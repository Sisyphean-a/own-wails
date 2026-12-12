import { useEffect, useRef, useState } from "react";
import * as api from "./api";
import { Modal } from "./Modal";

const titles = { import: "导入配置", export: "导出配置", sync: "双向同步", restore: "恢复上次迁移前的配置" };
type Mode = keyof typeof titles;
const labels: Record<string, string> = { add: "新增", update: "更新本机", same: "无变化", duplicate: "可能重复", push: "上传", merge: "合并", conflict: "冲突", delete: "删除" };
function describe(s: api.Server | null) {
  if (!s) return "无此条目";
  return `${s.name} · ${s.username}@${s.host}:${s.port} · ${s.authType === "password" ? "密码" : s.privateKeyPath} · ${s.directories.map(d => `${d.id === s.defaultDirectoryId ? "★" : ""}${d.name} ${d.path}`).join("、") || "无常用目录"}`;
}
function initial(c: api.Change) {
  if (c.Kind === "merge") return "merge";
  if (c.Kind === "update" || c.Kind === "add") return "remote";
  if (c.Kind === "push" || c.Kind === "same") return "local";
  return "";
}
export function ConfigTransfer({ settings, disabled, dirty, onSaved }: {
  settings: api.Settings; disabled: boolean; dirty: boolean; onSaved: (s: api.Settings) => void;
}) {
  const [mode, setMode] = useState<Mode | null>(null);
  const [rows, setRows] = useState<api.Change[] | null>(null);
  const [choices, setChoices] = useState<Record<string, string>>({});
  const [ids, setIds] = useState<string[]>([]);
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [token, setToken] = useState("");
  const [gist, setGist] = useState("");
  const [format, setFormat] = useState("personal");
  const [locked, setLocked] = useState(false);
  const plain = format === "json";
  const [keys, setKeys] = useState(false);
  const [auto, setAuto] = useState(false);
  const [active, setActive] = useState(false);
  const [working, setWorking] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const cloud = mode === "sync";
  const exporting = mode === "export";
  function reset() {
    setRows(null); setMode(null); setPassword(""); setToken(""); setConfirm(""); setKeys(false); setFormat("personal"); setLocked(false); setAuto(false); setError("");
  }
  async function run(action: () => Promise<void>) {
    setWorking(true); setError("");
    try { await action(); } catch (e) { setError(api.fault(e).message); } finally { setWorking(false); }
  }
  async function saved(s: api.Settings, enabled: boolean) {
    onSaved(s); setActive(enabled); reset();
    if (mode === "import" && rows) {
      const applied = rows.filter(c => choices[c.ID] === "remote");
      const matched = new Set(applied.map(c => c.ID));
      const imported = s.servers.filter(v => matched.has(v.syncId ?? v.id));
      const missing = imported.filter(v => v.authType === "password" && !v.hasSavedSecret);
      const paths = applied.filter(c => c.Missing);
      setNotice([
        imported.length ? `本次导入 ${imported.length} 台，已保存 ${imported.filter(v => v.hasSavedSecret).length} 项凭据，未改动 ${rows.length - applied.length} 台。` : "没有变更，已保留本机配置和凭据。",
        missing.length ? `文件和本机都没有已保存的密码：${missing.map(v => v.name).join("、")}。` : "",
        paths.length ? `请核对私钥路径：${paths.map(c => c.Incoming?.name).join("、")}。` : "",
      ].join(""));
    } else setNotice(`${new Date().toLocaleTimeString()} 已完成。${await api.checkSettings()}`);
  }
  const tick = useRef(() => {});
  tick.current = () => {
    if (disabled || working || mode || document.querySelector("dialog[open]")) return;
    void run(async () => {
      try { await saved(await api.autoTransfer(), true); }
      catch (e) { setActive(false); await api.cancelTransfer(true); throw e; }
    });
  };
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => tick.current(), 300000);
    return () => window.clearInterval(timer);
  }, [active]);
  async function openImport(unlock = false) {
    try {
      const preview = await api.previewTransfer(unlock ? "unlock" : "import", unlock ? password : "", "", "", false);
      if (!preview) { reset(); return; }
      setRows(preview);
      setChoices(Object.fromEntries(preview.map(c => [c.ID, initial(c)])));
      setPassword(""); setLocked(false);
    } catch (e) {
      if (api.fault(e).code === "ARCHIVE_LOCKED") { setLocked(true); return; }
      throw e;
    }
  }
  async function submit() {
    if (!mode) return;
    if (rows) { await saved(await api.applyTransfer(choices, cloud && auto), cloud && auto); return; }
    if (mode === "import") return openImport(locked);
    if (exporting) {
      const path = await api.exportSettings(ids, password, plain, keys);
      if (path) {
        const count = plain ? 0 : settings.servers.filter(v => ids.includes(v.id) && v.hasSavedSecret).length;
        setNotice(`已导出 ${ids.length} 台服务器、${count} 项凭据：${path}`); reset();
      }
      return;
    }
    const preview = await api.previewTransfer(mode, password, token.trim(), gist.trim(), keys);
    if (!preview) return;
    setRows(preview); setChoices(Object.fromEntries(preview.map(c => [c.ID, initial(c)])));
    setPassword(""); setConfirm(""); setToken("");
  }
  const invalid = rows ? rows.some(c => !choices[c.ID]) :
    (exporting && !ids.length) || ((exporting && format === "encrypted" || cloud) && (Array.from(password.trim()).length < 12 || password !== confirm)) || (cloud && (!token.trim() || !gist.trim())) || (locked && !password);
  return <section className="configuration-transfer" aria-label="配置迁移">
    <div><strong>配置迁移与同步</strong>
      <small>{dirty ? "请先保存或放弃修改。" : active ? "本次管理窗口每 5 分钟自动同步，冲突时暂停。" : "本地导出包含已保存的密码。导入覆盖匹配项，保留其他服务器。"}</small>
      {notice && <small role="status" className="configuration-notice">{notice}</small>}
      {!mode && error && <small role="alert">{error}</small>}
    </div>
    <div className="actions">
      {active && <button disabled={working} onClick={() => void run(async () => { await api.cancelTransfer(true); setActive(false); })}>停止自动同步</button>}
      {(["restore", "import", "export", "sync"] as Mode[]).map(m => <button key={m} disabled={disabled || working || m === "export" && !settings.servers.length}
        onClick={() => {
          setMode(m); setError(""); setNotice(""); setIds(settings.servers.map(s => s.id));
          if (m === "import") void run(() => openImport());
        }}>
        {m === "restore" ? "撤销迁移" : titles[m]}</button>)}
    </div>
    {working && !mode && <Modal title="正在同步" onDismiss={() => {}}><p>正在核对配置，请稍候。</p></Modal>}
    {mode && <Modal title={titles[mode]} className="transfer-dialog" onDismiss={() => { if (!working) void run(async () => { await api.cancelTransfer(false); reset(); }); }}>
      <fieldset disabled={working}>
        {!rows && exporting && <>
          <select aria-label="导出方式" value={format} onChange={e => {setFormat(e.target.value); setKeys(false); setPassword(""); setConfirm("");}}>
            <option value="personal">完整配置 · 免密，包含已保存的凭据</option>
            <option value="encrypted">完整配置 · 加密保护</option>
            <option value="json">仅服务器和目录 · 不带凭据</option>
          </select>
          {format === "personal" && <strong>文件包含明文密码{keys && "和私钥"}，任何拿到文件的人都能读取。请仅在自己的设备间传递，用完删除。</strong>}
          <button onClick={() => setIds(ids.length === settings.servers.length ? [] : settings.servers.map(s => s.id))}>全选 / 清空 · 已选 {ids.length}</button>
          <div className="configuration-preview">{settings.servers.map(s => <label key={s.id}><input type="checkbox" checked={ids.includes(s.id)} onChange={e => setIds(e.target.checked ? [...ids, s.id] : ids.filter(id => id !== s.id))} />{s.name} · {s.host} · {s.hasSavedSecret ? "已保存凭据" : "无已保存凭据"} {s.privateKeyPath}</label>)}</div>
        </>}
        {!rows && cloud && <>
          <p>使用同一个 GitHub Secret Gist。首次同步会创建独立的 remotesend.rsenc，包含全部服务器及已保存凭据。</p>
          <input aria-label="Gist ID" placeholder="Secret Gist ID" value={gist} onChange={e => setGist(e.target.value)} />
          <input type="password" autoComplete="off" placeholder="GitHub Token（gist 权限）" value={token} onChange={e => setToken(e.target.value)} />
        </>}
        {!rows && (locked || cloud || exporting && format === "encrypted") && <>
          {locked && <small>这是之前加密导出的文件，只需输入当时的加密密码。</small>}
          <input type="password" autoComplete="new-password" placeholder={mode === "import" ? "原文件的加密密码" : "独立加密密码，至少 12 个字符"} value={password} onChange={e => setPassword(e.target.value)} />
          {!locked && <input type="password" autoComplete="new-password" placeholder="再次输入加密密码" value={confirm} onChange={e => setConfirm(e.target.value)} />}
        </>}
        {!rows && (cloud || exporting && !plain) && settings.servers.some(s => s.authType === "privateKey") &&
          <label><input type="checkbox" checked={keys} onChange={e => setKeys(e.target.checked)} />同时带上本机 SSH 私钥文件（请先核对路径）</label>}
        {!rows && mode === "restore" && <p>预览最近一次导入或同步前的本机加密备份。不会更改云端。</p>}
        {rows && <>
          <strong>{Object.entries(labels).filter(([k]) => rows.some(c => c.Kind === k)).map(([k,v]) => `${v} ${rows.filter(c => c.Kind === k).length}`).join(" · ") || "双方均为空"}</strong>
          <div className="configuration-preview">{rows.map(c => <div key={c.ID}>
            <strong>{labels[c.Kind]} · {c.Incoming?.name ?? c.Local?.name}</strong>
            <small>本机：{describe(c.Local)}</small><small>{cloud ? "云端" : "文件"}：{describe(c.Incoming)}</small>
            <span>{c.Detail} {c.Credential ? "包含已保存凭据" : mode === "import" && c.Incoming?.authType === "password" ? c.Retained ? "沿用本机已保存的密码" : "文件未带密码，连接时需要输入" : ""} {c.Key && "包含私钥"} {c.Missing && "请在导入后重新选择本机私钥"}</span>
            {mode === "import" && (c.Kind === "update" || c.Kind === "add") ?
              <label><input type="checkbox" checked={choices[c.ID] === "remote"} onChange={e => setChoices({...choices, [c.ID]:e.target.checked ? "remote" : "local"})} />{c.Kind === "update" ? "覆盖本机匹配项" : "新增到本机"}</label>
              : c.Kind !== "same" && <select aria-label="处理方式" value={choices[c.ID]} onChange={e => setChoices({...choices, [c.ID]:e.target.value})}>
              <option value="">请确认处理方式</option>
              <option value="local">{!cloud ? "跳过" : c.Local ? "使用本机版本并上传" : "从两端删除"}</option>
              <option value="remote">{c.Incoming ? c.Kind === "duplicate" ? "确认新增独立条目" : mode === "import" ? "覆盖本机配置" : "使用传入版本" : "删除本机条目"}</option>
              {c.Kind === "merge" && <option value="merge">合并独立修改</option>}
            </select>}
          </div>)}</div>
          <small>仅接受可信来源。删除或更换登录目标可能移除本机凭据，首次连接仍需核对指纹。</small>
          {cloud && <label><input type="checkbox" checked={auto} onChange={e => setAuto(e.target.checked)} />本次窗口每 5 分钟同步一次（不自动读取新私钥文件）</label>}
        </>}
        {error && <p role="alert">{error}</p>}
        <div className="dialog-actions"><button autoFocus onClick={() => void run(async () => { await api.cancelTransfer(false); reset(); })}>取消</button>
          <button className="primary" disabled={invalid || disabled} onClick={() => void run(submit)}>{working ? "处理中…" : rows ? mode === "import" ? "确认导入" : "确认应用" : exporting ? "选择保存位置" : locked ? "解密" : mode === "import" ? "重新选择文件" : "预览差异"}</button></div>
      </fieldset>
    </Modal>}
  </section>;
}
