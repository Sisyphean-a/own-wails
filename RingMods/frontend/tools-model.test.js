import test from 'node:test'
import assert from 'node:assert/strict'
import {
  addToQueue, applyGiveResult, buildItemRequest, filterItems, formatBackupSize,
  formatBackupTime, paginateItems, removeFromQueue
} from './tools-model.js'

const weapon = { Kind: 'weapon', ID: 1000000, Name: '匕首' }
const sword = { Kind: 'weapon', ID: 1000100, Name: '厚重匕首' }
const goods = { Kind: 'goods', ID: 4000000, Name: '卢恩弯弧' }
const armor = { Kind: 'armor', ID: 2000000, Name: '旅人风帽' }

test('物品搜索支持中文名称、数字 ID 与类别组合',()=>{
  const items=[weapon,sword,goods,armor]
  assert.deepEqual(filterItems(items,{query:'匕首'}).map(x=>x.ID),[1000000,1000100])
  assert.deepEqual(filterItems(items,{query:'1000100'}).map(x=>x.ID),[1000100])
  assert.deepEqual(filterItems(items,{query:'1000'}).map(x=>x.ID),[1000000,1000100])
  assert.deepEqual(filterItems(items,{query:'1000',kind:'armor'}),[])
  assert.deepEqual(filterItems(items,{kind:'goods'}).map(x=>x.ID),[4000000])
})

test('物品分页限制渲染数量并收敛越界页码',()=>{
  const items=Array.from({length:95},(_,i)=>({Kind:'goods',ID:i+1,Name:String(i+1)}))
  const first=paginateItems(items,0,40)
  assert.equal(first.pages,3)
  assert.equal(first.slice.length,40)
  const last=paginateItems(items,99,40)
  assert.equal(last.page,2)
  assert.deepEqual(last.slice.map(x=>x.ID),[81,82,83,84,85,86,87,88,89,90,91,92,93,94,95])
  assert.equal(paginateItems(items,-3,40).page,0)
  const empty=paginateItems([],5,40)
  assert.deepEqual({page:empty.page,pages:empty.pages,slice:empty.slice.length},{page:0,pages:1,slice:0})
})

test('领取参数：仅道具可设数量，仅武器可设强化且范围严格',()=>{
  assert.deepEqual(buildItemRequest(goods,{quantity:'999',level:'25'}),{
    request:{Kind:'goods',ID:4000000,Quantity:999,Level:0},error:''
  })
  for (const bad of ['0','1000','1.5','',null]) {
    assert.ok(buildItemRequest(goods,{quantity:bad}).error,`应拒绝数量 ${bad}`)
  }
  assert.deepEqual(buildItemRequest(armor,{quantity:99,level:25}).request,{
    Kind:'armor',ID:2000000,Quantity:1,Level:0
  })
  assert.deepEqual(buildItemRequest(weapon,{quantity:8,level:'25'}).request,{
    Kind:'weapon',ID:1000000,Quantity:1,Level:25
  })
  for (const bad of ['-1','26','1.5','',null]) {
    assert.ok(buildItemRequest(weapon,{level:bad}).error,`应拒绝强化 ${bad}`)
  }
})

test('清单合并道具数量、拦截超限与重复非道具，移除不改原数组',()=>{
  const first=addToQueue([],goods,{quantity:500})
  assert.equal(first.error,'')
  const second=addToQueue(first.queue,goods,{quantity:400})
  assert.equal(second.merged,true)
  assert.equal(second.queue.length,1)
  assert.equal(second.queue[0].Quantity,900)
  const over=addToQueue(second.queue,goods,{quantity:100})
  assert.ok(over.error)
  assert.equal(over.queue[0].Quantity,900)
  const duplicate=addToQueue(second.queue,goods,{quantity:20})
  assert.equal(duplicate.queue[0].Quantity,920)

  const weapons=addToQueue([],weapon,{level:0})
  const duplicateWeapon=addToQueue(weapons.queue,weapon,{level:0})
  assert.ok(duplicateWeapon.error)
  assert.equal(duplicateWeapon.queue.length,1)
  const stronger=addToQueue(weapons.queue,weapon,{level:25})
  assert.equal(stronger.error,'')
  assert.equal(stronger.queue.length,2)
  assert.notEqual(weapons.queue[1],stronger.queue[1])

  const removed=removeFromQueue(stronger.queue,weapons.queue[0].key)
  assert.equal(removed.length,1)
  assert.equal(stronger.queue.length,2)
})

test('领取结果仅按 Completed 移除已调用条目，并保留失败与未调用条目',()=>{
  const items=[goods,weapon,armor]
  const queue=items.reduce((list,item,index)=>addToQueue(list,item,{
    quantity:index===0?3:1,level:index===1?5:0
  }).queue,[])
  const applied=applyGiveResult(queue,queue,{Completed:2,Problem:'第 3 项超时'},true)
  assert.equal(applied.state,'partial')
  assert.equal(applied.completed,2)
  assert.equal(applied.removed,2)
  assert.equal(applied.remaining.length,1)
  assert.equal(applied.remaining[0].ID,armor.ID)
  assert.equal(queue.length,3)

  const none=applyGiveResult(queue,queue,{Completed:0,Problem:'未连接插件'},true)
  assert.equal(none.state,'failed')
  assert.equal(none.remaining.length,3)

  const complete=applyGiveResult(queue,queue,{Completed:3,Problem:''},true)
  assert.equal(complete.state,'complete')
  assert.equal(complete.remaining.length,0)

  const over=applyGiveResult(queue,queue,{Completed:99,Problem:''},true)
  assert.equal(over.completed,3)
  assert.equal(over.remaining.length,0)

  const single=applyGiveResult(queue,[queue[0]],{Completed:1,Problem:''},false)
  assert.equal(single.state,'complete')
  assert.equal(single.remaining.length,3)
  assert.equal(single.removed,0)
})

test('备份展示：大小与时间格式化容错',()=>{
  assert.equal(formatBackupSize(0),'0 B')
  assert.equal(formatBackupSize(1536),'1.5 KB')
  assert.equal(formatBackupSize(1048576),'1 MB')
  assert.equal(formatBackupSize(-1),'大小未知')
  assert.equal(formatBackupSize('abc'),'大小未知')
  assert.equal(formatBackupTime(''),'时间未知')
  assert.equal(formatBackupTime('不是时间'),'不是时间')
  assert.match(formatBackupTime('2026-12-18T10:20:30Z'),/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/)
})
