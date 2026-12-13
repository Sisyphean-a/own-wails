import { ConfigFiles, ReadConfig, SaveConfig } from './wailsjs/go/main/App'
import { EventsEmit } from './wailsjs/runtime/runtime'
import './editor.css'
import { buildVisual } from './visual'

const get = id => document.getElementById('config-'+id)
const dialog = document.getElementById('editor')
const discard = document.getElementById('discard-config')
const text = get('text'), files = get('file'), search = get('search')
let mod, current, file, busy = false, dirty = false
let visual, invalid = 0
const panel = get('panel')
function setMode(useForm) {
  invalid = 0
  search.value = ''
  visual = useForm && current ? buildVisual(file,text.value,(draft,errors)=>{
    invalid = errors
    text.value = draft
    sync()
    if (errors) message(`${errors} 个设置值无效，请修正后再保存。`,true)
    else message(dirty?'修改尚未写入文件。':'与读取时一致。')
  }) : null
  if (!visual?.count) visual = null
  text.hidden = !!visual
  panel.hidden = get('summary').hidden = !visual
  get('find').hidden = !!visual
  get('visual').setAttribute('aria-pressed',String(!!visual))
  get('raw').setAttribute('aria-pressed',String(!visual))
  search.placeholder = visual?'搜索设置或参数名':'查找内容 · Ctrl+F'
  search.setAttribute('aria-label',search.placeholder)
  sync()
}
get('visual').onclick = () => {
  if (visual) return
  setMode(true)
  if (!visual) message('未识别到可视化参数，请用原文编辑。')
}
get('raw').onclick = () => {
  if (invalid) {search.value='';visual.focusError();return}
  if (visual) setMode(false)
}
search.oninput = () => visual?.search(search.value)

function message(value, error=false) {
  get('feedback').textContent = value
  get('feedback').classList.toggle('issue',error)
}
function sync() {
  const changed = !!current && (invalid>0 || current.Text!==text.value)
  panel.inert = busy
  get('visual').disabled = get('raw').disabled = busy || !current
  if (changed!==dirty) {
    dirty = changed
    EventsEmit('config:dirty',dirty)
  }
  get('info').textContent = current ? current.Format+(dirty?' · 未保存':'') : ''
  text.readOnly = busy || !current
  files.disabled = busy || !files.length
  search.disabled = get('find').disabled = busy || !current
  get('restore').disabled = busy || !current?.HasBackup
  get('restore').title = current?.HasBackup?'将备份载入编辑区，保存后生效':'首次保存后会保留修改前的文件'
  get('save').disabled = busy || !dirty
  get('save').title = dirty?'保存配置 (Ctrl+S)':'没有待保存的修改'
  get('close').disabled = get('reload').disabled = busy
}
async function perform(label, action) {
  if (busy) return
  busy = true
  dialog.setAttribute('aria-busy','true')
  sync()
  const delay = setTimeout(()=>{dialog.classList.add('waiting');message(label+'中…')},150)
  try { await action() }
  catch(e) { message(label+'失败：'+String(e),true) }
  finally {
    clearTimeout(delay)
    dialog.classList.remove('waiting')
    dialog.setAttribute('aria-busy','false')
    busy = false
    sync()
  }
}
function canDiscard() {
  if (!dirty) return true
  discard.returnValue='no'
  return new Promise(resolve=>{
    discard.onclose=()=>resolve(discard.returnValue==='yes')
    discard.showModal()
  })
}
function show(doc) {
  current = doc
  text.value = doc?.Text ?? ''
  get('path').title = get('path').textContent = doc?.Path ?? ''
  text.scrollTop = text.scrollLeft = 0
  setMode(!!doc)
}
async function read(name) {
  const doc = await ReadConfig(mod,name,false)
  file = files.value = name
  show(doc)
  message(visual?'保存会修改原文件并保留上一版。建议先退出游戏。':'未识别到可视化参数，请用原文编辑。保存将保留上一版。')
}
async function load() {
  const names = await ConfigFiles(mod)
  if (!names.length) {
    files.replaceChildren()
    show(null)
    message('未找到配置。支持模组目录、config、configs、settings 及插件同名目录下的 INI、TOML、JSON、CFG。')
    return
  }
  const next = names.includes(file)?file:names[0]
  files.replaceChildren(...names.map(name=>new Option(name,name)))
  files.value = next
  await read(next)
}
export function openEditor(path,name) {
  mod = path
  file = ''
  files.replaceChildren()
  search.value = ''
  show(null)
  message('')
  document.getElementById('editor-title').textContent = '编辑配置 · '+name
  dialog.showModal()
  perform('读取配置',load)
}
files.onchange = async () => {
  const next = files.value
  files.value = file
  if (await canDiscard()) perform('读取配置',()=>read(next))
}
get('reload').onclick = async () => {
  if (await canDiscard()) perform('重新读取',load)
}
get('restore').onclick = async () => {
  if (!await canDiscard()) return
  perform('读取备份',async()=>{
    const backup = await ReadConfig(mod,file,true)
    text.value = backup.Text
    text.scrollTop = 0
    setMode(!!visual)
    message('正在预览上一版。点击保存配置才会替换磁盘文件。')
  })
}
get('save').onclick = () => perform('保存配置',async()=>{
  if (invalid) {
    search.value=''
    panel.inert=false
    visual.focusError()
    message('存在无效的设置值，已定位到第一处。',true)
    return
  }
  current = await SaveConfig(mod,file,current.Revision,text.value)
  visual?.commit()
  message('配置已保存，上一版已备份。部分模组需重启游戏才能生效。')
})
get('close').onclick = async () => {
  if (busy || !await canDiscard()) return
  show(null)
  dialog.close()
}
dialog.oncancel = event => {event.preventDefault();get('close').click()}
text.oninput = () => {sync();message(dirty?'修改尚未写入文件。':'与读取时一致。')}
get('find').onclick = () => {
  if (!search.value) {search.focus();return}
  const query = search.value.toLowerCase(), value = text.value.toLowerCase()
  let start = value.indexOf(query,text.selectionEnd)
  if (start<0) start=value.indexOf(query)
  if (start<0) {message('未找到匹配内容。');return}
  const line = value.slice(0,start).split('\n').length
  text.focus()
  text.setSelectionRange(start,start+query.length)
  text.scrollTop = (line-1)*parseFloat(getComputedStyle(text).lineHeight)-text.clientHeight/2
  message('第 '+line+' 行')
}
dialog.onkeydown = event => {
  if (event.ctrlKey && ['s','f'].includes(event.key.toLowerCase())) {
    event.preventDefault()
    if (event.key.toLowerCase()==='s') get('save').click()
    else {search.focus();search.select()}
  } else if (event.target===search && event.key==='Enter' && !event.isComposing) {
    event.preventDefault()
    if (visual) get('fields').querySelector('input,select,button')?.focus()
    else get('find').click()
  }
}
