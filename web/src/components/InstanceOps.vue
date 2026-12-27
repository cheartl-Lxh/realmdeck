<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { api } from '../api'
import type { FeatureSpec } from './LaunchWizard.vue'

const props = defineProps<{
  instanceId: string
  tab: 'commands' | 'mods' | 'items' | 'players' | 'console'
  features?: FeatureSpec
  initialGivePlayer?: string
}>()

const emit = defineEmits<{
  notify: [msg: string]
  error: [msg: string]
  refresh: []
  giveToPlayer: [playerId: string]
}>()

interface CommandView {
  id: string
  name: string
  template: string
  description: string
  params: string[]
}

interface ModStatus {
  folder: string
  name: string
  version: string
  enabled: boolean
  has_mod_info: boolean
  has_dll: boolean
  has_tmod?: boolean
  has_jar?: boolean
  workshop_id?: string
  source_file?: string
  sha256?: string
  warnings?: string[]
}

interface WorkshopItem {
  published_file_id: string
  title: string
  description?: string
  tags?: string[]
  file_size: number
  consumer_app_id: number
  preview_url?: string
  time_updated?: number
  subscriptions?: number
  app_match: boolean
  already_installed?: boolean
}

interface WorkshopResolveResult {
  kind: 'item' | 'collection'
  root_id: string
  title: string
  description?: string
  app_id: string
  items: WorkshopItem[]
  warnings?: string[]
  total_size: number
}

interface WorkshopItemLiveStatus {
  status: 'pending' | 'downloading' | 'installed' | 'failed'
  error?: string
}

interface WorkshopStatusResponse {
  installing: boolean
  message: string
  speed_bps?: number
  downloaded_bytes?: number
  total_bytes?: number
  elapsed_sec?: number
  item_states?: Record<string, WorkshopItemLiveStatus>
  job?: {
    id: number
    status: string
    progress: number
    error_msg?: string
  } | null
}

interface EventEntry {
  id: number
  created_at: string
  event_type: string
  message: string
}

interface ItemEntry {
  item_id: string
  display_name: string
  icon_path: string
  mod_source: string
}

interface OnlinePlayer {
  id: string
  name: string
  pos?: string
  health?: number
  deaths?: number
  zombies?: number
  level?: number
  platform_id?: string
  ping?: number
  group?: string
  logged_in?: boolean
}

interface InventoryItemView {
  item_id: string
  name?: string
  count: number
  quality?: number
  quality_color?: string
  slot?: number
}

interface InventoryPayload {
  player_id?: string
  belt?: InventoryItemView[]
  bag?: InventoryItemView[]
  equipment?: InventoryItemView[]
}

interface PlayersResponse {
  capabilities: {
    actions: Record<string, boolean>
    inventory: { view: string; offline: boolean }
  }
  serverkit: {
    serverkit_installed: boolean
    harmony_installed: boolean
    serverkit_url?: string
    inventory_available: boolean
    setup_supported?: boolean
    note: string
  }
  online: OnlinePlayer[]
  online_error: string
  offline_write_policy: string
}

const cmds = ref<CommandView[]>([])
const selectedCmdId = ref('')
const cmdParams = ref<Record<string, string>>({})
const cmdOutput = ref('')
const cmdDialog = ref<HTMLDialogElement | null>(null)

const mods = ref<ModStatus[]>([])
const modWarnings = ref<string[]>([])
const modEvents = ref<EventEntry[]>([])
const modFile = ref<File | null>(null)
const skipDisallowed = ref(false)
const pendingDelMod = ref('')
const delModDialog = ref<HTMLDialogElement | null>(null)
const manifestJson = ref('')

const wsQuery = ref('')
const wsDismissedJobId = ref<number | null>(null)
const wsRankKind = ref<'mods' | 'collections'>('mods')
const wsRankSort = ref<'trend' | 'popular' | 'updated'>('trend')
const wsRankLoading = ref(false)
const wsRankSource = ref('')
const wsRankItems = ref<WorkshopItem[]>([])
const wsRankError = ref('')

const steamCfg = ref<{ username?: string; has_password: boolean; has_api_key: boolean; mode: string } | null>(null)
const steamUserInput = ref('')
const steamPassInput = ref('')
const steamKeyInput = ref('')
const savingSteamCfg = ref(false)
const steamCfgMsg = ref('')

async function loadSteamCfg() {
  if (!props.features?.mods_workshop) return
  try {
    const res = await api<{ username?: string; has_password: boolean; has_api_key: boolean; mode: string }>('/api/settings/steam')
    steamCfg.value = res
    steamUserInput.value = res.username || ''
  } catch {
    // ignore
  }
}

async function saveSteamCfg(clearPass = false, clearKey = false) {
  savingSteamCfg.value = true
  steamCfgMsg.value = ''
  try {
    const res = await api<{ username?: string; has_password: boolean; has_api_key: boolean; mode: string }>('/api/settings/steam', {
      method: 'PUT',
      body: JSON.stringify({
        username: steamUserInput.value.trim(),
        password: steamPassInput.value,
        web_api_key: steamKeyInput.value.trim(),
        clear_password: clearPass,
        clear_api_key: clearKey,
      }),
    })
    steamCfg.value = res
    steamPassInput.value = ''
    steamKeyInput.value = ''
    steamCfgMsg.value = res.mode === 'account' ? `已保存账号 ${res.username}` : '已切换为匿名模式'
  } catch (e) {
    emit('error', (e as Error).message)
  } finally {
    savingSteamCfg.value = false
  }
}

async function loadWorkshopRankings() {
  if (!props.instanceId || !props.features?.mods_workshop) return
  wsRankLoading.value = true
  wsRankError.value = ''
  try {
    const res = await api<{ source: string; items: WorkshopItem[] }>(
      `/api/instances/${props.instanceId}/mods/workshop/rankings?kind=${wsRankKind.value}&sort=${wsRankSort.value}&page=1`,
    )
    wsRankSource.value = res.source
    wsRankItems.value = res.items || []
  } catch (e) {
    wsRankError.value = (e as Error).message
  } finally {
    wsRankLoading.value = false
  }
}

function pickRankingItem(id: string) {
  wsQuery.value = id
  void resolveWorkshop()
}

async function directDownloadRankingItem(it: WorkshopItem) {
  if (!props.instanceId || !it.published_file_id) return
  if (!it.app_match) {
    emit('error', `模组 ${it.title} 不属于当前游戏`)
    return
  }
  try {
    await api(`/api/instances/${props.instanceId}/mods/workshop/install`, {
      method: 'POST',
      body: JSON.stringify({
        title: it.title,
        items: [it],
      }),
    })
    emit('notify', `已开始下载 ${it.title}（${it.published_file_id}）…`)
    await refreshWorkshopStatus()
    stopWsPoll()
    wsPollTimer = window.setInterval(() => void refreshWorkshopStatus(), 1000)
  } catch (e) {
    emit('error', (e as Error).message)
  }
}

interface LogTailResponse {
  path: string
  lines: string[]
  size_bytes: number
  updated_at: string
  running: boolean
  crash_hints?: string[]
}

const logData = ref<LogTailResponse | null>(null)
const logEl = ref<HTMLElement | null>(null)
const logAutoRefresh = ref(true)
const logAutoScroll = ref(true)
const logAwayFromBottom = ref(false)
const logViewClearedCount = ref(0)
const logCmd = ref('')
const logCmdOut = ref('')
let logPollTimer: number | null = null

const displayedLogLines = computed(() => {
  const all = logData.value?.lines || []
  return logViewClearedCount.value > 0 && logViewClearedCount.value <= all.length
    ? all.slice(logViewClearedCount.value)
    : all
})

function logLineClass(line: string): string {
  const low = line.toLowerCase()
  if (low.includes('error') || low.includes('fatal') || low.includes('exception') || low.includes('failed')) return 'log-err'
  if (low.includes('warn')) return 'log-warn'
  if (low.includes('done (') || low.includes('listening on port') || low.includes('world saved') || low.includes('saved the game')) return 'log-ok'
  if (low.includes('info')) return 'log-info'
  return ''
}

function onLogScroll() {
  const el = logEl.value
  if (!el) return
  const dist = el.scrollHeight - el.scrollTop - el.clientHeight
  logAwayFromBottom.value = dist > 48
  if (logAwayFromBottom.value && logAutoScroll.value) {
    logAutoScroll.value = false
  } else if (!logAwayFromBottom.value && !logAutoScroll.value) {
    logAutoScroll.value = true
  }
}

