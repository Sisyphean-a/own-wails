import { List, Toggle, SwapAdjacent, CheckConflicts, Inspect, Install, UpdateDLL, Discard, Rename, Launch, Pick, SetNexus, CheckUpdates, CancelUpdateCheck } from './wailsjs/go/main/App'
import { EventsOn, OnFileDrop, BrowserOpenURL } from './wailsjs/runtime/runtime'
import { openEditor } from './editor'
import { initToolsDialog } from './tools'

const $ = id => document.getElementById(id)
const known = {
  'mapforgoblins.dll': ['地图标记', '在地图上显示收集物与地点图标'],
  'questpath.dll': ['任务追踪', '查看任务进度 · 默认 Page Up 打开面板'],
  'erdgametools.dll': ['游戏参数调整', '调整负重、速度等参数 · 设置见 erdGameTools.ini'],
  'melinaassist.dll': ['梅琳娜助手', '插件设置见 melina-assist.toml'],
  'melinaassets': ['梅琳娜角色资源', '包含 chr 角色文件 · 建议与梅琳娜助手一起启停']
}

const filters = [...document.querySelectorAll('nav button')]
const limit = 100
let mods = [], selected, filter = 0, page = 0, ready = false, busy = false
let timer

function node(tag, value) {
  const el = document.createElement(tag)
  el.textContent = value
  return el
}
function label(m) {
  const key = m.Name.toLowerCase()
  const fallback = m.Kind==='packages' && m.Source && m.Source!==m.Name ? m.Source+' / '+m.Name : m.Name
  const [name,desc] = Object.hasOwn(known,key) ? known[key] : [fallback,
    m.Kind === 'natives' ? '启用前请确认插件来源和游戏版本。' : '注意其他资源包是否替换了同名文件。']
  return [m.Alias || name, desc, name]
}
function rename(m) {
  const dialog = $('rename')
  const input = $('alias')
  const [name,,original] = label(m)
  input.value = name
  $('restore').onclick = () => {input.value=original; input.focus()}
  $('cancel-name').onclick = () => dialog.close('cancel')
  dialog.returnValue = 'cancel'
  dialog.onclose = () => {
    if (dialog.returnValue !== 'save') return
    const next = input.value.trim()
    run('修改名称',async()=>{
      await Rename(m.Path,next===original?'':next)
      return '显示名称已保存'
    })
  }
  dialog.showModal()
  input.select()
}
function status(text) {
  $('status').title = $('status').textContent = text
}
function fail(text) {
  $('error').firstElementChild.textContent = text
  $('error').hidden = false
  clearTimeout(timer)
  timer = setTimeout(() => $('error').hidden = true, 5000)
}
$('dismiss').onclick = () => $('error').hidden = true
$('error').onmouseenter = () => clearTimeout(timer)
$('error').onmouseleave = () => timer = setTimeout(() => $('error').hidden = true, 5000)

