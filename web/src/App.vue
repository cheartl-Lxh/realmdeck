<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from './api'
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
type ManageSubTab = 'snapshots' | 'players' | 'items' | 'mods' | 'commands'

const user = ref<{ username: string; role: string } | null>(null)
const checking = ref(true)
const tab = ref<TabKey>('overview')
const overviewLogTab = ref<'events' | 'audit'>('events')
const manageTab = ref<ManageSubTab>('snapshots')
const giveTargetPlayer = ref('')
const notice = ref('')
const errMsg = ref('')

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

const createDialog = ref<HTMLDialogElement | null>(null)
const rollbackDialog = ref<HTMLDialogElement | null>(null)
const worldDialog = ref<HTMLDialogElement | null>(null)

const newInst = ref({ id: '', display_name: '', game: '7dtd', game_world: 'Navezgane', game_name: 'MyWorld01' })
const pendingRollback = ref('')
const editWorld = ref({ id: '', game_world: '', game_name: '', old_world: '', old_name: '' })
const worldChangeNeedsConfirm = ref(false)

const tabItems = computed<{ key: TabKey; label: string }[]>(() => [
  { key: 'overview', label: '总览' },
  { key: 'manage', label: selectedId.value ? `管理实例（${selectedId.value}）` : '管理实例' },
  { key: 'wizard', label: '我要开服' },
])

const selectedInstance = computed(() => instances.value.find((i) => i.id === selectedId.value) || null)
const selectedAdapter = computed(() =>
  selectedInstance.value ? adapters.value.find((a) => a.id === selectedInstance.value!.game) || null : null,
)
const selectedFeatures = computed<FeatureSpec>(() => selectedAdapter.value?.features || {})
const activeTheme = computed(() => {
  if (tab.value === 'manage' && selectedInstance.value) {
    return selectedFeatures.value.theme || selectedInstance.value.game || 'lobby'
  }
  return 'lobby'
})
const themeBadge = computed(() => {
  if (activeTheme.value === '7dtd') return '☣ 血月废土终端 · 7 Days to Die'
  if (activeTheme.value === 'tshock') return '🌲 晶洞翠绿秘境 · Terraria / TShock'
  return '✦ 星际指挥大厅 · 多游戏开服控制台'
})
const manageSubTabs = computed<{ key: ManageSubTab; label: string }[]>(() => {
  const f = selectedFeatures.value
  const list: { key: ManageSubTab; label: string }[] = []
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
  errMsg.value = ''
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
  }
}

async function onLogin() {
  errMsg.value = ''
  try {
    user.value = await api('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username: loginUser.value, password: loginPass.value }),
    })
    loginPass.value = ''
    await loadAll()
  } catch (e) {
    errMsg.value = (e as Error).message
  }
}

async function onLogout() {
  await api('/api/auth/logout', { method: 'POST' })
  user.value = null
  instances.value = []
}

async function onCreateInstance() {
  errMsg.value = ''
  notice.value = ''
  try {
    await api('/api/instances', { method: 'POST', body: JSON.stringify(newInst.value) })
    createDialog.value?.close()
    notice.value = `已创建实例 ${newInst.value.id} 并自动分配不冲突端口。`
    selectedId.value = newInst.value.id
    newInst.value = { id: '', display_name: '', game: '7dtd', game_world: 'Navezgane', game_name: 'MyWorld01' }
    await loadAll()
  } catch (e) {
    errMsg.value = (e as Error).message
  }
}

async function onSelectInstance(id: string, enterManage = false, subTab?: ManageSubTab) {
  selectedId.value = id
  giveTargetPlayer.value = ''
  notice.value = ''
  errMsg.value = ''
  if (enterManage) tab.value = 'manage'
  if (subTab) manageTab.value = subTab
  const [snaps, rt] = await Promise.all([
    api<SnapshotItem[]>(`/api/instances/${id}/snapshots`),
    api<RuntimeStatus>(`/api/instances/${id}/runtime`).catch(() => null),
  ])
  snapshots.value = snaps
  runtimeInfo.value = rt
}

