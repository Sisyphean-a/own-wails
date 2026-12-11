import { useCallback, useEffect, useRef, useState } from "react";
import { EventsOn } from "../wailsjs/runtime/runtime";
import * as api from "./api";
import { Modal } from "./Modal";

export function IntegrationPanel({ disabled }: { disabled: boolean }) {
  const [status, setStatus] = useState<api.IntegrationStatus | null>(null);
  const [error, setError] = useState<api.Fault | null>(null);
  const [loading, setLoading] = useState(false);
  const [processing, setProcessing] = useState(false);
  const [action, setAction] = useState<"Install" | "Remove" | "Cleanup" | null>(null);
  const [cleanupNotice, setCleanupNotice] = useState("");
  const pendingAction = useRef<typeof action>(null);
  const alive = useRef(false);
  const refresh = useCallback(async () => {
    setLoading(true);
    setError(null);
    setCleanupNotice("");
    try {
      const next = await api.integrationStatus();
      if (alive.current) {
        setStatus(next);
        setProcessing(next.state === "working");
      }
    } catch (e) {
      if (alive.current) setError(api.fault(e));
    } finally {
      if (alive.current) setLoading(false);
    }
  }, []);
  useEffect(() => {
    alive.current = true;
    const off = EventsOn(
      "remotesend:integration",
      (next: api.IntegrationStatus) => {
        if (alive.current) {
          setProcessing(false);
          setStatus(next);
          if (pendingAction.current === "Cleanup" && next.state !== "error") {
            setCleanupNotice(next.oldVersionCount === 0 && !next.cleanupIssues?.length
              ? "旧版本已清理，仅保留当前版本"
              : "清理尚未全部完成，请查看残留原因");
          }
          pendingAction.current = null;
          if (next.state === "error")
            setError({ code: "INTEGRATION_FAILED", message: next.message });
        }
      },
    );
    void refresh();
    return () => {
      alive.current = false;
      off();
    };
  }, [refresh]);
  async function execute() {
    if (!action) return;
    setError(null);
    setProcessing(true);
    setCleanupNotice("");
    pendingAction.current = action;
    try {
      await api.changeIntegration(action);
      setAction(null);
    } catch (e) {
      setProcessing(false);
      pendingAction.current = null;
      setError(api.fault(e));
    }
  }
  const locked = loading || processing || disabled;
  const button =
    status?.state === "update"
      ? "更新右键菜单"
      : status?.state === "repair"
        ? "修复右键菜单"
        : "安装右键菜单";
  return (
    <>
      <section
        className="integration-bar"
        aria-label="文件右键菜单"
        aria-busy={loading || processing}
      >
        <div className="integration-status">
          <strong>文件右键菜单</strong>
          <span role="status">
            {processing
              ? "正在处理，请勿关闭窗口"
              : loading
                ? "正在检测本机状态"
                : error
                  ? error.message
                  : (status?.message ?? "等待检测")}
          </span>
          {status?.installedVersion && (
            <small className="mono">已注册 {status.installedVersion}</small>
          )}
          {!!status?.oldVersionCount && <small>发现 {status.oldVersionCount} 个历史版本目录 · 可回收 {(Number(status.cleanupBytes || "0") / 1048576).toFixed(1)} MB</small>}
          {cleanupNotice && <span role="status">{cleanupNotice}</span>}
        </div>
        <div className="actions">
          <button disabled={locked} onClick={() => void refresh()}>
            刷新状态
          </button>
          {!!status?.oldVersionCount && <button disabled={locked || !status.canCleanup}
            title={status.canCleanup ? "核验并清理旧版本，保留当前版本和配置" : "暂不可清理，请查看检测结果"}
            onClick={() => setAction("Cleanup")}>清理旧版本</button>}
          {status?.canRemove && (
            <button disabled={locked} onClick={() => setAction("Remove")}>
              移除菜单
            </button>
          )}
          {status?.canInstall && (
            <button
              className="primary"
              disabled={locked}
              title={disabled ? "请先结束当前连接操作" : undefined}
              onClick={() => setAction("Install")}
            >
              {button}
            </button>
          )}
        </div>
      </section>
      {!!status?.cleanupIssues?.length && <details className="version-cleanup-issues">
        <summary>版本清理有 {status.cleanupIssues.length} 项需要处理</summary>
        {status.cleanupIssues.map((issue, index) => <div key={issue.path + index}>
          <span>{issue.message}</span><small className="mono">{issue.path}</small>
        </div>)}
      </details>}
      {action && (
        <Modal
          title={action === "Install" ? button : action === "Cleanup" ? "清理历史版本？" : "移除本机右键菜单？"}
          onDismiss={() => {
            if (!processing) setAction(null);
          }}
        >
          {action === "Install" ? (
            <>
              <p>
                将程序安装到当前用户的应用目录，同时添加 Windows 11
                新版和经典右键菜单中的“发送到远程服务器”。保留当前菜单样式。安装成功后自动核验并清理旧版本；被占用或归属不明的文件保留并提示。
              </p>
              <p>
                首次安装需要管理员确认，将此公钥证书加入整台电脑的“受信任人”（TrustedPeople）。这会让本机所有用户信任由该证书签名的应用包；已有信任时不会再次提权。
              </p>
              <p>
                提权步骤只导入公钥，不添加根证书、不携带私钥；菜单仍安装到当前登录用户。取消管理员确认会停止安装。
              </p>
              <dl className="details">
                <dt>证书指纹</dt>
                <dd className="mono">{status?.certificateThumbprint}</dd>
                <dt>版本</dt>
                <dd>{status?.version}</dd>
              </dl>
            </>
          ) : action === "Cleanup" ? (
            <>
              <p>重新核对部署记录、菜单引用、运行中的程序和文件签名后，清理不再使用的历史副本及对应的过期状态记录。</p>
              <p>保留当前版本、菜单注册、服务器配置、密码及证书。被占用或包含未知文件的目录不会强删；关闭旧窗口并从开始菜单打开当前版本后，可再次清理。</p>
            </>
          ) : (
            <p>
              移除新版、经典菜单入口和开始菜单快捷方式，保留服务器配置、密码、程序文件和证书。
            </p>
          )}
          {error && (
            <p className="field-error" role="alert">
              {error.message}
            </p>
          )}
          <div className="dialog-actions">
            <button
              autoFocus
              disabled={processing}
              onClick={() => setAction(null)}
            >
              取消操作
            </button>
            <button
              className={action === "Install" ? "primary" : "danger"}
              disabled={processing}
              onClick={() => void execute()}
            >
              {processing
                ? "正在处理"
                : action === "Remove"
                  ? "移除菜单"
                  : action === "Cleanup"
                    ? "确认清理旧版本"
                    : "同意并继续安装"}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