const versionLabels = {
  unlinked:'未关联', unchecked:'未检查', unknown:'待填版本', failed:'检查失败',
  same:'版本一致', update:'有更新', ahead:'本地较新', review:'需核对'
}
function nexusURL(id) {
  return `https://www.nexusmods.com/eldenring/mods/${Number(id)}`
}
function editSource(m) {
  const dialog = $('source-editor')
  const url = $('source-url')
  const local = $('local-version')
  const n = m.Nexus
  $('source-name').textContent = label(m)[0]
  url.value = n.ID ? nexusURL(n.ID) : ''
  local.value = n.Local
  $('source-error').textContent = ''
  let saving = false
  const save = async auto => {
    if (saving) return
    saving = true
    try {
      await SetNexus(m.Path,url.value,local.value,auto)
      dialog.close()
      await run('读取配置',()=>auto?'已恢复自动识别':'来源已保存')
    } catch (e) {
      $('source-error').textContent = String(e)
      url.focus()
    } finally { saving=false }
  }
  $('source-form').onsubmit = e => {e.preventDefault();save(false)}
  $('detect').onclick = () => save(true)
  $('close-source').onclick = () => {if (!saving) dialog.close()}
  dialog.oncancel = e => {if (saving) e.preventDefault()}
  dialog.showModal()
  url.select()
}
function sourcePanel(m) {
  const n = m.Nexus
  const panel = node('div','')
  panel.className = 'nexus'
  const top = node('div','')
  top.className = 'heading'
  const edit = node('button',n.ID?'编辑来源':'关联页面')
  edit.onclick = () => editSource(m)
  top.append(node('strong','Nexus Mods'),edit)
  panel.append(top)
  if (n.ID) {
    const link = node('button','↗  '+(n.Name || '打开 N 网页面'))
    link.className = 'page-link'
    link.title = (n.Name || '')+' '+nexusURL(n.ID)
    link.onclick = () => BrowserOpenURL(nexusURL(n.ID))
    panel.append(link,node('p',`#${n.ID} · ${n.Origin}`))
  }
  const values = node('dl','')
  values.append(node('dt','本地版本'),node('dd',n.Local || '未填写'),node('dt','N 网版本'),node('dd',n.Remote || '—'))
  panel.append(values)
  if (n.Checked) panel.append(node('p','上次检查　'+new Date(n.Checked).toLocaleString('zh-CN',{hour12:false})))
  const tip = {unlinked:'关联模组页面后即可检查版本。',unchecked:'点击顶栏「检查更新」查询页面版本。',unknown:'请在「编辑来源」填写已安装版本。',review:'版本格式不同，请在 N 网核对文件和分支。',update:'页面有新版，请核对游戏版本及所用分支。',failed:n.Failure+'。请检查来源或稍后重试。'}[n.State]
  if (tip) {
    const p = node('p',tip)
    p.className = n.State
    panel.append(p)
  }
  return panel
}
function orderControls(m) {
  const bar = node('div','')
  bar.className = 'order'
  const type = m.Kind==='natives'?'插件':'资源包'
  const group = mods.filter(other=>other.Kind===m.Kind)
  const filtered = filter!==0 || !!$('search').value.trim()
  bar.append(node('strong',type+'顺序 '+m.Order+' / '+group.length))
  for (const step of [-1,1]) {
    const other = group[m.Order-1+step]
    const button = node('button',step<0?'上移':'下移')
    button.disabled = !other || filtered
    if (other) button.title = filtered?'清除筛选后调整顺序':'与 '+label(other)[0]+' 交换位置'
    button.onclick = () => run('调整顺序', async()=>{
      await SwapAdjacent(...(step<0?[other.Path,m.Path]:[m.Path,other.Path]))
      return {moved:m.Path}
    })
    bar.append(button)
  }
  return [bar,node('p',filtered?'请切换到「全部」并清空搜索后调整顺序。':'编号为同类配置顺序，含停用项。ME3 依赖与提前加载规则优先。')]
}
function details(m) {
  const box = $('detail')
  box.replaceChildren()
  if (!m) return
  const [name, desc] = label(m)
  const title = node('h2',name)
  title.title = name
  const heading = node('div','')
  heading.className = 'heading'
  const edit = node('button','修改名称')
  edit.onclick = () => rename(m)
  const config = node('button','编辑配置')
  config.onclick = () => openEditor(m.Path,name)
  config.disabled = !!m.Problem
  config.title = m.Problem || '查看和修改模组配置'
  heading.append(title,edit,config)
  box.append(heading,node('p',desc),...orderControls(m))
  for (const next of mods) {
    const plan = next.Upgrade
    if (!plan || (plan.OldPath!==m.Path && plan.NewPath!==m.Path)) continue
    const update = node('button','更新插件 · '+plan.From+' → '+plan.To)
    update.className = 'upgrade-link'
    update.title = plan.NewPath
    update.onclick = () => updateExisting(plan)
    box.append(update)
  }
  box.append(sourcePanel(m),node('h3',m.Kind==='natives'?'插件路径':'资源目录'),node('code',m.Path))
  if (m.Source) box.append(node('h3','来源包'),node('code',m.Source))
  if (m.Problem) {
    const issue = node('p',m.Problem+'。请恢复文件后刷新，或停用此项。')
    issue.className = 'issue'
    box.append(issue)
  }
}
function select(m,button) {
  $('list').querySelector('[aria-current]')?.removeAttribute('aria-current')
  button.setAttribute('aria-current','true')
  selected = m.Path
  details(m)
}
function row(m) {
  const item = node('div','')
  const name = label(m)[0]
  const open = node('button','')
  open.className = 'open'
  open.title = name+' · '+m.Path
  const file = node('code',m.Name)
  file.className = 'filename'
  const title = node('strong',name)
  const order = node('span',m.Order+' · ')
  order.title = '同类配置顺序（含停用项）'
  title.prepend(order)
  open.append(title,file,node('span',m.Kind==='natives'?'插件':'资源包'))
  const version = node('span',m.Upgrade?'可替换旧版':versionLabels[m.Nexus.State])
  version.className = m.Upgrade?'update':m.Nexus.State
  version.title = `本地 ${m.Nexus.Local || '未知'} · N 网 ${m.Nexus.Remote || '未知'}${m.Nexus.Checked?' · '+new Date(m.Nexus.Checked).toLocaleString():''}`
  open.append(version)
  if (m.Path === selected) open.setAttribute('aria-current','true')
  open.onclick = () => select(m,open)
  const toggle = node('button',m.Enabled?'已启用':'未启用')
  toggle.setAttribute('role','switch')
  toggle.setAttribute('aria-label',name)
  toggle.setAttribute('aria-checked',String(m.Enabled))
  if (m.Problem) {
    open.firstChild.prepend(node('em','异常'))
    toggle.disabled = !m.Enabled
    toggle.title = m.Problem
  }
  toggle.onclick = async () => {
    if (busy) return
    select(m,open)
    if (m.Upgrade?.Enabled) return updateExisting(m.Upgrade)
    if (m.Kind==='natives' && !m.Enabled && !(await approve(m))) return
    await run('保存配置',async()=>{
      await Toggle(m.Path,!m.Enabled)
      return name+(m.Enabled?' 已停用':' 已启用')+' · 下次启动生效'
    })
    const active = $('list').querySelector('[aria-current]')
    if (selected===m.Path && active) active.nextElementSibling.focus()
    else filters[filter].focus()
  }
  item.append(open,toggle)
  return item
}
function render(reset=false) {
  const query = $('search').value.trim().toLowerCase()
  const checked = mods.some(m=>['update','same','ahead'].includes(m.Nexus.State))
  $('updates').textContent = checked ? '有更新 '+mods.filter(m=>m.Nexus.State==='update').length : '有更新'
  const matches = mods.filter(m=>(!filter || (filter===3 ? m.Nexus.State==='update' : m.Enabled===(filter===1))) &&
    (label(m)[0]+' '+label(m)[2]+' '+m.Name+' '+m.Source+' '+m.Nexus.Name+' '+(m.Nexus.ID||'')).toLowerCase().includes(query))
  const pages = Math.ceil(matches.length/limit)
  page = reset ? 0 : Math.max(0,Math.min(page,pages-1))
  const slice = matches.slice(page*limit,(page+1)*limit)
  const current = slice.find(m=>m.Path===selected) ?? slice[0]
  selected = current?.Path
  details(current)
  filters.forEach((button,i)=>button.setAttribute('aria-pressed',String(i===filter)))
  $('list').replaceChildren(...slice.map(row))
  $('pager').hidden = pages<=1
  $('page').textContent = (page+1)+' / '+pages
  $('prev').disabled = !page
  $('prev').title = !page?'已到第一页':'上一页'
  $('next').disabled = page+1>=pages
  $('next').title = $('next').disabled?'已到最后一页':'下一页'
  if (reset) $('scroll').scrollTop = 0
  if (!slice.length) {
    const empty = node('div','')
    empty.className = 'empty'
    const action = node('button',!ready?'重新读取':mods.length?'清除筛选':'选择文件')
    action.onclick = () => !ready ? $('refresh').click() : mods.length ? clearFilter() : $('file').click()
    if (ready && mods.length && filter===3 && !query) {
      const pending = mods.some(m=>m.Nexus.State==='unchecked')
      if (pending) {
        action.textContent = '检查更新'
        action.onclick = ()=>$('check').click()
      }
      empty.append(node('h2',pending?'还有模组未检查':'没有确认可更新的模组'),
        node('p',pending?'查询已关联的 N 网页面。':'未关联、检查失败或版本不明的条目不在此列。'),action)
    } else {
      empty.append(node('h2',!ready?'无法读取配置':mods.length?'没有匹配的模组':'当前配置没有模组'),
        node('p',!ready?'检查 ME3 配置路径后重试。':mods.length?'换个关键词或查看全部。':'拖入一个模组，安装后默认停用。'),action)
    }
    $('list').append(empty)
  }
}
function clearFilter() {
  filter = 0
  $('search').value = ''
  render(true)
}
filters.forEach((button,i)=>button.onclick = () => {filter=i;render(true)})
$('search').oninput = () => render(true)
$('prev').onclick = () => {page--;render();$('scroll').scrollTop=0}
$('next').onclick = () => {page++;render();$('scroll').scrollTop=0}