function onGiveToPlayer(playerId: string) {
  giveTargetPlayer.value = playerId
  manageTab.value = 'items'
}

async function onLifecycle(id: string, action: 'start' | 'stop' | 'restart') {
  errMsg.value = ''
  notice.value = ''
  try {
    const r = await api<{ status: string; pid?: number; forced?: boolean }>(`/api/instances/${id}/${action}`, {
      method: 'POST',
    })
    notice.value = `实例 ${id} ${action} → ${r.status}${r.pid ? ` (PID ${r.pid})` : ''}${r.forced ? '（超时强杀）' : ''}。`
    selectedId.value = id
    await loadAll()
    if (action === 'start' || action === 'restart') startStatusPoll(id)
  } catch (e) {
    errMsg.value = (e as Error).message
  }
}

async function onCreateSnapshot() {
  if (!selectedId.value) return
  errMsg.value = ''
  notice.value = ''
  try {
    const snap = await api<SnapshotItem>(`/api/instances/${selectedId.value}/snapshots`, { method: 'POST' })
    notice.value = `已生成全量快照 ${snap.dir_name}（${fmtBytes(snap.size_bytes)}，${snap.manifest.trigger_reason}）。`
    await loadAll()
  } catch (e) {
    errMsg.value = (e as Error).message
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
  errMsg.value = ''
  try {
    const r = await api<{ prerollback_backup: string }>(`/api/instances/${selectedId.value}/rollback`, {
      method: 'POST',
      body: JSON.stringify({ dir_name: pendingRollback.value, confirm: true }),
    })
    notice.value = `已回滚到 ${pendingRollback.value}；回滚前已自动备份为 ${r.prerollback_backup}。`
    await loadAll()
  } catch (e) {
    errMsg.value = (e as Error).message
  }
}

function openEditWorld(inst: InstanceSummary) {
  editWorld.value = {
    id: inst.id,
    game_world: inst.game_world,
    game_name: inst.game_name,
    old_world: inst.game_world,
    old_name: inst.game_name,
  }
  worldChangeNeedsConfirm.value = false
  worldDialog.value?.showModal()
}

async function submitWorldUpdate(confirmChange: boolean) {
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
    notice.value = `已更新实例 ${editWorld.value.id} 世界配置。`
    await loadAll()
  } catch (e) {
    const err = e as Error & { status?: number }
    if (err.status === 409 && !confirmChange) {
      worldChangeNeedsConfirm.value = true
      return
    }
    errMsg.value = err.message
  }
}

function openWizard(id = '') {
  wizardInstanceId.value = id
  wizardKey.value++
  tab.value = 'wizard'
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
  errMsg.value = ''
  notice.value = msg
}

function onError(msg: string) {
  notice.value = ''
  errMsg.value = msg
}

