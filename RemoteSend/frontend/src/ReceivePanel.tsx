import { useEffect, useRef, useState } from "react";
import * as api from "./api";
import { terminal, type SnapshotView } from "./operations";

interface Props {
  boot: api.Bootstrap;
  settings: api.Settings;
  snapshot: SnapshotView | null;
  working: boolean;
  error: api.Fault | null;
  run: (action: () => Promise<unknown>) => Promise<unknown>;
  runOperation: (action: () => Promise<api.Snapshot>) => Promise<void>;
  onOpenManager: () => void;
}

const pageSize = 100;

function bytes(value: string) {
  const size = BigInt(value);
  if (size < 1024n) return size + " 字节";
  if (size < 1048576n) return `${Number(size * 10n / 1024n) / 10} KB`;
  if (size < 1073741824n) return `${Number(size * 10n / 1048576n) / 10} MB`;
  return `${Number(size * 10n / 1073741824n) / 10} GB`;
}

function statusText(snapshot: SnapshotView | null, working: boolean) {
  if (!snapshot) return working ? "正在连接" : "未连接";
  if (snapshot.state === "failed") return snapshot.files.length ? "获取失败" : "连接失败";
  if (snapshot.state === "completed") return snapshot.files.at(0)?.state === "skipped" ? "已跳过" : "获取完成";
  const labels: Record<string, string> = {
    browsing: "已连接", downloading: "正在获取", connecting: "正在连接",
    awaiting_input: "等待确认", cancelled: "已取消", cancelling: "正在取消",
  };
  return labels[snapshot.state] ?? snapshot.state;
}

function EntryIcon({ kind }: { kind: "folder" | "file" | "link" }) {
  return <svg className="receive-kind" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true">
    {kind === "folder" ? <path d="M3 6h6l2 2h10v12H3z" />
      : kind === "link" ? <><path d="m10 14 4-4m-6 1-2 2a4 4 0 0 0 5 5l2-2m-2-8 2-2a4 4 0 0 1 5 5l-2 2" /><path d="m4 4 16 16" /></>
        : <><path d="M6 3h8l4 4v14H6z" /><path d="M14 3v5h4M9 12h6m-6 4h6" /></>}
  </svg>;
}

