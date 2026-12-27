<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { api, describeError } from '../api'
import DirPicker from './DirPicker.vue'
import InstanceOps from './InstanceOps.vue'

export interface FieldOption {
  value: string
  label: string
}

export interface FieldSpec {
  key: string
  label: string
  type: string
  default?: string
  placeholder?: string
  required?: boolean
  secret?: boolean
  help?: string
  options?: FieldOption[]
}

export interface VersionOption {
  id: string
  label: string
  description?: string
}

export interface SetupSpec {
  summary?: string
  supports_auto_install?: boolean
  supports_local_import?: boolean
  supports_modpack_import?: boolean
  allow_custom_version?: boolean
  version_hint?: string
  local_import_hint?: string
  supports_steam_auth?: boolean
  versions?: VersionOption[]
  world_fields?: FieldSpec[]
  server_fields?: FieldSpec[]
}

export interface PortSpecInfo {
  name: string
  protocol: string
  default_port: number
  count: number
}

export interface FeatureSpec {
  theme?: string
  snapshots?: boolean
  commands?: boolean
  mods?: boolean
  mods_label?: string
  mods_workshop?: boolean
  workshop_app_id?: string
  item_catalog?: boolean
  item_quality?: boolean
  item_quality_hint?: string
  players?: boolean
}

export interface AdapterInfo {
  id: string
  name: string
  ports?: PortSpecInfo[]
  runtimes?: string[]
  features?: FeatureSpec
  setup?: SetupSpec
}

interface InstallResponse {
  status: {
    installed: boolean
    executable?: string
    message: string
    missing_hint?: string
  }
  installing: boolean
  message: string
  server_dir?: string
  save_dir?: string
  server_dir_raw?: string
  server_dir_free_bytes?: number
  job?: {
    id: number
    status: string
    progress: number
    error_msg?: string
  } | null
}

interface SettingsResponse {
  schema: SetupSpec
  ports: Record<string, number>
  values: Record<string, string>
  version: string
  server_dir?: string
  save_dir?: string
  instance: {
    id: string
    display_name: string
    game: string
    version: string
    game_world: string
    game_name: string
  }
}

const props = defineProps<{
  adapters: AdapterInfo[]
  existingIds: string[]
  resumeInstanceId?: string
}>()

const emit = defineEmits<{
  notify: [msg: string]
  error: [msg: string]
  started: [id: string]
  refresh: []
  requestDelete: [id: string]
}>()

const step = ref<1 | 2 | 3 | 4 | 5>(1)
const instanceId = ref('')
const selectedGame = ref('7dtd')
const displayName = ref('')
const customId = ref('')

const versions = ref<VersionOption[]>([])
const loadingVersions = ref(false)
let versionReqSeq = 0
const installSource = ref<'auto' | 'modpack' | 'link' | 'local'>('auto')
const selectedVersion = ref('')
const customVersion = ref('')
const serverDirInput = ref('')
const localDir = ref('')
const steamUser = ref('')
const steamPass = ref('')
const installState = ref<InstallResponse | null>(null)
const installDismissedJobId = ref<number | null>(null)
let pollTimer: number | null = null

interface ModpackReport {
  mode: string
  format: string
  loader_detected?: string
  mc_version_detected?: string
  recommended_memory_mb?: number
  total_mods: number
  kept_mods: number
  removed_client_only: { file: string; mod_id?: string; name?: string; reason: string }[]
  unknown_count: number
  overrides_copied: number
  remote_downloaded?: number
  remote_failed?: number
  warnings?: string[]
}

const mcPackMode = ref<'server' | 'client'>('server')
const mcPackInput = ref<'upload' | 'local_path'>('upload')
const mcPackFile = ref<File | null>(null)
const mcPackLocalPath = ref('')
const mcPackBusy = ref(false)
const mcPackUploadPct = ref(0)
const mcPackStageMsg = ref('')
const mcPackReport = ref<ModpackReport | null>(null)

function onMcPackFile(ev: Event) {
  const input = ev.target as HTMLInputElement
  mcPackFile.value = input.files?.[0] || null
  mcPackReport.value = null
}

function uploadModpackWithProgress(url: string, fd: FormData): Promise<ModpackReport> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', url, true)
    xhr.withCredentials = true
    xhr.upload.onprogress = (ev) => {
      if (ev.lengthComputable && ev.total > 0) {
        const pct = Math.min(100, Math.round((ev.loaded * 100) / ev.total))
        mcPackUploadPct.value = pct
        mcPackStageMsg.value = pct >= 100
          ? '上传完成，正在解压、识别版本与检测 Java 运行时，请稍候…'
          : `正在上传整合包（${pct}% · ${fmtBytes(ev.loaded)} / ${fmtBytes(ev.total)}）…`
      }
    }
    xhr.onload = () => {
      let data: Record<string, unknown> = {}
      try {
        data = JSON.parse(xhr.responseText || '{}') as Record<string, unknown>
      } catch {
        // non-json response handled below
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(data as unknown as ModpackReport)
        return
      }
      const msg = typeof data.error === 'string' && data.error ? data.error : `请求失败（HTTP ${xhr.status}）`
      reject(new Error(msg))
    }
    xhr.onerror = () => reject(new Error('无法连接到 RealmDeck 后端服务，上传已中断'))
    xhr.send(fd)
  })
}

