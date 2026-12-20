<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../api'

const props = defineProps<{
  instanceId: string
  tab: 'commands' | 'mods' | 'items' | 'players'
}>()

const emit = defineEmits<{
  notify: [msg: string]
  error: [msg: string]
  refresh: []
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
  source_file?: string
  sha256?: string
  warnings?: string[]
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
  ping?: number
  group?: string
  logged_in?: boolean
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

const itemQuery = ref('')
const items = ref<ItemEntry[]>([])
const itemPlayer = ref('')
const itemCount = ref('1')
const pendingGiveItem = ref('')
const giveDialog = ref<HTMLDialogElement | null>(null)

const playersData = ref<PlayersResponse | null>(null)
const playerReason = ref('')
const pendingAction = ref<{ action: string; player: string } | null>(null)
const actionDialog = ref<HTMLDialogElement | null>(null)
const inventoryResult = ref('')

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
    } else if (props.tab === 'items') {
      await searchItems()
    } else if (props.tab === 'players') {
      playersData.value = await api<PlayersResponse>(`/api/instances/${props.instanceId}/players`)
    }
  } catch (e) {
    emit('error', (e as Error).message)
  }
}

watch(() => [props.instanceId, props.tab], () => {
  cmdOutput.value = ''
  manifestJson.value = ''
  inventoryResult.value = ''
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

async function searchItems() {
  const q = encodeURIComponent(itemQuery.value.trim())
  items.value = await api<ItemEntry[]>(`/api/instances/${props.instanceId}/items?q=${q}&limit=50`)
}

function iconUrl(iconPath: string): string | null {
  if (!iconPath.startsWith('loose:')) return null
  const name = iconPath.slice('loose:'.length)
  return `/api/instances/${encodeURIComponent(props.instanceId)}/items/icon/${encodeURIComponent(name)}`
}

function askGiveItem(itemId: string) {
  pendingGiveItem.value = itemId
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
        player: itemPlayer.value,
        item: pendingGiveItem.value,
        count: itemCount.value || '1',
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

async function viewInventory(playerId: string) {
  try {
    const inv = await api<Record<string, unknown>>(
      `/api/instances/${props.instanceId}/players/${encodeURIComponent(playerId)}/inventory`,
    )
    inventoryResult.value = JSON.stringify(inv, null, 2)
  } catch (e) {
    emit('error', (e as Error).message)
  }
}
</script>

<template>
  <p v-if="!instanceId" class="muted">请先在“总览与实例”创建并选择一个实例。</p>

  <section v-else-if="tab === 'commands'" class="card">
    <h2>指令模板执行（{{ instanceId }}）</h2>
    <p class="muted">所有指令均通过适配器控制台通道执行，执行前需二次确认，并记录至审计日志。</p>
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
      <form method="dialog" class="row">
        <button value="cancel" autofocus>取消</button>
        <button value="confirm" class="danger">确认执行</button>
      </form>
    </dialog>
  </section>

  <section v-else-if="tab === 'mods'">
    <div class="card" style="margin-bottom: 1rem">
      <h2>模组上传与安全校验（{{ instanceId }}）</h2>
      <p class="muted">自动拦截路径穿越、符号链接、压缩炸弹与非白名单扩展名；无 <code>ModInfo.xml</code> 的配置覆盖目录不会被误删。</p>
      <form class="row" @submit.prevent="onUploadMod">
        <label for="mod-zip-input" style="margin: 0">
          <span class="visually-hidden">选择模组 zip 包</span>
          <input id="mod-zip-input" name="file" type="file" accept=".zip" @change="onFileChange" />
        </label>
        <button type="submit" class="primary">校验并安装</button>
        <button type="button" @click="onExportManifest">导出客户端清单</button>
      </form>
      <label class="muted" style="display: inline-flex; align-items: center; gap: 0.4rem; margin-top: 0.5rem">
        <input v-model="skipDisallowed" type="checkbox" style="width: auto" />
        跳过整合包内非白名单附属文件（如源码/备份/.exe，仍严格拦截路径穿越/软链/压缩炸弹）
      </label>
    </div>

    <p v-for="w in modWarnings" :key="w" class="banner">{{ w }}</p>
    <pre v-if="manifestJson" class="console-out" style="margin-bottom: 1rem">{{ manifestJson }}</pre>

    <div tabindex="0" role="region" aria-labelledby="mods-caption" class="table-wrapper">
      <table>
        <caption id="mods-caption">模组列表（禁用将移至 mods_disabled/）</caption>
        <thead>
          <tr><th>目录</th><th>名称 / 版本</th><th>状态</th><th>特征与提醒</th><th>操作</th></tr>
        </thead>
        <tbody>
          <tr v-if="mods.length === 0"><td colspan="5" class="muted">暂无已安装模组。</td></tr>
          <tr v-for="m in mods" :key="`${m.enabled}-${m.folder}`">
            <th>{{ m.folder }}</th>
            <td data-label="名称">{{ m.name }} <span class="muted">{{ m.version || '-' }}</span></td>
            <td data-label="状态"><span class="pill">{{ m.enabled ? '已启用' : '已禁用' }}</span></td>
            <td data-label="提醒">
              <span v-if="!m.has_mod_info" class="pill">无 ModInfo.xml（保留）</span>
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

    <div v-if="modEvents.length" class="card" style="margin-top: 1rem">
      <h3>日志模组健康告警</h3>
      <ul class="event-list">
        <li v-for="ev in modEvents" :key="ev.id"><code>{{ ev.event_type }}</code> {{ ev.message }}</li>
      </ul>
    </div>

    <dialog ref="delModDialog" aria-labelledby="del-mod-title" @close="onDelModClose">
      <h1 id="del-mod-title">确认删除模组？</h1>
      <p class="muted">将永久移除模组目录 <code>{{ pendingDelMod }}</code>。</p>
      <form method="dialog" class="row">
        <button value="cancel" autofocus>取消</button>
        <button value="confirm" class="danger">确认删除</button>
      </form>
    </dialog>
  </section>

  <section v-else-if="tab === 'items'">
    <div class="card" style="margin-bottom: 1rem">
      <h2>物品目录与刷取</h2>
      <div class="row" style="margin-bottom: 0.75rem">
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
            />
            <button type="submit" class="primary">搜索</button>
          </form>
        </search>
        <button type="button" @click="refreshItems">刷新目录索引</button>
      </div>
      <div class="row">
        <label for="give-player" class="inline-field">目标玩家
          <input id="give-player" v-model="itemPlayer" placeholder="玩家名或 ID" autocorrect="off" autocapitalize="none" />
        </label>
        <label for="give-count" class="inline-field">数量
          <input id="give-count" v-model="itemCount" type="text" inputmode="numeric" style="width: 72px" />
        </label>
      </div>
    </div>

    <div tabindex="0" role="region" aria-labelledby="items-caption" class="table-wrapper">
      <table>
        <caption id="items-caption">物品检索结果（最多显示 50 条）</caption>
        <thead>
          <tr><th>图标</th><th>物品 ID</th><th>显示名称</th><th>来源</th><th>操作</th></tr>
        </thead>
        <tbody>
          <tr v-if="items.length === 0"><td colspan="5" class="muted">暂无匹配物品，可先点击“刷新目录索引”。</td></tr>
          <tr v-for="it in items" :key="it.item_id">
            <td data-label="图标">
              <img v-if="iconUrl(it.icon_path)" :src="iconUrl(it.icon_path)!" :alt="it.display_name" width="28" height="28" class="item-icon" />
              <span v-else class="muted">-</span>
            </td>
            <th>{{ it.item_id }}</th>
            <td data-label="名称">{{ it.display_name }}</td>
            <td data-label="来源"><span class="pill">{{ it.mod_source }}</span></td>
            <td data-label="操作"><button type="button" :disabled="!itemPlayer.trim()" @click="askGiveItem(it.item_id)">刷取</button></td>
          </tr>
        </tbody>
      </table>
    </div>

    <dialog ref="giveDialog" aria-labelledby="give-title" @close="onGiveClose">
      <h1 id="give-title">确认刷取物品？</h1>
      <p class="muted">向 <strong>{{ itemPlayer }}</strong> 发放 <code>{{ pendingGiveItem }}</code> × {{ itemCount || '1' }}。</p>
      <form method="dialog" class="row">
        <button value="cancel" autofocus>取消</button>
        <button value="confirm" class="primary">确认发放</button>
      </form>
    </dialog>
  </section>

  <section v-else-if="tab === 'players'">
    <div v-if="playersData" class="card" style="margin-bottom: 1rem">
      <h2>玩家管理与能力探测（{{ instanceId }}）</h2>
      <p v-if="playersData.serverkit?.note" class="banner">{{ playersData.serverkit.note }}</p>
      <p v-if="playersData.online_error" class="muted">在线列表暂不可用（{{ playersData.online_error }}）；离线直写策略：<code>{{ playersData.offline_write_policy }}</code>。</p>
      <div class="field" style="max-width: 360px">
        <label for="player-reason">操作原因（踢出/封禁可选）</label>
        <input id="player-reason" v-model="playerReason" placeholder="例如：违规或维护" />
      </div>
    </div>

    <div v-if="playersData" tabindex="0" role="region" aria-labelledby="players-caption" class="table-wrapper">
      <table>
        <caption id="players-caption">在线玩家列表（由适配器实时获取）</caption>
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
              <button v-if="playersData.serverkit?.inventory_available" type="button" @click="viewInventory(p.id)">背包</button>
              <button v-if="playersData.capabilities.actions.kick" type="button" class="danger" @click="askPlayerAction('kick', p.id)">踢出</button>
              <button v-if="playersData.capabilities.actions.mute" type="button" @click="askPlayerAction('mute', p.id)">禁言</button>
              <button v-if="playersData.capabilities.actions.ban" type="button" class="danger" @click="askPlayerAction('ban', p.id)">封禁</button>
              <button v-if="playersData.capabilities.actions.whitelist" type="button" @click="askPlayerAction('whitelist', p.id)">白名单</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <pre v-if="inventoryResult" class="console-out" style="margin-top: 1rem">{{ inventoryResult }}</pre>

    <dialog ref="actionDialog" aria-labelledby="pa-title" @close="onPlayerActionClose">
      <h1 id="pa-title">确认玩家操作？</h1>
      <p class="muted">将对玩家 <code>{{ pendingAction?.player }}</code> 执行 <strong>{{ pendingAction?.action }}</strong>，并写入审计日志。</p>
      <form method="dialog" class="row">
        <button value="cancel" autofocus>取消</button>
        <button value="confirm" class="danger">确认执行</button>
      </form>
    </dialog>
  </section>
</template>