export function ReceivePanel({ boot, settings, snapshot, working, error, run, runOperation, onOpenManager }: Props) {
  const [serverId, setServerId] = useState(boot.sendSelection.lastServerId);
  const [page, setPage] = useState<api.DirectoryPage | null>(null);
  const [path, setPath] = useState("");
  const [selected, setSelected] = useState("");
  const [filter, setFilter] = useState("");
  const [pageIndex, setPageIndex] = useState(0);
  const [reading, setReading] = useState(false);
  const [showLoading, setShowLoading] = useState(false);
  const [readError, setReadError] = useState<api.Fault | null>(null);
  const currentOperation = useRef(snapshot?.operationId);
  const navigation = useRef(0);
  const listRef = useRef<HTMLDivElement>(null);
  currentOperation.current = snapshot?.operationId;

  const connected = snapshot?.kind === "receive" && snapshot.state === "browsing";
  const active = !!snapshot && !terminal(snapshot);
  const currentServer = settings.servers.find(server => server.id === (active ? snapshot.serverId : serverId));
  const selectedEntry = page?.entries.find(entry => entry.path === selected);
  const file = snapshot?.files.at(0);
  const transferring = snapshot?.state === "downloading";
  const ended = !!snapshot && terminal(snapshot);
  const listedEntries = page?.entries ?? [];
  const filteredEntries = filter
    ? listedEntries.filter(entry => entry.name.toLocaleLowerCase().includes(filter.toLocaleLowerCase()))
    : listedEntries;
  const pageCount = Math.max(1, Math.ceil(filteredEntries.length / pageSize));
  const visibleEntries = filteredEntries.slice(pageIndex * pageSize, (pageIndex + 1) * pageSize);
  const progress = file?.sizeBytes && BigInt(file.sizeBytes) > 0n
    ? Number(BigInt(file.bytesSent) * 100n / BigInt(file.sizeBytes)) : 0;
  const failure = readError ?? error ?? snapshot?.error ?? file?.error ?? null;
  const canConnect = !active && !working && settings.servers.some(server => server.id === serverId);

  async function load(remotePath: string) {
    if (!snapshot) return;
    const id = snapshot.operationId;
    const request = ++navigation.current;
    setReading(true);
    setReadError(null);
    try {
      const next = await api.readDirectory(id, remotePath);
      if (currentOperation.current !== id || navigation.current !== request) return;
      setPage(next);
      setPath(next.path);
      setSelected("");
      setFilter("");
      setPageIndex(0);
      listRef.current?.scrollTo(0, 0);
    } catch (reason) {
      if (currentOperation.current === id && navigation.current === request) setReadError(api.fault(reason));
    } finally {
      if (currentOperation.current === id && navigation.current === request) setReading(false);
    }
  }

  useEffect(() => {
    setPage(null);
    setPath("");
    setSelected("");
    setFilter("");
    setPageIndex(0);
    setReading(false);
    setReadError(null);
    navigation.current++;
    return () => { navigation.current++; };
  }, [snapshot?.operationId]);

  useEffect(() => {
    if (connected && snapshot.browser && !page && !reading && !readError) void load(snapshot.browser.path);
  }, [connected, snapshot?.browser?.path, snapshot?.operationId]);

  useEffect(() => {
    if (!reading) { setShowLoading(false); return; }
    const timer = window.setTimeout(() => setShowLoading(true), 150);
    return () => window.clearTimeout(timer);
  }, [reading]);

  const disabledReason = reading ? "正在读取目录，请稍候" : !connected ? "请先连接服务器" : !selected ? "请先选择一个远程文件" : "获取到当前文件夹";
  const start = () => void run(() => runOperation(() => api.openReceiver(serverId)));
  const retryable = snapshot?.state === "failed" && file && snapshot.serverId === serverId && snapshot.error?.code !== "REMOTE_SOURCE_CHANGED";
  const retry = (copyFile: boolean) => void run(() => runOperation(() => api.retryReceive(snapshot!.operationId, copyFile)));
  const disconnect = () => void run(() => api.cancel(snapshot!.operationId));
  const acquire = () => void run(() => api.receiveFile(snapshot!.operationId, selected));

  return <>
    <section className="receive-toolbar" aria-label="服务器与远程位置">
      <div className="receive-scope">
        {active || ended ? <div className="receive-connection">
          <span className={`connection-dot${connected ? " connected" : active ? " pending" : ""}`} />
          <strong title={snapshot.serverName}>{snapshot.serverName}</strong>
          <span className="connection-state">{statusText(snapshot, working)}</span>
          {connected && currentServer && <span className="connection-endpoint" title={`${currentServer.username}@${currentServer.host}:${currentServer.port}`}>
            {currentServer.username}@{currentServer.host}:{currentServer.port}
          </span>}
          {active && !connected && <span className="spinner" aria-hidden="true" />}
        </div> : <span className="connection-state">未连接</span>}
        {!active && <div className="receive-connect">
          <select aria-label="服务器" title={settings.servers.length ? "选择服务器" : "请先添加服务器"}
            value={serverId} disabled={working || settings.servers.length === 0} onChange={event => setServerId(event.target.value)}>
            <option value="">选择服务器</option>
            {settings.servers.map(server => <option key={server.id} value={server.id}>{server.name} · {server.username}@{server.host}:{server.port}</option>)}
          </select>
          <button className="primary" disabled={!canConnect} title={settings.servers.length === 0 ? "请先添加服务器" : !serverId ? "请选择服务器" : "连接后浏览文件"} onClick={start}>
            {working ? "正在连接" : ended ? "重新连接" : "连接服务器"}
          </button>
        </div>}
      </div>
      {page || connected ? <div className="receive-location">
        <button aria-label="返回上一级" title={!connected ? "请重新连接" : "返回上一级"}
          disabled={!connected || reading || !page?.parent} onClick={() => void load(page!.parent)}>↑</button>
        <button aria-label="返回登录目录" title={!connected ? "请重新连接" : "返回登录目录"}
          disabled={!connected || reading || !page} onClick={() => void load(page!.home)}>⌂</button>
        <input aria-label="远程目录" className="mono" title={path} value={path} disabled={!connected || reading}
          onChange={event => setPath(event.target.value)} onKeyDown={event => { if (event.key === "Enter") void load(path); }} />
        <button disabled={!connected || reading || !path} title={!connected ? "请重新连接" : "转到输入的目录"} onClick={() => void load(path)}>转到</button>
      </div> : null}
      {failure && <div className="receive-error" role="alert">
        <span>{failure.message}</span>
        {retryable && <>
          {snapshot.error?.code?.startsWith("LOCAL_") && <button disabled={working} title="重新下载到当前目录，用新文件名保存，不覆盖已有文件" onClick={() => retry(true)}>另存副本</button>}
          <button className="primary" disabled={working} title={`重新连接并获取 ${file.remotePath}`} onClick={() => retry(false)}>重试获取</button>
        </>}
        {connected && readError && <button onClick={() => void load(path || snapshot!.browser!.path)} disabled={reading}>重试读取</button>}
      </div>}
    </section>

    <section className="receive-workspace" aria-label="远程文件列表" aria-busy={reading}>
      <div className="receive-list" ref={listRef}>
        <div className="receive-list-head">
          <span>名称</span><span>大小</span>
        </div>
        {!snapshot && <div className="receive-empty">
          <strong>{settings.servers.length ? "尚未连接服务器" : "尚未配置服务器"}</strong>
          <span>{settings.servers.length ? "选择服务器，连接后浏览文件。" : "先添加服务器，再选择远程文件。"}</span>
          <button disabled={working || (!!settings.servers.length && !canConnect)} onClick={settings.servers.length ? start : onOpenManager}>
            {settings.servers.length ? "连接服务器" : "管理服务器"}
          </button>
        </div>}
        {active && !page && !connected && !failure && <div className="receive-empty" role="status">
          <span className="spinner" />
          <strong>{statusText(snapshot, working)}</strong>
          {snapshot.state === "awaiting_input" && <span>请完成连接确认。</span>}
        </div>}
        {ended && !page && !failure && <div className="receive-empty"><strong>连接已结束</strong><span>重新连接即可继续浏览。</span></div>}
        {failure && !page && <div className="receive-empty"><strong>{retryable ? file.name : "远程文件暂不可用"}</strong><span>{retryable ? "处理上方问题后，可直接重试获取。" : connected ? "重试读取目录，或输入其他路径。" : "请检查提示后重新连接。"}</span></div>}
        {page && !connected && <div className="receive-list-note">{active ? "正在获取 · 目录暂不可操作" : "连接已关闭 · 上次读取的目录"}</div>}
        {visibleEntries.map(entry => {
          const isSelected = selected === entry.path;
          const unsupported = entry.isLink || (!entry.isDirectory && !entry.selectable);
          const kind = entry.isDirectory ? "folder" : entry.isLink ? "link" : "file";
          const title = entry.isLink ? `${entry.path} · 不支持获取符号链接`
            : unsupported ? `${entry.path} · 不支持此文件类型` : !connected ? `${entry.path} · 请重新连接` : entry.path;
          return <button key={entry.path} aria-pressed={!entry.isDirectory && isSelected}
            aria-label={`${entry.isDirectory ? "目录" : entry.isLink ? "链接" : "文件"} ${entry.name}${entry.isDirectory ? "，进入目录" : entry.selectable ? `，${bytes(entry.sizeBytes)}` : "，不支持获取"}`}
            title={title} className={`receive-entry${isSelected ? " selected" : ""}`}
            disabled={reading || unsupported || !connected}
            onClick={() => entry.isDirectory ? void load(entry.path) : setSelected(entry.path)}>
            <span className="receive-entry-name"><EntryIcon kind={kind} /><span className="receive-name" title={entry.name}>{entry.name}</span></span>
            <span className="receive-entry-size">{entry.isDirectory ? "—" : entry.selectable ? bytes(entry.sizeBytes) : "不支持"}</span>
          </button>;
        })}
        {connected && page && !filteredEntries.length && <div className="receive-empty">
          <strong>{filter ? "没有匹配的文件" : "此目录为空"}</strong>
          <span>{filter ? "修改筛选条件，或清除筛选。" : "返回上一级继续查找。"}</span>
          <button disabled={reading} onClick={() => filter ? (setFilter(""), setPageIndex(0)) : void load(page.parent)}>{filter ? "清除筛选" : "返回上一级"}</button>
        </div>}
      </div>
      {showLoading && <div className="receive-loading" role="status"><span className="spinner" />正在读取目录</div>}
      {page && <div className="receive-list-tools">
        <span className="receive-count">{filteredEntries.length} 项{selectedEntry ? " · 已选 1 个文件" : ""}</span>
        {listedEntries.length > 20 && <input type="search" aria-label="筛选文件" placeholder="筛选名称" value={filter} disabled={!connected || reading}
          onChange={event => { setFilter(event.target.value); setPageIndex(0); listRef.current?.scrollTo(0, 0); }} />}
        {pageCount > 1 && <div className="receive-pagination">
          <button title="上一页" disabled={pageIndex === 0} onClick={() => { setPageIndex(pageIndex - 1); listRef.current?.scrollTo(0, 0); }}>上一页</button>
          <span>{pageIndex + 1} / {pageCount}</span>
          <button title="下一页" disabled={pageIndex + 1 === pageCount} onClick={() => { setPageIndex(pageIndex + 1); listRef.current?.scrollTo(0, 0); }}>下一页</button>
        </div>}
      </div>}
    </section>

    <footer className="receive-footer">
      <div className="receive-feedback" aria-live="polite">
        {file ? <>
          <div className="receive-feedback-title">
            <strong title={file.name}>{ended ? statusText(snapshot, working) : file.name}</strong>
            {transferring && <span>{bytes(file.bytesSent)} / {bytes(file.sizeBytes ?? "0")}</span>}
          </div>
          {transferring && <progress aria-label="获取进度" max="100" value={progress} />}
          <span className="receive-feedback-detail" title={file.localPath}>{ended ? file.name + " · " : "保存到 · "}{file.localPath}</span>
        </> : selectedEntry && connected ? <>
          <strong className="receive-selected-file" title={selectedEntry.name}>{selectedEntry.name}</strong>
          <span>{bytes(selectedEntry.sizeBytes)} · 已选择 1 个文件</span>
        </> : <span>{connected ? reading ? "正在读取目录" : "未选择文件" : statusText(snapshot, working)}</span>}
        {!!snapshot?.localCleanup?.length && <div className="field-error">有临时文件未清理：{snapshot.localCleanup.map(p => <span className="receive-cleanup" key={p}>{p}</span>)}</div>}
      </div>
      <div className="receive-actions">
        {!active && <button onClick={onOpenManager} disabled={working}>管理服务器</button>}
        {active && <button className={transferring ? "danger-text" : undefined} onClick={disconnect} disabled={working || snapshot.state === "cancelling"}>
          {transferring ? "取消获取" : connected ? "断开连接" : snapshot.state === "cancelling" ? "正在取消" : "取消连接"}
        </button>}
        {!active && <button onClick={() => void run(api.exit)}>关闭窗口</button>}
        {(connected || transferring) && <button className="primary" disabled={!connected || !selected || reading || working} title={disabledReason} onClick={acquire}>
          {transferring ? "正在获取" : "获取文件"}
        </button>}
      </div>
    </footer>
  </>;
}