async function importModpackStep2() {
  if (!instanceId.value) return
  mcPackBusy.value = true
  mcPackReport.value = null
  mcPackUploadPct.value = 0
  mcPackStageMsg.value = ''
  try {
    let report: ModpackReport
    if (mcPackInput.value === 'local_path') {
      const lp = mcPackLocalPath.value.trim()
      if (!lp) {
        emit('error', '导入整合包失败：请先填写本机 .zip 或 .mrpack 压缩包的绝对路径')
        return
      }
      mcPackStageMsg.value = '正在直接解压本机整合包、识别版本与检测 Java 运行时，请稍候…'
      report = await api<ModpackReport>(`/api/instances/${instanceId.value}/minecraft/modpack`, {
        method: 'POST',
        body: JSON.stringify({
          local_path: lp,
          mode: mcPackMode.value,
          server_dir: serverDirInput.value.trim(),
        }),
      })
    } else {
      if (!mcPackFile.value) {
        emit('error', '导入整合包失败：请先选择要上传的 .zip 或 .mrpack 整合包文件')
        return
      }
      const fd = new FormData()
      fd.append('mode', mcPackMode.value)
      if (serverDirInput.value.trim()) fd.append('server_dir', serverDirInput.value.trim())
      fd.append('file', mcPackFile.value)
      const q = new URLSearchParams({ mode: mcPackMode.value })
      if (serverDirInput.value.trim()) q.set('server_dir', serverDirInput.value.trim())
      mcPackStageMsg.value = '正在准备上传整合包…'
      report = await uploadModpackWithProgress(`/api/instances/${instanceId.value}/minecraft/modpack?${q.toString()}`, fd)
    }
    mcPackReport.value = report
    const verText = report.mc_version_detected ? `（MC ${report.mc_version_detected}）` : ''
    const memText = report.recommended_memory_mb ? `，建议内存已同步为 ${report.recommended_memory_mb} MB` : ''
    emit('notify', `整合包部署完成${verText}：总模组 ${report.total_mods}，保留 ${report.kept_mods}，隔离客户端模组 ${report.removed_client_only.length}${memText}。`)
    emit('refresh')
    await loadStep2()
  } catch (e) {
    const info = describeError(e, '导入整合包失败')
    emit('error', `${info.title}：${info.message}`)
  } finally {
    mcPackBusy.value = false
    mcPackStageMsg.value = ''
  }
}

const settingsData = ref<SettingsResponse | null>(null)
const formValues = ref<Record<string, string>>({})
const customCombobox = ref<Record<string, boolean>>({})
const needsWorldConfirm = ref(false)
const creating = ref(false)
const savingSettings = ref(false)
const settingsError = ref('')
const starting = ref(false)
const dirPicker = ref<InstanceType<typeof DirPicker> | null>(null)
const dirPickTarget = ref<'server' | 'local' | 'save'>('server')

function openDirPicker(target: 'server' | 'local' | 'save') {
  dirPickTarget.value = target
  let initial = ''
  if (target === 'server') initial = serverDirInput.value || installState.value?.server_dir || ''
  if (target === 'local') initial = localDir.value || ''
  if (target === 'save') initial = formValues.value.save_dir || settingsData.value?.save_dir || ''
  dirPicker.value?.open(initial)
}

function onDirPicked(picked: string) {
  if (dirPickTarget.value === 'server') serverDirInput.value = picked
  else if (dirPickTarget.value === 'local') localDir.value = picked
  else if (dirPickTarget.value === 'save') formValues.value.save_dir = picked
}

const activeAdapter = computed(() => props.adapters.find((a) => a.id === selectedGame.value) || props.adapters[0])
const installedReady = computed(() => Boolean(installState.value?.status?.installed))

function suggestId(game: string): string {
  const prefix = game.replace(/[^a-z0-9]/g, '') || 'srv'
  for (let i = 1; i <= 99; i++) {
    const candidate = `${prefix}-${String(i).padStart(2, '0')}`
    if (!props.existingIds.includes(candidate)) return candidate
  }
  return `${prefix}-${Date.now().toString().slice(-4)}`
}

function fmtBytes(n?: number): string {
  if (!n) return '-'
  if (n >= 1024 ** 3) return `${(n / 1024 ** 3).toFixed(1)} GB`
  if (n >= 1024 ** 2) return `${(n / 1024 ** 2).toFixed(1)} MB`
  return `${(n / 1024).toFixed(0)} KB`
}

function defaultPortList(ad: AdapterInfo): string[] {
  const parts: string[] = []
  for (const p of ad.ports || []) {
    if (!p.default_port) continue
    if (p.count > 1) parts.push(`${p.protocol.toUpperCase()} ${p.default_port}-${p.default_port + p.count - 1}`)
    else parts.push(`${p.protocol.toUpperCase()} ${p.default_port}`)
  }
  return parts
}

function stopPoll() {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
}

function resetVersionState() {
  versionReqSeq++
  versions.value = []
  selectedVersion.value = ''
  customVersion.value = ''
  loadingVersions.value = false
}

function pickGame(id: string) {
  if (selectedGame.value !== id) {
    resetVersionState()
  }
  selectedGame.value = id
  if (!customId.value || props.adapters.some((a) => customId.value.startsWith(a.id + '-'))) {
    customId.value = suggestId(id)
  }
}

