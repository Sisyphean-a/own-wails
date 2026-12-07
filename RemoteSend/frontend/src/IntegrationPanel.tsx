import { useCallback, useEffect, useRef, useState } from "react";
import { EventsOn } from "../wailsjs/runtime/runtime";
import * as api from "./api";
import { Modal } from "./Modal";

export function IntegrationPanel({ disabled }: { disabled: boolean }) {
  const [status, setStatus] = useState<api.IntegrationStatus | null>(null);
  const [error, setError] = useState<api.Fault | null>(null);
  const [loading, setLoading] = useState(false);
  const [processing, setProcessing] = useState(false);
  const [action, setAction] = useState<"Install" | "Remove" | null>(null);
  const alive = useRef(false);
  const refresh = useCallback(async () => {
    setLoading(true);
    setError(null);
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
    try {
      await api.changeIntegration(action);
      setAction(null);
    } catch (e) {
      setProcessing(false);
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
        </div>
        <div className="actions">
          <button disabled={locked} onClick={() => void refresh()}>
            刷新状态
          </button>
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
      {action && (
        <Modal
          title={action === "Install" ? button : "移除本机右键菜单？"}
          onDismiss={() => {
            if (!processing) setAction(null);
          }}
        >
          {action === "Install" ? (
            <>
              <p>
                将程序安装到当前用户的应用目录，同时添加 Windows 11
                新版和经典右键菜单中的“发送到远程服务器”。保留当前菜单样式。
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
              className={action === "Remove" ? "danger" : "primary"}
              disabled={processing}
              onClick={() => void execute()}
            >
              {processing
                ? "正在处理"
                : action === "Remove"
                  ? "移除菜单"
                  : "同意并继续安装"}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