function scrollLogToBottom(force = false) {
  const el = logEl.value
  if (!el) return
  if (force || logAutoScroll.value) {
    el.scrollTop = el.scrollHeight
    logAwayFromBottom.value = false
    if (force) logAutoScroll.value = true
  }
}

async function copyLogs() {
  const txt = displayedLogLines.value.join('\n')
  if (!txt) return
  try {
    await navigator.clipboard.writeText(txt)
    emit('notify', '已复制当前控制台日志。')
  } catch {
    emit('error', '复制失败，请手动选中复制。')
  }
}

function clearLogView() {
  logViewClearedCount.value = logData.value?.lines?.length || 0
}

function stopLogPoll() {
  if (logPollTimer !== null) {
    window.clearInterval(logPollTimer)
    logPollTimer = null
  }
}

async function refreshLogs() {
  if (!props.instanceId) return
  try {
    logData.value = await api<LogTailResponse>(`/api/instances/${props.instanceId}/logs?tail=300`)
    if (logViewClearedCount.value > (logData.value?.lines?.length || 0)) {
      logViewClearedCount.value = 0
    }
    await nextTick()
    scrollLogToBottom(false)
  } catch {
    // keep previous output
  }
}

interface ModpackConvertReport {
  mode: string
  format: string
  loader_detected?: string
  mc_version_detected?: string
  total_mods: number
  kept_mods: number
  removed_client_only: { file: string; mod_id?: string; name?: string; reason: string }[]
  unknown_count: number
  overrides_copied: number
  remote_downloaded?: number
  remote_failed?: number
  warnings?: string[]
}

const mcPackMode = ref<'client' | 'server'>('client')
const mcPackFile = ref<File | null>(null)
const mcPackBusy = ref(false)
const mcPackReport = ref<ModpackConvertReport | null>(null)

function onMcPackFile(ev: Event) {
  const input = ev.target as HTMLInputElement
  mcPackFile.value = input.files?.[0] || null
}

async function uploadMcModpack() {
  if (!props.instanceId || !mcPackFile.value) return
  mcPackBusy.value = true
  mcPackReport.value = null
  try {
    const fd = new FormData()
    fd.append('mode', mcPackMode.value)
    fd.append('file', mcPackFile.value)
    const data = await api<ModpackConvertReport>(`/api/instances/${props.instanceId}/minecraft/modpack`, {
      method: 'POST',
      body: fd,
    })
    mcPackReport.value = data
    const remoteNote = (data.remote_downloaded || data.remote_failed)
      ? `，远程下载 ${data.remote_downloaded || 0} 个${data.remote_failed ? `（失败 ${data.remote_failed}）` : ''}`
      : ''
    emit('notify', `整合包处理完成：保留 ${data.kept_mods} 个服务端模组，隔离 ${data.removed_client_only.length} 个客户端模组${remoteNote}。`)
    emit('refresh')
  } catch (e) {
    emit('error', `整合包导入失败：${(e as Error).message}`)
  } finally {
    mcPackBusy.value = false
  }
}

async function sendQuickConsoleCmd() {
  const cmd = logCmd.value.trim()
  if (!props.instanceId || !cmd) return
  try {
    const r = await api<{ command: string; output: string }>(`/api/instances/${props.instanceId}/commands/exec`, {
      method: 'POST',
      body: JSON.stringify({ raw: cmd, confirm: true }),
    })
    logCmdOut.value = r.output || `已发送：${r.command}`
    logCmd.value = ''
    setTimeout(() => void refreshLogs(), 300)
  } catch (e) {
    emit('error', `发送指令失败：${(e as Error).message}`)
  }
}

watch([() => props.tab, logAutoRefresh, () => props.instanceId], ([t, auto]) => {
  stopLogPoll()
  if (t === 'console' && auto) {
    logPollTimer = window.setInterval(() => void refreshLogs(), 2000)
  }
})
const wsResolving = ref(false)
const wsResolved = ref<WorkshopResolveResult | null>(null)
const wsSelectedIds = ref<string[]>([])
const wsStatus = ref<WorkshopStatusResponse | null>(null)
let wsPollTimer: number | null = null

const itemQuery = ref('')
const itemSource = ref('')
const itemSources = ref<string[]>([])
const itemTotal = ref(0)
const items = ref<ItemEntry[]>([])
const onlineForItems = ref<OnlinePlayer[]>([])
const itemPlayer = ref('')
const customItemPlayer = ref(false)
const itemCount = ref('1')
const itemQuality = ref('')
const pendingGiveItem = ref<ItemEntry | null>(null)
const giveDialog = ref<HTMLDialogElement | null>(null)

const playersData = ref<PlayersResponse | null>(null)
const playerReason = ref('')
const pendingAction = ref<{ action: string; player: string } | null>(null)
const actionDialog = ref<HTMLDialogElement | null>(null)
const inventoryData = ref<InventoryPayload | null>(null)
const inventoryRaw = ref('')
const skUrl = ref('')
const skVersion = ref('')
const skUser = ref('')
const skPass = ref('')
const skBusy = ref(false)

const selectedCmd = computed(() => cmds.value.find((c) => c.id === selectedCmdId.value) || null)

async function loadTab() {
  if (!props.instanceId) return
  try {
    if (props.tab === 'commands') {
      cmds.value = await api<CommandView[]>(`/api/instances/${props.instanceId}/commands`)
      if (!selectedCmdId.value && cmds.value.length > 0) {
        selectedCmdId.value = cmds.value[0].id
      }
    } else if (props.tab === 'mods') {
      const r = await api<{ mods: ModStatus[]; warnings: string[]; events: EventEntry[] }>(
        `/api/instances/${props.instanceId}/mods`,
      )
      mods.value = r.mods || []
      modWarnings.value = r.warnings || []
      modEvents.value = r.events || []
      if (props.features?.mods_workshop) {
        await Promise.all([refreshWorkshopStatus(), loadSteamCfg()])
      }
    } else if (props.tab === 'items') {
      await Promise.all([searchItems(), loadOnlinePlayersForItems()])
    } else if (props.tab === 'players') {
      playersData.value = await api<PlayersResponse>(`/api/instances/${props.instanceId}/players`)
      skUrl.value = playersData.value.serverkit?.serverkit_url || skUrl.value || 'http://127.0.0.1:8888'
    } else if (props.tab === 'console') {
      await refreshLogs()
      if (logAutoRefresh.value && logPollTimer === null) {
        logPollTimer = window.setInterval(() => void refreshLogs(), 2000)
      }
    }
  } catch (e) {
    emit('error', (e as Error).message)
  }
}

watch(() => props.initialGivePlayer, (val) => {
  if (!val) return
  itemPlayer.value = val
  customItemPlayer.value = !onlineForItems.value.some((p) => p.id === val)
}, { immediate: true })

watch(() => props.instanceId, () => {
  stopWsPoll()
  selectedCmdId.value = ''
  itemQuery.value = ''
  itemSource.value = ''
  itemSources.value = []
  itemQuality.value = ''
  itemPlayer.value = props.initialGivePlayer || ''
  customItemPlayer.value = false
  skUrl.value = ''
  skVersion.value = ''
  skUser.value = ''
  skPass.value = ''
  inventoryData.value = null
  inventoryRaw.value = ''
  wsQuery.value = ''
  wsResolved.value = null
  wsSelectedIds.value = []
  wsStatus.value = null
})

onBeforeUnmount(() => {
  stopWsPoll()
  stopLogPoll()
})

watch(() => [props.instanceId, props.tab], () => {
  cmdOutput.value = ''
  manifestJson.value = ''
  inventoryData.value = null
  inventoryRaw.value = ''
  void loadTab()
}, { immediate: true })

function openCmdConfirm() {
  if (!selectedCmd.value) return
  cmdDialog.value?.showModal()
}

