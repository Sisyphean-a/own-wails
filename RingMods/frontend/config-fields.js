import { describe } from './config-labels.js'

const decimal = /^[+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?$/i

// 记录原始值的字符区间。写回时不重新序列化整个文件，保留缩进、行尾注释与重复键。
export function parseFields(file,source) {
  const fields=[]
  const toml=/\.toml$/i.test(file)
  const json=/\.json$/i.test(file)
  function add(section,key,start,raw) {
    const meta=describe(file,section,key)
    let kind='text', value=raw, quote=''
    if (/^['"]/.test(raw)) {
      quote=raw[0]
      if (quote==='"' && (toml||json)) {
        try {value=JSON.parse(raw)} catch {return}
      } else value=raw.slice(1,-1)
      if (/[\r\n\0]/.test(value)) return
    } else if (/^(true|false)$/i.test(raw) || (meta.bit && /^[01]$/.test(raw))) {
      kind='toggle'
    } else if (decimal.test(raw) && Number.isFinite(Number(raw))) {
      kind='number'
    } else if (toml||json) return
    if (meta.options && Object.hasOwn(meta.options,value)) kind='select'
    fields.push({...meta,key,section,start,end:start+raw.length,raw,value,kind,quote,toml,json})
  }
  if (json) {
    try { JSON.parse(source) } catch {return []}
    const stack=[]
    let key=null
    for (const t of source.matchAll(/"(?:[^"\\]|\\.)*"|[{}\[\]:,]|[^\s{}\[\]:,"]+/g)) {
      const token=t[0]
      if (token==='{'||token==='[') {stack.push({name:key,type:token});key=null}
      else if (token==='}'||token===']') {stack.pop();key=null}
      else if (token!==':' && token!==',' && stack.at(-1)?.type==='{') {
        if (key===null) key=JSON.parse(token)
        else {
          if (!stack.some(x=>x.type==='[')) add(stack.map(x=>x.name).filter(Boolean).join(' / '),key,t.index,token)
          key=null
        }
      }
    }
    return fields
  }
  // 多行字符串中的赋值可能只是正文，交给原文编辑。
  if (toml && /"""|'''/.test(source)) return []
  let section=''
  for (const line of source.matchAll(/^[^\n]+/gm)) {
    const header=line[0].match(/^\s*\[([^\]]+)\]\s*(?:[#;].*)?$/)
    if (header) {section=header[1];continue}
    const m=line[0].match(/^(\s*([\w.-]+)\s*=\s*)("(?:[^"\\]|\\.)*"|'[^']*'|[^;#"']*?)\s*(?:[;#].*)?$/)
    if (!m || /^[\[{]/.test(m[3])) continue
    const prefix=!m[3] && /[;#]/.test(line[0]) ? m[1].trimEnd() : m[1]
    add(section,m[2],line.index+prefix.length,m[3])
  }
  return fields
}

export function serializeField(f,value) {
  if (value===f.value) return f.raw
  if (f.kind==='number') {
    if (!decimal.test(value)||!Number.isFinite(+value)) throw Error('请输入有效数字')
    if (f.json && !/^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/.test(value)) throw Error('请输入有效的 JSON 数字')
    if (f.range && (+value<f.range[0]||+value>f.range[1])) throw Error('请输入 '+f.range.join(' – ')+' 之间的数值')
    if (f.toml && /[.e]/i.test(f.raw) && !/[.e]/i.test(value)) return value+'.0'
    if (f.toml && !/[.e]/i.test(f.raw) && /[.e]/i.test(value)) throw Error('请输入整数')
  }
  if (f.quote==='"' && (f.json||f.toml)) return JSON.stringify(value)
  if (f.quote && value.includes(f.quote)) throw Error('包含引号，请使用原文编辑')
  if (!f.quote && /[;#\r\n]/.test(value)) throw Error('含注释符，请使用原文编辑')
  return f.quote+value+f.quote
}
export function patchFields(source,changes) {
  let output='',pos=0
  for (const [f,replacement] of [...changes].sort(([a],[b])=>a.start-b.start)) {
    output+=source.slice(pos,f.start)+replacement
    pos=f.end
  }
  return output+source.slice(pos)
}
