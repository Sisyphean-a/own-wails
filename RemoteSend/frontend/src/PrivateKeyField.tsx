import { useEffect, useId, useRef, useState } from "react";
import * as api from "./api";

export function PrivateKeyField({
  value,
  onChange,
  error,
}: {
  value: string;
  onChange: (path: string) => void;
  error?: string;
}) {
  const inputId = useId();
  const [paths, setPaths] = useState<string[]>([]);
  const [detecting, setDetecting] = useState(true);
  const [choosing, setChoosing] = useState(false);
  const [failure, setFailure] = useState("");
  const latest = useRef({ value, onChange });
  latest.current = { value, onChange };
  const touched = useRef(false);
  const alive = useRef(false);
  useEffect(() => {
    alive.current = true;
    let cancelled = false;
    void api
      .discoverKeys()
      .then((found) => {
        if (cancelled) return;
        setPaths(found);
        // Rule: 异步检测不能覆盖已有配置、用户输入或已打开的手动选择。
        if (found.length === 1 && !latest.current.value && !touched.current) {
          latest.current.onChange(found[0]);
        }
      })
      .catch((e) => {
        if (!cancelled) setFailure(api.fault(e).message);
      })
      .finally(() => {
        if (!cancelled) setDetecting(false);
      });
    return () => {
      cancelled = true;
      alive.current = false;
    };
  }, []);
  function change(path: string) {
    touched.current = true;
    onChange(path);
  }
  async function browse() {
    touched.current = true;
    setChoosing(true);
    try {
      const path = await api.chooseKey();
      if (alive.current && path) latest.current.onChange(path);
    } catch (e) {
      if (alive.current) setFailure(api.fault(e).message);
    } finally {
      if (alive.current) setChoosing(false);
    }
  }
  return (
    <div className="field">
      <label htmlFor={inputId}>私钥文件</label>
      {paths.length > 1 && (
        <select
          aria-label="本机常用私钥"
          value={paths.includes(value) ? value : ""}
          onChange={(e) => {
            if (e.target.value) change(e.target.value);
          }}
        >
          <option value="">检测到 {paths.length} 把私钥，请选择</option>
          {paths.map((path) => (
            <option key={path} value={path}>
              {path}
            </option>
          ))}
        </select>
      )}
      <div className="input-action">
        <input
          id={inputId}
          value={value}
          onChange={(e) => change(e.target.value)}
          aria-invalid={!!error}
        />
        <button type="button" disabled={choosing} onClick={() => void browse()}>
          {choosing ? "正在选择" : "选择文件"}
        </button>
      </div>
      {error && <small className="field-error">{error}</small>}
      {failure ? (
        <small className="field-error" role="alert">
          本机私钥检测或选择失败：{failure}
        </small>
      ) : (
        <small className="muted" role="status">
          {detecting
            ? "正在检查用户 .ssh 目录"
            : paths.length === 0
              ? "未发现常用私钥，可手动选择；请选择不带 .pub 的私钥文件。"
              : "已检测用户 .ssh 目录；请选择私钥，不要选择 .pub 公钥。"}
        </small>
      )}
    </div>
  );
}