function approve(m) {
  const dialog = document.querySelector('dialog')
  $('warning').textContent = m.Name + ' 会在启动游戏时执行代码。请确认来源可信，且与当前游戏版本兼容。'
  dialog.returnValue = 'no'
  return new Promise(resolve => {
    dialog.onclose = () => resolve(dialog.returnValue === 'yes')
    dialog.onclick = e => {
      const r = dialog.getBoundingClientRect()
      if (e.target===dialog && (e.clientX<r.left || e.clientX>r.right || e.clientY<r.top || e.clientY>r.bottom)) dialog.close('no')
    }
    dialog.showModal()
  })
}

async function refresh(imported) {
  ready = false
  const {Mods,Profile} = await List()
  $('list').inert = false
  mods = Mods
  ready = true
  $('profile').title = $('path').textContent = Profile
  $('profile').textContent = Profile.split(/[\\/]/).pop()
  $('hint').textContent = Profile.endsWith('RingMods.me3') ?
    '正在使用独立副本。桌面快捷方式仍加载原配置。' : '首次修改会创建独立副本，不改变桌面快捷方式。'
  const plugins = mods.filter(m=>m.Kind==='natives').length
  const issues = mods.filter(m=>m.Problem).length
  $('count').textContent = plugins+' 个插件 · '+(mods.length-plugins)+' 个资源包 · 已启用 '+mods.filter(m=>m.Enabled).length+' 项'+(issues?' · 异常 '+issues+' 项':'')
  if (imported) {
    filter = 0
    $('search').value = ''
    const index = mods.findIndex(m=>m.Path===imported)
    selected = mods[index]?.Path
    page = Math.max(0,Math.floor(index/limit))
  }
  render()
  if (imported) $('list').querySelector('[aria-current]')?.scrollIntoView({block:'nearest'})
}
async function run(task, action) {
  if (busy) return
  busy = true
  $('error').hidden = true
  const area = document.querySelector('.viewport')
  area.setAttribute('aria-busy','true')
  const delay = setTimeout(()=>{
    $('progress').textContent = task+'中…'
    $('mask').hidden = false
    status(task+'中…')
  },150)
  const checking = task==='检查更新'
  $('check').hidden = checking
  $('stop-check').hidden = !checking
  const controls = [...document.querySelectorAll('main button,header button,main input')].filter(c=>!c.disabled && c.id!=='stop-check' && !c.closest('#pager'))
  $('pager').inert = true
  const focused = document.activeElement
  controls.forEach(c=>{c.disabled=true;c.dataset.tip=c.title;c.title=task+'中'})
  try {
    const result = await action()
    if (result?.moved) {
      await refresh(result.moved)
      status('已保存配置顺序 · 下次启动生效')
    } else if (result?.updated) {
      await refresh(result.updated)
      status('已更新到 '+result.version+' · '+(result.enabled?'已启用，下次启动生效':'仍为停用')+' · 旧版文件已保留')
    } else if (Array.isArray(result)) {
      await refresh(result[0])
      status('已安装 '+result.length+' 个组件 · 未启用')
    } else {
      await refresh()
      if (checking) {
        const pages = new Set(mods.filter(m=>m.Nexus.ID).map(m=>m.Nexus.ID))
        const failed = new Set(mods.filter(m=>m.Nexus.State==='failed').map(m=>m.Nexus.ID))
        status(`检查 ${pages.size} 个页面 · ${failed.size} 个失败 · ${mods.filter(m=>m.Nexus.State==='unknown').length} 项待填版本`)
      } else status(result)
    }
  } catch (e) {
    if (checking && String(e).includes('已取消检查')) {status(String(e));return}
    const reason = (ready ? task : '读取配置')+'失败'
    status(reason+' · 请检查后重试')
    fail(reason+'，请检查后重试：'+String(e))
    if (!ready) {
      $('profile').textContent = '配置不可用'
      $('hint').textContent = String(e)
      if (!mods.length) render()
      else {
        $('count').textContent = '上次读取结果 · 请刷新'
        $('list').inert = true
      }
    }
  } finally {
    $('check').hidden = false
    $('stop-check').hidden = true
    clearTimeout(delay)
    area.setAttribute('aria-busy','false')
    $('mask').hidden = true
    $('pager').inert = false
    controls.forEach(c=>{c.disabled=false;c.title=c.dataset.tip})
    busy = false
    updateLaunch()
    if (focused.isConnected) focused.focus()
  }
}
async function confirmUpdate(plan,token='',index=0,allowSeparate=false) {
  const dialog = $('upgrade')
  const name = plan.NewPath.split(/[\\/]/).pop()
  $('upgrade-title').textContent = '更新 '+name+' · '+plan.From+' → '+plan.To
  $('upgrade-old').textContent = plan.OldPath
  $('upgrade-new').textContent = plan.NewPath
  $('upgrade-state').textContent = 'N 网 #'+plan.Page+' · 替换原加载项，保留顺序和'+(plan.Enabled?'启用':'停用')+'状态。旧版文件不会删除。'
  $('upgrade-map').hidden = !plan.MapSettings
  $('keep-map').checked = plan.MapSettings
  const describe = () => {
    $('upgrade-settings').textContent = $('keep-map').checked ?
      '用旧版 INI 替换新版设置，原有新版 INI 会备份；只补充缺少的隐藏标记文件。' :
      '使用新版目录的文件。旧版设置、字体等不会自动复制，请按作者说明迁移。'
  }
  $('keep-map').onchange = describe
  describe()
  $('upgrade-separate').hidden = !allowSeparate
  $('upgrade-submit').textContent = plan.Enabled?'信任并更新':'更新并保持停用'
  dialog.returnValue = 'cancel'
  const choice = await new Promise(resolve=>{
    dialog.onclose = () => resolve(dialog.returnValue)
    dialog.showModal()
  })
  if (choice==='separate' && allowSeparate) return Install(token,[index])
  if (choice!=='update') return '已取消更新'
  await UpdateDLL(token,index,plan,$('keep-map').checked)
  return {updated:plan.NewPath,version:plan.To,enabled:plan.Enabled}
}
function updateExisting(plan) {
  return run('更新插件',()=>confirmUpdate(plan))
}
function chooseComponents(pkg) {
  const dialog = $('preview')
  $('package').textContent = pkg.Name
  $('choice-tip').hidden = pkg.Items.length===1
  const choices = $('choices')
  const checks = []
  choices.replaceChildren(...pkg.Items.map(item=>{
    const row = node('label','')
    const check = document.createElement('input')
    check.type = 'checkbox'
    check.checked = pkg.Items.length===1
    checks.push(check)
    const root = item.Relative==='.' ? pkg.Name+'（根目录）' : item.Relative
    const path = item.Resources?.length ? root+'  →  '+item.Resources.join('、') : root
    const type = item.Kind==='natives'?'DLL 插件':'资源包'
    row.append(check,node('span',type),node('code',path))
    if (item.Regulation) row.append(node('strong','regulation.bin'))
    if (item.Upgrade) {
      const note = node('strong',item.Upgrade.From+' → '+item.Upgrade.To)
      note.className = 'upgrade-note'
      row.append(note)
    }
    return row
  }))
  const notes = [...(pkg.Warnings || [])]
  if (pkg.Items.some(item=>item.Regulation)) notes.push('regulation.bin 不会自动合并，同一时间只能启用一份。')
  $('notices').replaceChildren(...notes.map(text=>node('p',text)))
  const submit = $('confirm-import')
  const selectedIndices = () => checks.flatMap((check,i)=>check.checked?[i]:[])
  choices.onchange = () => {
    const n = selectedIndices().length
    submit.disabled = !n
    submit.title = n?'':'请至少选择一个组件'
    const matching = selectedIndices().filter(i=>pkg.Items[i].Upgrade)
    const canUpdate = n===1 && matching.length===1
    const update = $('update-import')
    update.hidden = !canUpdate
    update.classList.toggle('primary',canUpdate)
    submit.classList.toggle('primary',!canUpdate)
    submit.textContent = matching.length?'另装为停用项':n?'安装 '+n+' 项':'安装所选'
  }
  choices.onchange()
  $('cancel-import').onclick = () => dialog.close('cancel')
  dialog.returnValue = 'cancel'
  return new Promise(resolve=>{
    dialog.onclose = () => resolve({choice:dialog.returnValue,indices:selectedIndices()})
    dialog.showModal()
  })
}
function install(path) {
  if (!path) return
  run('安装模组',async()=>{
    const pkg = await Inspect(path)
    try {
      if (pkg.Items.length===1 && pkg.Items[0].Upgrade && !pkg.Warnings?.length)
        return await confirmUpdate(pkg.Items[0].Upgrade,pkg.Token,0,true)
      const {indices,choice} = await chooseComponents(pkg)
      if (choice==='update' && indices.length===1)
        return await confirmUpdate(pkg.Items[indices[0]].Upgrade,pkg.Token,indices[0])
      if (choice!=='install' || !indices.length) return '已取消安装'
      return await Install(pkg.Token,indices)
    } finally {
      await Discard(pkg.Token)
    }
  })
}
async function pick(folder) {
  try { install(await Pick(folder)) }
  catch(e) { fail('选择失败，请重试：'+String(e)) }
}
$('file').onclick = () => pick(false)
$('folder').onclick = () => pick(true)
$('conflicts').onclick = () => run('检查冲突', async()=>{
  const {Blocking,Overlaps} = await CheckConflicts()
  const results = $('conflict-results')
  results.replaceChildren()
  for (const [heading,items] of [['需处理 · 阻止启动',Blocking],['可能覆盖 · 不阻止启动',Overlaps]]) {
    if (!items?.length) continue
    const title = node('h3',heading)
    if (items===Blocking) title.className = 'blocking'
    results.append(title)
    for (const item of items) results.append(node('p',item))
  }
  if (!results.childElementCount) results.append(node('p','未发现已知冲突。'))
  $('conflict-report').showModal()
  return '冲突检查完成'
})
$('check').onclick = () => run('检查更新',CheckUpdates)
$('stop-check').onclick = () => CancelUpdateCheck().catch(e=>fail(String(e)))
$('refresh').onclick = () => run('读取配置',()=> '配置已刷新')
const enableItems = $('enable-items')
enableItems.checked = localStorage.getItem('ringmods.enableItems') === 'true'
enableItems.onchange = () => localStorage.setItem('ringmods.enableItems', String(enableItems.checked))

