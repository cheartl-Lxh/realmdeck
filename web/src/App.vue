<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api, describeError, type ApiErrorInfo } from './api'
import InstanceOps from './components/InstanceOps.vue'
import LaunchWizard, { type AdapterInfo, type FeatureSpec } from './components/LaunchWizard.vue'

interface InstanceSummary {
  id: string
  display_name: string
  game: string
  version: string
  game_world: string
  game_name: string
  ports_json: string
  status: string
  pid: number
  updated_at: string
}

interface SnapshotItem {
  dir_name: string
  size_bytes: number
  manifest: {
    created_at_utc: string
    trigger_reason: string
    worlds: string[]
  }
}

interface AuditEntry {
  ID: number
  CreatedAt: string
  Actor: string
  Role: string
  Action: string
  Target: string
  ParamsSummary: string
  Result: string
}

interface EventEntry {
  id: number
  instance_id: string
  created_at: string
  event_type: string
  message: string
  result: string
}

interface VolumeSpace {
  label: string
  path: string
  free_bytes: number
  total_bytes: number
  low_space: boolean
  instances: string[]
}

interface SpaceReport {
  data_dir: string
  total_bytes: number
  free_bytes: number
  min_free_bytes: number
  low_space: boolean
  breakdown: {
    instances_bytes: number
    runtimes_bytes: number
    backups_bytes: number
    logs_bytes: number
  }
  volumes?: VolumeSpace[]
}

interface RuntimeStatus {
  running: boolean
  status: string
  pid: number
  memory_mb: number
  pending_restart_reason?: string
  last_snapshot_at?: string
}

type TabKey = 'overview' | 'manage' | 'wizard'
type ManageSubTab = 'snapshots' | 'console' | 'players' | 'items' | 'mods' | 'commands'

const user = ref<{ username: string; role: string } | null>(null)
const checking = ref(true)
const tab = ref<TabKey>('overview')
const overviewLogTab = ref<'events' | 'audit'>('events')
const manageTab = ref<ManageSubTab>('snapshots')
const giveTargetPlayer = ref('')
const notice = ref('')
const errInfo = ref<ApiErrorInfo | null>(null)
const modalErr = ref<ApiErrorInfo | null>(null)
const errBox = ref<HTMLElement | null>(null)
let toastTimer: number | null = null

const loginUser = ref('admin')
const loginPass = ref('')

const adapters = ref<AdapterInfo[]>([])
const instances = ref<InstanceSummary[]>([])
const selectedId = ref('')
const wizardInstanceId = ref('')
const wizardKey = ref(0)
const initializedLanding = ref(false)
const runtimeInfo = ref<RuntimeStatus | null>(null)
let statusPollTimer: number | null = null
const snapshots = ref<SnapshotItem[]>([])
const events = ref<EventEntry[]>([])
const audits = ref<AuditEntry[]>([])
const space = ref<SpaceReport | null>(null)
const sameVolume = ref(true)

const mobileMenu = ref<HTMLElement | null>(null)
const createDialog = ref<HTMLDialogElement | null>(null)
const rollbackDialog = ref<HTMLDialogElement | null>(null)
const worldDialog = ref<HTMLDialogElement | null>(null)
const deleteDialog = ref<HTMLDialogElement | null>(null)

const perGameTheme = ref(localStorage.getItem('realmdeck_per_game_theme') === '1')
watch(perGameTheme, (v) => {
  localStorage.setItem('realmdeck_per_game_theme', v ? '1' : '0')
})

const newInst = ref({ id: '', display_name: '', game: '7dtd', game_world: 'Navezgane', game_name: 'MyWorld01' })
const pendingRollback = ref('')
const pendingDeleteId = ref('')
const pendingDeleteServerDir = ref('')
const pendingDeleteSaveDir = ref('')
const deleteBackups = ref(false)
const deleteServerFiles = ref(false)
const deleting = ref(false)
const editWorld = ref({ id: '', game: '', game_world: '', game_name: '', old_world: '', old_name: '' })
const worldChangeNeedsConfirm = ref(false)

const tabItems: { key: TabKey; label: string }[] = [
  { key: 'overview', label: '总览' },
  { key: 'manage', label: '管理实例' },
  { key: 'wizard', label: '我要开服' },
]

const selectedInstance = computed(() => instances.value.find((i) => i.id === selectedId.value) || null)
const selectedAdapter = computed(() =>
  selectedInstance.value ? adapters.value.find((a) => a.id === selectedInstance.value!.game) || null : null,
)
const selectedFeatures = computed<FeatureSpec>(() => selectedAdapter.value?.features || {})
const activeTheme = computed(() => {
  if (perGameTheme.value && tab.value === 'manage' && selectedInstance.value) {
    return selectedFeatures.value.theme || selectedInstance.value.game || 'lobby'
  }
  return 'lobby'
})
const themeSubtitle = computed(() => {
  if (activeTheme.value === '7dtd') return '七日杀废土终端'
  if (activeTheme.value === 'minecraft') return 'Minecraft 方块工坊'
  if (activeTheme.value === 'tshock') {
    return selectedInstance.value?.game === 'tmodloader' ? '泰拉瑞亚 tModLoader 秘境' : '泰拉瑞亚 TShock 秘境'
  }
  return '星际指挥大厅'
})
const manageSubTabs = computed<{ key: ManageSubTab; label: string }[]>(() => {
  const f = selectedFeatures.value
  const list: { key: ManageSubTab; label: string }[] = []
  list.push({ key: 'console', label: '控制台日志' })
  if (f.snapshots !== false) list.push({ key: 'snapshots', label: '存档快照' })
  if (f.players !== false) list.push({ key: 'players', label: '玩家管理' })
  if (f.item_catalog !== false) list.push({ key: 'items', label: '物品目录' })
  if (f.mods !== false) list.push({ key: 'mods', label: f.mods_label || '模组管理' })
  if (f.commands !== false) list.push({ key: 'commands', label: '指令模板' })
  return list
})

