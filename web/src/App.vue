<script setup lang="ts">
import { onMounted, ref } from 'vue'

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

const user = ref<{ username: string; role: string } | null>(null)
const checking = ref(true)
const tab = ref<'instances' | 'snapshots' | 'space'>('instances')
const notice = ref('')
const errMsg = ref('')

const loginUser = ref('admin')
const loginPass = ref('')

const instances = ref<InstanceSummary[]>([])
const selectedId = ref('')
const snapshots = ref<SnapshotItem[]>([])
const audits = ref<AuditEntry[]>([])
const space = ref<SpaceReport | null>(null)
const sameVolume = ref(true)

const createDialog = ref<HTMLDialogElement | null>(null)
const rollbackDialog = ref<HTMLDialogElement | null>(null)
const worldDialog = ref<HTMLDialogElement | null>(null)

const newInst = ref({ id: '', display_name: '', game: '7dtd', game_world: 'Redeker City', game_name: 'MyRWG01' })
const pendingRollback = ref<string>('')
const editWorld = ref({ id: '', game_world: '', game_name: '', old_world: '', old_name: '' })

function fmtBytes(n: number): string {
  if (n >= 1024 ** 3) return `${(n / 1024 ** 3).toFixed(2)} GB`
  if (n >= 1024 ** 2) return `${(n / 1024 ** 2).toFixed(1)} MB`
  if (n >= 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${n} B`
}

async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', ...(init?.headers || {}) },
    ...init,
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    const err = new Error(data.error || `HTTP ${res.status}`) as Error & { status?: number; payload?: unknown }
    err.status = res.status
    err.payload = data
    throw err
  }
  return data as T
}

async function loadAll() {
  errMsg.value = ''
  const [st, sp, list, au] = await Promise.all([
    api<{ same_volume: boolean }>('/api/status'),
    api<SpaceReport>('/api/space'),
    api<InstanceSummary[]>('/api/instances'),
    api<AuditEntry[]>('/api/audit'),
  ])
  sameVolume.value = st.same_volume
  space.value = sp
  instances.value = list
  audits.value = au || []
  if (!selectedId.value && list.length > 0) selectedId.value = list[0].id
  if (selectedId.value) {
    snapshots.value = await api<SnapshotItem[]>(`/api/instances/${selectedId.value}/snapshots`)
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
    newInst.value = { id: '', display_name: '', game: '7dtd', game_world: 'Redeker City', game_name: 'MyRWG01' }
    await loadAll()
  } catch (e) {
    errMsg.value = (e as Error).message
  }
}

async function onSelectInstance(id: string) {
  selectedId.value = id
  tab.value = 'snapshots'
  snapshots.value = await api<SnapshotItem[]>(`/api/instances/${id}/snapshots`)
}

async function onCreateSnapshot() {
  if (!selectedId.value) return
  errMsg.value = ''
  notice.value = ''
  try {
    const snap = await api<SnapshotItem>(`/api/instances/${selectedId.value}/snapshots`, { method: 'POST' })
    notice.value = `已生成全量快照 ${snap.dir_name}（${fmtBytes(snap.size_bytes)}）。`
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
    worldDialog.value?.close()
    notice.value = `已更新实例 ${editWorld.value.id} 世界配置。`
    await loadAll()
  } catch (e) {
    const err = e as Error & { status?: number }
    if (err.status === 409 && !confirmChange) {
      if (confirm(`检测到世界绑定变更：${editWorld.value.old_world}/${editWorld.value.old_name} → ${editWorld.value.game_world}/${editWorld.value.game_name}，可能导致看不到旧存档。确认继续？`)) {
        await submitWorldUpdate(true)
      }
      return
    }
    errMsg.value = err.message
  }
}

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
  <main class="shell">
    <p v-if="checking" class="muted">正在连接 RealmDeck…</p>

    <section v-else-if="!user" class="card login-wrap">
      <h1>RealmDeck 登录</h1>
      <p class="banner">管理端口默认仅监听 <code>127.0.0.1</code>，切勿直接映射到公网。</p>
      <p v-if="errMsg" class="banner error">{{ errMsg }}</p>
      <form @submit.prevent="onLogin">
        <label>用户名 <input v-model="loginUser" autocomplete="username" required /></label>
        <label>密码 <input v-model="loginPass" type="password" autocomplete="current-password" required /></label>
        <button type="submit" class="primary">登录控制台</button>
      </form>
    </section>

    <template v-else>
      <header class="topbar">
        <div class="brand">
          <h1>RealmDeck</h1>
          <span class="muted">跨平台多游戏开服器 · M1a</span>
        </div>
        <div class="row">
          <span class="muted">{{ user.username }}（{{ user.role }}）</span>
          <button type="button" @click="loadAll">刷新</button>
          <button type="button" @click="onLogout">退出</button>
        </div>
      </header>

      <p v-if="space?.low_space" class="banner error">磁盘剩余空间低于阈值（{{ fmtBytes(space.free_bytes) }}），已禁止启动新实例，请先清理旧快照或日志。</p>
      <p v-if="sameVolume" class="banner">提示：存档与备份目录似乎位于同一盘符，建议定期拷贝至其他物理盘；同时请将 <code>data</code> 与存档目录加入杀毒软件白名单。</p>
      <p v-if="errMsg" class="banner error">{{ errMsg }}</p>
      <p v-if="notice" class="banner">{{ notice }}</p>

      <nav class="tabs" aria-label="控制台视图">
        <button type="button" :class="{ active: tab === 'instances' }" @click="tab = 'instances'">总览与实例</button>
        <button type="button" :class="{ active: tab === 'snapshots' }" @click="tab = 'snapshots'">存档快照</button>
        <button type="button" :class="{ active: tab === 'space' }" @click="tab = 'space'">空间与审计</button>
      </nav>

      <section v-if="tab === 'instances'">
        <div class="grid" v-if="space">
          <div class="card"><div class="muted">磁盘剩余空间</div><div class="metric">{{ fmtBytes(space.free_bytes) }}</div></div>
          <div class="card"><div class="muted">实例总数</div><div class="metric">{{ instances.length }}</div></div>
          <div class="card"><div class="muted">备份占用</div><div class="metric">{{ fmtBytes(space.breakdown.backups_bytes) }}</div></div>
        </div>
        <div class="row" style="margin-bottom: 0.75rem">
          <button type="button" class="primary" @click="createDialog?.showModal()">新建实例</button>
        </div>
        <div tabindex="0" role="region" aria-labelledby="inst-caption" class="table-wrapper">
          <table>
            <caption id="inst-caption">实例列表（端口由适配器自动错开）</caption>
            <thead>
              <tr><th>ID</th><th>游戏</th><th>世界 / 存档名</th><th>端口</th><th>状态</th><th>操作</th></tr>
            </thead>
            <tbody>
              <tr v-if="instances.length === 0"><td colspan="6" class="muted">暂无实例，点击“新建实例”创建。</td></tr>
              <tr v-for="inst in instances" :key="inst.id">
                <th>{{ inst.id }}</th>
                <td data-label="游戏">{{ inst.game }} · {{ inst.version }}</td>
                <td data-label="世界">{{ inst.game_world || '-' }} / {{ inst.game_name || '-' }}</td>
                <td data-label="端口"><code>{{ inst.ports_json }}</code></td>
                <td data-label="状态"><span class="pill">{{ inst.status }}</span></td>
                <td data-label="操作" class="row">
                  <button type="button" @click="onSelectInstance(inst.id)">快照</button>
                  <button type="button" @click="openEditWorld(inst)">改世界名</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <section v-else-if="tab === 'snapshots'">
        <div class="row" style="margin-bottom: 0.75rem">
          <select v-model="selectedId" aria-label="选择实例" @change="onSelectInstance(selectedId)">
            <option v-for="inst in instances" :key="inst.id" :value="inst.id">{{ inst.id }}</option>
          </select>
          <button type="button" class="primary" :disabled="!selectedId" @click="onCreateSnapshot">立即创建快照</button>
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
      </section>

      <section v-else>
        <div class="grid" v-if="space">
          <div class="card"><div class="muted">实例程序与存档</div><div class="metric">{{ fmtBytes(space.breakdown.instances_bytes) }}</div></div>
          <div class="card"><div class="muted">共享运行时</div><div class="metric">{{ fmtBytes(space.breakdown.runtimes_bytes) }}</div></div>
          <div class="card"><div class="muted">快照备份</div><div class="metric">{{ fmtBytes(space.breakdown.backups_bytes) }}</div></div>
          <div class="card"><div class="muted">日志</div><div class="metric">{{ fmtBytes(space.breakdown.logs_bytes) }}</div></div>
        </div>
        <div tabindex="0" role="region" aria-labelledby="audit-caption" class="table-wrapper">
          <table>
            <caption id="audit-caption">高危操作审计日志</caption>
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
      </section>

      <dialog ref="createDialog" aria-labelledby="create-title">
        <h1 id="create-title">新建实例</h1>
        <form @submit.prevent="onCreateInstance">
          <label>不可变短 ID（小写字母/数字/-/_）<input v-model="newInst.id" required autofocus /></label>
          <label>显示名称 <input v-model="newInst.display_name" /></label>
          <label>游戏适配器 <select v-model="newInst.game"><option value="7dtd">七日杀 (7dtd)</option></select></label>
          <label>GameWorld <input v-model="newInst.game_world" /></label>
          <label>GameName <input v-model="newInst.game_name" /></label>
          <div class="row">
            <button type="button" @click="createDialog?.close()">取消</button>
            <button type="submit" class="primary">创建并自动分配端口</button>
          </div>
        </form>
      </dialog>

      <dialog ref="worldDialog" aria-labelledby="world-title">
        <h1 id="world-title">修改世界绑定（{{ editWorld.id }}）</h1>
        <form @submit.prevent="submitWorldUpdate(false)">
          <label>GameWorld <input v-model="editWorld.game_world" autofocus /></label>
          <label>GameName <input v-model="editWorld.game_name" /></label>
          <div class="row">
            <button type="button" @click="worldDialog?.close()">取消</button>
            <button type="submit" class="primary">保存</button>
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
</template>