let launching = false
function updateLaunch() {
  const blocked = mods.some(m=>m.Enabled&&m.Problem)
  $('launch').disabled = busy || launching || !ready || blocked
  if (!launching) {
    $('launch-label').textContent = '离线启动游戏'
    $('launch').title = !ready?'请先刷新配置':blocked?'请修复或停用异常模组':'使用当前配置离线启动'
  }
}
function launchProgress(message) {
  $('launch-label').textContent = message
  const hint = message==='等待 Steam 就绪…' ? '等待 Steam 就绪，请在 Steam 窗口完成登录或更新。' : message
  $('launch').title = hint
  status(hint)
}
$('launch').onclick = async () => {
  if (busy || launching) return
  launching = true
  $('error').hidden = true
  updateLaunch()
  launchProgress('正在检查配置…')
  const off = EventsOn('launch:progress', launchProgress)
  try {
    await Launch(enableItems.checked)
    status('游戏已退出，卡顿记录目录：%LOCALAPPDATA%\\RingMods\\Stutter')
  } catch (e) {
    const [message,...detail] = String(e).split('\n')
    status(message)
    fail(message)
    if (detail.length) {
      const more = node('details','')
      more.append(node('summary','查看详细信息'),node('div',detail.join('\n')))
      $('error').firstElementChild.append(more)
    }
  } finally {
    off()
    launching = false
    updateLaunch()
  }
}
OnFileDrop((x,y,paths)=>{
  if (busy || document.querySelector('dialog[open]')) return fail('操作尚未完成，请稍后重新拖入。')
  if (paths.length!==1) return fail('请一次拖入一个模组。')
  install(paths[0])
},false)
initToolsDialog()
run('读取配置',()=> '配置已读取')
