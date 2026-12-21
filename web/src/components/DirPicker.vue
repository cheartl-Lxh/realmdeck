<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../api'

interface DirEntry {
  name: string
  path: string
}

interface DirListResp {
  path: string
  parent: string
  exists: boolean
  dirs: DirEntry[]
  free_bytes: number
}

const emit = defineEmits<{
  select: [path: string]
}>()

const dlg = ref<HTMLDialogElement | null>(null)
const currentPath = ref('')
const parentPath = ref('')
const exists = ref(true)
const dirs = ref<DirEntry[]>([])
const freeBytes = ref(0)
const loading = ref(false)
const err = ref('')
const newFolderName = ref('')
const creating = ref(false)

function fmtBytes(n: number): string {
  if (!n) return ''
  if (n >= 1024 ** 3) return `${(n / 1024 ** 3).toFixed(1)} GB 可用`
  if (n >= 1024 ** 2) return `${(n / 1024 ** 2).toFixed(1)} MB 可用`
  return `${(n / 1024).toFixed(0)} KB 可用`
}

async function load(target: string) {
  loading.value = true
  err.value = ''
  try {
    const res = await api<DirListResp>(`/api/fs/dirs?path=${encodeURIComponent(target)}`)
    currentPath.value = res.path
    parentPath.value = res.parent
    exists.value = res.exists
    dirs.value = res.dirs || []
    freeBytes.value = res.free_bytes || 0
  } catch (e) {
    err.value = (e as Error).message
  } finally {
    loading.value = false
  }
}

function open(initialPath = '') {
  newFolderName.value = ''
  dlg.value?.showModal()
  void load(initialPath)
}

async function createFolder() {
  const name = newFolderName.value.trim()
  if (!name || !currentPath.value) return
  creating.value = true
  err.value = ''
  try {
    const sep = currentPath.value.includes('\\') ? '\\' : '/'
    const full = currentPath.value.endsWith(sep)
      ? `${currentPath.value}${name}`
      : `${currentPath.value}${sep}${name}`
    const res = await api<{ path: string }>('/api/fs/mkdir', {
      method: 'POST',
      body: JSON.stringify({ path: full }),
    })
    newFolderName.value = ''
    await load(res.path)
  } catch (e) {
    err.value = (e as Error).message
  } finally {
    creating.value = false
  }
}

function confirmPick() {
  if (!currentPath.value) return
  emit('select', currentPath.value)
  dlg.value?.close()
}

defineExpose({ open })
</script>

<template>
  <dialog ref="dlg" class="dir-picker-dialog" aria-labelledby="dir-picker-title">
    <h1 id="dir-picker-title">选择目录</h1>

    <div class="input-with-btn" style="margin-bottom: 0.65rem">
      <input
        v-model="currentPath"
        placeholder="输入路径后回车跳转，如 D:\apps\fwduan"
        @keydown.enter.prevent="load(currentPath)"
      />
      <button type="button" @click="load(currentPath)">跳转</button>
    </div>

    <div class="row" style="justify-content: space-between; margin-bottom: 0.5rem">
      <div class="row">
        <button type="button" :disabled="loading || (!currentPath && !parentPath)" @click="load(parentPath)">← 上一级</button>
        <button type="button" :disabled="loading" @click="load('')">盘符列表</button>
      </div>
      <span v-if="freeBytes" class="muted">{{ fmtBytes(freeBytes) }}</span>
    </div>

    <p v-if="err" class="banner error" role="alert">{{ err }}</p>
    <p v-else-if="!exists && currentPath" class="banner">
      目录 <code>{{ currentPath }}</code> 尚不存在；选择后安装时会自动创建。
    </p>

    <div class="dir-list" role="listbox" aria-label="子目录列表">
      <div v-if="loading" class="muted" style="padding: 0.75rem">加载中…</div>
      <div v-else-if="dirs.length === 0" class="muted" style="padding: 0.75rem">当前目录下无子文件夹</div>
      <button
        v-for="d in dirs"
        :key="d.path"
        type="button"
        class="dir-item"
        @click="load(d.path)"
      >
        <span>📁</span>
        <span class="dir-item-name">{{ d.name }}</span>
      </button>
    </div>

    <div v-if="currentPath" class="input-with-btn" style="margin-top: 0.75rem">
      <input v-model="newFolderName" placeholder="在当前目录下新建文件夹名…" @keydown.enter.prevent="createFolder" />
      <button type="button" :disabled="creating || !newFolderName.trim()" @click="createFolder">
        {{ creating ? '创建中…' : '新建' }}
      </button>
    </div>

    <div class="row" style="justify-content: flex-end; margin-top: 1rem">
      <button type="button" @click="dlg?.close()">取消</button>
      <button type="button" class="primary" :disabled="!currentPath" @click="confirmPick">选择此目录</button>
    </div>
  </dialog>
</template>
