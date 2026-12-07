import { useEffect, useId, useRef, type ReactNode } from "react";

export function Modal({
  title,
  children,
  onDismiss,
  className = "",
}: {
  title: string;
  children: ReactNode;
  onDismiss: () => void;
  className?: string;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  useEffect(() => {
    const dialog = ref.current!;
    dialog.showModal();
    // Rule: 原生 dialog 显示后再聚焦安全操作，避免焦点落在危险确认上。
    const initial =
      dialog.querySelector<HTMLElement>("[autofocus]") ??
      dialog.querySelector<HTMLElement>(
        ".dialog-actions button:not(:disabled)",
      );
    initial?.focus();
    return () => dialog.close();
  }, []);
  return (
    <dialog
      ref={ref}
      className={className}
      aria-labelledby={titleId}
      onCancel={(e) => {
        e.preventDefault();
        onDismiss();
      }}
    >
      <div className="dialog-head">
        <h2 id={titleId} title={title}>
          {title}
        </h2>
        <button className="icon" aria-label="关闭对话框" onClick={onDismiss}>
          ×
        </button>
      </div>
      {children}
    </dialog>
  );
}
