import './tools.css'

import { BackupSaves, GiveItems, ListBackups, ListItems, RestoreBackup, SetAutoBackup } from './wailsjs/go/main/App'
import {
  ITEM_KINDS, ITEMS_PER_PAGE, KIND_LABELS, addToQueue, applyGiveResult,
  buildItemRequest, filterItems, formatBackupSize, formatBackupTime, itemKey,
  kindLabel, paginateItems, removeFromQueue, requestKey
} from './tools-model'

const $ = id => document.getElementById(id)

function node(tag, text = '') {
  const el = document.createElement(tag)
  el.textContent = text
  return el
}

export function initToolsDialog() {
  const dialog = $('tools-dialog')
  const confirmItemsDialog = $('confirm-items')
  const confirmRestoreDialog = $('confirm-restore')
  const tabs = { items: $('tab-items'), saves: $('tab-saves') }
  const panels = { items: $('panel-items'), saves: $('panel-saves') }

  let activeTab = 'items'
  let categoryButtons = []
  let catalogView = null
  let selectedKey = null
  let composerActionMessage = ''

  let items = []
  let itemsLoading = false
  let itemsAttempted = false
  let itemsError = ''
  let itemQuery = ''
  let itemKind = ''
  let itemPage = 0
  let queue = []
  let itemBusy = false

  let backups = []
  let backupDirectory = ''
  let backupsLoaded = false
  let backupsAttempted = false
  let backupsLoading = false
  let backupsError = ''
  let autoBackup = false
  let autoKnown = false
  let backupBusy = false
  let autoBusy = false
  let restoreBusy = false

  const modalBusy = () => itemBusy || backupBusy || autoBusy || restoreBusy
  const selectedItem = () => items.find(item => itemKey(item) === selectedKey) || null

  for (let level = 0; level <= 25; level++) {
    const option = document.createElement('option')
    option.value = String(level)
    option.textContent = `+${level}`
    $('item-level').append(option)
  }

  function writeResult(id, text, error = false) {
    const el = $(id)
    el.textContent = text
    el.hidden = !text
    el.classList.toggle('issue', error)
    el.setAttribute('role', error ? 'alert' : 'status')
  }

  function setItemResult(kind, text) {
    const el = $('item-result')
    el.textContent = text
    el.hidden = !text
    el.className = `tool-result-area ${kind}`
    el.setAttribute('role', kind === 'error' ? 'alert' : 'status')
  }

  function clearItemResult() {
    const el = $('item-result')
    el.textContent = ''
    el.hidden = true
    el.className = 'tool-result-area'
  }

  function currentComposer() {
    const item = selectedItem()
    if (!item) return { request: null, error: '请先选择物品。' }
    return buildItemRequest(item, {
      quantity: $('item-quantity').value,
      level: $('item-level').value
    })
  }

  function syncComposer() {
    const item = selectedItem()
    const locked = itemBusy || itemsLoading
    const checked = item ? currentComposer() : { request: null, error: '' }
    const message = item ? (checked.error || composerActionMessage) : ''
    const errorEl = $('composer-error')
    errorEl.textContent = message
    errorEl.hidden = !message
    $('add-item').disabled = locked || !item || !!checked.error
    $('give-selected').disabled = locked || !item || !!checked.error
    $('item-quantity').disabled = locked || item?.Kind !== 'goods'
    $('item-level').disabled = locked || item?.Kind !== 'weapon'
  }

  function syncCatalogControls() {
    const locked = itemBusy || itemsLoading
    $('item-search').disabled = locked
    for (const { button } of categoryButtons) button.disabled = locked
    const view = catalogView
    $('item-prev').disabled = locked || !view || view.page <= 0
    $('item-next').disabled = locked || !view || view.page + 1 >= view.pages || !view.total
    for (const button of $('item-list').querySelectorAll('.empty-action')) button.disabled = locked
  }

  function syncQueueControls() {
    const locked = itemBusy || itemsLoading
    $('clear-queue').disabled = locked || !queue.length
    $('give-queue').disabled = locked || !queue.length
    for (const button of $('queue-list').querySelectorAll('button')) button.disabled = locked
  }

  function syncSavesControls() {
    const writeLocked = backupBusy || autoBusy || restoreBusy
    const listLocked = writeLocked || backupsLoading
    $('backup-note').disabled = writeLocked
    $('backup-saves').disabled = listLocked
    $('auto-backup').disabled = listLocked || !autoKnown
    $('refresh-backups').disabled = listLocked
    for (const button of $('backup-list').querySelectorAll('.restore-backup')) button.disabled = listLocked
  }

  function syncControls() {
    const busy = modalBusy()
    $('close-tools').disabled = busy
    $('dismiss-tools').disabled = busy
    tabs.items.disabled = busy
    tabs.saves.disabled = busy
    dialog.setAttribute('aria-busy', String(busy || itemsLoading || backupsLoading))
    syncCatalogControls()
    syncQueueControls()
    syncComposer()
    syncSavesControls()
  }

  function activateTab(name, focus = false) {
    if (modalBusy()) return
    activeTab = name
    for (const key of ['items', 'saves']) {
      const selected = key === name
      tabs[key].setAttribute('aria-selected', String(selected))
      tabs[key].tabIndex = selected ? 0 : -1
      panels[key].hidden = !selected
    }
    if (name === 'items') {
      if (!itemsAttempted && !itemsLoading) void loadItems()
    } else if (!backupsAttempted && !backupsLoading) {
      void loadBackups()
    }
    if (focus) tabs[name].focus()
  }

  for (const key of ['items', 'saves']) {
    tabs[key].onclick = () => activateTab(key)
    tabs[key].onkeydown = event => {
      if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
      if (modalBusy()) return
      event.preventDefault()
      const next = event.key === 'Home' ? 'items'
        : event.key === 'End' ? 'saves'
          : key === 'items' ? 'saves' : 'items'
      activateTab(next, true)
    }
  }

  function renderCategories() {
    const counts = new Map()
    for (const item of items) counts.set(item.Kind, (counts.get(item.Kind) || 0) + 1)
    const definitions = [{ kind: '', label: '全部' }, ...ITEM_KINDS]
    const host = $('item-categories')
    categoryButtons = definitions.map(definition => {
      const button = node('button')
      button.type = 'button'
      button.className = 'category-filter'
      button.setAttribute('aria-pressed', String(definition.kind === itemKind))
      button.title = `筛选${definition.label}`
      button.append(
        node('span', definition.label),
        node('small', String(definition.kind ? counts.get(definition.kind) || 0 : items.length))
      )
      button.onclick = () => {
        if (itemBusy || itemsLoading) return
        itemKind = definition.kind
        itemPage = 0
        selectedKey = null
        composerActionMessage = ''
        updateCategoryPressed()
        renderCatalog()
      }
      return { kind: definition.kind, button }
    })
    host.replaceChildren(...categoryButtons.map(entry => entry.button))
  }

  function updateCategoryPressed() {
    for (const { kind, button } of categoryButtons) {
      button.setAttribute('aria-pressed', String(kind === itemKind))
    }
  }

  function emptyPanel(title, description, action) {
    const box = node('div')
    box.className = 'empty'
    box.append(node('strong', title), node('p', description))
    if (action) box.append(action)
    return box
  }

  function clearItemFilters() {
    itemKind = ''
    itemQuery = ''
    $('item-search').value = ''
    itemPage = 0
    selectedKey = null
    composerActionMessage = ''
    updateCategoryPressed()
    renderCatalog()
  }

  function renderCatalog() {
    const listEl = $('item-list')
    const summary = $('item-summary')
    const pageEl = $('item-page')

    if (itemsLoading) {
      catalogView = null
      listEl.replaceChildren(emptyPanel('正在读取物品表…', '请稍候；读取失败后可手动重新读取。'))
      summary.textContent = '读取中…'
      pageEl.textContent = ''
      syncCatalogControls()
      return
    }
    if (itemsError) {
      catalogView = null
      selectedKey = null
      const retry = node('button', '重新读取物品表')
      retry.type = 'button'
      retry.className = 'empty-action'
      retry.onclick = () => { if (!itemsLoading) void loadItems() }
      listEl.replaceChildren(emptyPanel('无法读取物品表', itemsError, retry))
      summary.textContent = '读取失败'
      pageEl.textContent = ''
      renderComposer(true)
      syncCatalogControls()
      return
    }
    if (!itemsAttempted) {
      catalogView = null
      listEl.replaceChildren(emptyPanel('尚未读取物品表', '打开物品获取页签后会读取物品表。'))
      summary.textContent = ''
      pageEl.textContent = ''
      syncCatalogControls()
      return
    }
    if (!items.length) {
      catalogView = null
      selectedKey = null
      listEl.replaceChildren(emptyPanel('物品表为空', '请确认管理器内置物品表可用。'))
      summary.textContent = '共 0 项'
      pageEl.textContent = ''
      renderComposer(true)
      syncCatalogControls()
      return
    }

    const filtered = filterItems(items, { query: itemQuery, kind: itemKind })
    const view = paginateItems(filtered, itemPage, ITEMS_PER_PAGE)
    catalogView = view
    itemPage = view.page
    if (!view.slice.some(item => itemKey(item) === selectedKey)) {
      const next = view.slice.length ? itemKey(view.slice[0]) : null
      if (next !== selectedKey) {
        selectedKey = next
        composerActionMessage = ''
        renderComposer(true)
      }
    }
    if (!view.total) {
      const clear = node('button', '清除筛选')
      clear.type = 'button'
      clear.className = 'empty-action'
      clear.onclick = clearItemFilters
      listEl.replaceChildren(emptyPanel('没有匹配的物品', '换个中文名称或数字 ID，或切换类别。', clear))
      summary.textContent = '共 0 项'
      pageEl.textContent = ''
      syncCatalogControls()
      return
    }

    const rows = view.slice.map(item => {
      const key = itemKey(item)
      const row = node('button')
      row.type = 'button'
      row.className = 'item-row'
      row.dataset.key = key
      row.title = `${item.Name} · ${kindLabel(item.Kind)} · ID ${item.ID}`
      if (key === selectedKey) row.setAttribute('aria-current', 'true')
      const name = node('strong', item.Name)
      const kind = node('span', kindLabel(item.Kind))
      kind.className = 'kind-badge'
      const id = node('code', String(item.ID))
      row.append(name, kind, id)
      row.onclick = () => {
        if (key === selectedKey) return
        selectedKey = key
        composerActionMessage = ''
        for (const button of listEl.querySelectorAll('.item-row')) {
          if (button.dataset.key === key) button.setAttribute('aria-current', 'true')
          else button.removeAttribute('aria-current')
        }
        renderComposer(true)
      }
      return row
    })
    listEl.replaceChildren(...rows)
    summary.textContent = `共 ${view.total} 项`
    pageEl.textContent = `${view.page + 1} / ${view.pages}`
    syncCatalogControls()
  }

  function renderComposer(reset = false) {
    const item = selectedItem()
    const body = $('composer-body')
    const empty = $('composer-empty')
    const badge = $('composer-kind')
    if (!item) {
      body.hidden = true
      empty.hidden = false
      badge.hidden = true
      badge.textContent = ''
      composerActionMessage = ''
      syncComposer()
      return
    }
    empty.hidden = true
    body.hidden = false
    badge.hidden = false
    badge.textContent = kindLabel(item.Kind)
    $('composer-name').textContent = item.Name
    $('composer-id').textContent = `#${item.ID}`
    if (reset) {
      $('item-quantity').value = '1'
      $('item-level').value = '0'
      composerActionMessage = ''
    }
    if (item.Kind !== 'goods') $('item-quantity').value = '1'
    if (item.Kind !== 'weapon') $('item-level').value = '0'
    $('qty-note').textContent = item.Kind === 'goods' ? '1–999，按数量领取' : '固定为 1（仅道具可设数量）'
    $('level-note').textContent = item.Kind === 'weapon' ? '0–25，仅武器可设强化' : '仅武器可设置强化'
    syncComposer()
  }

  async function loadItems() {
    if (itemsLoading) return
    itemsLoading = true
    itemsAttempted = true
    itemsError = ''
    composerActionMessage = ''
    renderCatalog()
    syncControls()
    try {
      const list = await ListItems()
      if (!Array.isArray(list)) throw new Error('物品表格式无效。')
      for (const entry of list) {
        if (!entry || typeof entry !== 'object' || !Object.hasOwn(KIND_LABELS, entry.Kind) ||
          !Number.isInteger(entry.ID) || entry.ID <= 0 || typeof entry.Name !== 'string' || !entry.Name) {
          throw new Error('物品表条目格式无效。')
        }
      }
      items = list
      selectedKey = null
      itemPage = 0
      $('tools-status').textContent = `已读取 ${items.length} 件物品。`
    } catch (error) {
      items = []
      itemsError = String(error)
      $('tools-status').textContent = '读取物品表失败。'
    } finally {
      itemsLoading = false
      renderCategories()
      updateCategoryPressed()
      renderCatalog()
      renderQueue()
      renderComposer(true)
      syncControls()
    }
  }

  $('item-search').oninput = () => {
    if (itemsLoading) return
    itemQuery = $('item-search').value
    itemPage = 0
    selectedKey = null
    composerActionMessage = ''
    renderCatalog()
  }
  $('item-prev').onclick = () => {
    if (itemBusy || itemsLoading || !catalogView || catalogView.page <= 0) return
    itemPage = catalogView.page - 1
    selectedKey = null
    composerActionMessage = ''
    renderCatalog()
  }
  $('item-next').onclick = () => {
    if (itemBusy || itemsLoading || !catalogView || catalogView.page + 1 >= catalogView.pages) return
    itemPage = catalogView.page + 1
    selectedKey = null
    composerActionMessage = ''
    renderCatalog()
  }
  $('item-quantity').oninput = () => {
    composerActionMessage = ''
    syncComposer()
  }
  $('item-level').onchange = () => {
    composerActionMessage = ''
    syncComposer()
  }

  function renderQueue() {
    const listEl = $('queue-list')
    $('queue-count').textContent = String(queue.length)
    if (!queue.length) {
      const empty = node('div', '清单为空。可从左侧添加多件物品后批量领取。')
      empty.className = 'queue-empty'
      listEl.replaceChildren(empty)
    } else {
      listEl.replaceChildren(...queue.map((entry, index) => {
        const row = node('div')
        row.className = 'queue-entry'
        const order = node('span', String(index + 1))
        order.className = 'queue-order'
        const copy = node('div')
        copy.className = 'queue-copy'
        const name = node('strong', entry.Name || `物品 ${entry.ID}`)
        const meta = node('p')
        meta.append(node('code', `#${entry.ID}`), document.createTextNode(` · ${kindLabel(entry.Kind)}`))
        if (entry.Kind === 'goods') meta.append(document.createTextNode(` · 数量 ${entry.Quantity}`))
        if (entry.Kind === 'weapon') meta.append(document.createTextNode(` · 强化 +${entry.Level}`))
        copy.append(name, meta)
        const remove = node('button', '×')
        remove.type = 'button'
        remove.className = 'queue-remove'
        remove.title = `移除 ${entry.Name || entry.ID}`
        remove.setAttribute('aria-label', `从领取清单移除 ${entry.Name || entry.ID}`)
        remove.onclick = () => {
          if (itemBusy || itemsLoading) return
          queue = removeFromQueue(queue, entry.key)
          composerActionMessage = ''
          renderQueue()
          syncControls()
          $('tools-status').textContent = '已从领取清单移除。'
        }
        row.append(order, copy, remove)
        return row
      }))
    }
    $('give-queue').textContent = queue.length ? `批量领取（${queue.length}）` : '批量领取'
    syncQueueControls()
  }

  $('add-item').onclick = () => {
    if (itemBusy || itemsLoading) return
    const item = selectedItem()
    if (!item) return
    const result = addToQueue(queue, item, {
      quantity: $('item-quantity').value,
      level: $('item-level').value
    })
    if (result.error) {
      composerActionMessage = result.error
      syncComposer()
      $('tools-status').textContent = '未加入领取清单。'
      return
    }
    queue = result.queue
    composerActionMessage = ''
    renderQueue()
    syncControls()
    $('tools-status').textContent = result.merged
      ? `已将数量合并到现有条目，清单共 ${queue.length} 项。`
      : `已加入领取清单，共 ${queue.length} 项。`
  }

  $('clear-queue').onclick = () => {
    if (itemBusy || itemsLoading || !queue.length) return
    queue = []
    composerActionMessage = ''
    renderQueue()
    syncControls()
    $('tools-status').textContent = '已清空领取清单。'
  }

  function askConfirm(target) {
    target.returnValue = 'no'
    return new Promise(resolve => {
      target.addEventListener('close', () => resolve(target.returnValue === 'yes'), { once: true })
      target.showModal()
    })
  }

  function confirmGive(entries) {
    const summary = $('confirm-items-summary')
    summary.replaceChildren()
    if (entries.length === 1) {
      const entry = entries[0]
      summary.append(
        node('strong', `单独领取：${entry.Name}`),
        node('p', `类别：${kindLabel(entry.Kind)} · ID ${entry.ID}`),
        node('p', `数量：${entry.Quantity}${entry.Kind === 'weapon' ? ` · 强化 +${entry.Level}` : ''}`)
      )
      $('confirm-items-yes').textContent = '确认领取'
    } else {
      summary.append(node('strong', `批量领取：按顺序发送 ${entries.length} 项`))
      const list = node('ol')
      for (const entry of entries.slice(0, 12)) {
        const li = node('li')
        const extra = entry.Kind === 'goods' ? ` × ${entry.Quantity}`
          : entry.Kind === 'weapon' ? ` +${entry.Level}` : ''
        li.append(node('span', `${entry.Name}${extra}`), node('code', ` #${entry.ID} · ${kindLabel(entry.Kind)}`))
        list.append(li)
      }
      summary.append(list)
      if (entries.length > 12) summary.append(node('p', `…另有 ${entries.length - 12} 项未在此展开。`))
      $('confirm-items-yes').textContent = `确认领取 ${entries.length} 项`
    }
    return askConfirm(confirmItemsDialog)
  }

  async function runGive(entries, fromQueue) {
    if (itemBusy) return
    itemBusy = true
    composerActionMessage = ''
    setItemResult('pending', `正在发送 ${entries.length} 项请求…\n请保持离线单人稳定场景，勿重复点击；未响应时先核对游戏内状态，不会自动重试。`)
    $('tools-status').textContent = `正在发送 ${entries.length} 项请求…`
    syncControls()
    const payload = entries.map(({ Kind, ID, Quantity, Level }) => ({ Kind, ID, Quantity, Level }))
    try {
      const raw = await GiveItems(payload)
      const applied = applyGiveResult(queue, entries, {
        Completed: raw?.Completed,
        Problem: raw?.Problem ?? ''
      }, fromQueue)
      if (fromQueue) {
        queue = applied.remaining
        renderQueue()
      }
      const invoked = applied.completed
      const total = entries.length
      if (applied.state === 'complete') {
        const removedNote = fromQueue ? `已从领取清单移除 ${applied.removed} 项。` : ''
        setItemResult('success',
          `已完成调用 ${invoked} / ${total} 项（不代表已到账）。${removedNote}\n请在游戏内核对背包与木箱；修改过的存档勿用于官方联机。`)
        $('tools-status').textContent = '请求已调用，请在游戏内核对。'
      } else if (invoked === 0) {
        setItemResult('error',
          `未能完成调用（0 / ${total} 项）${applied.problem ? `：${applied.problem}` : '，游戏未返回完成计数。'}\n清单未移除条目；请先核对游戏内状态、离线单人和新版插件连接，不要直接重试。`)
        $('tools-status').textContent = '请求未完成，请先核对游戏内状态。'
      } else {
        const remainNote = fromQueue
          ? `已从领取清单移除已调用的 ${applied.removed} 项；清单保留 ${queue.length} 项，首项可能已发送，请先核对。`
          : `已调用 ${invoked} 项。`
        setItemResult('warning',
          `已调用 ${invoked} / ${total} 项（不代表已到账）。${applied.problem ? `\n问题：${applied.problem}` : '\n未返回失败原因，但完成数少于提交数。'}\n${remainNote}\n请先在游戏内核对背包与木箱；结果不明的条目不要重试。`)
        $('tools-status').textContent = `已调用 ${invoked} / ${total} 项，请先核对结果。`
      }
    } catch (error) {
      setItemResult('error',
        `领取请求失败或结果不明：${String(error)}\n未收到已调用条目数，无法确认是否有条目被调用；领取清单未改动。请先在游戏内核对背包与木箱，不要直接重试。`)
      $('tools-status').textContent = '领取请求未完成，请先核对游戏内状态。'
    } finally {
      itemBusy = false
      renderQueue()
      syncControls()
    }
  }

  $('give-selected').onclick = async () => {
    if (itemBusy || itemsLoading) return
    const item = selectedItem()
    if (!item) return
    const { request, error } = currentComposer()
    if (error) {
      composerActionMessage = error
      syncComposer()
      return
    }
    const entry = { key: requestKey(request), ...request, Name: item.Name }
    if (!await confirmGive([entry])) return
    if (itemBusy) return
    await runGive([entry], false)
  }

  $('give-queue').onclick = async () => {
    if (itemBusy || itemsLoading || !queue.length) return
    const entries = queue.map(entry => ({ ...entry }))
    if (!await confirmGive(entries)) return
    if (itemBusy || !queue.length) return
    await runGive(entries, true)
  }

  function renderAuto() {
    const button = $('auto-backup')
    const state = $('auto-backup-state')
    if (!autoKnown) {
      state.textContent = backupsLoading ? '正在读取自动备份状态…' : '自动备份默认关闭'
      button.setAttribute('aria-checked', 'false')
      button.textContent = '关闭'
      button.title = backupsLoading ? '正在读取自动备份状态' : '自动备份状态尚未读取'
      return
    }
    button.setAttribute('aria-checked', String(autoBackup))
    button.textContent = autoBackup ? '已开启' : '已关闭'
    button.title = autoBackup ? '点击关闭启动前自动备份' : '点击开启启动前自动备份'
    state.textContent = autoBackup ? '启动前自动备份已开启' : '自动备份已关闭（默认）'
  }

  function renderBackups() {
    const listEl = $('backup-list')
    const errorEl = $('backups-error')
    $('backups-title').textContent = backupsLoaded ? `备份记录（${backups.length}）` : '备份记录'
    $('backup-directory').textContent = backupsLoaded
      ? (backupDirectory || '未返回备份目录')
      : backupsLoading ? '正在读取备份目录…' : '尚未读取备份目录'
    listEl.setAttribute('aria-busy', String(backupsLoading))
    if (backupsError) {
      errorEl.textContent = `${backupsLoaded ? '刷新备份列表失败' : '读取备份列表失败'}：${backupsError}`
      errorEl.hidden = false
    } else {
      errorEl.textContent = ''
      errorEl.hidden = true
    }
    if (backupsLoading && !backups.length) {
      listEl.replaceChildren(emptyPanel('正在读取备份列表…', '请稍候；读取失败后可点击「刷新列表」。'))
      return
    }
    if (!backups.length) {
      if (backupsError) {
        listEl.replaceChildren(emptyPanel('无法显示备份记录', '请确认存档目录可访问后，点击上方「刷新列表」。'))
      } else if (!backupsAttempted) {
        listEl.replaceChildren(emptyPanel('尚未读取备份列表', '切换到存档管理后会读取备份列表。'))
      } else {
        listEl.replaceChildren(emptyPanel('还没有备份', '点击上方「备份当前存档」创建第一份备份。'))
      }
      return
    }
    listEl.replaceChildren(...backups.map(entry => {
      const article = node('article')
      article.className = 'backup-entry'
      const info = node('div')
      info.className = 'backup-info'
      const noteText = String(entry?.Note || '').trim()
      const note = node('strong', noteText || '无备注')
      if (!noteText) note.className = 'no-note'
      const name = node('code', String(entry?.Name || ''))
      name.className = 'backup-name'
      const meta = node('div')
      meta.className = 'backup-meta'
      meta.append(
        node('span', `时间 ${formatBackupTime(entry?.Created)}`),
        node('span', `大小 ${formatBackupSize(entry?.Size)}`)
      )
      info.append(note, name, meta)
      const restore = node('button', '恢复')
      restore.type = 'button'
      restore.className = 'restore-backup'
      restore.title = `恢复 ${entry?.Name || ''}（整目录替换当前存档）`
      restore.setAttribute('aria-label', `恢复备份 ${entry?.Name || ''}`)
      restore.onclick = () => { void restoreBackup(entry) }
      article.append(info, restore)
      return article
    }))
  }

  async function loadBackups() {
    if (backupsLoading) return
    backupsLoading = true
    backupsAttempted = true
    backupsError = ''
    renderAuto()
    renderBackups()
    syncControls()
    try {
      const data = await ListBackups()
      if (!data || typeof data !== 'object' || !Array.isArray(data.Entries)) {
        throw new Error('备份列表格式无效。')
      }
      backups = data.Entries.filter(entry => entry && typeof entry === 'object')
      backupDirectory = typeof data.Directory === 'string' ? data.Directory : ''
      autoBackup = Boolean(data.Auto)
      autoKnown = true
      backupsLoaded = true
    } catch (error) {
      backupsError = String(error)
      $('tools-status').textContent = '读取备份列表失败。'
    } finally {
      backupsLoading = false
      renderAuto()
      renderBackups()
      syncControls()
    }
  }

  $('backup-saves').onclick = async () => {
    if (modalBusy() || backupsLoading) return
    backupBusy = true
    writeResult('backup-result', '')
    syncControls()
    $('tools-status').textContent = '正在备份存档…'
    try {
      const note = $('backup-note').value.trim()
      const path = await BackupSaves(note)
      writeResult('backup-result', `备份成功：${String(path)}`)
      $('backup-note').value = ''
      $('tools-status').textContent = '存档已备份，正在刷新列表…'
      await loadBackups()
      $('tools-status').textContent = '存档备份完成。'
    } catch (error) {
      writeResult('backup-result', `备份存档失败：${String(error)}`, true)
      $('tools-status').textContent = '备份未完成。'
    } finally {
      backupBusy = false
      syncControls()
    }
  }

  $('auto-backup').onclick = async () => {
    if (modalBusy() || !autoKnown || backupsLoading) return
    const next = !autoBackup
    autoBusy = true
    writeResult('auto-backup-result', next ? '正在开启自动备份…' : '正在关闭自动备份…')
    $('tools-status').textContent = '正在更新自动备份设置…'
    syncControls()
    try {
      await SetAutoBackup(next)
      autoBackup = next
      renderAuto()
      writeResult('auto-backup-result', next ? '启动前自动备份已开启。' : '自动备份已关闭。')
      $('tools-status').textContent = '自动备份设置已保存。'
    } catch (error) {
      renderAuto()
      writeResult('auto-backup-result', `设置自动备份失败：${String(error)}；请刷新列表核对当前状态。`, true)
      $('tools-status').textContent = '自动备份设置未确认。'
    } finally {
      autoBusy = false
      syncControls()
    }
  }

  $('refresh-backups').onclick = () => {
    if (modalBusy() || backupsLoading) return
    void loadBackups()
  }

  function confirmRestore(entry) {
    const target = $('confirm-restore-target')
    target.replaceChildren()
    const note = String(entry?.Note || '').trim() || '无备注'
    target.append(
      node('strong', `将恢复：${entry?.Name || ''}`),
      node('p', `备注：${note}`),
      node('p', `时间：${formatBackupTime(entry?.Created)} · 大小：${formatBackupSize(entry?.Size)}`)
    )
    return askConfirm(confirmRestoreDialog)
  }

  async function restoreBackup(entry) {
    if (modalBusy() || backupsLoading) return
    if (!await confirmRestore(entry)) return
    if (modalBusy()) return
    restoreBusy = true
    writeResult('restore-result', `正在恢复「${entry.Name}」…\n请保持游戏完全退出；正在创建恢复前的安全备份并替换存档目录，请勿关闭窗口。`)
    $('tools-status').textContent = '正在恢复存档…'
    syncControls()
    try {
      const safety = await RestoreBackup(entry.Name)
      writeResult('restore-result', `已恢复「${entry.Name}」。\n恢复前的安全备份已保留：${String(safety)}`)
      $('tools-status').textContent = '存档已恢复，正在刷新列表…'
      await loadBackups()
      $('tools-status').textContent = '存档恢复完成，请核对游戏内存档。'
    } catch (error) {
      writeResult('restore-result',
        `恢复存档失败：${String(error)}\n恢复可能未完成或结果不明。请检查游戏是否完全退出和存档目录；不要重复恢复。`, true)
      $('tools-status').textContent = '恢复未完成，请先核对存档目录。'
    } finally {
      restoreBusy = false
      syncControls()
    }
  }

  $('tools-button').onclick = () => {
    if (dialog.open || modalBusy()) return
    dialog.showModal()
    activateTab(activeTab, true)
  }

  function closeTools() {
    if (modalBusy()) return
    dialog.close()
  }
  $('close-tools').onclick = closeTools
  $('dismiss-tools').onclick = closeTools
  dialog.oncancel = event => { if (modalBusy()) event.preventDefault() }

  renderCategories()
  renderComposer(true)
  renderQueue()
  renderAuto()
  renderBackups()
  renderCatalog()
  syncControls()
}
