import { useCallback, useEffect, useRef, useState } from "react";
import * as api from "./api";
import type { Directory, DirectoryPage, Fault, Snapshot } from "./api";
import { Modal } from "./Modal";

export interface BrowserRequest {
  serverId: string;
  serverName: string;
  initialPath?: string;
  opened: Promise<Snapshot>;
}
export function DirectoryPicker({
  request,
  mode = "multiple",
  snapshot,
  onAdd,
  onDismiss,
  onError,
  onResumeChallenge,
}: {
  request: BrowserRequest;
  mode?: "single" | "multiple";
  snapshot: Snapshot | null;
  onAdd: (directories: Directory[]) => void;
  onDismiss: () => void;
  onError: (fault: Fault) => void;
  onResumeChallenge: () => void;
}) {
  const [operationId, setOperationId] = useState("");
  const [page, setPage] = useState<DirectoryPage | null>(null);
  const [jump, setJump] = useState("");
  const [basket, setBasket] = useState<Directory[]>([]);
  const [resolvedPaths, setResolvedPaths] = useState<Record<string, string>>(
    {},
  );
  const [error, setError] = useState<Fault | null>(null);
  const [pending, setPending] = useState(false);
  const [closing, setClosing] = useState(false);
  const [scrollTop, setScrollTop] = useState(0);
  const [listHeight, setListHeight] = useState(240);
  const list = useRef<HTMLDivElement>(null);
  const alive = useRef(false);
  const closePromise = useRef<Promise<void> | null>(null);
  const initialized = useRef(false);
  const callbacks = useRef({ onError, onDismiss });
  callbacks.current = { onError, onDismiss };
  const own = snapshot?.operationId === operationId ? snapshot : null;
  const ready = own?.state === "browsing";
  const closeConnection = useCallback(() => {
    if (!closePromise.current) {
      // Rule: 初始化失败没有创建会话，不应阻止用户关闭错误界面。
      closePromise.current = request.opened
        .then(
          (s) => api.closeBrowser(s.operationId),
          () => undefined,
        )
        .catch((e) => {
          const fault = api.fault(e);
          if (fault.code !== "BROWSER_CLOSED") {
            closePromise.current = null;
            throw fault;
          }
        });
    }
    return closePromise.current;
  }, [request.opened]);
  useEffect(() => {
    alive.current = true;
    request.opened
      .then((s) => {
        if (alive.current) setOperationId(s.operationId);
      })
      .catch((e) => {
        if (alive.current) setError(api.fault(e));
      });
    const unload = () => {
      void closeConnection().catch((e) =>
        callbacks.current.onError(api.fault(e)),
      );
    };
    window.addEventListener("pagehide", unload);
    return () => {
      alive.current = false;
      window.removeEventListener("pagehide", unload);
      // Rule: StrictMode 的同轮重挂载不关闭真实会话；实际卸载必须释放连接。
      queueMicrotask(() => {
        if (!alive.current)
          void closeConnection().catch((e) =>
            callbacks.current.onError(api.fault(e)),
          );
      });
    };
  }, [request.opened, closeConnection]);
  const navigate = useCallback(
    async (path: string) => {
      if (!operationId || closePromise.current) return;
      setPending(true);
      setError(null);
      try {
        const next = await api.readDirectory(operationId, path);
        if (!alive.current || closePromise.current) return;
        setPage(next);
        setJump(next.path);
        setScrollTop(0);
        if (list.current) list.current.scrollTop = 0;
      } catch (e) {
        if (alive.current && !closePromise.current) setError(api.fault(e));
      } finally {
        if (alive.current) setPending(false);
      }
    },
    [operationId],
  );
  useEffect(() => {
    if (ready && own?.browser && !initialized.current) {
      initialized.current = true;
      const initial = request.initialPath || own.browser.path;
      setJump(initial);
      void navigate(initial);
    }
  }, [ready, own?.browser, navigate, request.initialPath]);
  useEffect(() => {
    const element = list.current;
    if (!element) return;
    const observer = new ResizeObserver(() =>
      setListHeight(element.clientHeight),
    );
    observer.observe(element);
    return () => observer.disconnect();
  }, [!!page]);
  async function dismiss() {
    if (closing) return;
    setClosing(true);
    try {
      await closeConnection();
      callbacks.current.onDismiss();
    } catch (e) {
      setError(api.fault(e));
      setClosing(false);
    }
  }
  async function toggle(path: string) {
    if (pending || closing) return;
    const known = resolvedPaths[path] ?? path;
    if (basket.some((d) => d.path === known)) {
      setBasket((old) => old.filter((d) => d.path !== known));
      return;
    }
    setPending(true);
    setError(null);
    try {
      const directories = await api.resolveDirectories(operationId, [path]);
      if (alive.current && !closePromise.current) {
        if (directories[0])
          setResolvedPaths((old) => ({ ...old, [path]: directories[0].path }));
        setBasket((old) => [
          ...old,
          ...directories.filter((d) => !old.some((x) => x.path === d.path)),
        ]);
      }
    } catch (e) {
      if (alive.current && !closePromise.current) setError(api.fault(e));
    } finally {
      if (alive.current) setPending(false);
    }
  }
  async function add() {
    setPending(true);
    setError(null);
    try {
      const directories = await api.resolveDirectories(
        operationId,
        mode === "single" ? [current] : basket.map((d) => d.path),
      );
      await closeConnection();
      if (alive.current) {
        onAdd(directories);
        onDismiss();
      }
    } catch (e) {
      if (alive.current) setError(api.fault(e));
    } finally {
      if (alive.current) setPending(false);
    }
  }
  const current = page?.path ?? own?.browser?.path ?? "";
  const visibleError = error ?? own?.error ?? null;
  const entries = page?.entries ?? [];
  const virtual = entries.length > 200;
  const start = virtual ? Math.max(0, Math.floor(scrollTop / 40) - 4) : 0;
  const end = virtual
    ? Math.min(entries.length, start + Math.ceil(listHeight / 40) + 8)
    : entries.length;
  return (
    <Modal
      title={
        (mode === "single" ? "选择目标目录 · " : "选择常用目录 · ") +
        (request.serverName || "当前服务器")
      }
      onDismiss={() => void dismiss()}
      className="directory-picker"
    >
      <div className="browse-range">
        <div className="browse-navigation">
          <button
            disabled={!ready || pending || closing || !page?.parent}
            onClick={() => void navigate(page!.parent)}
          >
            返回上级
          </button>
          <button
            disabled={!ready || pending || closing}
            onClick={() => void navigate(page?.home ?? own!.browser!.home)}
          >
            登录目录
          </button>
          <span className="mono" title={current}>
            {current || "正在建立 SFTP 连接"}
          </span>
        </div>
        <form
          className="browse-jump"
          onSubmit={(e) => {
            e.preventDefault();
            if (ready && !pending && !closing) void navigate(jump);
          }}
        >
          <label className="field">
            跳转到远程路径
            <input
              className="mono"
              value={jump}
              onChange={(e) => setJump(e.target.value)}
              disabled={!ready || pending || closing}
            />
          </label>
          <button
            type="submit"
            disabled={!ready || pending || closing || !jump}
          >
            跳转目录
          </button>
        </form>
      </div>
      {visibleError && (
        <div className="error-box" role="alert">
          {visibleError.message}
          {visibleError.remotePath && (
            <div className="mono">{visibleError.remotePath}</div>
          )}
        </div>
      )}
      {own?.challenge && (
        <div className="notice">
          <span>连接等待身份或认证确认</span>
          <button onClick={onResumeChallenge}>继续确认</button>
        </div>
      )}
      <section
        className="browse-object"
        aria-label="远程目录"
        aria-busy={pending || (!ready && !visibleError)}
      >
        {page && mode === "multiple" && (
          <label className="check browse-current">
            <input
              type="checkbox"
              disabled={!ready || pending || closing}
              checked={basket.some((d) => d.path === page.path)}
              onChange={() => void toggle(page.path)}
            />
            选择当前目录
            <span className="mono" title={page.path}>
              {page.path}
            </span>
          </label>
        )}
        <div
          className="browse-list"
          tabIndex={0}
          ref={list}
          onScroll={(e) => setScrollTop(e.currentTarget.scrollTop)}
        >
          {virtual && <div style={{ height: start * 40 }} />}
          {entries.slice(start, end).map((entry) => (
            <div className="browse-row" key={entry.path}>
              {mode === "multiple" && (
                <label className="check">
                  <input
                    type="checkbox"
                    aria-label={"选择目录 " + entry.name}
                    disabled={!ready || pending || closing}
                    checked={basket.some(
                      (d) =>
                        d.path === (resolvedPaths[entry.path] ?? entry.path),
                    )}
                    onChange={() => void toggle(entry.path)}
                  />
                </label>
              )}
              <button
                className="browse-open"
                title={entry.path}
                disabled={!ready || pending || closing}
                onClick={() => void navigate(entry.path)}
              >
                <span>{entry.name}</span>
                {entry.isLink && <small>链接</small>}
              </button>
              <button
                className="text-button"
                disabled={!ready || pending || closing}
                onClick={() => void navigate(entry.path)}
                aria-label={"进入目录 " + entry.name}
              >
                进入
              </button>
            </div>
          ))}
          {virtual && <div style={{ height: (entries.length - end) * 40 }} />}
          {page && !entries.length && !pending && (
            <div className="empty">
              <h3>没有可列出的子目录</h3>
              <p>可以选择当前目录，或跳转到其他路径。</p>
            </div>
          )}
          {!page && !visibleError && !own?.challenge && (
            <div className="empty">
              {own?.state !== "cancelled" && <span className="spinner" />}
              <p>
                {own?.state === "cancelled"
                  ? "浏览已取消，请关闭后重新打开"
                  : pending
                    ? "正在读取目录"
                    : "正在连接服务器"}
              </p>
            </div>
          )}
        </div>
        {pending && page && (
          <div className="browse-loading">
            <span className="spinner" />
            正在读取或核对目录
          </div>
        )}
      </section>
      {mode === "multiple" && (
        <section className="browse-selection" aria-label="已选目录">
          <div className="section-heading">
            <h3>已选 {basket.length} 个目录</h3>
          </div>
          {basket.length === 0 ? (
            <p className="muted">勾选目录后可跨层级继续选择。</p>
          ) : (
            <div className="browse-basket">
              {basket.map((d) => (
                <div key={d.path}>
                  <span className="mono" title={d.path}>
                    {d.path}
                  </span>
                  <button
                    className="icon"
                    aria-label={"移除选择 " + d.path}
                    disabled={pending || closing}
                    onClick={() =>
                      setBasket((old) => old.filter((x) => x.path !== d.path))
                    }
                  >
                    ×
                  </button>
                </div>
              ))}
            </div>
          )}
        </section>
      )}
      <div className="dialog-actions">
        <span className="muted" role="status">
          {closing
            ? "正在关闭连接"
            : ready
              ? mode === "single"
                ? "只读浏览 · 选择后用于本次发送"
                : "只读浏览 · 添加后仍需保存配置"
              : own?.state === "failed"
                ? "连接已结束"
                : own?.state === "cancelled"
                  ? "浏览已取消"
                  : ""}
        </span>
        <button autoFocus disabled={closing} onClick={() => void dismiss()}>
          取消选择
        </button>
        <button
          className="primary"
          disabled={
            !ready ||
            pending ||
            closing ||
            (mode === "single" ? !page : basket.length === 0)
          }
          title={
            mode === "multiple" && basket.length === 0
              ? "请先选择目录"
              : undefined
          }
          onClick={() => void add()}
        >
          {mode === "single" ? "使用当前目录" : "添加选中目录"}
        </button>
      </div>
    </Modal>
  );
}
