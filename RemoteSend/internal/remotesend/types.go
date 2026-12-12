package remotesend

import (
	"errors"
	"github.com/google/uuid"
)

type Fault struct {
	Code       string            `json:"code"`
	Message    string            `json:"message"`
	Field      string            `json:"field,omitempty"`
	FileID     string            `json:"fileId,omitempty"`
	RemotePath string            `json:"remotePath,omitempty"`
	Details    map[string]string `json:"details,omitempty"`
}

func (e *Fault) Error() string            { return e.Message }
func Failure(code, message string) *Fault { return &Fault{Code: code, Message: message} }
func AsFault(err error) *Fault {
	if err == nil {
		return nil
	}
	var f *Fault
	if errors.As(err, &f) {
		return f
	}
	return Failure("OPERATION_FAILED", err.Error())
}

type Result struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error *Fault `json:"error,omitempty"`
}

func Success(data any) Result { return Result{OK: true, Data: data} }
func ResultOf(data any, err error) Result {
	if err != nil {
		return Result{Error: AsFault(err)}
	}
	return Success(data)
}
func NewID() string          { return uuid.NewString() }
func ValidID(id string) bool { _, e := uuid.Parse(id); return e == nil && len(id) == 36 }

type Directory struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}
type Server struct {
	SyncID             string      `json:"syncId,omitempty"`
	ID                 string      `json:"id"`
	Name               string      `json:"name"`
	Host               string      `json:"host"`
	Port               int         `json:"port"`
	Username           string      `json:"username"`
	AuthType           string      `json:"authType"`
	PrivateKeyPath     string      `json:"privateKeyPath"`
	RememberSecret     bool        `json:"rememberSecret"`
	Directories        []Directory `json:"directories"`
	DefaultDirectoryID *string     `json:"defaultDirectoryId"`
	HasSavedSecret     bool        `json:"hasSavedSecret,omitempty"`
}
type Settings struct {
	SchemaVersion int      `json:"schemaVersion"`
	Servers       []Server `json:"servers"`
}
type SecretChange struct {
	Operation string `json:"operation"`
	Value     string `json:"value"`
}
type SaveInput struct {
	Settings Settings                `json:"settings"`
	Secrets  map[string]SecretChange `json:"secrets"`
}
type TestInput struct {
	Server Server  `json:"server"`
	Secret *string `json:"secret"`
}
type File struct {
	source       *localSource
	ID           string `json:"id"`
	RelativePath string `json:"relativePath"`
	IsDirectory  bool   `json:"isDirectory"`
	commit       commitEvidence
	LocalPath    string  `json:"localPath"`
	Name         string  `json:"name"`
	SizeBytes    *string `json:"sizeBytes"`
	State        string  `json:"state"`
	BytesSent    string  `json:"bytesSent"`
	RemotePath   string  `json:"remotePath"`
	Error        *Fault  `json:"error"`
	CleanupPath  string  `json:"cleanupPath"`
}

func MakeFile(p string) File {
	f, opened := describeLocal(p, false)
	if opened != nil {
		opened.Close()
	}
	return f
}

type Challenge struct {
	ID      string            `json:"id"`
	Kind    string            `json:"kind"`
	Title   string            `json:"title"`
	Message string            `json:"message"`
	Details map[string]string `json:"details"`
}
type CleanupArtifact struct {
	ServerName string `json:"serverName"`
	Endpoint   string `json:"endpoint"`
	Path       string `json:"path"`
}

type FileUpdate struct {
	Index int  `json:"index"`
	File  File `json:"file"`
}

type Snapshot struct {
	FilesDelta           bool              `json:"filesDelta"`
	BaseRevision         uint64            `json:"baseRevision"`
	FileUpdates          []FileUpdate      `json:"fileUpdates"`
	FollowDirectoryLinks bool              `json:"followDirectoryLinks"`
	LocalLinks           []LocalLink       `json:"localLinks"`
	OperationID          string            `json:"operationId"`
	ScannedItems         int               `json:"scannedItems"`
	ReconnectAttempt     int               `json:"reconnectAttempt"`
	ReconnectLimit       int               `json:"reconnectLimit"`
	Kind                 string            `json:"kind"`
	Revision             uint64            `json:"revision"`
	State                string            `json:"state"`
	ServerID             string            `json:"serverId"`
	ServerName           string            `json:"serverName"`
	RemoteDirectory      string            `json:"remoteDirectory"`
	Files                []File            `json:"files"`
	Cleanup              []CleanupArtifact `json:"cleanup"`
	LocalCleanup         []string          `json:"localCleanup"`
	Browser              *BrowserLocation  `json:"browser"`
	Progress             TransferProgress  `json:"progress"`
	Challenge            *Challenge        `json:"challenge"`
	Error                *Fault            `json:"error"`
}
type StartInput struct {
	FollowDirectoryLinks bool     `json:"followDirectoryLinks"`
	ServerID             string   `json:"serverId"`
	RemoteDirectory      string   `json:"remoteDirectory"`
	FileIDs              []string `json:"fileIds"`
}
type Answer struct {
	OperationID string `json:"operationId"`
	ChallengeID string `json:"challengeId"`
	Decision    string `json:"decision"`
	Secret      string `json:"secret"`
}
type TrustUpdate struct {
	ServerID       string `json:"serverId"`
	OldFingerprint string `json:"oldFingerprint"`
	NewFingerprint string `json:"newFingerprint"`
}

func Terminal(s string) bool { return s == "completed" || s == "failed" || s == "cancelled" }
func invalid(field, message string) error {
	return &Fault{Code: "INVALID_INPUT", Message: message, Field: field}
}
