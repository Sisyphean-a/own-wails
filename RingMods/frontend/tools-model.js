export const ITEM_KINDS = Object.freeze([
  { kind: 'weapon', label: '武器' },
  { kind: 'armor', label: '防具' },
  { kind: 'talisman', label: '护符' },
  { kind: 'goods', label: '道具' },
  { kind: 'ash', label: '战灰' }
])
export const KIND_LABELS = Object.freeze(Object.fromEntries(ITEM_KINDS.map(item => [item.kind, item.label])))
export const ITEMS_PER_PAGE = 40

export function kindLabel(kind) {
  return KIND_LABELS[kind] || kind || '未知'
}

export function itemKey(item) {
  return `${item.Kind}:${item.ID}`
}

export function requestKey(request) {
  return `${request.Kind}:${request.ID}:${request.Level}`
}

export function filterItems(items, { query = '', kind = '' } = {}) {
  const q = String(query).trim().toLowerCase()
  return items.filter(item => {
    if (kind && item.Kind !== kind) return false
    if (!q) return true
    return String(item.Name).toLowerCase().includes(q) || String(item.ID).includes(q)
  })
}

export function paginateItems(items, page, pageSize = ITEMS_PER_PAGE) {
  const size = Math.max(1, Math.trunc(Number(pageSize)) || ITEMS_PER_PAGE)
  const total = items.length
  const pages = Math.max(1, Math.ceil(total / size))
  const requested = Number.isFinite(Number(page)) ? Math.trunc(Number(page)) : 0
  const current = Math.min(Math.max(0, requested), pages - 1)
  return {
    page: current,
    total,
    pages,
    slice: items.slice(current * size, (current + 1) * size)
  }
}

function parseInteger(value) {
  if (typeof value === 'number') return Number.isInteger(value) ? value : null
  const text = String(value ?? '').trim()
  if (!text) return null
  const number = Number(text)
  return Number.isInteger(number) ? number : null
}

export function buildItemRequest(item, { quantity = 1, level = 0 } = {}) {
  if (!item || !Object.hasOwn(KIND_LABELS, item.Kind)) {
    return { request: null, error: '未知物品类别。' }
  }
  const id = Number(item.ID)
  if (!Number.isInteger(id) || id <= 0) {
    return { request: null, error: '物品 ID 无效。' }
  }
  let amount = 1
  if (item.Kind === 'goods') {
    const parsed = parseInteger(quantity)
    if (parsed === null || parsed < 1 || parsed > 999) {
      return { request: null, error: '道具数量须为 1–999 的整数。' }
    }
    amount = parsed
  }
  let upgrade = 0
  if (item.Kind === 'weapon') {
    const parsed = parseInteger(level)
    if (parsed === null || parsed < 0 || parsed > 25) {
      return { request: null, error: '武器强化等级须为 0–25 的整数。' }
    }
    upgrade = parsed
  }
  return {
    request: { Kind: item.Kind, ID: id, Quantity: amount, Level: upgrade },
    error: ''
  }
}

export function addToQueue(queue, item, options = {}) {
  const { request, error } = buildItemRequest(item, options)
  if (error) return { queue, entry: null, error, merged: false }
  const key = requestKey(request)
  const index = queue.findIndex(entry => entry.key === key)
  if (index >= 0) {
    if (request.Kind !== 'goods') {
      const suffix = request.Kind === 'weapon' ? `（强化 +${request.Level}）` : ''
      return { queue, entry: null, error: `领取清单中已有该物品${suffix}，已避免重复添加。`, merged: false }
    }
    const mergedQuantity = queue[index].Quantity + request.Quantity
    if (mergedQuantity > 999) {
      return {
        queue,
        entry: null,
        error: `合并后数量为 ${mergedQuantity}，超过 999 上限，请减少数量或分批领取。`,
        merged: false
      }
    }
    const entry = { ...queue[index], Quantity: mergedQuantity }
    return {
      queue: queue.map((existing, i) => (i === index ? entry : existing)),
      entry,
      error: '',
      merged: true
    }
  }
  const entry = { key, ...request, Name: item.Name }
  return { queue: [...queue, entry], entry, error: '', merged: false }
}

export function removeFromQueue(queue, key) {
  return queue.filter(entry => entry.key !== key)
}

// Completed 是已调用条目数而非到账数；仅移除已调用条目，未调用与结果不明项留给玩家核对。
export function applyGiveResult(queue, submitted, result, removeInvoked = true) {
  const total = submitted.length
  const raw = Number(result?.Completed)
  const completed = Number.isFinite(raw) ? Math.min(total, Math.max(0, Math.trunc(raw))) : 0
  const problem = result?.Problem ? String(result.Problem).trim() : ''
  const invokedKeys = new Set(submitted.slice(0, completed).map(entry => entry.key))
  const remaining = removeInvoked ? queue.filter(entry => !invokedKeys.has(entry.key)) : queue.slice()
  const removed = removeInvoked ? queue.length - remaining.length : 0
  let state = 'complete'
  if (problem) state = completed > 0 ? 'partial' : 'failed'
  else if (completed < total) state = 'partial'
  return { remaining, completed, total, removed, problem, state }
}

export function formatBackupSize(bytes) {
  const value = Number(bytes)
  if (!Number.isFinite(value) || value < 0) return '大小未知'
  if (value < 1024) return `${Math.trunc(value)} B`
  const units = ['KB', 'MB', 'GB', 'TB']
  let size = value / 1024
  let unit = 0
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024
    unit++
  }
  const rounded = Number(size.toFixed(size >= 100 ? 0 : 1))
  return `${rounded} ${units[unit]}`
}

export function formatBackupTime(value) {
  const text = value == null ? '' : String(value).trim()
  if (!text) return '时间未知'
  const date = new Date(text)
  if (Number.isNaN(date.getTime())) return text
  const pad = number => String(number).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`
}
