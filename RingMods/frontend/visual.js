import { parseFields, patchFields, serializeField } from './config-fields'

const make=(tag,content='')=>{
  const el=document.createElement(tag)
  el.textContent=content
  return el
}
const groups=document.getElementById('config-groups')
const fields=document.getElementById('config-fields')
const summary=document.getElementById('config-summary')

function control(f,change) {
  const box=make('div')
  box.className='field-control'
  let input
  if (f.kind==='toggle') {
    input=make('button')
    const on=/^(true|1)$/i.test(f.value)
    const pair=/^[01]$/.test(f.value)?['0','1']:['false','true']
    const display=enabled=>{
      input.setAttribute('aria-pressed',String(enabled))
      input.textContent=enabled?'开启':'关闭'
    }
    display(on)
    input.onclick=()=>{
      const enabled=input.getAttribute('aria-pressed')!=='true'
      display(enabled)
      let value=pair[Number(enabled)]
      if (f.raw===f.raw.toUpperCase()) value=value.toUpperCase()
      else if (/^[A-Z]/.test(f.raw)) value=value[0].toUpperCase()+value.slice(1)
      change(value)
    }
  } else if (f.kind==='select') {
    input=make('select')
    for (const [key,label] of Object.entries(f.options)) input.add(new Option(label,key))
    input.value=f.value
    input.onchange=()=>change(input.value)
  } else {
    input=make('input')
    input.type='text'
    input.value=f.value
    input.spellcheck=false
    input.autocomplete='off'
    if (f.kind==='number') input.inputMode='decimal'
    if (f.range && f.kind==='number') {
      const slider=make('input')
      slider.type='range'
      slider.setAttribute('aria-label',f.label+'滑块')
      ;[slider.min,slider.max]=f.range
      slider.step='0.01'
      slider.value=f.value
      slider.oninput=()=>{input.value=slider.value;change(input.value)}
      box.append(slider)
      input.oninput=()=>{slider.value=input.value;change(input.value)}
    } else input.oninput=()=>change(input.value)
  }
  input.setAttribute('aria-label',f.label)
  box.append(input)
  return box
}

// 原文和表单共用同一份草稿，分组、筛选和翻页不会重建输入框或丢失错误状态。
export function buildVisual(file,source,onEdit) {
  const all=parseFields(file,source)
  const changes=new Map(), invalid=new Set(), rows=new Map(), buttons=new Map()
  let group='',query='',page=0
  let saved = new Map()
  const limit=100
  const totals=new Map([['',all.length]])
  for (const f of all) totals.set(f.group,(totals.get(f.group)||0)+1)
  groups.replaceChildren()
  fields.replaceChildren()
  function row(f) {
    if (rows.has(f)) return rows.get(f)
    const el=make('div'),copy=make('div'),error=make('p')
    el.className='config-row'
    error.className='issue'
    copy.append(make('strong',f.label))
    if (f.label!==f.key) copy.append(make('code',f.key))
    if (f.hint) copy.append(make('p',f.hint))
    copy.append(error)
    const box=control(f,value=>{
      try {
        const raw=serializeField(f,value)
        if (raw===f.raw) changes.delete(f)
        else changes.set(f,raw)
        invalid.delete(f)
        error.textContent=''
      } catch(e) {
        invalid.add(f)
        error.textContent=e.message
      }
      box.lastElementChild.setAttribute('aria-invalid',String(invalid.has(f)))
      el.classList.toggle('modified',changes.get(f)!==saved.get(f)||invalid.has(f))
      onEdit(patchFields(source,changes),invalid.size)
    })
    el.append(copy,box)
    rows.set(f,el)
    return el
  }
  function render() {
    const matches=all.filter(f=>(!group||f.group===group)&&[f.group,f.section,f.label,f.key,f.hint].some(s=>s?.toLowerCase().includes(query)))
    for (const [key,button] of buttons) button.setAttribute('aria-pressed',String(key===group))
    fields.replaceChildren()
    let previous
    for (const f of matches.slice(page*limit,(page+1)*limit)) {
      if (previous!==f.group) fields.append(make('h3',f.group))
      fields.append(row(f))
      previous=f.group
    }
    if (!matches.length) fields.append(make('p','没有匹配的设置，请调整搜索词或切换到原文。'))
    if (matches.length>limit) {
      const pager=make('div')
      for (const [title,step] of [['上一页',-1],['下一页',1]]) {
        const b=make('button',title)
        b.disabled=step<0?!page:(page+1)*limit>=matches.length
        b.onclick=()=>{page+=step;render()}
        pager.append(b)
      }
      fields.append(pager)
    }
    fields.scrollTop=0
    summary.textContent=matches.length+' 项 · 其他参数见原文'
  }
  for (const [key,count] of totals) {
    const button=make('button',key||'全部设置')
    button.append(make('span',count))
    button.onclick=()=>{group=key;page=0;render()}
    groups.append(button)
    buttons.set(key,button)
  }
  render()
  return {
    count:all.length,
    commit(){saved=new Map(changes);for (const el of rows.values()) el.classList.remove('modified')},
    search(value){query=value.trim().toLowerCase();group='';page=0;render()},
    focusError(){
      const f=invalid.values().next().value
      if (!f) return
      group='';query='';page=Math.floor(all.indexOf(f)/limit);render()
      rows.get(f).querySelector('[aria-invalid=true]').focus()
    }
  }
}