function applyVersionList(vers: VersionOption[], currentVer: string, allowPreserveCustom = false) {
  versions.value = vers
  if (allowPreserveCustom && selectedVersion.value === '__custom__') return
  const target = (allowPreserveCustom ? selectedVersion.value : '') || currentVer || vers[0]?.id || ''
  if (!target) {
    selectedVersion.value = ''
    customVersion.value = ''
    return
  }
  if (vers.some((v) => v.id === target)) {
    selectedVersion.value = target
    customVersion.value = ''
  } else if (activeAdapter.value?.setup?.allow_custom_version) {
    selectedVersion.value = '__custom__'
    customVersion.value = target
  } else {
    selectedVersion.value = vers[0]?.id || ''
    customVersion.value = ''
  }
}

async function fetchOfficialVersions(currentVer = '', gameOverride = '') {
  const game = gameOverride || selectedGame.value
  if (!game) return
  const seq = ++versionReqSeq
  loadingVersions.value = true
  try {
    const vers = await api<VersionOption[]>(`/api/adapters/${game}/versions`)
    if (seq !== versionReqSeq || selectedGame.value !== game) return
    if (vers?.length) {
      applyVersionList(vers, currentVer, true)
    }
  } catch {
    // Keep fallback versions already populated for this exact game.
  } finally {
    if (seq === versionReqSeq) loadingVersions.value = false
  }
}

async function loadStep2(): Promise<boolean> {
  if (!instanceId.value) return false
  try {
    const [instInfo, instRes] = await Promise.all([
      api<{ instance: { game: string; version: string } }>(`/api/instances/${instanceId.value}`),
      api<InstallResponse>(`/api/instances/${instanceId.value}/install`),
    ])
    const gameChanged = selectedGame.value !== instInfo.instance.game
    selectedGame.value = instInfo.instance.game
    const adapterForGame = props.adapters.find((a) => a.id === instInfo.instance.game)
    const fallback = adapterForGame?.setup?.versions || []
    if (gameChanged || versions.value.length === 0) {
      resetVersionState()
      if (fallback.length > 0) {
        applyVersionList(fallback, instInfo.instance.version, false)
      }
    }
    installState.value = instRes
    if (!serverDirInput.value && instRes.server_dir_raw && instRes.server_dir_raw !== 'server') {
      serverDirInput.value = instRes.server_dir_raw
    }
    if (instRes.installing && pollTimer === null) {
      pollTimer = window.setInterval(() => void refreshInstall(), 1000)
    }
    void fetchOfficialVersions(instInfo.instance.version, instInfo.instance.game)
    return Boolean(instRes.status?.installed)
  } catch (e) {
    emit('error', `加载安装状态失败：${(e as Error).message}`)
    return false
  }
}

async function refreshInstall() {
  if (!instanceId.value) return
  try {
    const res = await api<InstallResponse>(`/api/instances/${instanceId.value}/install`)
    installState.value = res
    if (!res.installing) {
      stopPoll()
      if (res.job?.status === 'succeeded' && res.status.installed) {
        emit('notify', '服务端已安装就绪，可以继续配置世界与服务器参数。')
        emit('refresh')
      } else if (res.job?.status === 'failed' && res.job.error_msg) {
        emit('error', `安装失败：${res.job.error_msg}`)
      }
    }
  } catch {
    stopPoll()
  }
}

async function loadStep3() {
  if (!instanceId.value) return
  try {
    const res = await api<SettingsResponse>(`/api/instances/${instanceId.value}/settings`)
    settingsData.value = res
    const next: Record<string, string> = {
      save_dir: res.values?.save_dir ?? 'saves',
    }
    const nextCustom: Record<string, boolean> = {}
    for (const f of [...(res.schema.world_fields || []), ...(res.schema.server_fields || [])]) {
      const raw = res.values?.[f.key]
      const val = raw !== undefined && raw !== '' ? raw : (f.default ?? '')
      next[f.key] = val
      if (f.type === 'combobox') {
        const opts = f.options || []
        nextCustom[f.key] = Boolean(val) && !opts.some((o) => o.value === val)
      }
    }
    formValues.value = next
    customCombobox.value = nextCustom
    needsWorldConfirm.value = false
  } catch (e) {
    emit('error', `读取配置失败：${(e as Error).message}`)
  }
}

watch(
  () => props.resumeInstanceId,
  async (id) => {
    stopPoll()
    installSource.value = 'auto'
    resetVersionState()
    serverDirInput.value = ''
    localDir.value = ''
    steamUser.value = ''
    steamPass.value = ''
    installState.value = null
    settingsData.value = null
    customCombobox.value = {}
    mcPackReport.value = null
    mcPackFile.value = null
    mcPackLocalPath.value = ''
    mcPackUploadPct.value = 0
    mcPackStageMsg.value = ''
    if (!id) {
      instanceId.value = ''
      step.value = 1
      if (props.adapters.length > 0 && !props.adapters.some((a) => a.id === selectedGame.value)) {
        selectedGame.value = props.adapters[0].id
      }
      customId.value = suggestId(selectedGame.value)
      return
    }
    instanceId.value = id
    const ready = await loadStep2()
    step.value = ready ? 3 : 2
    if (step.value === 3) await loadStep3()
  },
  { immediate: true },
)

onBeforeUnmount(stopPoll)

