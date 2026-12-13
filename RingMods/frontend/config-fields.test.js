import test from 'node:test'
import assert from 'node:assert/strict'
import { parseFields, serializeField, patchFields } from './config-fields.js'

test('修改重复键时只改指定行，保留缩进、中文和注释',()=>{
  const s='; 地图\n[one]\n  enabled = 1 ; 保留\n[two]\nenabled = 0\nkey =  ; 空值\n'
  const [first,second,blank]=parseFields('sample.ini',s)
  assert.equal(first.kind,'number')
  const result=patchFields(s,new Map([[blank,'R3'],[second,'9']]))
  assert.equal(result,'; 地图\n[one]\n  enabled = 1 ; 保留\n[two]\nenabled = 9\nkey =R3  ; 空值\n')
  assert.equal(parseFields('bettercamera.ini',s)[0].kind,'toggle')
})
test('轮盘：滑块范围与枚举、float 和字符串转义',()=>{
  const s='item_names = "center" # 名称\ncontroller_min_radius = 0.65\nmods = ["a"]\nname = "abc#d"\n'
  const [mode,stick,name]=parseFields('spellwheel.toml',s)
  assert.equal(mode.options.show,'全部显示')
  assert.throws(()=>serializeField(stick,'1.3'))
  const edits=new Map([[mode,serializeField(mode,'show')],[stick,serializeField(stick,'1')],[name,serializeField(name,'中"文')]])
  assert.equal(patchFields(s,edits),'item_names = "show" # 名称\ncontroller_min_radius = 1.0\nmods = ["a"]\nname = "中\\"文"\n')
  assert.equal(parseFields('a.toml','description="""\nvalue = 3\n"""').length,0)
})
test('嵌套 JSON 保留数字精度、空白与数组，按原区间替换',()=>{
  const s='{"key": {"id":12345678901234567890, "a":true}, "list":[{"a":true}], "a":"x"}'
  const fields=parseFields('config.json',s)
  assert.deepEqual(fields.map(x=>x.key),['id','a','a'])
  assert.equal(fields[1].group,'key')
  assert.equal(patchFields(s,new Map([[fields[1],'false']])),s.replace('true','false'))
  assert.throws(()=>serializeField(fields[0],'01'))
})