async function onCmdDialogClose() {
  const dlg = cmdDialog.value
  const choice = dlg?.returnValue ?? ''
  if (dlg) dlg.returnValue = ''
  if (choice !== 'confirm' || !selectedCmd.value) return
  try {
    const r = await api<{ command: string; output: string }>(`/api/instances/${props.instanceId}/commands/exec`, {
      method: 'POST',
      body: JSON.stringify({
        command_id: selectedCmd.value.id,
        params: cmdParams.value,
        confirm: true,
      }),
    })
    cmdOutput.value = `$ ${r.command}\n${r.output || '(empty response)'}`
    emit('notify', `已执行指令 ${r.command} 并写入审计日志。`)
    emit('refresh')
  } catch (e) {
    emit('error', (e as Error).message)
  }
}

function onFileChange(ev: Event) {
  const input = ev.target as HTMLInputElement
  modFile.value = input.files?.[0] || null
}

async function onUploadMod() {
  if (!modFile.value) {
    emit('error', '请先选择 .zip 模组包')
    return
  }
  const fd = new FormData()
  fd.append('file', modFile.value)
  try {
    const q = skipDisallowed.value ? '?skip_disallowed=true' : ''
    const r = await api<ModStatus>(`/api/instances/${props.instanceId}/mods/upload${q}`, {
      method: 'POST',
      body: fd,
    })
    modFile.value = null
    emit('notify', `已通过安全校验并安装模组 ${r.folder}。`)
    await loadTab()
    emit('refresh')
  } catch (e) {
    emit('error', `模组上传被拦截：${(e as Error).message}`)
    emit('refresh')
  }
}

async function onToggleMod(m: ModStatus) {
  try {
    await api(`/api/instances/${props.instanceId}/mods/${encodeURIComponent(m.folder)}/toggle`, {
      method: 'POST',
      body: JSON.stringify({ enabled: !m.enabled }),
    })
    emit('notify', `已将模组 ${m.folder} ${m.enabled ? '移至 mods_disabled/' : '恢复至 mods/'}。`)
    await loadTab()
    emit('refresh')
  } catch (e) {
    emit('error', (e as Error).message)
  }
}

function askDeleteMod(folder: string) {
  pendingDelMod.value = folder
  delModDialog.value?.showModal()
}

async function onDelModClose() {
  const dlg = delModDialog.value
  const choice = dlg?.returnValue ?? ''
  if (dlg) dlg.returnValue = ''
  if (choice !== 'confirm' || !pendingDelMod.value) return
  try {
    await api(`/api/instances/${props.instanceId}/mods/${encodeURIComponent(pendingDelMod.value)}?confirm=true`, {
      method: 'DELETE',
    })
    emit('notify', `已删除模组 ${pendingDelMod.value}。`)
    await loadTab()
    emit('refresh')
  } catch (e) {
    emit('error', (e as Error).message)
  }
}

async function onExportManifest() {
  try {
    const m = await api<Record<string, unknown>>(`/api/instances/${props.instanceId}/mods/manifest`)
    manifestJson.value = JSON.stringify(m, null, 2)
    emit('notify', '已生成客户端模组清单（含哈希与白名单提示）。')
  } catch (e) {
    emit('error', (e as Error).message)
  }
}