async function createInstanceStep() {
  creating.value = true
  try {
    const id = customId.value.trim()
    await api('/api/instances', {
      method: 'POST',
      body: JSON.stringify({
        id,
        display_name: displayName.value.trim() || id,
        game: selectedGame.value,
      }),
    })
    instanceId.value = id
    resetVersionState()
    emit('notify', `已创建实例 ${id} 并分配端口，请继续选择版本并安装服务端。`)
    emit('refresh')
    step.value = 2
    await loadStep2()
  } catch (e) {
    emit('error', `创建实例失败：${(e as Error).message}`)
  } finally {
    creating.value = false
  }
}

async function startInstall() {
  if (!instanceId.value) return
  const ver = selectedVersion.value === '__custom__' ? customVersion.value.trim() : selectedVersion.value
  if (installSource.value === 'auto' && !ver) {
    emit('error', '请先选择或填写要安装的服务端版本')
    return
  }
  try {
    await api(`/api/instances/${instanceId.value}/install`, {
      method: 'POST',
      body: JSON.stringify({
        source: installSource.value,
        version: ver,
        server_dir: serverDirInput.value.trim(),
        local_dir: localDir.value.trim(),
        steam_user: steamUser.value.trim(),
        steam_pass: steamPass.value,
      }),
    })
    steamPass.value = ''
    const msg =
      installSource.value === 'link'
        ? '已关联本机服务端目录…'
        : installSource.value === 'local'
          ? '正在导入本地服务端目录…'
          : '已启动服务端下载任务…'
    emit('notify', msg)
    await refreshInstall()
    stopPoll()
    pollTimer = window.setInterval(() => void refreshInstall(), 1000)
  } catch (e) {
    emit('error', `启动安装失败：${(e as Error).message}`)
  }
}

async function goStep(target: 1 | 2 | 3 | 4 | 5) {
  if (target > 1 && !instanceId.value) return
  if (target >= 3 && !installedReady.value) {
    emit('error', '请先完成服务端下载或导入，就绪后再设置世界与服务器参数。')
    return
  }
  step.value = target
  if (target === 2) await loadStep2()
  if (target === 3) await loadStep3()
}

async function saveSettingsStep(confirmWorld: boolean) {
  if (!instanceId.value) return
  savingSettings.value = true
  settingsError.value = ''
  try {
    await api(`/api/instances/${instanceId.value}/settings`, {
      method: 'PUT',
      body: JSON.stringify({
        values: formValues.value,
        confirm_world_change: confirmWorld,
      }),
    })
    needsWorldConfirm.value = false
    emit('notify', '世界与服务器设置已保存。')
    emit('refresh')
    step.value = 4
  } catch (e) {
    const err = e as Error & { status?: number }
    if (err.status === 409 && !confirmWorld) {
      needsWorldConfirm.value = true
      return
    }
    settingsError.value = err.message
    emit('error', `保存设置失败：${err.message}`)
  } finally {
    savingSettings.value = false
  }
}

async function launchServer() {
  if (!instanceId.value) return
  starting.value = true
  try {
    const r = await api<{ pid?: number }>(`/api/instances/${instanceId.value}/start`, { method: 'POST' })
    emit('notify', `实例 ${instanceId.value} 已启动${r.pid ? ` (PID ${r.pid})` : ''}！`)
    emit('started', instanceId.value)
  } catch (e) {
    emit('error', `启动服务端失败：${(e as Error).message}`)
  } finally {
    starting.value = false
  }
}
</script>

