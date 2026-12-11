import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { ClipboardSetText } from "../wailsjs/runtime/runtime";
import * as api from "./api";
import { Modal } from "./Modal";
import { PrivateKeyField } from "./PrivateKeyField";
import { IntegrationPanel } from "./IntegrationPanel";
import { ReceivePanel } from "./ReceivePanel";
import { DirectoryPicker } from "./DirectoryPicker";
import { terminal, type SnapshotView } from "./operations";
import { FileRows } from "./fileRows";
import { useOperations } from "./useOperations";
import type {
  Bootstrap,
  Settings,
  Server,
  FileItem,
  Fault,
  SecretChange,
} from "./api";

const labels: Record<string, string> = {
  pending: "待发送",
  uploading: "正在上传",
  success: "成功",
  failed: "失败",
  skipped: "已跳过",
  cancelled: "已取消",
  not_sent: "未发送",
  scanning: "正在扫描文件夹",
  reconnecting: "网络中断，正在重连",
  verifying: "正在核实远端提交结果",
  connecting: "正在连接",
  awaiting_input: "等待确认",
  cancelling: "正在取消",
  completed: "处理结束",
};
const clone = <T,>(v: T): T => structuredClone(v);
function bytes(value: string | null) {
  if (value === null) return "—";
  const n = BigInt(value);
  if (n < 1024n) return n + " B";
  if (n < 1048576n) return Number((n * 10n) / 1024n) / 10 + " KB";
  if (n < 1073741824n) return Number((n * 10n) / 1048576n) / 10 + " MB";
  return Number((n * 10n) / 1073741824n) / 10 + " GB";
}
function stateText(s: SnapshotView | null) {
  if (!s) return "待发送";
  if (s.kind === "test" && s.state === "completed")
    return "SSH 与 SFTP 连接成功";
  if (s.kind === "trust" && s.state === "completed") return "主机信任已更新";
  if (s.kind === "browse")
    return s.state === "browsing"
      ? "正在浏览远程目录"
      : terminal(s)
        ? "目录浏览已结束"
        : (labels[s.state] ?? s.state);
  if (s.state === "scanning")
    return "正在扫描 · 已发现 " + s.scannedItems + " 项";
  if (s.state === "reconnecting")
    return `网络中断 · 第 ${s.reconnectAttempt}/${s.reconnectLimit} 次重连`;
  if (s.state === "completed") {
    return s.progress.failedItems
      ? "处理结束 · 含未成功文件"
      : s.progress.succeededItems === s.progress.totalFiles + s.progress.totalDirectories
        ? "全部发送成功"
        : "处理结束";
  }
  return labels[s.state] ?? s.state;
}
function ErrorBox({ error }: { error: Fault | null }) {
  return error ? (
    <div className="error-box" role="alert">
      {error.message}
    </div>
  ) : null;
}
function TransferProgressBar({ snapshot }: { snapshot: SnapshotView }) {
  const p = snapshot.progress;
  const total = BigInt(p.totalBytes || "0"),
    sent = BigInt(p.sentBytes || "0");
  const percent =
    total > 0n
      ? Number((sent * 100n) / total)
      : p.totalFiles > 0
        ? Math.floor((p.succeededFiles * 100) / p.totalFiles)
        : 0;
  return (
    <section className="transfer-progress" aria-label="整体上传进度">
      <div className="actions">
        <span>
          已处理 {p.processedFiles}/{p.totalFiles} 个文件 · {p.totalDirectories}{" "}
          个目录
        </span>
        <span className="mono">
          {bytes(p.sentBytes)} / {bytes(p.totalBytes)} · {percent}%
        </span>
      </div>
      <progress
        max={100}
        value={snapshot.state === "scanning" ? undefined : percent}
        aria-label="已完成和当前文件的上传字节进度"
      />
      {snapshot.reconnectAttempt > 0 && (
        <small className="muted">
          本任务已重连 {snapshot.reconnectAttempt}/{snapshot.reconnectLimit}{" "}
          次；未完成文件从头传，已成功文件保留。
        </small>
      )}
    </section>
  );
}
function FileList({
  files,
  onOpen,
}: {
  files: FileRows;
  onOpen: (selection: { index: number; file: FileItem }) => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [top, setTop] = useState(0);
  const [height, setHeight] = useState(400);
  useEffect(() => {
    const el = ref.current!;
    const observer = new ResizeObserver(() => setHeight(el.clientHeight));
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  const virtual = files.length > 200;
  const start = virtual ? Math.max(0, Math.floor(top / 40) - 4) : 0;
  const end = virtual
    ? Math.min(files.length, start + Math.ceil(height / 40) + 8)
    : files.length;
  return (
    <section className="file-list" aria-label="本次文件">
      <div className="file-heading">
        <span>文件</span>
        <span>大小</span>
        <span>状态</span>
      </div>
      <div
        className="file-scroll"
        ref={ref}
        onScroll={(e) => setTop(e.currentTarget.scrollTop)}
      >
        {virtual && <div style={{ height: start * 40 }} />}
        {files.slice(start, end).map((f, offset) => (
          <button
            key={f.id}
            className="file-row"
            onClick={() => onOpen({ index: start + offset, file: f })}
            title={
              f.localPath + "\n" + (f.error?.message ?? "查看文件位置与结果")
            }
          >
            <span className="file-name">
              <strong>
                {f.isDirectory ? "文件夹 · " : ""}
                {f.relativePath || f.name}
              </strong>
              <small>
                {f.cleanupPath
                  ? "临时文件未清理"
                  : (f.error?.message ?? f.localPath)}
              </small>
            </span>
            <span className="mono muted">
              {f.isDirectory ? "目录" : bytes(f.sizeBytes)}
            </span>
            <span className={"state " + f.state}>
              {labels[f.state] ?? f.state}
            </span>
          </button>
        ))}
        {virtual && <div style={{ height: (files.length - end) * 40 }} />}
      </div>
    </section>
  );
}
function directoryFor(server: Server, selection: api.SendSelection) {
  return (
    selection.directories[server.id] ??
    server.directories.find((d) => d.id === server.defaultDirectoryId)?.path ??
    ""
  );
}
const newServer = (): Server => ({
  id: crypto.randomUUID(),
  name: "",
  host: "",
  port: 22,
  username: "",
  authType: "privateKey",
  privateKeyPath: "",
  rememberSecret: false,
  directories: [],
  defaultDirectoryId: null,
});
export default function App() {
  const [boot, setBoot] = useState<Bootstrap | null>(null);
  const [settings, setSettings] = useState<Settings>({
    schemaVersion: 1,
    servers: [],
  });
  const [baseline, setBaseline] = useState<Settings>({
    schemaVersion: 1,
    servers: [],
  });
  const [selectionError, setSelectionError] = useState<Fault | null>(null);
  const remembered = useRef<api.SendSelection>({
    schemaVersion: 1,
    lastServerId: "",
    directories: {},
  });
  const selectionQueue = useRef<Promise<void>>(Promise.resolve());
  const [error, setError] = useState<Fault | null>(null);
  const [working, setWorking] = useState(false);
  const [selected, setSelected] = useState("");
  const [serverId, setServerId] = useState("");
  const [directory, setDirectory] = useState("");
  const [followDirectoryLinks, setFollowDirectoryLinks] = useState(false);
  const [query, setQuery] = useState("");
  const [dirty, setDirty] = useState(false);
  const [secrets, setSecrets] = useState<Record<string, SecretChange>>({});
  const [switchTo, setSwitchTo] = useState<string | null>(null);
  const [deleteId, setDeleteId] = useState<string | null>(null);
  const [fileSelection, setFileSelection] = useState<{ index: number; file: FileItem } | null>(null);
  const detail = fileSelection?.file;
  const [cleanupDialog, setCleanupDialog] = useState(false);
  const [cleanupCopyError, setCleanupCopyError] = useState<Fault | null>(null);
  const [trustDialog, setTrustDialog] = useState(false);
  const [importPreview, setImportPreview] = useState<Settings | null>(null);
  const [configNotice, setConfigNotice] = useState("");
  const {
    operationSnapshot, browserSnapshot, browserRequest, snapshot, busy,
    dismissedChallenge, secretInput, closeDialog, operations,
  } = useOperations({
    dirty,
    onBootstrap: (b) => {
      setBoot(b);
      setSettings(b.settings);
      setBaseline(clone(b.settings));
      setSelected(b.settings.servers[0]?.id ?? "");
      remembered.current = b.sendSelection;
      setSelectionError(b.selectionError);
      const previous = b.settings.servers.find(
        (s) => s.id === b.sendSelection.lastServerId,
      );
      if (b.mode === "send" && previous) {
        setServerId(previous.id);
        setDirectory(directoryFor(previous, b.sendSelection));
      }
      setError(b.configError);
    },
    beforeExit: () => rememberTarget(serverId, directory),
    onError: setError,
  });
  const {
    run: runOperation, setDismissedChallenge, setSecretInput, setCloseDialog,
  } = operations;
  const selectedFiles = useMemo(() => FileRows.from((boot?.files ?? []).map((f) =>
    followDirectoryLinks && f.error?.code === "LOCAL_LINK_DISABLED"
      ? { ...f, state: "pending", error: null }
      : f,
  )), [boot, followDirectoryLinks]);
  const files = operationSnapshot?.kind === "upload" ? operationSnapshot.files : selectedFiles;
  const current = settings.servers.find((s) => s.id === selected);
  const target = settings.servers.find((s) => s.id === serverId);
  const refs = useRef({ busy, dirty, serverId, directory });
  refs.current = { busy, dirty, serverId, directory };
  const refresh = useCallback(async () => {
    if (refs.current.busy) return;
    try {
      const s = await api.settings();
      setSettings(s);
      setError(null);
      if (!s.servers.some((x) => x.id === refs.current.serverId)) {
        setServerId("");
        setDirectory("");
      }
    } catch (e) {
      setError(api.fault(e));
    }
  }, []);
  useEffect(() => {
    if (boot?.mode !== "send" && boot?.mode !== "receive") return;
    const onFocus = () => {
      void refresh();
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [boot?.mode, refresh]);
  useEffect(() => {
    if (boot) void api.dirty(dirty).catch((e) => setError(api.fault(e)));
  }, [boot, dirty]);
  useEffect(() => {
    if (working || !error?.field) return;
    const input =
      document.querySelector<HTMLInputElement>('[aria-invalid="true"]') ??
      (error.field.endsWith(".directories")
        ? document.querySelector<HTMLInputElement>(".directory-list input")
        : null);
    input?.focus();
  }, [error, selected, working]);
  useEffect(() => {
    setFileSelection((old) => {
      if (!old) return null;
      const row = files.at(old.index);
      if (row?.id === old.file.id) return row === old.file ? old : { ...old, file: row };
      const index = files.findIndex((f) => f.id === old.file.id);
      return index === -1 ? old : { index, file: files.at(index)! };
    });
  }, [files]);
  async function run(action: () => Promise<unknown>) {
    setWorking(true);
    setError(null);
    try {
      return await action();
    } catch (e) {
      const f = api.fault(e);
      setError(f);
      if (f.field) {
        const id = f.field.split(".")[1];
        if (settings.servers.some((s) => s.id === id)) setSelected(id);
      }
      return undefined;
    } finally {
      setWorking(false);
    }
  }
  function edit(patch: Partial<Server>) {
    if (!current) return;
    setSettings((s) => ({
      ...s,
      servers: s.servers.map((x) =>
        x.id === current.id ? { ...x, ...patch } : x,
      ),
    }));
    setDirty(true);
  }
  function rememberTarget(id: string, path: string) {
    if (!id) return selectionQueue.current;
    remembered.current = {
      ...remembered.current,
      lastServerId: id,
      directories: { ...remembered.current.directories, [id]: path },
    };
    selectionQueue.current = selectionQueue.current
      .then(() => api.rememberTarget(id, path))
      .then(() => setSelectionError(null))
      .catch((e) => setSelectionError(api.fault(e)));
    return selectionQueue.current;
  }
  function chooseDirectory(path: string) {
    setDirectory(path);
    void rememberTarget(serverId, path);
  }
  function pickServer(id: string) {
    setServerId(id);
    const s = settings.servers.find((x) => x.id === id);
    const path = s ? directoryFor(s, remembered.current) : "";
    setDirectory(path);
    void rememberTarget(id, path);
  }
  async function save(): Promise<boolean> {
    let saved = false;
    await run(async () => {
      const s = await api.save(settings, secrets);
      setSettings(s);
      setBaseline(clone(s));
      setSecrets({});
      setDirty(false);
      saved = true;
    });
    return saved;
  }
  function discard() {
    setSettings(clone(baseline));
    setSecrets({});
    setDirty(false);
    setError(null);
  }
  function chooseObject(id: string) {
    if (id === selected) return;
    if (dirty) setSwitchTo(id);
    else {
      setSelected(id);
      setError(null);
    }
  }
  function openSendDirectoryPicker() {
    if (!target || busy || working) return;
    setError(null);
    operations.openBrowser(target, null, { initialPath: directory });
  }
  function openDirectoryPicker() {
    if (!current || busy || working) return;
    setError(null);
    const secret = secrets[current.id]?.operation === "set"
      ? secrets[current.id].value : null;
    operations.openBrowser(current, secret, { preserveError: true });
  }
  async function begin() {
    await run(async () => {
      await rememberTarget(serverId, directory);
      await runOperation(() => api.start(
        serverId, directory, boot!.files.map((f) => f.id), followDirectoryLinks,
      ));
    });
  }
  async function answer(decision: string) {
    await run(() => operations.answer(decision));
  }
  async function stop() {
    await run(operations.cancel);
  }
  const fieldError = (field: string) =>
    error?.field === field || error?.field?.endsWith("." + field)
      ? error.message
      : undefined;
  function textField(
    field: "name" | "host" | "username",
    label: string,
    extra?: ReactNode,
  ) {
    return (
      <label className="field">
        {label}
        <div className="input-action">
          <input
            value={current?.[field] ?? ""}
            onChange={(e) => edit({ [field]: e.target.value })}
            aria-invalid={!!fieldError(field)}
          />
          {extra}
        </div>
        {fieldError(field) && (
          <small className="field-error">{fieldError(field)}</small>
        )}
      </label>
    );
  }
  const challenge = snapshot?.challenge;
  const activeChallenge =
    challenge &&
    challenge.id !== dismissedChallenge &&
    !closeDialog &&
    !detail &&
    !cleanupDialog;
  if (!boot)
    return (
      <main className="startup" aria-busy={!error}>
        <h1>发送到远程服务器</h1>
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <p className="muted">
            <span className="spinner" />
            正在读取配置
          </p>
        )}
      </main>
    );
  return (
    <main className={"app " + boot.mode}>
      {boot.mode !== "manage" && <header className={"topbar" + (boot.mode === "receive" ? " receive-topbar" : "")}>
        <div>
          <h1>{boot.mode === "receive" ? "获取文件" : "发送文件"}</h1>
          <p className="context" title={boot.mode === "receive" ? boot.localDirectory : undefined}>
            {boot.mode === "receive" ? <><span>保存到 · </span><strong className="destination-path">{boot.localDirectory}</strong></> : files.length + " 个文件或目录"}
          </p>
        </div>
        <span className="muted">SFTP</span>
      </header>}
      {boot.mode === "manage" && <>
        <IntegrationPanel disabled={busy || working} />
        <section className="configuration-transfer" aria-label="配置迁移">
          <div>
            <strong>配置迁移</strong>
            <small>{dirty ? "请先保存或放弃修改，再导入或导出。" : "迁移服务器和常用目录，不包含密码、私钥文件及主机信任。"}</small>
            {configNotice && <small role="status" className="configuration-notice">{configNotice}</small>}
          </div>
          <div className="actions">
            <button disabled={busy || working || dirty} title="从 JSON 配置文件新增服务器，不覆盖本机配置"
              onClick={() => void run(async () => {
                setConfigNotice("");
                const incoming = await api.readSettingsImport();
                if (incoming) setImportPreview(incoming);
              })}>导入配置</button>
            <button disabled={busy || working || dirty || baseline.servers.length === 0} title="导出已保存的配置，文件中包含服务器地址和用户名，请妥善保管"
              onClick={() => void run(async () => {
                setConfigNotice("");
                const path = await api.exportSettings();
                if (path) setConfigNotice(`已导出到 ${path}`);
              })}>导出配置</button>
          </div>
        </section>
      </>}
      {boot.mode === "receive" ? <ReceivePanel boot={boot} settings={settings} snapshot={operationSnapshot} working={working} error={error} run={run} runOperation={runOperation} onOpenManager={() => void run(api.manager)} /> : boot.mode === "send" ? (
        <>
          <section className="target-bar" aria-busy={working}>
            <div className="target-grid">
              <label className="field">
                服务器
                <select
                  value={serverId}
                  disabled={busy || working}
                  onChange={(e) => pickServer(e.target.value)}
                >
                  <option value="">选择服务器</option>
                  {settings.servers.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name} · {s.username}@{s.host}:{s.port}
                    </option>
                  ))}
                </select>
              </label>
              <label className="field">
                常用目录
                <select
                  disabled={!target || busy || working}
                  value={
                    target?.directories.find((d) => d.path === directory)?.id ??
                    ""
                  }
                  onChange={(e) =>
                    chooseDirectory(
                      target?.directories.find((d) => d.id === e.target.value)
                        ?.path ?? "",
                    )
                  }
                >
                  <option value="">手动输入或浏览目录</option>
                  {target?.directories.map((d) => (
                    <option key={d.id} value={d.id}>
                      {d.name}
                    </option>
                  ))}
                </select>
              </label>
            </div>
            <div className="field">
              <label htmlFor="send-directory">目标目录</label>
              <div className="input-action">
                <input
                  id="send-directory"
                  className="mono"
                  value={directory}
                  disabled={busy || working}
                  onChange={(e) => setDirectory(e.target.value)}
                  onBlur={() => {
                    if (serverId) void rememberTarget(serverId, directory);
                  }}
                  aria-invalid={error?.field === "remoteDirectory"}
                />
                <button
                  disabled={!target || busy || working}
                  onClick={openSendDirectoryPicker}
                >
                  浏览远程目录
                </button>
              </div>
            </div>
            {boot.files.some((f) => f.isDirectory || f.error?.code === "LOCAL_LINK_DISABLED") && (
              <details className="send-options"
                open={boot.files.some((f) => f.error?.code === "LOCAL_LINK_DISABLED") ? true : undefined}>
                <summary>发送选项{followDirectoryLinks ? " · 已开启目录链接跟随" : ""}</summary>
                <label className="check local-links-option">
                  <input type="checkbox" checked={followDirectoryLinks}
                    disabled={busy || working}
                    onChange={(e) => setFollowDirectoryLinks(e.target.checked)} />
                  <span>跟随本地目录链接，上传实际内容</span>
                </label>
                <small className="muted">仅影响下一次发送；默认不跟随。开启后扫描实际内容，连接前统一确认链接位置，不修改原链接。</small>
              </details>
            )}
            {settings.servers.length === 0 && (
              <div className="empty-inline">
                <span>尚未配置服务器 · 添加后继续发送</span>
                <button onClick={() => void run(api.manager)}>
                  添加服务器
                </button>
              </div>
            )}
          </section>
          <ErrorBox error={error ?? snapshot?.error ?? null} />
          <ErrorBox error={selectionError} />
          {!!snapshot?.cleanup.length && (
            <div className="notice">
              <span>{snapshot.cleanup.length} 处远程临时文件尚未确认清理</span>
              <button
                onClick={() => {
                  setCleanupCopyError(null);
                  setCleanupDialog(true);
                }}
              >
                查看待清理位置
              </button>
            </div>
          )}
          {challenge && !activeChallenge && (
            <div className="notice">
              任务等待确认
              <button onClick={() => setDismissedChallenge("")}>
                继续处理
              </button>
            </div>
          )}
          {operationSnapshot?.kind === "upload" &&
            operationSnapshot.progress && (
              <TransferProgressBar snapshot={operationSnapshot} />
            )}
          <FileList files={files} onOpen={setFileSelection} />
          <footer className="footer">
            <div className="summary">
              <span className={busy ? "spinner" : ""} />
              <strong role="status">{stateText(snapshot)}</strong>
              {operationSnapshot?.kind === "upload" && (
                <span className="muted">
                  {operationSnapshot.progress.succeededItems} 成功 · {operationSnapshot.progress.failedItems} 失败 · {operationSnapshot.progress.skippedItems} 跳过
                </span>
              )}
              {operationSnapshot?.kind === "upload" && (
                <span className="muted last-target" title="此处是上次发送位置；重试仍使用此位置，重新发送使用上方当前目标。">
                  {terminal(operationSnapshot) ? "上次发送" : "正在发送"}：{operationSnapshot.serverName} · {operationSnapshot.remoteDirectory}
                </span>
              )}
            </div>
            <div className="actions">
              <button onClick={() => void run(api.manager)} disabled={working}>
                管理服务器
              </button>
              <button
                onClick={() => void refresh()}
                disabled={busy || working}
                title={busy ? "上传结束后可刷新配置" : "重新读取服务器配置"}
              >
                刷新配置
              </button>
              {busy ? (
                <button
                  className="danger"
                  disabled={working || snapshot?.state === "cancelling"}
                  onClick={() => void stop()}
                >
                  取消上传
                </button>
              ) : snapshot && terminal(snapshot) ? (
                <>
                  {files.findIndex(
                    (f) => f.state === "failed" || f.state === "not_sent",
                  ) !== -1 && (
                    <button
                      disabled={working}
                      title={`仅重试上次目标：${operationSnapshot?.serverName} · ${operationSnapshot?.remoteDirectory}`}
                      onClick={() =>
                        void run(() => runOperation(api.retry))
                      }
                    >
                      重试未成功文件
                    </button>
                  )}
                  <button
                    disabled={!target || !directory || working}
                    title="将本次选中的全部文件发送到上方当前目标；不会沿用上次的成功或跳过状态"
                    onClick={() => void begin()}
                  >
                    发送到此位置
                  </button>
                  <button className="primary" disabled={working} onClick={() => void run(api.exit)}>关闭窗口</button>
                </>
              ) : (
                <button
                  className="primary"
                  disabled={!target || !directory || working}
                  title={
                    !target
                      ? "请先选择服务器"
                      : !directory
                        ? "请填写目标目录"
                        : undefined
                  }
                  onClick={() => void begin()}
                >
                  发送文件
                </button>
              )}
            </div>
          </footer>
        </>
      ) : (
        <>
          <div className="manager-body">
            <aside className="sidebar">
              <div className="sidebar-tools">
                <input
                  aria-label="搜索服务器"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder="搜索服务器"
                />
                <button
                  className="icon"
                  aria-label="新增服务器"
                  disabled={busy || working}
                  onClick={() => {
                    if (dirty) {
                      setError({
                        code: "UNSAVED",
                        message: "请先保存或放弃当前修改，再新增服务器",
                      });
                      return;
                    }
                    const s = newServer();
                    setSettings((v) => ({ ...v, servers: [...v.servers, s] }));
                    setSelected(s.id);
                    setDirty(true);
                  }}
                >
                  ＋
                </button>
              </div>
              <nav aria-label="服务器">
                {settings.servers
                  .filter((s) =>
                    (s.name + s.host)
                      .toLowerCase()
                      .includes(query.toLowerCase()),
                  )
                  .map((s) => (
                    <button
                      className={
                        "server-row " + (s.id === selected ? "selected" : "")
                      }
                      key={s.id}
                      disabled={busy || working}
                      aria-current={s.id === selected ? "true" : undefined}
                      onClick={() => chooseObject(s.id)}
                    >
                      <strong>{s.name || "未命名服务器"}</strong>
                      <small className="mono">
                        {s.username ? s.username + "@" : ""}
                        {s.host || "尚未填写地址"}
                        {s.host ? ":" + s.port : ""}
                      </small>
                    </button>
                  ))}
              </nav>
            </aside>
            <section className="editor" aria-label="服务器配置">
              <ErrorBox
                error={
                  [
                    "name",
                    "host",
                    "port",
                    "username",
                    "privateKeyPath",
                    "directories",
                    "secret",
                  ].some((field) => fieldError(field))
                    ? null
                    : error
                }
              />
              {!current ? (
                <div className="empty">
                  <h2>尚未选择服务器</h2>
                  <p>新增服务器，配置登录方式和常用目录。</p>
                  <button
                    className="primary"
                    onClick={() => {
                      const s = newServer();
                      setSettings((v) => ({
                        ...v,
                        servers: [...v.servers, s],
                      }));
                      setSelected(s.id);
                      setDirty(true);
                    }}
                  >
                    新增服务器
                  </button>
                </div>
              ) : (
                <div className="form-scroll">
                  <fieldset disabled={busy || working}>
                    <section className="form-section">
                      <h2>连接</h2>
                      <div className="form-grid">
                        {textField("name", "服务器名称")}
                        {textField("host", "主机地址")}
                        <label className="field">
                          SSH 端口
                          <input
                            type="number"
                            min={1}
                            max={65535}
                            value={current.port || ""}
                            aria-invalid={!!fieldError("port")}
                            onChange={(e) =>
                              edit({ port: Number(e.target.value) })
                            }
                          />
                          {fieldError("port") && (
                            <small className="field-error">
                              {fieldError("port")}
                            </small>
                          )}
                        </label>
                        {textField("username", "用户名")}
                      </div>
                    </section>
                    <section className="form-section">
                      <h2>认证</h2>
                      <label className="field">
                        认证方式
                        <select
                          value={current.authType}
                          onChange={(e) => {
                            edit({
                              authType: e.target.value as Server["authType"],
                              rememberSecret: false,
                            });
                            setSecrets((s) => ({
                              ...s,
                              [current.id]: { operation: "delete", value: "" },
                            }));
                          }}
                        >
                          <option value="privateKey">SSH 私钥</option>
                          <option value="password">密码</option>
                        </select>
                      </label>
                      {current.authType === "privateKey" && (
                        <PrivateKeyField
                          key={current.id}
                          value={current.privateKeyPath}
                          onChange={(privateKeyPath) =>
                            edit({ privateKeyPath })
                          }
                          error={fieldError("privateKeyPath")}
                        />
                      )}
                      <label className="field">
                        {current.authType === "password" ? "密码" : "私钥口令"}
                        <SecretField
                          value={secrets[current.id]?.value ?? ""}
                          onChange={(value) => {
                            setSecrets((s) => ({
                              ...s,
                              [current.id]: {
                                operation: value ? "set" : "keep",
                                value,
                              },
                            }));
                            setDirty(true);
                          }}
                          saved={!!current.hasSavedSecret}
                          error={fieldError("secret")}
                        />
                      </label>
                      <label className="check">
                        <input
                          type="checkbox"
                          checked={current.rememberSecret}
                          onChange={(e) =>
                            edit({ rememberSecret: e.target.checked })
                          }
                        />
                        保存到 Windows 凭据管理器
                      </label>
                      {current.hasSavedSecret && (
                        <button
                          className="text-button"
                          onClick={() => {
                            setSecrets((s) => ({
                              ...s,
                              [current.id]: { operation: "delete", value: "" },
                            }));
                            edit({ rememberSecret: false });
                          }}
                        >
                          移除已保存凭据（保存后生效）
                        </button>
                      )}
                    </section>
                    <section className="form-section">
                      <div className="section-heading">
                        <h2>常用目录</h2>
                        <button onClick={openDirectoryPicker}>
                          浏览远程目录
                        </button>
                        <button
                          onClick={() =>
                            edit({
                              directories: [
                                ...current.directories,
                                { id: crypto.randomUUID(), name: "", path: "" },
                              ],
                            })
                          }
                        >
                          手动添加目录
                        </button>
                      </div>
                      {current.directories.length === 0 ? (
                        <p className="muted">
                          未设置常用目录，发送时可手动填写。
                        </p>
                      ) : (
                        <div className="directory-list">
                          <label className="check">
                            <input
                              type="radio"
                              name="default-directory"
                              checked={current.defaultDirectoryId === null}
                              onChange={() =>
                                edit({ defaultDirectoryId: null })
                              }
                            />
                            不设默认目录
                          </label>
                          {current.directories.map((d) => (
                            <div className="directory-row" key={d.id}>
                              <label className="field">
                                名称
                                <input
                                  value={d.name}
                                  onChange={(e) =>
                                    edit({
                                      directories: current.directories.map(
                                        (x) =>
                                          x.id === d.id
                                            ? { ...x, name: e.target.value }
                                            : x,
                                      ),
                                    })
                                  }
                                />
                              </label>
                              <label className="field grow">
                                远程绝对路径
                                <input
                                  className="mono"
                                  value={d.path}
                                  onChange={(e) =>
                                    edit({
                                      directories: current.directories.map(
                                        (x) =>
                                          x.id === d.id
                                            ? { ...x, path: e.target.value }
                                            : x,
                                      ),
                                    })
                                  }
                                />
                              </label>
                              <label className="check default-choice">
                                <input
                                  type="radio"
                                  name="default-directory"
                                  checked={current.defaultDirectoryId === d.id}
                                  onChange={() =>
                                    edit({ defaultDirectoryId: d.id })
                                  }
                                />
                                默认
                              </label>
                              <button
                                className="icon"
                                aria-label={"删除目录 " + d.name}
                                onClick={() => setDeleteId(d.id)}
                              >
                                ×
                              </button>
                            </div>
                          ))}
                        </div>
                      )}
                      {fieldError("directories") && (
                        <p className="field-error">
                          {fieldError("directories")}
                        </p>
                      )}
                    </section>
                  </fieldset>
                </div>
              )}
              <div className="editor-footer">
                <div>
                  <span role="status">
                    {working
                      ? "正在处理"
                      : dirty
                        ? "有未保存修改"
                        : "配置已保存"}
                  </span>
                  {snapshot?.kind !== "upload" &&
                    snapshot &&
                    snapshot.serverId === selected && (
                      <p className={snapshot.error ? "field-error" : "muted"}>
                        {stateText(snapshot)}
                      </p>
                    )}
                </div>
                <div className="actions">
                  {current && (
                    <button
                      className="danger-text"
                      disabled={busy || working}
                      onClick={() => setDeleteId(current.id)}
                    >
                      删除服务器
                    </button>
                  )}
                  {dirty && (
                    <button
                      disabled={busy || working}
                      onClick={() => {
                        setSwitchTo(selected);
                      }}
                    >
                      放弃修改
                    </button>
                  )}
                  {current && (
                    <button
                      disabled={busy || working}
                      onClick={() =>
                        void run(async () =>
                          runOperation(() =>
                            api.test(
                              current,
                              secrets[current.id]?.operation === "set"
                                ? secrets[current.id].value
                                : null,
                            ),
                          ),
                        )
                      }
                    >
                      测试连接
                    </button>
                  )}
                  {busy && snapshot && (
                    <button disabled={working} onClick={() => void stop()}>
                      取消操作
                    </button>
                  )}
                  <button
                    className="primary"
                    disabled={!dirty || busy || working}
                    title={
                      !dirty
                        ? "尚无修改"
                        : busy
                          ? "请先结束当前操作"
                          : undefined
                    }
                    onClick={() => void save()}
                  >
                    保存配置
                  </button>
                </div>
              </div>
              {snapshot?.kind !== "upload" &&
                snapshot?.error &&
                snapshot.serverId === selected && (
                  <div className="connection-result">
                    <ErrorBox error={snapshot.error} />
                    {snapshot.error.code === "HOST_KEY_CHANGED" &&
                      snapshot.error.details && (
                        <>
                          <dl>
                            <dt>原指纹</dt>
                            <dd className="mono">
                              {snapshot.error.details.oldFingerprint}
                            </dd>
                            <dt>新指纹</dt>
                            <dd className="mono">
                              {snapshot.error.details.newFingerprint}
                            </dd>
                          </dl>
                          <button
                            disabled={dirty || busy || working}
                            title={dirty ? "请先保存连接配置" : undefined}
                            onClick={() => setTrustDialog(true)}
                          >
                            核对并更新主机信任
                          </button>
                        </>
                      )}
                  </div>
                )}
              {challenge && !activeChallenge && (
                <div className="notice">
                  连接等待确认
                  <button onClick={() => setDismissedChallenge("")}>
                    继续处理
                  </button>
                </div>
              )}
            </section>
          </div>
        </>
      )}
      {browserRequest && (
        <DirectoryPicker
          request={browserRequest}
          mode={boot.mode === "send" ? "single" : "multiple"}
          snapshot={browserSnapshot}
          onResumeChallenge={() => setDismissedChallenge("")}
          onClose={(directories) => operations.dismissBrowser(() => {
            if (!directories) return;
            if (boot.mode === "send") {
              if (browserRequest.serverId === serverId && directories[0])
                chooseDirectory(directories[0].path);
              return;
            }
            const server = settings.servers.find(
              (s) => s.id === browserRequest.serverId,
            );
            if (!server) {
              setError({
                code: "INVALID_INPUT",
                message: "服务器配置已不存在，请重新选择",
              });
              return;
            }
            const additions = directories.filter(
              (d) =>
                !server.directories.some(
                  (existing) => existing.path === d.path,
                ),
            );
            if (additions.length) {
              setSettings((s) => ({
                ...s,
                servers: s.servers.map((item) =>
                  item.id === server.id
                    ? {
                        ...item,
                        directories: [...item.directories, ...additions],
                      }
                    : item,
                ),
              }));
              setDirty(true);
            }
          })}
        />
      )}
      {importPreview && (
        <Modal title="确认导入配置" onDismiss={() => { if (!working) { setImportPreview(null); setError(null); } }}>
          <p>将新增 {importPreview.servers.length} 台服务器，保留本机已有配置和凭据。同名服务器也会作为新项添加，重复导入会产生重复项。</p>
          <div className="configuration-preview">
            {importPreview.servers.map(server => <div key={server.id}>
              <strong>{server.name}</strong>
              <span className="mono">{server.username}@{server.host}:{server.port}</span>
              <small>{server.directories.length} 个常用目录 · {server.authType === "privateKey" ? "SSH 私钥，导入后请核对本机私钥路径" : "密码认证，连接时需重新输入"}</small>
            </div>)}
          </div>
          <p className="muted">不会导入密码、私钥内容或主机信任记录，也不会自动连接。首次连接仍需核对服务器指纹。</p>
          <ErrorBox error={error} />
          <div className="dialog-actions">
            <button autoFocus disabled={working} onClick={() => { setImportPreview(null); setError(null); }}>取消</button>
            <button className="primary" disabled={working || importPreview.servers.length === 0}
              onClick={() => void run(async () => {
                const merged = await api.importSettings(importPreview);
                const firstNew = merged.servers.find(server => !baseline.servers.some(existing => existing.id === server.id));
                setSettings(merged);
                setBaseline(clone(merged));
                setSecrets({});
                setDirty(false);
                setQuery("");
                if (firstNew) setSelected(firstNew.id);
                setConfigNotice(`已导入 ${importPreview.servers.length} 台服务器，请核对认证信息和私钥路径。`);
                setImportPreview(null);
              })}>{working ? "正在导入" : "确认导入"}</button>
          </div>
        </Modal>
      )}
      {cleanupDialog && snapshot && (
        <Modal
          title="尚未确认清理的远程位置"
          onDismiss={() => setCleanupDialog(false)}
        >
          <dl className="details">
            {snapshot.cleanup.map((artifact) => (
              <div key={artifact.endpoint + "\n" + artifact.path}>
                <dt>
                  {artifact.serverName} · {artifact.endpoint}
                </dt>
                <dd className="mono">{artifact.path}</dd>
              </div>
            ))}
          </dl>
          <ErrorBox error={cleanupCopyError} />
          <div className="dialog-actions">
            <button
              onClick={() => {
                setCleanupCopyError(null);
                void ClipboardSetText(
                  snapshot.cleanup
                    .map(
                      (a) => a.serverName + " [" + a.endpoint + "] " + a.path,
                    )
                    .join("\n"),
                )
                  .then((ok) => {
                    if (!ok)
                      setCleanupCopyError({
                        code: "CLIPBOARD_FAILED",
                        message: "复制失败，请手动记录这些位置后重试",
                      });
                  })
                  .catch((e) => setCleanupCopyError(api.fault(e)));
              }}
            >
              复制全部位置
            </button>
            <button autoFocus onClick={() => setCleanupDialog(false)}>
              关闭列表
            </button>
          </div>
        </Modal>
      )}
      {detail && (
        <Modal title={detail.name} onDismiss={() => setFileSelection(null)}>
          <dl className="details">
            <dt>本地位置</dt>
            <dd className="mono">{detail.localPath}</dd>
            <dt>状态</dt>
            <dd>{labels[detail.state]}</dd>
            {detail.remotePath && (
              <>
                <dt>远程位置</dt>
                <dd className="mono">{detail.remotePath}</dd>
              </>
            )}
            {detail.error && (
              <>
                <dt>失败原因</dt>
                <dd className="field-error">{detail.error.message}</dd>
              </>
            )}
            {detail.cleanupPath && (
              <>
                <dt>待清理位置</dt>
                <dd className="mono">{detail.cleanupPath}</dd>
              </>
            )}
          </dl>
          <div className="dialog-actions">
            {detail.cleanupPath && (
              <button onClick={() => void ClipboardSetText(detail.cleanupPath)}>
                复制待清理位置
              </button>
            )}
            <button autoFocus onClick={() => setFileSelection(null)}>
              关闭详情
            </button>
          </div>
        </Modal>
      )}
      {activeChallenge && snapshot && (
        <Modal
          title={challenge.title}
          onDismiss={() => setDismissedChallenge(challenge.id)}
        >
          <p>{challenge.message}</p>
          <dl className="details">
            {Object.entries(challenge.details).map(([key, value]) => (
              <div key={key}>
                <dt>
                  {{
                    host: "服务器",
                    server: "服务器",
                    algorithm: "算法",
                    fingerprint: "SHA-256 指纹",
                    remotePath: "远程文件",
                    localPath: "本地文件",
                    authType: "认证方式",
                  }[key] ?? key}
                </dt>
                <dd className="mono">{value}</dd>
              </div>
            ))}
          </dl>
          {challenge.kind === "local_links" && (
            <div className="local-link-list" aria-label="本次目录链接实际位置">
              {snapshot.localLinks.map((link) => (
                <div className="local-link-item" key={link.path}>
                  <strong>{link.kind}{link.outsideSelection ? " · 选区外" : ""}</strong>
                  <span className="mono">{link.path}</span>
                  <span className="muted">实际位置</span>
                  <span className="mono">{link.target}</span>
                </div>
              ))}
            </div>
          )}
          {challenge.kind === "secret_input" && (
            <label className="field">
              本次认证信息
              <SecretField value={secretInput} onChange={setSecretInput} />
            </label>
          )}
          <ErrorBox error={error} />
          <div className="dialog-actions">
            {challenge.kind === "host_trust" ? (
              <>
                <button
                  autoFocus
                  disabled={working}
                  onClick={() => void answer("reject")}
                >
                  拒绝连接
                </button>
                <button
                  className="primary"
                  disabled={working}
                  onClick={() => void answer("accept")}
                >
                  信任此指纹
                </button>
              </>
            ) : challenge.kind === "local_links" ? (
              <>
                <button autoFocus disabled={working} onClick={() => void answer("cancel")}>取消发送</button>
                <button className="primary" disabled={working} onClick={() => void answer("follow")}>确认上传实际内容</button>
              </>
            ) : challenge.kind === "file_conflict" ? (
              <>
                <button
                  autoFocus
                  disabled={working}
                  onClick={() => void answer("skip")}
                >
                  跳过文件
                </button>
                <button
                  className="danger"
                  disabled={working}
                  onClick={() => void answer("overwrite")}
                >
                  覆盖文件
                </button>
              </>
            ) : (
              <>
                <button
                  autoFocus
                  disabled={working}
                  onClick={() => void answer("cancel")}
                >
                  取消连接
                </button>
                <button
                  className="primary"
                  disabled={working || !secretInput}
                  onClick={() => void answer("provide")}
                >
                  继续连接
                </button>
              </>
            )}
          </div>
        </Modal>
      )}
      {closeDialog && (
        <Modal
          title={
            busy
              ? snapshot?.kind === "receive" ? "取消获取并退出？" : snapshot?.kind === "upload"
                ? "取消上传并退出？"
                : "取消连接操作并退出？"
              : dirty
                ? "保存配置后退出？"
                : "关闭窗口？"
          }
          onDismiss={() => setCloseDialog(false)}
        >
          <p>
            {busy
              ? snapshot?.kind === "receive" ? "已获取成功的文件保留，未完成文件将尝试清理。" : snapshot?.kind === "upload"
                ? "已发送成功的文件保留，未完成文件将尝试清理。"
                : dirty
                  ? "连接操作将取消，未保存的配置会丢失。"
                  : "本次连接操作将取消。"
              : dirty
                ? "当前配置有未保存修改。"
                : "任务结果将在窗口关闭后不再保留。"}
          </p>
          <div className="dialog-actions">
            <button autoFocus onClick={() => setCloseDialog(false)}>
              继续{dirty && !busy ? "编辑" : "留在窗口"}
            </button>
            {dirty && !busy && (
              <button
                disabled={working}
                onClick={async () => {
                  if (await save()) await api.exit();
                }}
              >
                保存并退出
              </button>
            )}
            <button
              className="danger"
              disabled={working}
              onClick={() => void run(api.exit)}
            >
              {busy
                ? dirty
                  ? "取消操作并放弃修改"
                  : "取消任务并退出"
                : dirty
                  ? "放弃修改并退出"
                  : "关闭窗口"}
            </button>
          </div>
        </Modal>
      )}
      {switchTo !== null && (
        <Modal title="保存当前修改？" onDismiss={() => setSwitchTo(null)}>
          <p>切换或放弃前，选择如何处理未保存配置。</p>
          <div className="dialog-actions">
            <button autoFocus onClick={() => setSwitchTo(null)}>
              继续编辑
            </button>
            <button
              onClick={() => {
                const id = switchTo;
                discard();
                setSelected(
                  baseline.servers.some((s) => s.id === id)
                    ? id
                    : (baseline.servers[0]?.id ?? ""),
                );
                setSwitchTo(null);
              }}
            >
              放弃修改
            </button>
            <button
              className="primary"
              disabled={working}
              onClick={async () => {
                if (await save()) {
                  setSelected(switchTo);
                  setSwitchTo(null);
                }
              }}
            >
              保存并切换
            </button>
          </div>
        </Modal>
      )}
      {deleteId && current && (
        <Modal
          title={
            deleteId === current.id ? "删除服务器配置？" : "删除常用目录？"
          }
          onDismiss={() => setDeleteId(null)}
        >
          <p>保存后移除此配置，不会删除远程文件。</p>
          <div className="dialog-actions">
            <button autoFocus onClick={() => setDeleteId(null)}>
              保留配置
            </button>
            <button
              className="danger"
              onClick={() => {
                if (deleteId === current.id) {
                  setSettings((s) => ({
                    ...s,
                    servers: s.servers.filter((x) => x.id !== deleteId),
                  }));
                  setSecrets((s) => {
                    const next = { ...s };
                    delete next[deleteId];
                    return next;
                  });
                  setSelected(
                    settings.servers.find((s) => s.id !== deleteId)?.id ?? "",
                  );
                } else {
                  edit({
                    directories: current.directories.filter(
                      (d) => d.id !== deleteId,
                    ),
                    defaultDirectoryId:
                      current.defaultDirectoryId === deleteId
                        ? null
                        : current.defaultDirectoryId,
                  });
                }
                setDirty(true);
                setDeleteId(null);
              }}
            >
              删除配置
            </button>
          </div>
        </Modal>
      )}
      {trustDialog && snapshot?.error?.details && (
        <Modal
          title="替换已信任的主机指纹？"
          onDismiss={() => setTrustDialog(false)}
        >
          <p>只有通过可信渠道确认服务器确实更换密钥后，才应更新。</p>
          <dl className="details">
            <dt>新指纹</dt>
            <dd className="mono">{snapshot.error.details.newFingerprint}</dd>
          </dl>
          <div className="dialog-actions">
            <button autoFocus onClick={() => setTrustDialog(false)}>
              保留原信任
            </button>
            <button
              className="danger"
              disabled={working}
              onClick={() =>
                void run(async () => {
                  const d = snapshot.error!.details!;
                  await runOperation(() =>
                    api.trust(
                      snapshot.serverId,
                      d.oldFingerprint,
                      d.newFingerprint,
                    ),
                  );
                  setTrustDialog(false);
                })
              }
            >
              已核对，更新信任
            </button>
          </div>
        </Modal>
      )}
    </main>
  );
}
function SecretField({
  value,
  onChange,
  saved = false,
  error,
}: {
  value: string;
  onChange: (v: string) => void;
  saved?: boolean;
  error?: string;
}) {
  const [visible, setVisible] = useState(false);
  return (
    <>
      <div className="input-action">
        <input
          type={visible ? "text" : "password"}
          autoComplete="off"
          value={value}
          aria-invalid={!!error}
          onChange={(e) => onChange(e.target.value)}
          placeholder={
            saved ? "已保存，留空保持不变" : "仅用于认证；未填写时连接会询问"
          }
        />
        <button
          type="button"
          aria-pressed={visible}
          onClick={() => setVisible((v) => !v)}
        >
          {visible ? "隐藏" : "显示"}
        </button>
      </div>
      {error && <small className="field-error">{error}</small>}
    </>
  );
}
