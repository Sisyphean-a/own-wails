package remotesend

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Rule: 用户确认期间暂停空闲超时；取消仍有固定截止时间。
type deadlineConn struct {
	net.Conn
	mu        sync.Mutex
	cleanupMu sync.Mutex
	paused    bool
	cutoff    time.Time
}

func (c *deadlineConn) due() time.Time {
	due := time.Now().Add(30 * time.Second)
	if c.paused {
		due = time.Time{}
	}
	if !c.cutoff.IsZero() && (due.IsZero() || c.cutoff.Before(due)) {
		due = c.cutoff
	}
	return due
}
func (c *deadlineConn) Read(b []byte) (int, error) {
	c.mu.Lock()
	_ = c.Conn.SetReadDeadline(c.due())
	c.mu.Unlock()
	return c.Conn.Read(b)
}
func (c *deadlineConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	_ = c.Conn.SetWriteDeadline(c.due())
	c.mu.Unlock()
	return c.Conn.Write(b)
}
func (c *deadlineConn) pause(value bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.paused = value
	_ = c.Conn.SetDeadline(c.due())
}
func (c *deadlineConn) cancel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cutoff = time.Now().Add(5 * time.Second)
	_ = c.Conn.SetDeadline(c.due())
}

type connection struct {
	sftp    *sftp.Client
	ssh     *ssh.Client
	raw     *deadlineConn
	stop    func() bool
	hostKey ssh.PublicKey
}

func (c *connection) Close() { c.stop(); c.raw.Close(); c.sftp.Close(); c.ssh.Close() }

// Rule: 仅复用本窗口的已认证连接，不跨任务保留密码或私钥认证材料。
func (e *Engine) takeUploadConnection(ctx context.Context, server Server) (*connection, error) {
	e.mu.Lock()
	c, previous := e.idleUpload, e.idleServer
	e.idleUpload = nil
	e.idleServer = Server{}
	e.mu.Unlock()
	if c == nil {
		return nil, nil
	}
	if previous.ID != server.ID || previous.Host != server.Host || previous.Port != server.Port ||
		previous.Username != server.Username || previous.AuthType != server.AuthType ||
		previous.PrivateKeyPath != server.PrivateKeyPath || previous.RememberSecret != server.RememberSecret ||
		previous.HasSavedSecret != server.HasSavedSecret {
		c.Close()
		return nil, nil
	}
	addr := net.JoinHostPort(strings.Trim(server.Host, "[]"), strconv.Itoa(server.Port))
	if err := e.checkHost(addr, c.raw.RemoteAddr(), c.hostKey); err != nil {
		c.Close()
		return nil, err
	}
	c.stop = context.AfterFunc(ctx, c.raw.cancel)
	c.raw.pause(false)
	return c, nil
}

func (e *Engine) keepUploadConnection(ctx context.Context, server Server, c *connection) {
	if !c.stop() || ctx.Err() != nil {
		c.Close()
		return
	}
	// Rule: 等待下一次用户操作时暂停 IO 空闲截止时间，不主动保活或后台重连。
	c.raw.pause(true)
	e.mu.Lock()
	if e.closed || ctx.Err() != nil {
		e.mu.Unlock()
		c.Close()
		return
	}
	e.idleUpload, e.idleServer = c, server
	e.mu.Unlock()
}