<template>
  <section class="card" aria-label="我要开服向导">
    <div class="row" style="justify-content: space-between; margin-bottom: 0.75rem">
      <div>
        <h2>我要开服（引导向导）</h2>
        <span class="muted">按游戏适配专属步骤：选游戏 → 下版本/服务端 → 世界与服务器设置 → 模组 → 开服</span>
      </div>
      <span v-if="instanceId" class="pill">当前实例：{{ instanceId }}</span>
    </div>

    <div class="stepper" role="navigation" aria-label="开服步骤">
      <button type="button" class="step-btn" :class="{ active: step === 1, done: !!instanceId && step > 1 }" @click="goStep(1)">
        1. 选择游戏
      </button>
      <button type="button" class="step-btn" :class="{ active: step === 2, done: installedReady && step > 2 }" :disabled="!instanceId" @click="goStep(2)">
        2. 服务端安装
      </button>
      <button type="button" class="step-btn" :class="{ active: step === 3, done: step > 3 }" :disabled="!installedReady" @click="goStep(3)">
        3. 世界与服务器设置
      </button>
      <button type="button" class="step-btn" :class="{ active: step === 4, done: step > 4 }" :disabled="!installedReady" @click="goStep(4)">
        4. 模组 / 插件
      </button>
      <button type="button" class="step-btn" :class="{ active: step === 5 }" :disabled="!installedReady" @click="goStep(5)">
        5. 一键开服
      </button>
    </div>

    <!-- Step 1: Select game & create instance -->
    <form v-if="step === 1" @submit.prevent="createInstanceStep">
      <div class="game-grid">
        <button
          v-for="ad in adapters"
          :key="ad.id"
          type="button"
          class="game-card"
          :class="{ selected: selectedGame === ad.id }"
          @click="pickGame(ad.id)"
        >
          <strong class="game-card-title">{{ ad.name }}</strong>
          <span class="muted game-card-desc">{{ ad.setup?.summary || ad.id }}</span>
          <div v-if="defaultPortList(ad).length" class="port-chips">
            <code v-for="pt in defaultPortList(ad)" :key="pt" class="port-chip">{{ pt }}</code>
          </div>
        </button>
      </div>
      <div class="field">
        <label for="wiz-display">给这个服务器起个名字</label>
        <input id="wiz-display" v-model="displayName" placeholder="例如：周末和朋友开荒服（可随时改）" />
      </div>
      <details style="margin-bottom: 0.85rem">
        <summary class="muted" style="cursor: pointer">高级：自定义实例短 ID（默认自动生成：<code>{{ customId }}</code>）</summary>
        <div class="field" style="margin-top: 0.5rem">
          <label for="wiz-id">实例短 ID（小写字母/数字/-/_，创建后不可改）*</label>
          <input id="wiz-id" v-model="customId" required autocorrect="off" autocapitalize="none" spellcheck="false" />
        </div>
      </details>
      <button type="submit" class="primary" :disabled="creating">{{ creating ? '创建中…' : '创建实例并前往下载服务端 →' }}</button>
    </form>

    <!-- Step 2: Version & Server install / link / local import -->
    <div v-else-if="step === 2">
      <div v-if="installState" class="banner" :class="{ ok: installedReady, error: !installedReady && installState.job?.status === 'failed' }">
        <div>
          <strong>{{ installState.status.message }}</strong>
          <span v-if="installState.status.executable"> · <code>{{ installState.status.executable }}</code></span>
          <span v-else-if="installState.status.missing_hint"> — {{ installState.status.missing_hint }}</span>
        </div>
        <div class="muted" style="margin-top: 0.25rem">
          当前服务端路径：<code>{{ installState.server_dir }}</code>
          <span v-if="installState.server_dir_free_bytes">（目标盘剩余 {{ fmtBytes(installState.server_dir_free_bytes) }}）</span>
        </div>
      </div>

      <div v-if="installState?.installing" style="margin-bottom: 1rem">
        <div class="row" style="justify-content: space-between; margin-bottom: 0.25rem">
          <span class="muted">{{ installState.message || '正在安装…' }}</span>
          <span class="muted">{{ installState.job?.progress ?? 0 }}%</span>
        </div>
        <progress class="progress-bar" :value="installState.job?.progress ?? 0" max="100"></progress>
      </div>
      <div
        v-else-if="installState?.job && installState.job.id !== installDismissedJobId && installState.job.status === 'failed'"
        class="banner error"
        style="margin-bottom: 1rem; display: flex; align-items: flex-start; justify-content: space-between; gap: 0.75rem"
      >
        <div style="min-inline-size: 0">
          <strong>上次安装失败</strong><span v-if="installState.job.error_msg">：{{ installState.job.error_msg }}</span>
        </div>
        <button
          type="button"
          class="ghost"
          style="min-block-size: 26px; padding: 0.1rem 0.45rem; flex: none"
          aria-label="关闭提示"
          @click="installDismissedJobId = installState!.job!.id"
        >关闭</button>
      </div>

      <div class="row" style="margin-bottom: 0.85rem">
        <button
          v-if="activeAdapter?.setup?.supports_auto_install !== false"
          type="button"
          :class="{ primary: installSource === 'auto' }"
          @click="installSource = 'auto'"
        >自动下载安装</button>
        <button
          v-if="activeAdapter?.setup?.supports_modpack_import"
          type="button"
          :class="{ primary: installSource === 'modpack' }"
          @click="installSource = 'modpack'"
        >导入整合包（.zip / .mrpack）</button>
        <button
          v-if="activeAdapter?.setup?.supports_local_import !== false"
          type="button"
          :class="{ primary: installSource === 'link' }"
          @click="installSource = 'link'"
        >直接关联本机目录（零拷贝）</button>
        <button
          v-if="activeAdapter?.setup?.supports_local_import !== false"
          type="button"
          :class="{ primary: installSource === 'local' }"
          @click="installSource = 'local'"
        >复制导入本机目录</button>
        <button type="button" @click="refreshInstall">重新检测服务端</button>
        <button
          v-if="instanceId && !installState?.installing"
          type="button"
          class="danger"
          style="margin-inline-start: auto"
          @click="emit('requestDelete', instanceId)"
        >删除此实例</button>
      </div>

      <form v-if="installSource === 'auto'" @submit.prevent="startInstall">
        <p v-if="activeAdapter?.setup?.version_hint" class="muted">{{ activeAdapter.setup.version_hint }}</p>
        <div class="field">
          <div class="row" style="justify-content: space-between">
            <label for="wiz-ver">选择服务端版本（官方版本列表）</label>
            <button type="button" :disabled="loadingVersions" @click="fetchOfficialVersions(selectedVersion === '__custom__' ? customVersion : selectedVersion)">
              {{ loadingVersions ? '正在获取官方列表…' : '刷新官方版本' }}
            </button>
          </div>
          <select id="wiz-ver" v-model="selectedVersion">
            <option v-if="versions.length === 0" value="">正在加载版本列表…</option>
            <option v-for="v in versions" :key="v.id" :value="v.id">{{ v.label }}</option>
            <option v-if="activeAdapter?.setup?.allow_custom_version" value="__custom__">手动输入其他分支 / Tag…</option>
          </select>
        </div>
        <div v-if="selectedVersion === '__custom__'" class="field">
          <label for="wiz-custom-ver">手动指定分支 / Tag *</label>
          <input id="wiz-custom-ver" v-model="customVersion" required placeholder="例如：alpha21.2 / v3.4.0 / v5.2.4" />
        </div>
        <div class="field">
          <label for="wiz-srv-dir">服务端安装路径（不存在会自动创建，留空使用默认目录）</label>
          <div class="input-with-btn">
            <input id="wiz-srv-dir" v-model="serverDirInput" :placeholder="installState?.server_dir || 'server'" />
            <button type="button" @click="openDirPicker('server')">选择目录…</button>
          </div>
        </div>
        <details v-if="activeAdapter?.setup?.supports_steam_auth" style="margin-bottom: 0.85rem">
          <summary class="muted" style="cursor: pointer">高级：私有加密分支 Steam 登录（公开版与历史稳定版无需填写）</summary>
          <div class="field-grid" style="margin-top: 0.5rem">
            <div class="field">
              <label for="wiz-st-user">Steam 账号</label>
              <input id="wiz-st-user" v-model="steamUser" placeholder="公开版请留空走匿名下载" autocomplete="off" />
            </div>
            <div class="field">
              <label for="wiz-st-pass">Steam 密码（不落盘保存）</label>
              <input id="wiz-st-pass" v-model="steamPass" type="password" placeholder="匿名下载请留空" autocomplete="off" />
            </div>
          </div>
        </details>
        <div class="row">
          <button type="submit" class="primary" :disabled="installState?.installing">
            {{ installState?.installing ? '正在安装中…' : installedReady ? '重新校验 / 更新服务端' : '开始下载安装服务端' }}
          </button>
          <button type="button" class="primary" :disabled="!installedReady" @click="goStep(3)">下一步：世界与服务器设置 →</button>
        </div>
      </form>

      <form v-else-if="installSource === 'modpack'" @submit.prevent="importModpackStep2">
        <p class="muted" style="margin-top: 0">
          无需提前解压或先下 Fabric 核心：直接导入<strong>完整服务端整合包</strong>（如 <code>方可梦服务端.zip</code>）或<strong>客户端整合包</strong>（<code>.zip</code> / <code>.mrpack</code> 自动剔除纯客户端模组并联网下载远程模组），自动识别 MC 版本、<code>user_jvm_args.txt</code> 内存建议与匹配 JDK。
        </p>
        <div class="row" style="margin-bottom: 0.75rem">
          <div class="seg-control" role="tablist" aria-label="整合包类型">
            <button type="button" role="tab" :aria-selected="mcPackMode === 'server'" @click="mcPackMode = 'server'">服务端整合包（直接部署 .zip）</button>
            <button type="button" role="tab" :aria-selected="mcPackMode === 'client'" @click="mcPackMode = 'client'">客户端整合包（自动转服务端）</button>
          </div>
          <div class="seg-control" role="tablist" aria-label="导入方式">
            <button type="button" role="tab" :aria-selected="mcPackInput === 'upload'" @click="mcPackInput = 'upload'">浏览器上传（≤16 GiB）</button>
            <button type="button" role="tab" :aria-selected="mcPackInput === 'local_path'" @click="mcPackInput = 'local_path'">本机压缩包路径（零上传）</button>
          </div>
        </div>

        <div v-if="mcPackInput === 'local_path'" class="field">
          <label for="wiz-pack-local">本机整合包压缩文件绝对路径（适合 3GB+ 大包，免走浏览器上传）*</label>
          <input id="wiz-pack-local" v-model="mcPackLocalPath" required placeholder="例如：D:\桌面\方可梦服务端_6.0.2fix_20261022.zip" />
        </div>
        <div v-else class="field">
          <label for="wiz-pack-file">选择整合包压缩文件（.zip 或 .mrpack）*</label>
          <input id="wiz-pack-file" type="file" accept=".zip,.mrpack" @change="onMcPackFile" />
          <span v-if="mcPackFile" class="muted">已选：{{ mcPackFile.name }}（{{ fmtBytes(mcPackFile.size) }}）</span>
        </div>

        <div class="field">
          <label for="wiz-pack-srv-dir">目标安装目录（不存在会自动创建，留空使用默认目录）</label>
          <div class="input-with-btn">
            <input id="wiz-pack-srv-dir" v-model="serverDirInput" :placeholder="installState?.server_dir || 'server'" />
            <button type="button" @click="openDirPicker('server')">选择目录…</button>
          </div>
        </div>

        <div v-if="mcPackBusy" style="margin-bottom: 0.9rem">
          <div class="row" style="justify-content: space-between; margin-bottom: 0.25rem">
            <span class="muted">{{ mcPackStageMsg || '正在处理整合包…' }}</span>
            <span v-if="mcPackInput === 'upload'" class="muted">{{ mcPackUploadPct }}%</span>
          </div>
          <progress
            class="progress-bar"
            :value="mcPackInput === 'upload' && mcPackUploadPct < 100 ? mcPackUploadPct : undefined"
            max="100"
          ></progress>
        </div>

        <div class="row">
          <button type="submit" class="primary" :disabled="mcPackBusy || installState?.installing">
            {{ mcPackBusy ? '正在部署整合包…' : mcPackMode === 'client' ? '导入并转为服务端' : '导入并部署服务端整合包' }}
          </button>
          <button type="button" class="primary" :disabled="!installedReady || mcPackBusy" @click="goStep(3)">下一步：世界与服务器设置 →</button>
        </div>

        <div v-if="mcPackReport" class="section-split">
          <div class="banner ok">
            <strong>导入完成</strong>（{{ mcPackReport.format.toUpperCase() }}<template v-if="mcPackReport.loader_detected"> · {{ mcPackReport.loader_detected }}</template><template v-if="mcPackReport.mc_version_detected"> · MC {{ mcPackReport.mc_version_detected }}</template><template v-if="mcPackReport.recommended_memory_mb"> · 建议内存 {{ mcPackReport.recommended_memory_mb }} MB</template>）：
            总模组 <strong>{{ mcPackReport.total_mods }}</strong>，保留 <strong>{{ mcPackReport.kept_mods }}</strong>，已隔离仅客户端模组 <strong>{{ mcPackReport.removed_client_only.length }}</strong>，部署文件 {{ mcPackReport.overrides_copied }} 个<template v-if="mcPackReport.remote_downloaded || mcPackReport.remote_failed">，远程下载 <strong>{{ mcPackReport.remote_downloaded || 0 }}</strong><template v-if="mcPackReport.remote_failed">（失败 <strong>{{ mcPackReport.remote_failed }}</strong>）</template></template>。
          </div>
          <p v-for="w in mcPackReport.warnings || []" :key="w" class="banner">{{ w }}</p>
          <div v-if="mcPackReport.removed_client_only.length" class="table-wrapper" style="max-block-size: 240px">
            <table>
              <thead><tr><th>已隔离客户端模组</th><th>Mod ID</th><th>隔离原因</th></tr></thead>
              <tbody>
                <tr v-for="rm in mcPackReport.removed_client_only" :key="rm.file">
                  <td data-label="模组">{{ rm.name || rm.file }}</td>
                  <td data-label="Mod ID"><code>{{ rm.mod_id || '-' }}</code></td>
                  <td data-label="原因" class="muted">{{ rm.reason }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </form>

      <form v-else @submit.prevent="startInstall">
        <p class="muted">
          {{ installSource === 'link'
            ? '零拷贝关联：不复制文件（适合 15GB+ 七日杀），直接从所填目录启动并同步模组；请确认填写绝对路径。'
            : (activeAdapter?.setup?.local_import_hint || '将本机已有服务端文件复制隔离到实例目录中。') }}
        </p>
        <div class="field">
          <label for="wiz-local-dir">本地服务端绝对路径<span class="req-mark">*</span></label>
          <div class="input-with-btn">
            <input id="wiz-local-dir" v-model="localDir" required placeholder="例如：D:\apps\fwduan 或 /opt/tshock" />
            <button type="button" @click="openDirPicker('local')">选择目录…</button>
          </div>
        </div>
        <div v-if="installSource === 'local'" class="field">
          <label for="wiz-copy-srv-dir">目标安装路径（不存在会自动创建，留空复制到默认实例目录）</label>
          <div class="input-with-btn">
            <input id="wiz-copy-srv-dir" v-model="serverDirInput" :placeholder="installState?.server_dir || 'server'" />
            <button type="button" @click="openDirPicker('server')">选择目录…</button>
          </div>
        </div>
        <div class="row">
          <button type="submit" class="primary" :disabled="installState?.installing">
            {{ installState?.installing ? '处理中…' : installSource === 'link' ? '关联该目录并检测' : '复制导入服务端' }}
          </button>
          <button type="button" class="primary" :disabled="!installedReady" @click="goStep(3)">下一步：世界与服务器设置 →</button>
        </div>
      </form>
    </div>

    <!-- Step 3: Game-specific World & Server settings -->
    <form v-else-if="step === 3 && settingsData" @submit.prevent="saveSettingsStep(needsWorldConfirm)">
      <p class="banner">
        已自动分配不冲突端口：
        <code v-if="settingsData.ports.game_tcp">TCP {{ settingsData.ports.game_tcp }}</code>
        <code v-if="settingsData.ports.game_udp_start"> · UDP {{ settingsData.ports.game_udp_start }}-{{ settingsData.ports.game_udp_end }}</code>
        <code v-if="settingsData.ports.telnet_tcp"> · Telnet {{ settingsData.ports.telnet_tcp }}</code>
        <code v-if="settingsData.ports.web_dashboard_tcp"> · REST {{ settingsData.ports.web_dashboard_tcp }}</code>
        — 若与朋友联机，请放行游戏 TCP/UDP 端口或使用内网穿透。
      </p>

      <div class="row" style="justify-content: space-between; margin-bottom: 0.5rem">
        <h3 style="margin: 0">世界与存档路径</h3>
        <button type="button" @click="loadStep3">重新扫描地图 / 配置</button>
      </div>
      <div class="field-grid">
        <div v-for="f in settingsData.schema.world_fields || []" :key="f.key" class="field">
          <label :for="`set-${f.key}`">{{ f.label }}<span v-if="f.required"> *</span></label>
          <select v-if="f.type === 'select'" :id="`set-${f.key}`" v-model="formValues[f.key]">
            <option v-for="opt in f.options || []" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
          </select>
          <template v-else-if="f.type === 'combobox'">
            <select
              :id="`set-${f.key}`"
              :value="customCombobox[f.key] ? '__custom__' : formValues[f.key]"
              @change="(ev) => {
                const v = (ev.target as HTMLSelectElement).value
                needsWorldConfirm = false
                if (v === '__custom__') {
                  customCombobox[f.key] = true
                  if ((f.options || []).some((o) => o.value === formValues[f.key])) formValues[f.key] = ''
                } else {
                  customCombobox[f.key] = false
                  formValues[f.key] = v
                }
              }"
            >
              <option v-for="opt in f.options || []" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
              <option value="__custom__">手动输入其他名称…</option>
            </select>
            <input
              v-if="customCombobox[f.key]"
              v-model="formValues[f.key]"
              :placeholder="f.placeholder"
              :required="f.required"
              style="margin-top: 0.35rem"
              @input="needsWorldConfirm = false"
            />
          </template>
          <input
            v-else
            :id="`set-${f.key}`"
            v-model="formValues[f.key]"
            :type="f.type === 'password' ? 'password' : f.type === 'number' ? 'number' : 'text'"
            :placeholder="f.placeholder"
            :required="f.required"
            @input="needsWorldConfirm = false"
          />
          <span v-if="f.help" class="muted">{{ f.help }}</span>
          <span v-if="(f.key === 'WorldGenSize' || f.key === 'WorldGenSeed') && formValues.game_world && formValues.game_world !== 'RWG'" class="muted">
            当前地图为 <code>{{ formValues.game_world }}</code>，此项仅选择 RWG 随机地图时生效
          </span>
        </div>
        <div class="field">
          <label for="set-save-dir">存档目录（可填绝对路径放到其他磁盘）</label>
          <div class="input-with-btn">
            <input id="set-save-dir" v-model="formValues.save_dir" placeholder="saves" />
            <button type="button" @click="openDirPicker('save')">选择目录…</button>
          </div>
          <span class="muted">当前解析路径：<code>{{ settingsData.save_dir }}</code></span>
        </div>
      </div>

      <h3 style="margin-top: 0.75rem">服务器设置</h3>
      <div class="field-grid">
        <div v-for="f in settingsData.schema.server_fields || []" :key="f.key" class="field">
          <label :for="`set-${f.key}`">{{ f.label }}<span v-if="f.required"> *</span></label>
          <select v-if="f.type === 'select'" :id="`set-${f.key}`" v-model="formValues[f.key]">
            <option v-for="opt in f.options || []" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
          </select>
          <input
            v-else
            :id="`set-${f.key}`"
            v-model="formValues[f.key]"
            :type="f.type === 'password' ? 'password' : f.type === 'number' ? 'number' : 'text'"
            :placeholder="f.placeholder"
            :required="f.required"
            autocomplete="off"
          />
          <span v-if="f.help" class="muted">{{ f.help }}</span>
        </div>
      </div>

      <p v-if="settingsError" class="banner error" role="alert" style="margin-top: 0.9rem">
        保存失败：{{ settingsError }}
      </p>
      <p v-if="needsWorldConfirm" class="banner error" role="alert" style="margin-top: 0.9rem">
        检测到世界/存档绑定变更，可能开启新存档。如确认变更，请再次点击“确认变更并保存”。
      </p>
      <div class="row" style="margin-top: 1rem">
        <button type="button" @click="goStep(2)">← 上一步</button>
        <button type="submit" :class="needsWorldConfirm ? 'danger' : 'primary'" :disabled="savingSettings">
          {{ savingSettings ? '保存中…' : needsWorldConfirm ? '确认变更并保存 →' : '保存设置并下一步 →' }}
        </button>
      </div>
    </form>
    <p v-else-if="step === 3" class="muted">正在加载配置表单…</p>

    <!-- Step 4: Optional Mods / Plugins -->
    <div v-else-if="step === 4">
      <template v-if="activeAdapter?.features?.mods !== false">
        <InstanceOps
          :instance-id="instanceId"
          tab="mods"
          :features="activeAdapter?.features"
          @notify="(m) => emit('notify', m)"
          @error="(m) => emit('error', m)"
          @refresh="emit('refresh')"
        />
      </template>
      <p v-else class="banner">当前游戏适配器无需额外配置模组/插件，可直接进入下一步开服。</p>
      <div class="row" style="margin-top: 0.85rem">
        <button type="button" @click="goStep(3)">← 上一步</button>
        <button type="button" class="primary" @click="goStep(5)">完成{{ activeAdapter?.features?.mods_label || '模组配置' }}，前往开服 →</button>
      </div>
    </div>

    <!-- Step 5: Launch -->
    <div v-else-if="step === 5">
      <div class="banner ok">
        <p style="margin: 0 0 0.35rem">
          一切就绪！实例 <strong>{{ instanceId }}</strong>（{{ activeAdapter?.name }} · 版本 <code>{{ (selectedVersion === '__custom__' ? customVersion : selectedVersion) || settingsData?.version || activeAdapter?.setup?.versions?.[0]?.id || 'latest' }}</code>）已完成安装与配置。
        </p>
        <p class="muted" style="margin: 0">
          服务端目录：<code>{{ settingsData?.server_dir || installState?.server_dir }}</code> · 存档目录：<code>{{ settingsData?.save_dir || installState?.save_dir }}</code>
        </p>
      </div>
      <div class="row">
        <button type="button" @click="goStep(4)">← 返回模组</button>
        <button type="button" class="primary" :disabled="starting" @click="launchServer">
          {{ starting ? '正在启动…' : '立即开服并进入控制台' }}
        </button>
      </div>
    </div>
    <DirPicker ref="dirPicker" @select="onDirPicked" />
  </section>
</template>