onBeforeUnmount(stopStatusPoll)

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
  <main class="shell">
    <p v-if="checking" class="muted">正在连接 RealmDeck…</p>

    <section v-else-if="!user" class="card login-wrap">
      <h1>RealmDeck 登录</h1>
      <p class="banner">管理端口默认仅监听 <code>127.0.0.1</code>，切勿直接映射到公网。</p>
      <p v-if="errMsg" class="banner error" role="alert">{{ errMsg }}</p>
      <form @submit.prevent="onLogin">
        <div class="field">
          <label for="login-user">用户名</label>
          <input id="login-user" v-model="loginUser" name="username" autocomplete="username" autocorrect="off" autocapitalize="none" spellcheck="false" required />
        </div>
        <div class="field">
          <label for="login-pass">密码</label>
          <input id="login-pass" v-model="loginPass" name="password" type="password" autocomplete="current-password" required />
        </div>
        <button type="submit" class="primary">登录控制台</button>
      </form>
    </section>

    <template v-else>
      <header class="topbar">
        <div class="brand">
          <h1>RealmDeck</h1>
          <span class="pill theme-badge">{{ themeBadge }}</span>
        </div>
        <div class="row">
          <button type="button" class="primary" @click="openWizard('')">+ 我要开服</button>
          <span class="muted">{{ user.username }}（{{ user.role }}）</span>
          <button type="button" @click="loadAll">刷新</button>
          <button type="button" @click="onLogout">退出</button>
        </div>
      </header>

      <p v-if="space?.low_space" class="banner error" role="alert">磁盘剩余空间低于阈值（{{ fmtBytes(space.free_bytes) }}），已禁止启动新实例，请先清理旧快照或日志。</p>
      <p v-if="runtimeInfo?.pending_restart_reason" class="banner error" role="alert">
        守护提示（{{ selectedId }}）：{{ runtimeInfo.pending_restart_reason }}
        <button type="button" class="danger" style="margin-inline-start: 0.5rem" @click="onLifecycle(selectedId, 'restart')">人工确认重启</button>
      </p>
      <p v-if="sameVolume" class="banner">提示：存档与备份目录似乎位于同一盘符，建议定期拷贝至其他物理盘；同时请将 <code>data</code> 与存档目录加入杀毒软件白名单。</p>
      <p v-if="errMsg" class="banner error" role="alert">{{ errMsg }}</p>
      <p v-if="notice" class="banner" role="status" aria-live="polite">{{ notice }}</p>

      <div class="tablist" role="tablist" aria-label="控制台视图">
        <button
          v-for="t in tabItems"
          :key="t.key"
          :id="`tab-${t.key}`"
          type="button"
          role="tab"
          :aria-selected="tab === t.key"
          @click="tab = t.key"
        >{{ t.label }}</button>
      </div>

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
      />

      <section v-else-if="tab === 'overview'" role="tabpanel" aria-labelledby="tab-overview">
        <div class="grid" v-if="space">
          <div class="card"><div class="muted">磁盘剩余空间</div><div class="metric">{{ fmtBytes(space.free_bytes) }}</div></div>
          <div class="card"><div class="muted">实例总数</div><div class="metric">{{ instances.length }}</div></div>
          <div class="card"><div class="muted">实例程序与存档</div><div class="metric">{{ fmtBytes(space.breakdown.instances_bytes) }}</div></div>
          <div class="card"><div class="muted">快照备份 / 日志</div><div class="metric">{{ fmtBytes(space.breakdown.backups_bytes) }} · {{ fmtBytes(space.breakdown.logs_bytes) }}</div></div>
        </div>
        <div class="row" style="margin-bottom: 0.75rem">
          <button type="button" class="primary" @click="openWizard('')">我要开服（分步向导）</button>
          <button type="button" @click="createDialog?.showModal()">快速新建实例</button>
        </div>
        <div tabindex="0" role="region" aria-labelledby="inst-caption" class="table-wrapper" style="margin-bottom: 1rem">
          <table>
            <caption id="inst-caption">实例总览（点击“进入管理”打开该游戏专属控制台）</caption>
            <thead>
              <tr><th>ID</th><th>游戏</th><th>世界 / 存档名</th><th>端口</th><th>状态</th><th>操作</th></tr>
            </thead>
            <tbody>
              <tr v-if="instances.length === 0"><td colspan="6" class="muted">暂无实例，点击“我要开服”创建。</td></tr>
              <tr v-for="inst in instances" :key="inst.id">
                <th>{{ inst.id }}</th>
                <td data-label="游戏">
                  <span class="pill game-chip" :data-game="inst.game">{{ inst.game === '7dtd' ? '☣ 7DTD' : inst.game === 'tshock' ? '🌲 TShock' : inst.game }}</span>
                  <span class="muted"> · {{ inst.version }}</span>
                </td>
                <td data-label="世界">{{ inst.game_world || '-' }} / {{ inst.game_name || '-' }}</td>
                <td data-label="端口"><code>{{ fmtPorts(inst.ports_json) }}</code></td>
                <td data-label="状态"><span class="pill">{{ inst.status === 'running' ? '● ' : '○ ' }}{{ inst.status }}<template v-if="inst.pid"> ({{ inst.pid }})</template></span></td>
                <td data-label="操作" class="row">
                  <button type="button" class="primary" @click="onSelectInstance(inst.id, true)">进入管理</button>
                  <button type="button" @click="onLifecycle(inst.id, 'start')">启动</button>
                  <button type="button" @click="onLifecycle(inst.id, 'stop')">停服</button>
                  <button type="button" @click="openWizard(inst.id)">配置向导</button>
                  <button type="button" @click="openEditWorld(inst)">改世界名</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <div class="card">
          <div class="row" style="justify-content: space-between; margin-bottom: 0.75rem">
            <div class="row" role="tablist" aria-label="日志视图">
              <button type="button" role="tab" :aria-selected="overviewLogTab === 'events'" :class="overviewLogTab === 'events' ? 'primary' : ''" @click="overviewLogTab = 'events'">
                全局运行事件与哨兵（{{ events.length }}）
              </button>
              <button type="button" role="tab" :aria-selected="overviewLogTab === 'audit'" :class="overviewLogTab === 'audit' ? 'primary' : ''" @click="overviewLogTab = 'audit'">
                高危操作审计日志（{{ audits.length }}）
              </button>
            </div>
          </div>

          <div v-if="overviewLogTab === 'events'" tabindex="0" role="region" aria-labelledby="event-caption" class="table-wrapper">
            <table>
              <caption id="event-caption" class="visually-hidden">全局运行事件与哨兵记录</caption>
              <thead>
                <tr><th>时间</th><th>实例</th><th>事件类型</th><th>详情</th></tr>
              </thead>
              <tbody>
                <tr v-if="events.length === 0"><td colspan="4" class="muted">暂无事件记录。</td></tr>
                <tr v-for="ev in events" :key="ev.id">
                  <th>{{ ev.created_at }}</th>
                  <td data-label="实例">{{ ev.instance_id }}</td>
                  <td data-label="类型"><code>{{ ev.event_type }}</code></td>
                  <td data-label="详情">{{ ev.message }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <div v-else tabindex="0" role="region" aria-labelledby="audit-caption" class="table-wrapper">
            <table>
              <caption id="audit-caption" class="visually-hidden">高危操作审计日志</caption>
              <thead>
                <tr><th>时间</th><th>操作人</th><th>动作</th><th>对象</th><th>摘要</th><th>结果</th></tr>
              </thead>
              <tbody>
                <tr v-for="a in audits" :key="a.ID">
                  <th>{{ a.CreatedAt }}</th>
                  <td data-label="操作人">{{ a.Actor }}</td>
                  <td data-label="动作">{{ a.Action }}</td>
                  <td data-label="对象">{{ a.Target }}</td>
                  <td data-label="摘要">{{ a.ParamsSummary }}</td>
                  <td data-label="结果">{{ a.Result }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </section>

      <section v-else-if="tab === 'manage'" role="tabpanel" aria-labelledby="tab-manage">
        <div v-if="!selectedInstance" class="card">
          <p class="muted" style="margin: 0 0 0.75rem">暂无可管理的实例，请先通过「我要开服」创建服务器。</p>
          <button type="button" class="primary" @click="openWizard('')">前往我要开服</button>
        </div>

        <template v-else>
          <div class="card hero-panel" style="margin-bottom: 1rem">
            <div class="row" style="justify-content: space-between; margin-bottom: 0.5rem">
              <div class="row">
                <label for="manage-inst-select" class="inline-field">切换实例
                  <select id="manage-inst-select" v-model="selectedId" @change="onSelectInstance(selectedId, true)">
                    <option v-for="inst in instances" :key="inst.id" :value="inst.id">{{ inst.id }} ({{ inst.game }})</option>
                  </select>
                </label>
                <span class="pill">{{ selectedAdapter?.name || selectedInstance.game }} · {{ selectedInstance.version }}</span>
                <span class="pill">{{ selectedInstance.status === 'running' ? '● ' : '○ ' }}{{ selectedInstance.status }}<template v-if="selectedInstance.pid"> · PID {{ selectedInstance.pid }}</template></span>
                <span v-if="runtimeInfo?.memory_mb" class="pill">内存 {{ runtimeInfo.memory_mb }} MB</span>
              </div>
              <div class="row">
                <button type="button" class="primary" @click="onLifecycle(selectedInstance.id, 'start')">启动</button>
                <button type="button" @click="onLifecycle(selectedInstance.id, 'stop')">停服</button>
                <button type="button" @click="onLifecycle(selectedInstance.id, 'restart')">重启</button>
                <button type="button" @click="openWizard(selectedInstance.id)">配置向导</button>
                <button type="button" @click="openEditWorld(selectedInstance)">改世界名</button>
                <button type="button" @click="tab = 'overview'">返回总览</button>
              </div>
            </div>
            <div class="muted">
              世界：<code>{{ selectedInstance.game_world || '-' }} / {{ selectedInstance.game_name || '-' }}</code>
              · 端口：<code>{{ fmtPorts(selectedInstance.ports_json) }}</code>
            </div>
          </div>

          <div class="workspace-layout">
            <aside class="workspace-rail">
              <div class="tablist rail-tabs" role="tablist" aria-label="实例功能面板">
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
            </aside>

            <div class="workspace-body">
              <div v-if="manageTab === 'snapshots'" role="tabpanel" aria-labelledby="subtab-snapshots">
                <div class="row" style="margin-bottom: 0.75rem">
                  <button type="button" class="primary" @click="onCreateSnapshot">立即创建快照</button>
                </div>
                <div tabindex="0" role="region" aria-labelledby="snap-caption" class="table-wrapper">
                  <table>
                    <caption id="snap-caption">存档快照（回滚前会自动生成 prerollback 备份）</caption>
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
            </div>
          </div>
        </template>
      </section>

      <dialog ref="createDialog" aria-labelledby="create-title">
        <h1 id="create-title">新建实例</h1>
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
          <div class="row">
            <button type="button" @click="createDialog?.close()">取消</button>
            <button type="submit" class="primary">创建并自动分配端口</button>
          </div>
        </form>
      </dialog>

      <dialog ref="worldDialog" aria-labelledby="world-title">
        <h1 id="world-title">修改世界绑定（{{ editWorld.id }}）</h1>
        <form @submit.prevent="submitWorldUpdate(worldChangeNeedsConfirm)">
          <div class="field">
            <label for="edit-world">GameWorld</label>
            <input id="edit-world" v-model="editWorld.game_world" name="game_world" autofocus @input="worldChangeNeedsConfirm = false" />
          </div>
          <div class="field">
            <label for="edit-save">GameName</label>
            <input id="edit-save" v-model="editWorld.game_name" name="game_name" @input="worldChangeNeedsConfirm = false" />
          </div>
          <p v-if="worldChangeNeedsConfirm" class="banner error" role="alert">
            检测到世界绑定变更：<code>{{ editWorld.old_world }}/{{ editWorld.old_name }}</code> → <code>{{ editWorld.game_world }}/{{ editWorld.game_name }}</code>，可能导致看不到旧存档。
          </p>
          <div class="row">
            <button type="button" @click="worldChangeNeedsConfirm = false; worldDialog?.close()">取消</button>
            <button type="submit" :class="worldChangeNeedsConfirm ? 'danger' : 'primary'">{{ worldChangeNeedsConfirm ? '确认变更并保存' : '保存' }}</button>
          </div>
        </form>
      </dialog>

      <dialog ref="rollbackDialog" aria-labelledby="rb-title" @close="onRollbackClose">
        <h1 id="rb-title">确认回滚存档？</h1>
        <p class="muted">将回滚 <strong>{{ selectedId }}</strong> 到 <code>{{ pendingRollback }}</code>。系统会先自动备份当前存档为 <code>prerollback_*</code>。</p>
        <form method="dialog" class="row">
          <button value="cancel" autofocus>取消</button>
          <button value="confirm" class="danger">确认回滚</button>
        </form>
      </dialog>
    </template>
  </main>
  </div>
</template>