function fmtSize(n?: number): string {
  if (!n) return '-'
  if (n >= 1024 ** 3) return `${(n / 1024 ** 3).toFixed(2)} GB`
  if (n >= 1024 ** 2) return `${(n / 1024 ** 2).toFixed(1)} MB`
  if (n >= 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${n} B`
}

function stopWsPoll() {
  if (wsPollTimer !== null) {
    window.clearInterval(wsPollTimer)
    wsPollTimer = null
  }
}

async function refreshWorkshopStatus() {
  if (!props.instanceId || !props.features?.mods_workshop) return
  try {
    const st = await api<WorkshopStatusResponse>(`/api/instances/${props.instanceId}/mods/workshop/status`)
    wsStatus.value = st
    if (st.installing && wsPollTimer === null) {
      wsPollTimer = window.setInterval(() => void refreshWorkshopStatus(), 1000)
    } else if (!st.installing && wsPollTimer !== null) {
      stopWsPoll()
      if (st.job?.status === 'succeeded') {
        emit('notify', st.message || '创意工坊模组下载并启用完成。')
        await loadTab()
        emit('refresh')
      } else if (st.job?.status === 'failed' && st.job.error_msg) {
        emit('error', `创意工坊下载失败：${st.job.error_msg}`)
      }
    }
  } catch {
    stopWsPoll()
  }
}

async function resolveWorkshop() {
  if (!props.instanceId || !wsQuery.value.trim()) return
  wsResolving.value = true
  try {
    const res = await api<WorkshopResolveResult>(`/api/instances/${props.instanceId}/mods/workshop/resolve`, {
      method: 'POST',
      body: JSON.stringify({ query: wsQuery.value.trim() }),
    })
    wsResolved.value = res
    wsSelectedIds.value = res.items.filter((i) => i.app_match).map((i) => i.published_file_id)
  } catch (e) {
    emit('error', (e as Error).message)
  } finally {
    wsResolving.value = false
  }
}

function toggleAllWorkshop(selectAll: boolean) {
  if (!wsResolved.value) return
  wsSelectedIds.value = selectAll
    ? wsResolved.value.items.filter((i) => i.app_match).map((i) => i.published_file_id)
    : []
}

async function installSelectedWorkshop() {
  if (!props.instanceId || !wsResolved.value) return
  const chosen = wsResolved.value.items.filter((i) => wsSelectedIds.value.includes(i.published_file_id))
  if (chosen.length === 0) {
    emit('error', '请至少勾选一个要下载的模组')
    return
  }
  try {
    await api(`/api/instances/${props.instanceId}/mods/workshop/install`, {
      method: 'POST',
      body: JSON.stringify({
        title: wsResolved.value.title,
        items: chosen,
      }),
    })
    emit('notify', `已启动 SteamCMD 下载任务，共 ${chosen.length} 个模组…`)
    await refreshWorkshopStatus()
    stopWsPoll()
    wsPollTimer = window.setInterval(() => void refreshWorkshopStatus(), 1000)
  } catch (e) {
    emit('error', (e as Error).message)
  }
}

async function refreshItems() {
  try {
    const r = await api<{ count: number }>(`/api/instances/${props.instanceId}/items/refresh`, { method: 'POST' })
    emit('notify', `已重建物品目录（应用 XPath 补丁与散图索引），共 ${r.count} 项。`)
    await searchItems()
    emit('refresh')
  } catch (e) {
    emit('error', (e as Error).message)
  }
}

async function loadOnlinePlayersForItems() {
  if (!props.instanceId || props.features?.players === false) {
    onlineForItems.value = []
    return
  }
  try {
    const res = await api<PlayersResponse>(`/api/instances/${props.instanceId}/players`)
    onlineForItems.value = res.online || []
    if (itemPlayer.value) {
      customItemPlayer.value = !onlineForItems.value.some((p) => p.id === itemPlayer.value)
    } else if (onlineForItems.value.length === 1) {
      itemPlayer.value = onlineForItems.value[0].id
      customItemPlayer.value = false
    }
  } catch {
    onlineForItems.value = []
  }
}

function onItemPlayerSelect(ev: Event) {
  const v = (ev.target as HTMLSelectElement).value
  if (v === '__custom__') {
    customItemPlayer.value = true
    if (onlineForItems.value.some((p) => p.id === itemPlayer.value)) {
      itemPlayer.value = ''
    }
  } else {
    customItemPlayer.value = false
    itemPlayer.value = v
  }
}

async function searchItems() {
  const q = encodeURIComponent(itemQuery.value.trim())
  const src = encodeURIComponent(itemSource.value.trim())
  const res = await api<{ items: ItemEntry[]; total: number; sources: string[] }>(
    `/api/instances/${props.instanceId}/items?q=${q}&source=${src}&limit=50&meta=1`,
  )
  items.value = res.items || []
  itemTotal.value = res.total ?? items.value.length
  itemSources.value = res.sources || []
}

function iconUrl(iconPath: string): string | null {
  if (!iconPath.startsWith('loose:')) return null
  const name = iconPath.slice('loose:'.length)
  return `/api/instances/${encodeURIComponent(props.instanceId)}/items/icon/${encodeURIComponent(name)}`
}

function askGiveItem(it: ItemEntry) {
  pendingGiveItem.value = it
  giveDialog.value?.showModal()
}

async function onGiveClose() {
  const dlg = giveDialog.value
  const choice = dlg?.returnValue ?? ''
  if (dlg) dlg.returnValue = ''
  if (choice !== 'confirm' || !pendingGiveItem.value) return
  try {
    const r = await api<{ command: string }>(`/api/instances/${props.instanceId}/players/action`, {
      method: 'POST',
      body: JSON.stringify({
        action: 'give_item',
        player: itemPlayer.value.trim(),
        item: pendingGiveItem.value.item_id,
        count: itemCount.value || '1',
        quality: props.features?.item_quality ? itemQuality.value : '',
        confirm: true,
      }),
    })
    emit('notify', `已发放物品：${r.command}`)
    emit('refresh')
  } catch (e) {
    emit('error', (e as Error).message)
  }
}

function askPlayerAction(action: string, player: string) {
  pendingAction.value = { action, player }
  actionDialog.value?.showModal()
}

async function onPlayerActionClose() {
  const dlg = actionDialog.value
  const choice = dlg?.returnValue ?? ''
  if (dlg) dlg.returnValue = ''
  if (choice !== 'confirm' || !pendingAction.value) return
  const act = pendingAction.value
  try {
    const r = await api<{ command: string }>(`/api/instances/${props.instanceId}/players/action`, {
      method: 'POST',
      body: JSON.stringify({
        action: act.action,
        player: act.player,
        reason: playerReason.value,
        confirm: true,
      }),
    })
    emit('notify', `已执行玩家操作：${r.command}`)
    await loadTab()
    emit('refresh')
  } catch (e) {
    emit('error', (e as Error).message)
  }
}

async function setupServerKit(installArchive: boolean) {
  if (!props.instanceId) return
  skBusy.value = true
  try {
    const r = await api<{ status: string; serverkit: PlayersResponse['serverkit'] }>(
      `/api/instances/${props.instanceId}/players/serverkit`,
      {
        method: 'POST',
        body: JSON.stringify({
          install: installArchive,
          version: skVersion.value.trim(),
          serverkit_url: skUrl.value.trim() || 'http://127.0.0.1:8888',
          serverkit_user: skUser.value.trim(),
          serverkit_pass: skPass.value,
        }),
      },
    )
    if (playersData.value) {
      playersData.value.serverkit = r.serverkit
      playersData.value.capabilities.actions.view_inventory = r.serverkit.inventory_available
    }
    skUrl.value = r.serverkit.serverkit_url || skUrl.value
    skPass.value = ''
    emit('notify', installArchive ? `已安装并配置 ServerKit：${r.serverkit.note}` : `已保存 ServerKit 配置：${r.serverkit.note}`)
    emit('refresh')
  } catch (e) {
    emit('error', (e as Error).message)
  } finally {
    skBusy.value = false
  }
}

async function viewInventory(player: OnlinePlayer) {
  const targetId = player.platform_id || player.id
  try {
    const inv = await api<InventoryPayload>(
      `/api/instances/${props.instanceId}/players/${encodeURIComponent(targetId)}/inventory`,
    )
    inventoryData.value = inv
    inventoryRaw.value = JSON.stringify(inv, null, 2)
  } catch (e) {
    emit('error', (e as Error).message)
  }
}
</script>

<template>
  <p v-if="!instanceId" class="muted">请先在“我要开服”或“总览”创建并选择一个实例。</p>

  <section v-else-if="tab === 'console'" class="card">
    <div class="row" style="justify-content: space-between; margin-bottom: 0.65rem">
      <div>
        <h2>控制台日志（无黑框后台托管）</h2>
        <div class="muted">
          <template v-if="logData?.path"><code>{{ logData.path }}</code></template>
          <template v-else>暂未生成日志文件（启动服务器后自动捕获全部输出）</template>
          <template v-if="logData?.updated_at"> · 更新于 {{ logData.updated_at }}</template>
        </div>
      </div>
      <div class="row">
        <label class="theme-switch">
          <input type="checkbox" v-model="logAutoRefresh" />
          <span>自动刷新 (2s)</span>
        </label>
        <label class="theme-switch">
          <input type="checkbox" v-model="logAutoScroll" @change="logAutoScroll && scrollLogToBottom(true)" />
          <span>自动滚到底</span>
        </label>
        <button type="button" class="ghost" @click="copyLogs">复制</button>
        <button type="button" class="ghost" @click="clearLogView">清屏</button>
        <button type="button" @click="refreshLogs">刷新</button>
      </div>
    </div>
    <div v-if="logData?.crash_hints?.length" class="banner error" style="margin-bottom: 0.65rem">
      <strong>崩溃诊断建议：</strong>
      <ul style="margin: 0.35rem 0 0; padding-inline-start: 1.2rem">
        <li v-for="h in logData.crash_hints" :key="h">{{ h }}</li>
      </ul>
    </div>
    <div class="console-wrap">
      <div
        ref="logEl"
        class="console-out console-terminal"
        role="log"
        aria-live="off"
        @scroll="onLogScroll"
      >
        <div v-if="displayedLogLines.length === 0" class="muted">（暂无日志输出）</div>
        <div
          v-for="(line, idx) in displayedLogLines"
          :key="idx"
          class="log-line"
          :class="logLineClass(line)"
        >{{ line }}</div>
      </div>
      <button
        v-if="logAwayFromBottom"
        type="button"
        class="primary log-jump-btn"
        @click="scrollLogToBottom(true)"
      >↓ 回到最新</button>
    </div>
    <form class="input-with-btn" style="margin-top: 0.75rem" @submit.prevent="sendQuickConsoleCmd">
      <input
        v-model="logCmd"
        placeholder="输入控制台指令并回车发送（例如 say hi / save / playing / list）"
        autocomplete="off"
        spellcheck="false"
      />
      <button type="submit" class="primary" :disabled="!logCmd.trim()">发送指令</button>
    </form>
    <p v-if="logCmdOut" class="muted" style="margin: 0.4rem 0 0; font-size: 0.8125rem">响应：<code>{{ logCmdOut }}</code></p>
  </section>

  <section v-else-if="tab === 'commands'" class="card">
    <h2>指令模板执行（{{ instanceId }}）</h2>
    <p class="section-desc">所有指令均通过适配器控制台通道执行，执行前需二次确认，并记录至审计日志。</p>
    <form aria-label="指令模板表单" @submit.prevent="openCmdConfirm">
      <div class="field">
        <label for="cmd-select">选择指令模板</label>
        <select id="cmd-select" v-model="selectedCmdId" name="command_id">
          <option v-for="c in cmds" :key="c.id" :value="c.id">{{ c.name }}（{{ c.template }}）</option>
        </select>
        <span v-if="selectedCmd" class="muted">{{ selectedCmd.description }}</span>
      </div>
      <div v-if="selectedCmd" class="field-grid">
        <div v-for="p in selectedCmd.params" :key="p" class="field">
          <label :for="`cmd-param-${p}`">{{ p }} *</label>
          <input
            :id="`cmd-param-${p}`"
            v-model="cmdParams[p]"
            :name="p"
            required
            autocorrect="off"
            autocapitalize="none"
            spellcheck="false"
          />
        </div>
      </div>
      <button type="submit" class="primary">预览并确认执行</button>
    </form>
    <pre v-if="cmdOutput" class="console-out">{{ cmdOutput }}</pre>

    <dialog ref="cmdDialog" aria-labelledby="cmd-confirm-title" @close="onCmdDialogClose">
      <h1 id="cmd-confirm-title">确认执行指令？</h1>
      <p class="muted">将在实例 <strong>{{ instanceId }}</strong> 执行模板 <code>{{ selectedCmd?.id }}</code>，此操作将写入审计日志。</p>
      <form method="dialog" class="row" style="justify-content: flex-end">
        <button value="cancel" autofocus>取消</button>
        <button value="confirm" class="danger">确认执行</button>
      </form>
    </dialog>
  </section>

  <section v-else-if="tab === 'mods'">
    <div v-if="features?.theme === 'minecraft'" class="card" style="margin-bottom: 1.25rem">
      <h2>整合包开服 / 客户端整合包一键转服务端</h2>
      <p class="section-desc">
        首次部署完整服务端整合包请直接在<strong>「配置向导 → 第 2 步 服务端安装 → 导入整合包」</strong>中操作（支持本机大包路径直读与 16 GiB 流式上传）。此处用于后续补充或重新转换整合包（<code>.zip</code> / <code>.mrpack</code>），支持自动解析 <code>modrinth.index.json</code> 并联网下载远程模组（校验 SHA-512/SHA-1、跳过 <code>env.server=unsupported</code>），同时将仅客户端模组安全移至 <code>mods_client_removed/</code>。
      </p>
      <div class="seg-control" role="tablist" aria-label="整合包模式" style="margin-bottom: 0.85rem">
        <button type="button" role="tab" :aria-selected="mcPackMode === 'client'" @click="mcPackMode = 'client'">客户端转服务端（自动过滤）</button>
        <button type="button" role="tab" :aria-selected="mcPackMode === 'server'" @click="mcPackMode = 'server'">直接导入服务端整合包</button>
      </div>
      <form class="row" @submit.prevent="uploadMcModpack">
        <input type="file" accept=".zip,.mrpack" @change="onMcPackFile" style="flex: 1; min-inline-size: 220px" />
        <button type="submit" class="primary" :disabled="mcPackBusy || !mcPackFile">
          {{ mcPackBusy ? '正在解析与转换…' : mcPackMode === 'client' ? '上传并转为服务端' : '上传并导入整合包' }}
        </button>
      </form>
      <div v-if="mcPackReport" class="section-split">
        <div class="banner ok">
          <strong>处理完成</strong>（{{ mcPackReport.format.toUpperCase() }}<template v-if="mcPackReport.loader_detected"> · {{ mcPackReport.loader_detected }}</template><template v-if="mcPackReport.mc_version_detected"> · MC {{ mcPackReport.mc_version_detected }}</template>）：
          总模组 <strong>{{ mcPackReport.total_mods }}</strong>，保留 <strong>{{ mcPackReport.kept_mods }}</strong>，已隔离仅客户端模组 <strong>{{ mcPackReport.removed_client_only.length }}</strong>，复制配置/资源文件 {{ mcPackReport.overrides_copied }} 个<template v-if="mcPackReport.remote_downloaded || mcPackReport.remote_failed">，远程下载 <strong>{{ mcPackReport.remote_downloaded || 0 }}</strong><template v-if="mcPackReport.remote_failed">（失败 <strong>{{ mcPackReport.remote_failed }}</strong>）</template></template>。
        </div>
        <p v-for="w in mcPackReport.warnings || []" :key="w" class="banner">{{ w }}</p>
        <div v-if="mcPackReport.removed_client_only.length" class="table-wrapper" style="max-block-size: 260px">
          <table>
            <thead><tr><th>已隔离客户端模组</th><th>Mod ID</th><th>隔离原因</th></tr></thead>
            <tbody>
              <tr v-for="rm in mcPackReport.removed_client_only" :key="rm.file">
                <th>{{ rm.name || rm.file }}</th>
                <td data-label="Mod ID"><code>{{ rm.mod_id || '-' }}</code></td>
                <td data-label="原因" class="muted">{{ rm.reason }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <div v-if="features?.mods_workshop" class="card" style="margin-bottom: 1.25rem">
      <div class="row" style="justify-content: space-between; margin-bottom: 0.5rem">
        <div>
          <h2>Steam 创意工坊下载（单个 Mod / 合集）</h2>
          <div class="muted">支持直接输入模组或合集的 Steam 链接 / ID（AppID {{ features.workshop_app_id || '1281930' }}），自动识别合集并批量拉取 <code>.tmod</code> 与生成 <code>enabled.json</code>。</div>
        </div>
      </div>
      <search>
        <form class="row" @submit.prevent="resolveWorkshop">
          <label for="ws-query" class="visually-hidden">创意工坊模组或合集链接 / ID</label>
          <input
            id="ws-query"
            v-model="wsQuery"
            type="search"
            name="workshop_query"
            placeholder="输入创意工坊 ID 或链接（如 2824688072 或 steamcommunity.com/sharedfiles/filedetails/?id=...）"
            autocorrect="off"
            autocapitalize="none"
            spellcheck="false"
            style="min-width: 280px; flex: 1"
          />
          <button type="submit" class="primary" :disabled="wsResolving || wsStatus?.installing">
            {{ wsResolving ? '正在解析…' : '解析模组 / 合集' }}
          </button>
        </form>
      </search>

      <div v-if="wsStatus?.installing" style="margin-top: 0.85rem">
        <div class="row" style="justify-content: space-between; margin-bottom: 0.25rem; gap: 0.5rem">
          <span role="status" aria-live="polite" class="muted">{{ wsStatus.message || '正在下载…' }}</span>
          <span class="muted" style="white-space: nowrap">
            <template v-if="wsStatus.speed_bps">
              {{ fmtSize(wsStatus.speed_bps) }}/s ·
            </template>
            <template v-if="wsStatus.downloaded_bytes">
              {{ fmtSize(wsStatus.downloaded_bytes) }}
              <template v-if="wsStatus.total_bytes"> / {{ fmtSize(wsStatus.total_bytes) }}</template>
              ·
            </template>
            <template v-if="wsStatus.elapsed_sec">
              {{ wsStatus.elapsed_sec }}s ·
            </template>
            {{ wsStatus.job?.progress ?? 0 }}%
          </span>
        </div>
        <progress class="progress-bar" :value="wsStatus.job?.progress ?? 0" max="100"></progress>
      </div>
      <div
        v-else-if="wsStatus?.job && wsStatus.job.id !== wsDismissedJobId"
        class="banner"
        :class="{ ok: wsStatus.job.status === 'succeeded', error: wsStatus.job.status === 'failed' }"
        style="margin-top: 0.85rem; display: flex; align-items: flex-start; justify-content: space-between; gap: 0.75rem"
      >
        <div style="min-inline-size: 0">
          <strong v-if="wsStatus.job.status === 'failed'">上次下载失败</strong>
          <strong v-else-if="wsStatus.job.status === 'succeeded'">下载完成</strong>
          <span v-else>{{ wsStatus.job.status }}</span>
          <span v-if="wsStatus.job.status === 'failed' && wsStatus.job.error_msg">：{{ wsStatus.job.error_msg }}</span>
          <span v-else-if="wsStatus.message">：{{ wsStatus.message }}</span>
        </div>
        <button
          type="button"
          class="ghost"
          style="min-block-size: 26px; padding: 0.1rem 0.45rem; flex: none"
          aria-label="关闭提示"
          @click="wsDismissedJobId = wsStatus!.job!.id"
        >关闭</button>
      </div>

      <div v-if="wsResolved" class="section-split">
        <div class="row" style="justify-content: space-between; margin-bottom: 0.4rem">
          <div>
            <span class="pill">{{ wsResolved.kind === 'collection' ? '合集' : '单个模组' }}</span>
            <strong style="margin-inline-start: 0.5rem">{{ wsResolved.title }}</strong>
            <span class="muted" style="margin-inline-start: 0.5rem">共 {{ wsResolved.items.length }} 项 · 预计 {{ fmtSize(wsResolved.total_size) }}</span>
          </div>
          <div class="row">
            <button type="button" class="ghost" @click="toggleAllWorkshop(true)">全选</button>
            <button type="button" class="ghost" @click="toggleAllWorkshop(false)">清空</button>
            <button type="button" class="primary" :disabled="wsStatus?.installing || wsSelectedIds.length === 0" @click="installSelectedWorkshop">
              {{ wsStatus?.installing ? '下载中…' : `下载并安装选中项（${wsSelectedIds.length}）` }}
            </button>
          </div>
        </div>
        <p v-if="wsResolved.description" class="muted" style="margin: 0 0 0.65rem; font-size: 0.8125rem">{{ wsResolved.description }}</p>
        <p v-for="w in wsResolved.warnings || []" :key="w" class="banner">{{ w }}</p>
        <div tabindex="0" role="region" aria-label="创意工坊解析列表" class="table-wrapper">
          <table>
            <thead>
              <tr><th>选择</th><th>模组信息</th><th>Workshop ID</th><th>体积</th><th>状态</th></tr>
            </thead>
            <tbody>
              <tr v-for="it in wsResolved.items" :key="it.published_file_id">
                <td data-label="选择">
                  <input
                    v-model="wsSelectedIds"
                    type="checkbox"
                    :value="it.published_file_id"
                    :disabled="!it.app_match"
                    style="width: auto; min-block-size: auto"
                  />
                </td>
                <th>
                  <div style="display: flex; align-items: flex-start; gap: 0.6rem; min-inline-size: 200px">
                    <img
                      v-if="it.preview_url"
                      :src="it.preview_url"
                      alt=""
                      width="40"
                      height="40"
                      loading="lazy"
                      class="item-icon"
                      style="flex: none; object-fit: cover"
                    />
                    <div style="font-weight: 400; min-inline-size: 0">
                      <div style="font-weight: 600">{{ it.title }}</div>
                      <div v-if="it.description" class="muted" style="font-size: 0.75rem; line-height: 1.35">{{ it.description }}</div>
                      <div v-if="it.tags?.length || it.subscriptions" class="muted" style="font-size: 0.75rem; margin-top: 0.2rem">
                        <span v-for="tg in (it.tags || []).slice(0, 3)" :key="tg" class="pill" style="font-size: 0.7rem; padding: 0.05rem 0.35rem; margin-inline-end: 0.25rem">{{ tg }}</span>
                        <span v-if="it.subscriptions">订阅 {{ it.subscriptions.toLocaleString() }}</span>
                        <span v-if="it.time_updated"> · 更新 {{ new Date(it.time_updated * 1000).toLocaleDateString() }}</span>
                      </div>
                    </div>
                  </div>
                </th>
                <td data-label="ID"><code>{{ it.published_file_id }}</code></td>
                <td data-label="体积" style="white-space: nowrap">{{ fmtSize(it.file_size) }}</td>
                <td data-label="状态" style="white-space: nowrap">
                  <span v-if="wsStatus?.item_states?.[it.published_file_id]?.status === 'downloading'" class="pill" style="color: var(--brand)">下载中…</span>
                  <span v-else-if="wsStatus?.item_states?.[it.published_file_id]?.status === 'installed'" class="pill" style="color: var(--ok)">已下载</span>
                  <span
                    v-else-if="wsStatus?.item_states?.[it.published_file_id]?.status === 'failed'"
                    class="pill"
                    style="color: var(--danger)"
                    :title="wsStatus?.item_states?.[it.published_file_id]?.error || '下载失败'"
                  >失败</span>
                  <span v-else-if="!it.app_match" class="pill">非目标游戏</span>
                  <span v-else-if="it.already_installed" class="pill">已安装（可更新）</span>
                  <span v-else class="muted">待下载</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
      <div class="section-split">
        <div class="row" style="justify-content: space-between; margin-bottom: 0.55rem">
          <div class="row">
            <h3 style="margin: 0; font-size: 0.95rem">热门排行</h3>
            <div class="seg-control" role="tablist" aria-label="排行类型">
              <button type="button" role="tab" :aria-selected="wsRankKind === 'mods'" @click="wsRankKind = 'mods'; loadWorkshopRankings()">模组排行</button>
              <button type="button" role="tab" :aria-selected="wsRankKind === 'collections'" @click="wsRankKind = 'collections'; loadWorkshopRankings()">合集排行</button>
            </div>
            <select v-model="wsRankSort" style="min-block-size: 32px; padding: 0.2rem 0.5rem" @change="loadWorkshopRankings">
              <option value="trend">本周热门</option>
              <option value="popular">最多订阅</option>
              <option value="updated">最近更新</option>
            </select>
          </div>
          <button type="button" :disabled="wsRankLoading" @click="loadWorkshopRankings">
            {{ wsRankLoading ? '加载中…' : wsRankItems.length ? '刷新排行' : '加载排行' }}
          </button>
        </div>
        <p v-if="wsRankError" class="banner error" style="margin: 0.4rem 0; font-size: 0.8125rem">{{ wsRankError }}</p>
        <div v-if="wsRankItems.length" tabindex="0" role="region" aria-label="创意工坊热门排行" class="table-wrapper" style="max-block-size: 380px">
          <table>
            <thead>
              <tr><th>模组 / ID / 简介</th><th style="width: 110px">热度 / 体积</th><th style="width: 112px">操作</th></tr>
            </thead>
            <tbody>
              <tr v-for="ri in wsRankItems" :key="`rk-${ri.published_file_id}`">
                <th style="white-space: normal">
                  <div style="display: flex; align-items: flex-start; gap: 0.55rem">
                    <img v-if="ri.preview_url" :src="ri.preview_url" alt="" width="36" height="36" loading="lazy" class="item-icon" style="flex: none; object-fit: cover" />
                    <div style="font-weight: 400; min-inline-size: 0">
                      <div style="font-weight: 600; overflow-wrap: anywhere">{{ ri.title }}</div>
                      <div class="muted" style="font-size: 0.75rem">
                        <code>ID {{ ri.published_file_id }}</code>
                        <span v-if="ri.already_installed" class="pill" style="margin-inline-start: 0.35rem; font-size: 0.7rem; padding: 0 0.35rem; color: var(--ok)">已安装</span>
                      </div>
                      <div v-if="ri.description" class="muted" style="font-size: 0.75rem; line-height: 1.35; overflow-wrap: anywhere">{{ ri.description }}</div>
                    </div>
                  </div>
                </th>
                <td data-label="热度/体积" style="white-space: nowrap; font-size: 0.8125rem">
                  <div>{{ ri.subscriptions ? `${ri.subscriptions.toLocaleString()} 订阅` : '-' }}</div>
                  <div class="muted" style="font-size: 0.75rem">{{ ri.file_size ? fmtSize(ri.file_size) : (wsRankKind === 'collections' ? '合集' : '-') }}</div>
                </td>
                <td data-label="操作" style="white-space: nowrap">
                  <button
                    v-if="wsRankKind === 'collections'"
                    type="button"
                    @click="pickRankingItem(ri.published_file_id)"
                  >展开合集</button>
                  <button
                    v-else
                    type="button"
                    class="primary"
                    :disabled="wsStatus?.installing || !ri.app_match"
                    @click="directDownloadRankingItem(ri)"
                  >直接下载</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-if="wsRankSource" class="muted" style="margin: 0.35rem 0 0; font-size: 0.75rem">
          数据来源：{{ wsRankSource === 'webapi' ? 'Steam 官方 Web API (QueryFiles)' : 'Steam 创意工坊公开页' }}
        </p>
      </div>

      <details class="section-split">
        <summary class="muted" style="cursor: pointer; font-weight: 500">
          Steam 凭证与排行 API 设置（当前：{{ steamCfg?.mode === 'account' ? `账号 ${steamCfg.username}` : '匿名下载' }}）
        </summary>
        <div class="field-grid" style="margin-top: 0.75rem">
          <div class="field">
            <label for="st-user">Steam 账号（留空走匿名下载）</label>
            <input id="st-user" v-model="steamUserInput" placeholder="匿名下载请留空" autocomplete="off" />
          </div>
          <div class="field">
            <label for="st-pass">Steam 密码（仅存本机 0600，不回显）</label>
            <input id="st-pass" v-model="steamPassInput" type="password" :placeholder="steamCfg?.has_password ? '已保存，留空保持不变' : '匿名模式无需填写'" autocomplete="new-password" />
          </div>
          <div class="field">
            <label for="st-key">Steam Web API Key（可选，用于官方排行接口）</label>
            <input id="st-key" v-model="steamKeyInput" type="password" :placeholder="steamCfg?.has_api_key ? '已保存，留空保持不变' : '留空也可浏览公开排行'" autocomplete="new-password" />
          </div>
        </div>
        <div class="row" style="margin-top: 0.75rem">
          <button type="button" class="primary" :disabled="savingSteamCfg" @click="saveSteamCfg(false, false)">
            {{ savingSteamCfg ? '保存中…' : '保存 Steam 设置' }}
          </button>
          <button v-if="steamCfg?.has_password" type="button" @click="saveSteamCfg(true, false)">清除密码</button>
          <button v-if="steamCfg?.has_api_key" type="button" @click="saveSteamCfg(false, true)">清除 API Key</button>
          <span v-if="steamCfgMsg" class="muted">{{ steamCfgMsg }}</span>
        </div>
      </details>
    </div>

    <div class="card" style="margin-bottom: 1.25rem">
      <h2>{{ features?.mods_label || '模组管理' }}与安全校验（{{ instanceId }}）</h2>
      <p class="section-desc">
        {{ features?.mods_workshop
          ? '除创意工坊直下外，也可手动上传本地 .tmod 文件或 .zip 模组包，启服前自动同步至 Saves/Mods 与 enabled.json。'
          : '自动拦截路径穿越、符号链接、压缩炸弹与非白名单扩展名；无 ModInfo.xml 的配置覆盖目录不会被误删。' }}
      </p>
      <form class="row" @submit.prevent="onUploadMod">
        <label for="mod-zip-input" style="margin: 0">
          <span class="visually-hidden">选择模组文件</span>
          <input id="mod-zip-input" name="file" type="file" :accept="features?.mods_workshop ? '.tmod,.zip' : '.zip'" @change="onFileChange" />
        </label>
        <button type="submit" class="primary">校验并安装</button>
        <button type="button" @click="onExportManifest">导出客户端清单</button>
      </form>
      <label class="muted" style="display: inline-flex; flex-direction: row; align-items: center; gap: 0.45rem; margin-top: 0.65rem">
        <input v-model="skipDisallowed" type="checkbox" style="width: auto; min-block-size: auto" />
        跳过整合包内非白名单附属文件（如源码/备份/.exe，仍严格拦截路径穿越/软链/压缩炸弹）
      </label>
    </div>

    <p v-for="w in modWarnings" :key="w" class="banner">{{ w }}</p>
    <pre v-if="manifestJson" class="console-out" style="margin-bottom: 1.25rem">{{ manifestJson }}</pre>

    <div class="card card-flush">
      <div class="card-head">
        <h2>已安装{{ features?.mods_label === '插件管理' ? '插件' : '模组' }}（{{ mods.length }}）</h2>
        <span class="muted">禁用将移至 <code>mods_disabled/</code></span>
      </div>
      <div tabindex="0" role="region" aria-labelledby="mods-caption" class="table-wrapper">
        <table>
          <caption id="mods-caption" class="visually-hidden">模组列表</caption>
          <thead>
            <tr><th>目录</th><th>名称 / 版本</th><th>状态</th><th>特征与提醒</th><th>操作</th></tr>
          </thead>
          <tbody>
            <tr v-if="mods.length === 0"><td colspan="5" class="muted">暂无已安装模组。</td></tr>
            <tr v-for="m in mods" :key="`${m.enabled}-${m.folder}`">
              <th>{{ m.folder }}</th>
              <td data-label="名称">{{ m.name }} <span class="muted">{{ m.version || '-' }}</span></td>
              <td data-label="状态">
                <span class="pill">
                  <span class="status-dot" :data-state="m.enabled ? 'running' : 'stopped'" aria-hidden="true"></span>
                  {{ m.enabled ? '已启用' : '已禁用' }}
                </span>
              </td>
              <td data-label="提醒">
                <span v-if="m.workshop_id" class="pill">工坊 #{{ m.workshop_id }}</span>
                <span v-else-if="m.has_tmod" class="pill">.tmod</span>
                <span v-else-if="m.has_jar" class="pill">.jar</span>
                <span v-else-if="!m.has_mod_info" class="pill">无 ModInfo.xml</span>
                <span v-if="m.has_dll" class="pill">含 DLL</span>
                <span v-if="m.warnings?.filter((w) => !w.startsWith('missing ModInfo.xml')).length" class="muted">
                  {{ m.warnings.filter((w) => !w.startsWith('missing ModInfo.xml')).join('；') }}
                </span>
              </td>
              <td data-label="操作" class="row">
                <button type="button" @click="onToggleMod(m)">{{ m.enabled ? '禁用' : '启用' }}</button>
                <button type="button" class="danger" @click="askDeleteMod(m.folder)">删除</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <div v-if="modEvents.length" class="card" style="margin-top: 1.25rem">
      <h3>日志模组健康告警</h3>
      <ul class="event-list">
        <li v-for="ev in modEvents" :key="ev.id"><code>{{ ev.event_type }}</code> {{ ev.message }}</li>
      </ul>
    </div>

    <dialog ref="delModDialog" aria-labelledby="del-mod-title" @close="onDelModClose">
      <h1 id="del-mod-title">确认删除模组？</h1>
      <p class="muted">将永久移除模组目录 <code>{{ pendingDelMod }}</code>。</p>
      <form method="dialog" class="row" style="justify-content: flex-end">
        <button value="cancel" autofocus>取消</button>
        <button value="confirm" class="danger">确认删除</button>
      </form>
    </dialog>
  </section>

  <section v-else-if="tab === 'items'">
    <div class="card" style="margin-bottom: 1.25rem">
      <div class="row" style="justify-content: space-between; margin-bottom: 0.75rem">
        <div>
          <h2>物品目录与刷取（{{ instanceId }}）</h2>
          <div class="muted">索引游戏原版与已启用模组全部物品，选中目标玩家与参数后一键发放</div>
        </div>
        <button type="button" @click="refreshItems">刷新目录索引</button>
      </div>
      <search>
        <form class="row" @submit.prevent="searchItems">
          <label for="item-q" class="visually-hidden">搜索物品名称或 ID</label>
          <input
            id="item-q"
            v-model="itemQuery"
            type="search"
            name="q"
            placeholder="输入中文名或物品 ID…"
            autocorrect="off"
            autocapitalize="none"
            spellcheck="false"
            style="min-width: 240px; flex: 1"
          />
          <label for="item-source" class="visually-hidden">按来源筛选</label>
          <select id="item-source" v-model="itemSource" @change="searchItems">
            <option value="">全部来源（原版 + 模组）</option>
            <option v-for="src in itemSources" :key="src" :value="src">{{ src === 'vanilla' ? '原版 (vanilla)' : src }}</option>
          </select>
          <button type="submit" class="primary">搜索物品</button>
        </form>
      </search>

      <div class="section-split row">
        <label for="give-player-sel" class="inline-field">目标玩家
          <select id="give-player-sel" :value="customItemPlayer ? '__custom__' : itemPlayer" @change="onItemPlayerSelect">
            <option value="">-- 选择在线玩家 --</option>
            <option v-for="p in onlineForItems" :key="p.id" :value="p.id">{{ p.name }} (ID: {{ p.id }})</option>
            <option value="__custom__">手动输入玩家名 / ID…</option>
          </select>
        </label>
        <input
          v-if="customItemPlayer"
          id="give-player"
          v-model="itemPlayer"
          placeholder="玩家名或 ID"
          autocorrect="off"
          autocapitalize="none"
          style="width: 165px"
        />
        <button v-if="features?.players !== false" type="button" class="ghost" @click="loadOnlinePlayersForItems">刷新在线玩家</button>
        <label for="give-count" class="inline-field">数量
          <input id="give-count" v-model="itemCount" type="text" inputmode="numeric" style="width: 76px" />
        </label>
        <label v-if="features?.item_quality" for="give-quality" class="inline-field" :title="features?.item_quality_hint || ''">品质
          <select id="give-quality" v-model="itemQuality" style="width: 118px">
            <option value="">默认</option>
            <option value="1">1 (粗糙)</option>
            <option value="2">2 (普通)</option>
            <option value="3">3 (优良)</option>
            <option value="4">4 (精良)</option>
            <option value="5">5 (史诗)</option>
            <option value="6">6 (传奇)</option>
          </select>
        </label>
      </div>
    </div>

    <div class="card card-flush">
      <div class="card-head">
        <h2>检索结果（共 {{ itemTotal }} 项）</h2>
        <span class="muted">展示前 {{ items.length }} 条</span>
      </div>
      <div tabindex="0" role="region" aria-labelledby="items-caption" class="table-wrapper">
        <table>
          <caption id="items-caption" class="visually-hidden">物品检索结果</caption>
          <thead>
            <tr><th>图标</th><th>物品 ID</th><th>显示名称</th><th>来源</th><th>操作</th></tr>
          </thead>
          <tbody>
            <tr v-if="items.length === 0"><td colspan="5" class="muted">暂无匹配物品，可先点击右上角「刷新目录索引」。</td></tr>
            <tr v-for="it in items" :key="it.item_id">
              <td data-label="图标">
                <img v-if="iconUrl(it.icon_path)" :src="iconUrl(it.icon_path)!" :alt="it.display_name" width="28" height="28" class="item-icon" />
                <span v-else class="muted">-</span>
              </td>
              <th>{{ it.item_id }}</th>
              <td data-label="名称">{{ it.display_name }}</td>
              <td data-label="来源"><span class="pill">{{ it.mod_source === 'vanilla' ? '原版' : it.mod_source }}</span></td>
              <td data-label="操作"><button type="button" :disabled="!itemPlayer.trim()" @click="askGiveItem(it)">刷取</button></td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <dialog ref="giveDialog" aria-labelledby="give-title" @close="onGiveClose">
      <h1 id="give-title">确认刷取物品？</h1>
      <p class="muted">
        向 <strong>{{ itemPlayer }}</strong> 发放
        <strong>{{ pendingGiveItem?.display_name || pendingGiveItem?.item_id }}</strong>
        (<code>{{ pendingGiveItem?.item_id }}</code>) × {{ itemCount || '1' }}<template v-if="features?.item_quality && itemQuality">（品质 {{ itemQuality }}）</template>。
      </p>
      <form method="dialog" class="row" style="justify-content: flex-end">
        <button value="cancel" autofocus>取消</button>
        <button value="confirm" class="primary">确认发放</button>
      </form>
    </dialog>
  </section>

  <section v-else-if="tab === 'players'">
    <div v-if="playersData" class="card" style="margin-bottom: 1.25rem">
      <div class="row" style="justify-content: space-between; margin-bottom: 0.5rem">
        <div>
          <h2>玩家管理与能力探测（{{ instanceId }}）</h2>
          <div class="muted">{{ playersData.serverkit?.note || '实时在线玩家管理' }}</div>
        </div>
        <div v-if="playersData.serverkit?.setup_supported" class="row">
          <span class="pill">{{ playersData.serverkit.harmony_installed ? '✔ 0_TFP_Harmony 已就绪' : '⏳ 缺 0_TFP_Harmony' }}</span>
          <span class="pill">{{ playersData.serverkit.serverkit_installed ? '✔ ServerKit 已安装' : '⏳ 未安装 ServerKit' }}</span>
          <span class="pill">{{ playersData.serverkit.inventory_available ? '✔ 背包接口可用' : '○ 待配置' }}</span>
        </div>
      </div>

      <div v-if="playersData.serverkit?.setup_supported" class="section-split">
        <form class="row" @submit.prevent="setupServerKit(false)">
          <label for="sk-url" class="inline-field">ServerKit 地址
            <input id="sk-url" v-model="skUrl" placeholder="http://127.0.0.1:8888" style="min-width: 230px" />
          </label>
          <button type="button" class="primary" :disabled="skBusy" @click="setupServerKit(true)">
            {{ skBusy ? '正在安装配置…' : '一键安装 ServerKit 并保存' }}
          </button>
          <button type="submit" :disabled="skBusy">仅保存 serverkit_url</button>
        </form>
        <details style="margin-top: 0.65rem">
          <summary class="muted" style="cursor: pointer">高级选项：指定 ServerKit Release / OAuth 凭据（留空自动读取 appsettings.json）</summary>
          <div class="field-grid" style="margin-top: 0.65rem">
            <div class="field">
              <label for="sk-ver">Release Tag（留空自动取最新稳定版）</label>
              <input id="sk-ver" v-model="skVersion" placeholder="如 v10.53 或 Pro3.2" />
            </div>
            <div class="field">
              <label for="sk-user">ServerKit 用户名（默认读配置 / admin）</label>
              <input id="sk-user" v-model="skUser" autocomplete="off" placeholder="admin" />
            </div>
            <div class="field">
              <label for="sk-pass">ServerKit 密码（默认读配置 / 123456）</label>
              <input id="sk-pass" v-model="skPass" type="password" autocomplete="new-password" placeholder="••••••" />
            </div>
          </div>
        </details>
      </div>

      <div class="section-split row" style="justify-content: space-between">
        <label for="player-reason" class="inline-field">操作原因（踢出 / 封禁可选）
          <input id="player-reason" v-model="playerReason" placeholder="例如：违规或维护" style="min-width: 220px" />
        </label>
        <span v-if="playersData.online_error" class="muted">
          在线列表暂不可用（{{ playersData.online_error }}）· 离线策略 <code>{{ playersData.offline_write_policy }}</code>
        </span>
      </div>
    </div>

    <div v-if="playersData" class="card card-flush">
      <div class="card-head">
        <h2>在线玩家（{{ playersData.online.length }}）</h2>
        <span class="muted">由游戏适配器实时读取</span>
      </div>
      <div tabindex="0" role="region" aria-labelledby="players-caption" class="table-wrapper">
        <table>
          <caption id="players-caption" class="visually-hidden">在线玩家列表</caption>
          <thead>
            <tr><th>ID</th><th>玩家名</th><th>状态 / 分组</th><th>坐标</th><th>延迟</th><th>操作</th></tr>
          </thead>
          <tbody>
            <tr v-if="playersData.online.length === 0"><td colspan="6" class="muted">当前无在线玩家。</td></tr>
            <tr v-for="p in playersData.online" :key="p.id">
              <th>{{ p.id }}</th>
              <td data-label="玩家名">{{ p.name }}</td>
              <td data-label="状态">
                <span v-if="p.group" class="pill">{{ p.group }}</span>
                <span v-else>HP {{ p.health ?? '-' }} / Lv {{ p.level ?? '-' }}</span>
              </td>
              <td data-label="坐标"><code>{{ p.pos || '-' }}</code></td>
              <td data-label="延迟">{{ p.ping ?? '-' }} ms</td>
              <td data-label="操作" class="row">
                <button v-if="features?.item_catalog !== false && playersData.capabilities.actions.give_item" type="button" class="primary" @click="emit('giveToPlayer', p.id)">刷取物品</button>
                <button v-if="playersData.serverkit?.inventory_available" type="button" @click="viewInventory(p)">背包</button>
                <div class="btn-group">
                  <button v-if="playersData.capabilities.actions.kick" type="button" class="danger" @click="askPlayerAction('kick', p.id)">踢出</button>
                  <button v-if="playersData.capabilities.actions.mute" type="button" @click="askPlayerAction('mute', p.id)">禁言</button>
                  <button v-if="playersData.capabilities.actions.ban" type="button" class="danger" @click="askPlayerAction('ban', p.id)">封禁</button>
                  <button v-if="playersData.capabilities.actions.whitelist" type="button" @click="askPlayerAction('whitelist', p.id)">白名单</button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <div v-if="inventoryData" class="card" style="margin-top: 1.25rem">
      <div class="row" style="justify-content: space-between; margin-bottom: 0.85rem">
        <h3>玩家背包详情（{{ inventoryData.player_id || '-' }}）</h3>
        <button type="button" @click="inventoryData = null; inventoryRaw = ''">关闭</button>
      </div>
      <div class="inv-grid">
        <div v-for="zone in [
          { key: 'belt', title: '腰带 (Belt)', items: inventoryData.belt || [] },
          { key: 'bag', title: '背包 (Bag)', items: inventoryData.bag || [] },
          { key: 'equipment', title: '装备 (Equipment)', items: inventoryData.equipment || [] },
        ]" :key="zone.key" class="inv-zone">
          <h4>{{ zone.title }}（{{ zone.items.length }}）</h4>
          <p v-if="zone.items.length === 0" class="muted" style="margin: 0">空</p>
          <ul v-else class="inv-list">
            <li v-for="(it, idx) in zone.items" :key="`${zone.key}-${idx}-${it.item_id}`">
              <span><strong>{{ it.name || it.item_id }}</strong> <code class="muted">{{ it.item_id }}</code></span>
              <span class="row">
                <span v-if="it.quality" class="pill">Q{{ it.quality }}</span>
                <span class="pill">× {{ it.count }}</span>
              </span>
            </li>
          </ul>
        </div>
      </div>
      <details v-if="inventoryRaw" style="margin-top: 0.85rem">
        <summary class="muted" style="cursor: pointer">查看原始 JSON</summary>
        <pre class="console-out">{{ inventoryRaw }}</pre>
      </details>
    </div>

    <dialog ref="actionDialog" aria-labelledby="pa-title" @close="onPlayerActionClose">
      <h1 id="pa-title">确认玩家操作？</h1>
      <p class="muted">将对玩家 <code>{{ pendingAction?.player }}</code> 执行 <strong>{{ pendingAction?.action }}</strong>，并写入审计日志。</p>
      <form method="dialog" class="row" style="justify-content: flex-end">
        <button value="cancel" autofocus>取消</button>
        <button value="confirm" class="danger">确认执行</button>
      </form>
    </dialog>
  </section>
</template>