watch(manageSubTabs, (tabs) => {
  if (tabs.length > 0 && !tabs.some((t) => t.key === manageTab.value)) {
    manageTab.value = tabs[0].key
  }
}, { immediate: true })

function closeMobileNav() {
  const el = mobileMenu.value as (HTMLElement & { hidePopover?: () => void }) | null
  try {
    el?.hidePopover?.()
  } catch {
    // ignore if closed
  }
}

function clearErrors() {
  errInfo.value = null
}

function setError(title: string, err: unknown) {
  notice.value = ''
  errInfo.value = describeError(err, title)
  void nextTick(() => {
    errBox.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  })
}

function setModalError(title: string, err: unknown) {
  modalErr.value = describeError(err, title)
}

async function copyError(info: ApiErrorInfo) {
  const parts = [info.title, info.message]
  if (info.status) parts.push(`状态码: HTTP ${info.status}`)
  if (info.hint) parts.push(`建议: ${info.hint}`)
  if (info.raw && info.raw !== info.message) parts.push(`原始信息: ${info.raw}`)
  try {
    await navigator.clipboard.writeText(parts.join('\n'))
    showNotice('已复制错误详情，可用于排查或反馈。')
  } catch {
    showNotice('浏览器拒绝访问剪贴板，请手动选中错误信息复制。')
  }
}

function showNotice(msg: string) {
  errInfo.value = null
  notice.value = msg
  if (toastTimer !== null) window.clearTimeout(toastTimer)
  if (msg) {
    toastTimer = window.setTimeout(() => {
      notice.value = ''
      toastTimer = null
    }, 6000)
  }
}