func (e *Engine) connect(ctx context.Context, server Server, override *string) (*connection, error) {
	return e.connectAuth(ctx, server, override, nil)
}
func (e *Engine) connectAuth(ctx context.Context, server Server, override *string, cached *ssh.AuthMethod) (result *connection, err error) {
	secret, found, err := e.store.Secret(server)
	if err != nil {
		return nil, err
	}
	if override != nil {
		secret = *override
		found = true
	}
	getSecret := func() (string, error) {
		if found {
			return secret, nil
		}
		answer, err := e.ask(ctx, "secret_input", "输入认证信息", "请输入本次连接使用的密码或私钥口令", map[string]string{"server": server.Name, "authType": server.AuthType}, nil)
		if err != nil {
			return "", err
		}
		secret = answer.Secret
		found = true
		return secret, nil
	}
	var auth ssh.AuthMethod
	if cached != nil && *cached != nil {
		auth = *cached
	} else if server.AuthType == "password" {
		value, err := getSecret()
		if err != nil {
			return nil, err
		}
		auth = ssh.Password(value)
	} else {
		b, err := os.ReadFile(server.PrivateKeyPath)
		if err != nil {
			return nil, Failure("LOCAL_FILE_FAILED", "无法读取私钥文件，请重新选择")
		}
		signer, err := ssh.ParsePrivateKey(b)
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			value, askErr := getSecret()
			if askErr != nil {
				return nil, askErr
			}
			signer, err = ssh.ParsePrivateKeyWithPassphrase(b, []byte(value))
		}
		if err != nil {
			return nil, Failure("AUTH_FAILED", "无法解析私钥或解锁口令不正确，请检查认证信息")
		}
		auth = ssh.PublicKeys(signer)
	}
	if cached != nil {
		*cached = auth
	}
	addr := net.JoinHostPort(strings.Trim(server.Host, "[]"), strconv.Itoa(server.Port))
	conn, err := (&net.Dialer{Timeout: 30 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, Failure("CONNECTION_LOST", "无法连接 SSH 服务器，请检查地址、端口和网络")
	}
	raw := &deadlineConn{Conn: conn}
	stop := context.AfterFunc(ctx, raw.cancel)
	ok := false
	defer func() {
		if !ok {
			stop()
			raw.Close()
		}
	}()
	var hostKey ssh.PublicKey
	config := &ssh.ClientConfig{User: server.Username, Auth: []ssh.AuthMethod{auth}, Timeout: 30 * time.Second, HostKeyCallback: func(host string, remote net.Addr, key ssh.PublicKey) error {
		hostKey = key
		err := e.checkHost(host, remote, key)
		var f *Fault
		if !errors.As(err, &f) || f.Code != "HOST_UNKNOWN" {
			return err
		}
		raw.pause(true)
		answer, askErr := e.ask(ctx, "host_trust", "核对服务器身份", "请通过可信渠道核对指纹，确认后连接", map[string]string{"host": addr, "algorithm": key.Type(), "fingerprint": ssh.FingerprintSHA256(key)}, nil)
		raw.pause(false)
		if askErr != nil {
			return askErr
		}
		if answer.Decision != "accept" {
			return Failure("HOST_UNKNOWN", "已拒绝服务器身份，本次未上传")
		}
		return e.writeTrust(host, remote, key, "")
	}}
	sshConn, chans, reqs, err := ssh.NewClientConn(raw, addr, config)
	if err != nil {
		var f *Fault
		if errors.As(err, &f) {
			return nil, f
		}
		var network net.Error
		if errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
			return nil, Failure("CONNECTION_LOST", "SSH 握手期间网络中断")
		}
		return nil, Failure("AUTH_FAILED", "SSH 握手或认证失败，请检查凭据、服务器与网络")
	}
	client := ssh.NewClient(sshConn, chans, reqs)
	sf, err := sftp.NewClient(client)
	if err != nil {
		client.Close()
		var network net.Error
		if errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
			return nil, Failure("CONNECTION_LOST", "初始化 SFTP 时网络中断")
		}
		return nil, Failure("SFTP_UNAVAILABLE", "SSH 已连接但 SFTP 不可用，请检查服务器配置")
	}
	ok = true
	return &connection{sftp: sf, ssh: client, raw: raw, stop: stop, hostKey: hostKey}, nil
}
func (e *Engine) trustPath() string { return filepath.Join(e.store.Root, "known_hosts") }
func (e *Engine) checkHost(host string, remote net.Addr, key ssh.PublicKey) error {
	p := e.trustPath()
	if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		return Failure("HOST_UNKNOWN", "尚未信任此服务器")
	}
	verify, err := knownhosts.New(p)
	if err != nil {
		return Failure("CONFIG_READ_FAILED", "服务器信任记录损坏，请检查 known_hosts")
	}
	err = verify(host, remote, key)
	if err == nil {
		return nil
	}
	var mismatch *knownhosts.KeyError
	if errors.As(err, &mismatch) {
		if len(mismatch.Want) == 0 {
			return Failure("HOST_UNKNOWN", "尚未信任此服务器")
		}
		return &Fault{Code: "HOST_KEY_CHANGED", Message: "服务器指纹发生变化，连接已停止；请在管理窗口核实后更新", Details: map[string]string{"host": host, "oldFingerprint": ssh.FingerprintSHA256(mismatch.Want[0].Key), "newFingerprint": ssh.FingerprintSHA256(key), "algorithm": key.Type()}}
	}
	return Failure("HOST_KEY_CHANGED", "服务器身份验证失败，连接已停止")
}
func (e *Engine) writeTrust(host string, remote net.Addr, key ssh.PublicKey, old string) error {
	unlock, err := LockWait("known_hosts")
	if err != nil {
		return err
	}
	defer unlock()
	current := e.checkHost(host, remote, key)
	if current == nil {
		return nil
	}
	var fault *Fault
	if !errors.As(current, &fault) {
		return current
	}
	if old == "" && fault.Code != "HOST_UNKNOWN" {
		return current
	}
	if old != "" && (fault.Code != "HOST_KEY_CHANGED" || fault.Details["oldFingerprint"] != old) {
		return Failure("HOST_KEY_CHANGED", "原信任记录已改变，请重新测试并核对")
	}
	b, err := os.ReadFile(e.trustPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Failure("CONFIG_READ_FAILED", "无法读取主机信任记录")
	}
	normalized := knownhosts.Normalize(host)
	lines := []string{}
	removed := false
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Fields(line)
		if old != "" && len(fields) >= 3 && fields[0] == normalized {
			removed = true
			continue
		}
		lines = append(lines, line)
	}
	if old != "" && !removed {
		return Failure("CONFIG_WRITE_FAILED", "无法安全替换此信任记录，请检查 known_hosts")
	}
	lines = append(lines, knownhosts.Line([]string{normalized}, key))
	if err = AtomicWrite(e.trustPath(), []byte(strings.Join(lines, "\n")+"\n")); err != nil {
		return Failure("CONFIG_WRITE_FAILED", "主机信任记录保存失败")
	}
	return nil
}
func (e *Engine) updateTrust(ctx context.Context, server Server, update TrustUpdate) error {
	addr := net.JoinHostPort(strings.Trim(server.Host, "[]"), strconv.Itoa(server.Port))
	raw, err := (&net.Dialer{Timeout: 30 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return Failure("CONNECTION_LOST", "无法重新核实服务器身份")
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	_ = raw.SetDeadline(time.Now().Add(30 * time.Second))
	var observed ssh.PublicKey
	sentinel := errors.New("host probe complete")
	cfg := &ssh.ClientConfig{User: server.Username, HostKeyCallback: func(host string, remote net.Addr, key ssh.PublicKey) error { observed = key; return sentinel }}
	_, _, _, _ = ssh.NewClientConn(raw, addr, cfg)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if observed == nil || ssh.FingerprintSHA256(observed) != update.NewFingerprint {
		return Failure("HOST_KEY_CHANGED", "当前服务器指纹与刚确认的值不同，未更新记录")
	}
	return e.writeTrust(addr, raw.RemoteAddr(), observed, update.OldFingerprint)
}