function fmtTime(iso: string): string {
  if (!iso) return '-'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function fmtPorts(raw: string): string {
  try {
    const p = JSON.parse(raw) as {
      game_tcp?: number
      game_udp_start?: number
      game_udp_end?: number
      telnet_tcp?: number
      web_dashboard_tcp?: number
    }
    const parts: string[] = []
    if (p.game_tcp) parts.push(`TCP ${p.game_tcp}`)
    if (p.game_udp_start) parts.push(`UDP ${p.game_udp_start}-${p.game_udp_end ?? p.game_udp_start}`)
    if (p.telnet_tcp) parts.push(`Telnet ${p.telnet_tcp}`)
    if (p.web_dashboard_tcp) parts.push(`REST ${p.web_dashboard_tcp}`)
    return parts.join(' · ') || '-'
  } catch {
    return raw
  }
}

function onNewGameChange() {
  if (newInst.value.game === '7dtd') {
    newInst.value.game_world = 'Navezgane'
    newInst.value.game_name = 'MyWorld01'
  } else {
    newInst.value.game_world = ''
    newInst.value.game_name = 'MyWorld'
  }
}

function fmtBytes(n: number): string {
  if (n >= 1024 ** 3) return `${(n / 1024 ** 3).toFixed(2)} GB`
  if (n >= 1024 ** 2) return `${(n / 1024 ** 2).toFixed(1)} MB`
  if (n >= 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${n} B`
}

async function loadAll() {
  clearErrors()
  const [st, sp, ads, list, au, ev] = await Promise.all([
    api<{ same_volume: boolean }>('/api/status'),
    api<SpaceReport>('/api/space'),
    api<AdapterInfo[]>('/api/adapters'),
    api<InstanceSummary[]>('/api/instances'),
    api<AuditEntry[]>('/api/audit'),
    api<EventEntry[]>('/api/events'),
  ])
  sameVolume.value = st.same_volume
  space.value = sp
  adapters.value = ads || []
  instances.value = list
  audits.value = au || []
  events.value = ev || []
  if (!initializedLanding.value) {
    initializedLanding.value = true
    if (list.length === 0) tab.value = 'wizard'
  }
  if (!selectedId.value || !list.some((i) => i.id === selectedId.value)) {
    selectedId.value = list[0]?.id || ''
  }
  if (selectedId.value) {
    const [snaps, rt] = await Promise.all([
      api<SnapshotItem[]>(`/api/instances/${selectedId.value}/snapshots`),
      api<RuntimeStatus>(`/api/instances/${selectedId.value}/runtime`).catch(() => null),
    ])
    snapshots.value = snaps
    runtimeInfo.value = rt
  } else {
    snapshots.value = []
    runtimeInfo.value = null
  }
}

async function onRefreshClick() {
  try {
    await loadAll()
  } catch (e) {
    setError('刷新控制台数据失败', e)
  }
}

async function onLogin() {
  clearErrors()
  try {
    user.value = await api('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username: loginUser.value, password: loginPass.value }),
    })
    loginPass.value = ''
    await loadAll()
  } catch (e) {
    setError('登录失败', e)
  }
}

async function onLogout() {
  try {
    await api('/api/auth/logout', { method: 'POST' })
    user.value = null
    instances.value = []
    clearErrors()
  } catch (e) {
    setError('退出登录失败', e)
  }
}

function openCreateDialog() {
  modalErr.value = null
  createDialog.value?.showModal()
}

async function onCreateInstance() {
  modalErr.value = null
  clearErrors()
  notice.value = ''
  try {
    const createdId = newInst.value.id.trim()
    await api('/api/instances', { method: 'POST', body: JSON.stringify({ ...newInst.value, id: createdId }) })
    createDialog.value?.close()
    showNotice(`已创建实例 ${createdId} 并自动分配不冲突端口。`)
    selectedId.value = createdId
    newInst.value = { id: '', display_name: '', game: '7dtd', game_world: 'Navezgane', game_name: 'MyWorld01' }
    await loadAll()
  } catch (e) {
    setModalError('创建实例失败', e)
  }
}

function switchTab(next: TabKey) {
  tab.value = next
  clearErrors()
  closeMobileNav()
}

function gameShortTag(game: string): string {
  if (game === 'tmodloader') return 'tML'
  if (game === 'tshock') return 'TS'
  if (game === '7dtd') return '7D'
  if (game === 'minecraft') return 'MC'
  return game
}

async function onSelectInstance(id: string, enterManage = false, subTab?: ManageSubTab) {
  selectedId.value = id
  giveTargetPlayer.value = ''
  notice.value = ''
  clearErrors()
  if (enterManage) tab.value = 'manage'
  if (subTab) manageTab.value = subTab
  closeMobileNav()
  try {
    const [snaps, rt] = await Promise.all([
      api<SnapshotItem[]>(`/api/instances/${id}/snapshots`),
      api<RuntimeStatus>(`/api/instances/${id}/runtime`).catch(() => null),
    ])
    snapshots.value = snaps
    runtimeInfo.value = rt
  } catch (e) {
    setError(`加载实例 ${id} 信息失败`, e)
  }
}

function onGiveToPlayer(playerId: string) {
  giveTargetPlayer.value = playerId
  manageTab.value = 'items'
}

async function onLifecycle(id: string, action: 'start' | 'stop' | 'restart') {
  const actionLabel = action === 'start' ? '启动' : action === 'stop' ? '停止' : '重启'
  clearErrors()
  notice.value = ''
  try {
    const r = await api<{ status: string; pid?: number; forced?: boolean }>(`/api/instances/${id}/${action}`, {
      method: 'POST',
    })
    showNotice(`实例 ${id} ${actionLabel} → ${r.status}${r.pid ? ` (PID ${r.pid})` : ''}${r.forced ? '（超时强杀）' : ''}。`)
    selectedId.value = id
    await loadAll()
    if (action === 'start' || action === 'restart') startStatusPoll(id)
  } catch (e) {
    setError(`实例 ${id} ${actionLabel}失败`, e)
  }
}

async function onCreateSnapshot() {
  if (!selectedId.value) return
  clearErrors()
  notice.value = ''
  try {
    const snap = await api<SnapshotItem>(`/api/instances/${selectedId.value}/snapshots`, { method: 'POST' })
    showNotice(`已生成全量快照 ${snap.dir_name}（${fmtBytes(snap.size_bytes)}，${snap.manifest.trigger_reason}）。`)
    await loadAll()
  } catch (e) {
    setError('创建快照失败', e)
  }
}

function askRollback(dirName: string) {
  pendingRollback.value = dirName
  rollbackDialog.value?.showModal()
}

async function onRollbackClose() {
  const dlg = rollbackDialog.value
  const choice = dlg?.returnValue ?? ''
  if (dlg) dlg.returnValue = ''
  if (choice !== 'confirm' || !selectedId.value || !pendingRollback.value) return
  clearErrors()
  try {
    const r = await api<{ prerollback_backup: string }>(`/api/instances/${selectedId.value}/rollback`, {
      method: 'POST',
      body: JSON.stringify({ dir_name: pendingRollback.value, confirm: true }),
    })
    showNotice(`已回滚到 ${pendingRollback.value}；回滚前已自动备份为 ${r.prerollback_backup}。`)
    await loadAll()
  } catch (e) {
    setError('回滚存档失败', e)
  }
}

function openEditWorld(inst: InstanceSummary) {
  modalErr.value = null
  editWorld.value = {
    id: inst.id,
    game: inst.game,
    game_world: inst.game_world,
    game_name: inst.game_name,
    old_world: inst.game_world,
    old_name: inst.game_name,
  }
  worldChangeNeedsConfirm.value = false
  worldDialog.value?.showModal()
}

async function submitWorldUpdate(confirmChange: boolean) {
  modalErr.value = null
  try {
    await api(`/api/instances/${editWorld.value.id}`, {
      method: 'PUT',
      body: JSON.stringify({
        game_world: editWorld.value.game_world,
        game_name: editWorld.value.game_name,
        confirm_world_change: confirmChange,
      }),
    })
    worldChangeNeedsConfirm.value = false
    worldDialog.value?.close()
    showNotice(`已更新实例 ${editWorld.value.id} 世界配置。`)
    await loadAll()
  } catch (e) {
    const err = e as Error & { status?: number }
    if (err.status === 409 && !confirmChange) {
      worldChangeNeedsConfirm.value = true
      return
    }
    setModalError('修改世界绑定失败', e)
  }
}

async function askDeleteInstance(id: string) {
  modalErr.value = null
  pendingDeleteId.value = id
  pendingDeleteServerDir.value = ''
  pendingDeleteSaveDir.value = ''
  deleteBackups.value = false
  deleteServerFiles.value = false
  deleteDialog.value?.showModal()
  try {
    const info = await api<{ server_dir?: string; save_dir?: string }>(`/api/instances/${encodeURIComponent(id)}`)
    pendingDeleteServerDir.value = info.server_dir || ''
    pendingDeleteSaveDir.value = info.save_dir || ''
  } catch {
    // Ignore if metadata already missing.
  }
}

async function confirmDeleteInstance() {
  const id = pendingDeleteId.value
  if (!id) return
  deleting.value = true
  modalErr.value = null
  clearErrors()
  try {
    const res = await api<{ deleted?: string[]; skipped?: string[] }>(
      `/api/instances/${encodeURIComponent(id)}?confirm=true&delete_backups=${deleteBackups.value ? 'true' : 'false'}&delete_server_files=${deleteServerFiles.value ? 'true' : 'false'}`,
      { method: 'DELETE' },
    )
    deleteDialog.value?.close()
    pendingDeleteId.value = ''
    if (wizardInstanceId.value === id) {
      wizardInstanceId.value = ''
      wizardKey.value++
      tab.value = 'overview'
    }
    if (selectedId.value === id) {
      selectedId.value = ''
      if (tab.value === 'manage') tab.value = 'overview'
    }
    const skipNote = res.skipped?.length ? `（部分路径已跳过：${res.skipped.join('；')}）` : ''
    showNotice(`已删除实例 ${id}。${skipNote}`)
    await loadAll()
  } catch (e) {
    setModalError(`删除实例 ${id} 失败`, e)
  } finally {
    deleting.value = false
  }
}

function openWizard(id = '') {
  wizardInstanceId.value = id
  wizardKey.value++
  tab.value = 'wizard'
  closeMobileNav()
}

function stopStatusPoll() {
  if (statusPollTimer !== null) {
    window.clearInterval(statusPollTimer)
    statusPollTimer = null
  }
}

function startStatusPoll(id: string) {
  stopStatusPoll()
  let tries = 0
  statusPollTimer = window.setInterval(async () => {
    tries++
    if (tries > 15) {
      stopStatusPoll()
      return
    }
    try {
      const rt = await api<RuntimeStatus>(`/api/instances/${id}/runtime`)
      runtimeInfo.value = rt
      if (rt.status !== 'starting') {
        stopStatusPoll()
        await loadAll()
      }
    } catch {
      stopStatusPoll()
    }
  }, 2000)
}

async function onWizardStarted(id: string) {
  selectedId.value = id
  tab.value = 'manage'
  await loadAll()
  startStatusPoll(id)
}

function onNotify(msg: string) {
  showNotice(msg)
}

function onError(msg: string) {
  notice.value = ''
  const idx = msg.indexOf('：')
  if (idx > 0 && idx <= 12) {
    setError(msg.slice(0, idx), msg.slice(idx + 1))
  } else {
    setError('操作失败', msg)
  }
}

onBeforeUnmount(() => {
  stopStatusPoll()
  if (toastTimer !== null) window.clearTimeout(toastTimer)
})

onMounted(async () => {
  try {
    user.value = await api('/api/auth/me')
    await loadAll()
  } catch {
    user.value = null
  } finally {
    checking.value = false
  }
})
</script>

<template>
  <div class="app-stage" :data-theme="activeTheme">
    <div v-if="checking" class="login-stage">
      <p class="muted">正在连接 RealmDeck…</p>
    </div>

    <div v-else-if="!user" class="login-stage">
      <main class="login-card">
        <div class="login-brand">
          <div class="brand-mark" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 2L3 7l9 5 9-5-9-5Z"/><path d="M3 17l9 5 9-5"/><path d="M3 12l9 5 9-5"/>
            </svg>
          </div>
          <h1>RealmDeck</h1>
        </div>
        <p class="login-sub">跨平台多游戏开服控制台 · 默认监听 127.0.0.1</p>
        <div v-if="errInfo" class="banner error error-card" role="alert">
          <div class="error-card-head">
            <strong>⚠ {{ errInfo.title }}<span v-if="errInfo.status" class="error-code">HTTP {{ errInfo.status }}</span></strong>
            <button type="button" class="ghost error-close" aria-label="关闭错误提示" @click="clearErrors">关闭</button>
          </div>
          <div class="error-card-msg">{{ errInfo.message }}</div>
          <div v-if="errInfo.hint" class="error-card-hint">排查建议：{{ errInfo.hint }}</div>
        </div>
        <form @submit.prevent="onLogin">
          <div class="field">
            <label for="login-user">用户名</label>
            <input id="login-user" v-model="loginUser" name="username" autocomplete="username" autocorrect="off" autocapitalize="none" spellcheck="false" required />
          </div>
          <div class="field">
            <label for="login-pass">密码</label>
            <input id="login-pass" v-model="loginPass" name="password" type="password" autocomplete="current-password" required />
          </div>
          <button type="submit" class="primary" style="width: 100%; margin-top: 0.35rem">登录控制台</button>
        </form>
      </main>
    </div>

    <div v-else class="console-layout">
      <!-- Desktop Persistent Navigation Rail -->
      <aside class="sidebar">
        <div class="sidebar-brand">
          <div class="brand-mark" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 2L3 7l9 5 9-5-9-5Z"/><path d="M3 17l9 5 9-5"/><path d="M3 12l9 5 9-5"/>
            </svg>
          </div>
          <div>
            <div class="brand-title">RealmDeck</div>
            <div class="brand-sub">{{ themeSubtitle }}</div>
          </div>
        </div>

        <nav aria-label="主导航">
          <div class="nav-section-title">控制台</div>
          <ul class="nav-list">
            <li v-for="t in tabItems" :key="t.key">
              <button
                :id="`tab-${t.key}`"
                type="button"
                class="nav-btn"
                :aria-current="tab === t.key ? 'page' : undefined"
                @click="switchTab(t.key)"
              >
                <svg v-if="t.key === 'overview'" width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>
                </svg>
                <svg v-else-if="t.key === 'manage'" width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <rect x="2" y="4" width="20" height="7" rx="2"/><rect x="2" y="13" width="20" height="7" rx="2"/><line x1="6" y1="7.5" x2="6.01" y2="7.5"/><line x1="6" y1="16.5" x2="6.01" y2="16.5"/>
                </svg>
                <svg v-else width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M12 5v14"/><path d="M5 12h14"/>
                </svg>
                <span>{{ t.label }}</span>
              </button>
            </li>
          </ul>
        </nav>

        <div v-if="instances.length > 0">
          <div class="nav-section-title">实例快捷切换（{{ instances.length }}）</div>
          <ul class="nav-list">
            <li v-for="inst in instances" :key="`side-${inst.id}`">
              <button
                type="button"
                class="nav-btn inst-rail-btn"
                :aria-current="tab === 'manage' && selectedId === inst.id ? 'page' : undefined"
                @click="onSelectInstance(inst.id, true)"
              >
                <span class="inst-rail-main">
                  <span class="status-dot" :data-state="inst.status" aria-hidden="true"></span>
                  <span class="inst-rail-name">{{ inst.id }}</span>
                </span>
                <span class="inst-rail-game">{{ gameShortTag(inst.game) }}</span>
              </button>
            </li>
          </ul>
        </div>

        <div class="sidebar-spacer"></div>

        <div class="sidebar-foot">
          <label class="theme-switch">
            <input type="checkbox" v-model="perGameTheme" />
            <span>按游戏切换实例风格</span>
          </label>
          <div v-if="sameVolume" class="sidebar-hint">
            存储提醒：存档与备份位于同盘符，建议定期跨盘备份并加入杀软白名单。
          </div>
          <div class="operator-row">
            <span class="muted operator-name" :title="`${user.username}（${user.role}）`">{{ user.username }}</span>
            <div class="row" style="gap: 0.25rem; flex-wrap: nowrap">
              <button type="button" class="ghost" style="padding: 0.25rem 0.45rem; min-block-size: 30px" @click="onRefreshClick" title="刷新数据">刷新</button>
              <button type="button" class="ghost" style="padding: 0.25rem 0.45rem; min-block-size: 30px" @click="onLogout">退出</button>
            </div>
          </div>
        </div>
      </aside>

      <!-- Mobile Popover Navigation -->
      <div id="mobile-nav-menu" ref="mobileMenu" class="mobile-nav-popover" popover="auto">
        <div class="nav-section-title">导航视图</div>
        <ul class="nav-list" style="margin-bottom: 0.9rem">
          <li v-for="t in tabItems" :key="`m-${t.key}`">
            <button type="button" class="nav-btn" :aria-current="tab === t.key ? 'page' : undefined" @click="switchTab(t.key)">
              <svg v-if="t.key === 'overview'" width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>
              </svg>
              <svg v-else-if="t.key === 'manage'" width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <rect x="2" y="4" width="20" height="7" rx="2"/><rect x="2" y="13" width="20" height="7" rx="2"/><line x1="6" y1="7.5" x2="6.01" y2="7.5"/><line x1="6" y1="16.5" x2="6.01" y2="16.5"/>
              </svg>
              <svg v-else width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M12 5v14"/><path d="M5 12h14"/>
              </svg>
              <span>{{ t.label }}</span>
            </button>
          </li>
        </ul>
        <template v-if="instances.length > 0">
          <div class="nav-section-title">切换实例</div>
          <ul class="nav-list" style="margin-bottom: 0.9rem">
            <li v-for="inst in instances" :key="`mside-${inst.id}`">
              <button type="button" class="nav-btn inst-rail-btn" :aria-current="tab === 'manage' && selectedId === inst.id ? 'page' : undefined" @click="onSelectInstance(inst.id, true)">
                <span class="inst-rail-main">
                  <span class="status-dot" :data-state="inst.status" aria-hidden="true"></span>
                  <span class="inst-rail-name">{{ inst.id }}</span>
                </span>
                <span class="inst-rail-game">{{ gameShortTag(inst.game) }}</span>
              </button>
            </li>
          </ul>
        </template>
        <div class="operator-row" style="border-top: 1px solid var(--border); padding-top: 0.65rem; flex-direction: column; align-items: stretch; gap: 0.5rem">
          <label class="theme-switch">
            <input type="checkbox" v-model="perGameTheme" />
            <span>按游戏切换实例风格</span>
          </label>
          <div class="operator-row">
            <span class="muted">{{ user.username }}</span>
            <div class="row">
              <button type="button" class="ghost" @click="onRefreshClick(); closeMobileNav()">刷新</button>
              <button type="button" class="ghost" @click="onLogout">退出</button>
            </div>
          </div>
        </div>
      </div>

      <!-- Main Operational Stage -->
      <main class="main-stage">
        <header class="stage-header">
          <div class="stage-title-wrap">
            <button
              type="button"
              class="mobile-menu-btn"
              popovertarget="mobile-nav-menu"
              popovertargetaction="toggle"
              aria-label="打开导航菜单"
            >菜单</button>

            <div v-if="tab === 'manage' && selectedInstance">
              <h1 class="stage-title">{{ selectedInstance.display_name || selectedInstance.id }}</h1>
              <div class="stage-meta">
                {{ selectedAdapter?.name || selectedInstance.game }} · {{ selectedInstance.version }}
                · {{ selectedInstance.status === 'running' ? '运行中' : selectedInstance.status === 'starting' ? '启动中' : '已停止' }}<template v-if="selectedInstance.pid"> (PID {{ selectedInstance.pid }})</template>
                <template v-if="runtimeInfo?.memory_mb"> · {{ runtimeInfo.memory_mb }} MB</template>
                · <code>{{ fmtPorts(selectedInstance.ports_json) }}</code>
              </div>
            </div>
            <div v-else-if="tab === 'manage'">
              <h1 class="stage-title">管理实例</h1>
              <div class="stage-meta">尚未选择实例 · 可在「我要开服」中创建或关联服务端</div>
            </div>
            <div v-else-if="tab === 'wizard'">
              <h1 class="stage-title">我要开服</h1>
              <div class="stage-meta">5 步分步部署与参数配置</div>
            </div>
            <div v-else>
              <h1 class="stage-title">总览</h1>
              <div class="stage-meta">托管实例 {{ instances.length }} 台 · 可用空间 {{ space ? fmtBytes(space.free_bytes) : '-' }}</div>
            </div>
          </div>

          <div class="row">
            <template v-if="tab === 'manage' && selectedInstance">
              <button
                v-if="selectedInstance.status === 'stopped'"
                type="button"
                class="primary"
                @click="onLifecycle(selectedInstance.id, 'start')"
              >启动服务器</button>
              <button
                v-else
                type="button"
                class="danger"
                @click="onLifecycle(selectedInstance.id, 'stop')"
              >停止服务器</button>
              <div class="btn-group">
                <button type="button" @click="onLifecycle(selectedInstance.id, 'restart')">重启</button>
                <button type="button" @click="openWizard(selectedInstance.id)">配置向导</button>
                <button type="button" @click="openEditWorld(selectedInstance)">改世界名</button>
                <button type="button" :disabled="selectedInstance.status !== 'stopped'" @click="askDeleteInstance(selectedInstance.id)">删除</button>
              </div>
            </template>
            <template v-else-if="tab === 'overview'">
              <button type="button" @click="openCreateDialog">快速新建</button>
              <button type="button" class="primary" @click="openWizard('')">+ 我要开服</button>
            </template>
          </div>
        </header>

        <div class="stage-content">
          <p v-if="space?.low_space" class="banner error" role="alert">
            磁盘剩余空间低于阈值（{{ fmtBytes(space.free_bytes) }}），已禁止启动新实例，请先清理旧快照或日志。
          </p>
          <p v-if="runtimeInfo?.pending_restart_reason" class="banner error" role="alert">
            守护提示（{{ selectedId }}）：{{ runtimeInfo.pending_restart_reason }}
            <button type="button" class="danger" style="margin-inline-start: 0.5rem" @click="onLifecycle(selectedId, 'restart')">人工确认重启</button>
          </p>
          <div v-if="errInfo" ref="errBox" class="banner error error-card" role="alert">
            <div class="error-card-head">
              <strong>⚠ {{ errInfo.title }}<span v-if="errInfo.status" class="error-code">HTTP {{ errInfo.status }}</span></strong>
              <div class="row" style="gap: 0.25rem; flex-wrap: nowrap">
                <button type="button" class="ghost error-close" @click="copyError(errInfo)">复制详情</button>
                <button type="button" class="ghost error-close" aria-label="关闭错误提示" @click="clearErrors">关闭</button>
              </div>
            </div>
            <div class="error-card-msg">{{ errInfo.message }}</div>
            <div v-if="errInfo.hint" class="error-card-hint">排查建议：{{ errInfo.hint }}</div>
          </div>

          <!-- Wizard View -->
          <LaunchWizard
            v-if="tab === 'wizard'"
            :key="wizardKey"
            :adapters="adapters"
            :existing-ids="instances.map((i) => i.id)"
            :resume-instance-id="wizardInstanceId"
            @notify="onNotify"
            @error="onError"
            @refresh="loadAll"
            @started="onWizardStarted"
            @request-delete="askDeleteInstance"
          />

          <!-- Overview View -->
          <section v-else-if="tab === 'overview'" aria-label="总览">
            <div class="grid" v-if="space">
              <div class="card">
                <div class="metric-label">磁盘剩余空间</div>
                <div class="metric">{{ fmtBytes(space.free_bytes) }}</div>
                <div v-if="space.volumes?.length" style="margin-top: 0.45rem; display: flex; flex-direction: column; gap: 0.2rem">
                  <div
                    v-for="v in space.volumes"
                    :key="v.path"
                    class="muted"
                    style="font-size: 0.75rem"
                    :style="v.low_space ? 'color: var(--danger)' : ''"
                  >
                    <code>{{ v.label }}</code> {{ fmtBytes(v.free_bytes) }} · {{ v.instances.join(', ') }}
                  </div>
                </div>
              </div>
              <div class="card">
                <div class="metric-label">托管实例数</div>
                <div class="metric">{{ instances.length }}</div>
              </div>
              <div class="card">
                <div class="metric-label">程序与存档占用</div>
                <div class="metric">{{ fmtBytes(space.breakdown.instances_bytes) }}</div>
              </div>
              <div class="card">
                <div class="metric-label">快照 / 日志占用</div>
                <div class="metric">{{ fmtBytes(space.breakdown.backups_bytes) }} · {{ fmtBytes(space.breakdown.logs_bytes) }}</div>
              </div>
            </div>

            <div class="card card-flush" style="margin-bottom: 1.25rem">
              <div class="card-head">
                <h2>实例列表</h2>
                <span class="muted">端口由游戏适配器自动错开分配</span>
              </div>
              <div tabindex="0" role="region" aria-labelledby="inst-caption" class="table-wrapper">
                <table>
                  <caption id="inst-caption" class="visually-hidden">实例总览列表</caption>
                  <thead>
                    <tr><th>ID</th><th>游戏</th><th>世界 / 存档</th><th>端口</th><th>状态</th><th>操作</th></tr>
                  </thead>
                  <tbody>
                    <tr v-if="instances.length === 0"><td colspan="6" class="muted">暂无实例，点击右上角「+ 我要开服」创建。</td></tr>
                    <tr v-for="inst in instances" :key="inst.id">
                      <th>{{ inst.id }}</th>
                      <td data-label="游戏">
                        <span class="pill game-chip" :data-game="inst.game">{{ inst.game === '7dtd' ? '☣ 7DTD' : inst.game === 'tshock' ? '🌲 TShock' : inst.game === 'tmodloader' ? '🌿 tModLoader' : inst.game === 'minecraft' ? '⛏ Minecraft' : inst.game }}</span>
                        <span class="muted"> {{ inst.version }}</span>
                      </td>
                      <td data-label="世界">{{ inst.game_world || '-' }} / {{ inst.game_name || '-' }}</td>
                      <td data-label="端口"><code>{{ fmtPorts(inst.ports_json) }}</code></td>
                      <td data-label="状态">
                        <span class="pill">
                          <span class="status-dot" :data-state="inst.status" aria-hidden="true"></span>
                          {{ inst.status }}<template v-if="inst.pid"> ({{ inst.pid }})</template>
                        </span>
                      </td>
                      <td data-label="操作" class="row">
                        <button type="button" class="primary" @click="onSelectInstance(inst.id, true)">进入管理</button>
                        <div class="btn-group">
                          <button type="button" @click="onLifecycle(inst.id, inst.status === 'stopped' ? 'start' : 'stop')">{{ inst.status === 'stopped' ? '启动' : '停服' }}</button>
                          <button type="button" @click="openWizard(inst.id)">向导</button>
                          <button type="button" @click="openEditWorld(inst)">世界</button>
                          <button type="button" :disabled="inst.status !== 'stopped'" @click="askDeleteInstance(inst.id)">删除</button>
                        </div>
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>

            <div class="card card-flush">
              <div class="card-head">
                <h2>监控日志</h2>
                <div class="seg-control" role="tablist" aria-label="日志视图">
                  <button type="button" role="tab" :aria-selected="overviewLogTab === 'events'" @click="overviewLogTab = 'events'">
                    运行事件（{{ events.length }}）
                  </button>
                  <button type="button" role="tab" :aria-selected="overviewLogTab === 'audit'" @click="overviewLogTab = 'audit'">
                    审计日志（{{ audits.length }}）
                  </button>
                </div>
              </div>
              <div v-if="overviewLogTab === 'events'" tabindex="0" role="region" aria-label="全局运行事件" class="table-wrapper">
                <table class="event-table">
                  <thead>
                    <tr><th class="col-time">时间</th><th class="col-inst">实例</th><th class="col-type">事件类型</th><th class="col-detail">详情</th></tr>
                  </thead>
                  <tbody>
                    <tr v-if="events.length === 0"><td colspan="4" class="muted">暂无事件记录。</td></tr>
                    <tr v-for="ev in events" :key="ev.id">
                      <td data-label="时间" class="cell-time" :title="ev.created_at">{{ fmtTime(ev.created_at) }}</td>
                      <td data-label="实例" class="cell-nowrap">{{ ev.instance_id }}</td>
                      <td data-label="类型" class="cell-nowrap"><code>{{ ev.event_type }}</code></td>
                      <td data-label="详情" class="cell-wrap">{{ ev.message }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
              <div v-else tabindex="0" role="region" aria-label="高危操作审计日志" class="table-wrapper">
                <table class="audit-table">
                  <thead>
                    <tr><th class="col-time">时间</th><th class="col-actor">操作人</th><th class="col-action">动作</th><th class="col-target">对象</th><th class="col-summary">摘要</th><th class="col-result">结果</th></tr>
                  </thead>
                  <tbody>
                    <tr v-if="audits.length === 0"><td colspan="6" class="muted">暂无审计记录。</td></tr>
                    <tr v-for="a in audits" :key="a.ID">
                      <td data-label="时间" class="cell-time" :title="a.CreatedAt">{{ fmtTime(a.CreatedAt) }}</td>
                      <td data-label="操作人" class="cell-nowrap">{{ a.Actor }}</td>
                      <td data-label="动作" class="cell-nowrap"><code>{{ a.Action }}</code></td>
                      <td data-label="对象" class="cell-nowrap" :title="a.Target">{{ a.Target }}</td>
                      <td data-label="摘要" class="cell-wrap" :title="a.ParamsSummary">{{ a.ParamsSummary }}</td>
                      <td data-label="结果" class="cell-nowrap">
                        <span class="pill result-pill" :data-result="a.Result">{{ a.Result }}</span>
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>
          </section>

          <!-- Instance Workspace View -->
          <section v-else-if="tab === 'manage'" aria-label="实例管理">
            <div v-if="!selectedInstance" class="card">
              <h2>尚未创建任何实例</h2>
              <p class="section-desc">通过分步向导安装服务端或直接关联本机已有服务端目录后，即可在此管理玩家、物品、模组与快照。</p>
              <button type="button" class="primary" @click="openWizard('')">前往我要开服</button>
            </div>

            <template v-else>
              <div class="subnav-tabs" role="tablist" aria-label="实例功能面板">
                <button
                  v-for="st in manageSubTabs"
                  :key="st.key"
                  :id="`subtab-${st.key}`"
                  type="button"
                  role="tab"
                  :aria-selected="manageTab === st.key"
                  @click="manageTab = st.key"
                >{{ st.label }}</button>
              </div>

              <div v-if="manageTab === 'snapshots'" role="tabpanel" aria-labelledby="subtab-snapshots">
                <div class="card card-flush">
                  <div class="card-head">
                    <div>
                      <h2>存档快照</h2>
                      <div class="muted">回滚前会自动生成 <code>prerollback_*</code> 保护备份</div>
                    </div>
                    <button type="button" class="primary" @click="onCreateSnapshot">立即创建快照</button>
                  </div>
                  <div tabindex="0" role="region" aria-labelledby="snap-caption" class="table-wrapper">
                    <table>
                      <caption id="snap-caption" class="visually-hidden">存档快照列表</caption>
                      <thead>
                        <tr><th>目录（UTC）</th><th>触发方式</th><th>包含世界</th><th>大小</th><th>操作</th></tr>
                      </thead>
                      <tbody>
                        <tr v-if="snapshots.length === 0"><td colspan="5" class="muted">当前实例暂无快照。</td></tr>
                        <tr v-for="sn in snapshots" :key="sn.dir_name">
                          <th>{{ sn.dir_name }}</th>
                          <td data-label="触发方式">{{ sn.manifest.trigger_reason }}</td>
                          <td data-label="包含世界">{{ sn.manifest.worlds?.join(', ') || '-' }}</td>
                          <td data-label="大小">{{ fmtBytes(sn.size_bytes) }}</td>
                          <td data-label="操作"><button type="button" class="danger" @click="askRollback(sn.dir_name)">回滚至此</button></td>
                        </tr>
                      </tbody>
                    </table>
                  </div>
                </div>
              </div>

              <div v-else role="tabpanel" :aria-labelledby="`subtab-${manageTab}`">
                <InstanceOps
                  :instance-id="selectedInstance.id"
                  :tab="manageTab"
                  :features="selectedFeatures"
                  :initial-give-player="giveTargetPlayer"
                  @notify="onNotify"
                  @error="onError"
                  @refresh="loadAll"
                  @give-to-player="onGiveToPlayer"
                />
              </div>
            </template>
          </section>
        </div>
      </main>

      <div v-if="notice" class="toast" role="status" aria-live="polite">
        <span>{{ notice }}</span>
        <button type="button" class="ghost" style="min-block-size: 28px; padding: 0.15rem 0.45rem" aria-label="关闭通知" @click="notice = ''">×</button>
      </div>

      <dialog ref="createDialog" aria-labelledby="create-title" @close="modalErr = null">
        <h1 id="create-title">新建实例</h1>
        <div v-if="modalErr" class="banner error error-card" role="alert">
          <div class="error-card-head"><strong>⚠ {{ modalErr.title }}<span v-if="modalErr.status" class="error-code">HTTP {{ modalErr.status }}</span></strong></div>
          <div class="error-card-msg">{{ modalErr.message }}</div>
          <div v-if="modalErr.hint" class="error-card-hint">排查建议：{{ modalErr.hint }}</div>
        </div>
        <form @submit.prevent="onCreateInstance">
          <div class="field">
            <label for="new-id">不可变短 ID（小写字母/数字/-/_）*</label>
            <input id="new-id" v-model="newInst.id" name="id" required autofocus autocorrect="off" autocapitalize="none" spellcheck="false" />
          </div>
          <div class="field">
            <label for="new-name">显示名称</label>
            <input id="new-name" v-model="newInst.display_name" name="display_name" />
          </div>
          <div class="field">
            <label for="new-game">游戏适配器</label>
            <select id="new-game" v-model="newInst.game" name="game" @change="onNewGameChange">
              <option v-if="adapters.length === 0" value="7dtd">七日杀 (7dtd)</option>
              <option v-for="a in adapters" :key="a.id" :value="a.id">{{ a.name }}</option>
            </select>
          </div>
          <div v-if="newInst.game === '7dtd'" class="field">
            <label for="new-world">GameWorld</label>
            <input id="new-world" v-model="newInst.game_world" name="game_world" />
          </div>
          <div class="field">
            <label for="new-save">{{ newInst.game === '7dtd' ? 'GameName' : '世界名（.wld 可省略）' }}</label>
            <input id="new-save" v-model="newInst.game_name" name="game_name" />
          </div>
          <div class="row" style="justify-content: flex-end">
            <button type="button" @click="createDialog?.close()">取消</button>
            <button type="submit" class="primary">创建并自动分配端口</button>
          </div>
        </form>
      </dialog>

      <dialog ref="worldDialog" aria-labelledby="world-title" @close="modalErr = null">
        <h1 id="world-title">修改世界绑定（{{ editWorld.id }}）</h1>
        <div v-if="modalErr" class="banner error error-card" role="alert">
          <div class="error-card-head"><strong>⚠ {{ modalErr.title }}<span v-if="modalErr.status" class="error-code">HTTP {{ modalErr.status }}</span></strong></div>
          <div class="error-card-msg">{{ modalErr.message }}</div>
          <div v-if="modalErr.hint" class="error-card-hint">排查建议：{{ modalErr.hint }}</div>
        </div>
        <form @submit.prevent="submitWorldUpdate(worldChangeNeedsConfirm)">
          <div v-if="editWorld.game === '7dtd'" class="field">
            <label for="edit-world">GameWorld</label>
            <input id="edit-world" v-model="editWorld.game_world" name="game_world" autofocus @input="worldChangeNeedsConfirm = false" />
          </div>
          <div class="field">
            <label for="edit-save">{{ editWorld.game === '7dtd' ? 'GameName' : '世界名称（.wld 可省略）' }}</label>
            <input id="edit-save" v-model="editWorld.game_name" name="game_name" @input="worldChangeNeedsConfirm = false" />
          </div>
          <p v-if="worldChangeNeedsConfirm" class="banner error" role="alert">
            检测到世界绑定变更：<code>{{ editWorld.old_world }}/{{ editWorld.old_name }}</code> → <code>{{ editWorld.game_world }}/{{ editWorld.game_name }}</code>，可能导致看不到旧存档。
          </p>
          <div class="row" style="justify-content: flex-end">
            <button type="button" @click="worldChangeNeedsConfirm = false; worldDialog?.close()">取消</button>
            <button type="submit" :class="worldChangeNeedsConfirm ? 'danger' : 'primary'">{{ worldChangeNeedsConfirm ? '确认变更并保存' : '保存' }}</button>
          </div>
        </form>
      </dialog>

      <dialog ref="rollbackDialog" aria-labelledby="rb-title" @close="onRollbackClose">
        <h1 id="rb-title">确认回滚存档？</h1>
        <p class="muted">将回滚 <strong>{{ selectedId }}</strong> 到 <code>{{ pendingRollback }}</code>。系统会先自动备份当前存档为 <code>prerollback_*</code>。</p>
        <form method="dialog" class="row" style="justify-content: flex-end">
          <button value="cancel" autofocus>取消</button>
          <button value="confirm" class="danger">确认回滚</button>
        </form>
      </dialog>

      <dialog ref="deleteDialog" aria-labelledby="del-inst-title" @close="modalErr = null">
        <h1 id="del-inst-title">确认删除实例？</h1>
        <div v-if="modalErr" class="banner error error-card" role="alert">
          <div class="error-card-head"><strong>⚠ {{ modalErr.title }}<span v-if="modalErr.status" class="error-code">HTTP {{ modalErr.status }}</span></strong></div>
          <div class="error-card-msg">{{ modalErr.message }}</div>
          <div v-if="modalErr.hint" class="error-card-hint">排查建议：{{ modalErr.hint }}</div>
        </div>
        <p class="muted">
          将移除实例 <strong>{{ pendingDeleteId }}</strong> 的配置、索引与默认实例目录。
        </p>
        <div style="display: flex; flex-direction: column; gap: 0.55rem; margin-bottom: 1rem">
          <label class="theme-switch">
            <input type="checkbox" v-model="deleteBackups" />
            <span>同时删除该实例的历史备份快照</span>
          </label>
          <label class="theme-switch" style="color: var(--danger)">
            <input type="checkbox" v-model="deleteServerFiles" />
            <span>同时删除服务端与存档全部文件（高危，不可恢复）</span>
          </label>
          <div v-if="deleteServerFiles" class="banner error" style="margin: 0.25rem 0 0; font-size: 0.8125rem">
            将永久删除：<br />
            <code v-if="pendingDeleteServerDir">{{ pendingDeleteServerDir }}</code><br v-if="pendingDeleteServerDir && pendingDeleteSaveDir" />
            <code v-if="pendingDeleteSaveDir">{{ pendingDeleteSaveDir }}</code>
          </div>
        </div>
        <div class="row" style="justify-content: flex-end">
          <button type="button" :disabled="deleting" @click="deleteDialog?.close()">取消</button>
          <button type="button" class="danger" :disabled="deleting" @click="confirmDeleteInstance">
            {{ deleting ? '删除中…' : '确认删除' }}
          </button>
        </div>
      </dialog>
    </div>
  </div>
</template>
