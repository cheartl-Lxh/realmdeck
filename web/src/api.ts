export interface ApiErrorInfo {
  title: string
  message: string
  hint?: string
  status?: number
  raw?: string
}

export class ApiError extends Error {
  status?: number
  payload?: unknown
  hint?: string

  constructor(message: string, opts?: { status?: number; payload?: unknown; hint?: string }) {
    super(message)
    this.name = 'ApiError'
    this.status = opts?.status
    this.payload = opts?.payload
    this.hint = opts?.hint
  }
}

const exactMessageMap: Record<string, { message: string; hint?: string }> = {
  'invalid json': { message: '请求参数格式有误（JSON 无效）', hint: '请刷新页面后重试。' },
  'invalid credentials': { message: '用户名或密码不正确', hint: '请核对大小写与首尾空格后重试。' },
  unauthorized: { message: '登录状态已失效，请重新登录', hint: '长时间未操作或服务已重启时需重新认证。' },
  'instance not found': { message: '未找到对应实例（可能已被删除）', hint: '请点击左侧「刷新」同步最新实例列表。' },
  'deletion requires ?confirm=true': { message: '删除操作缺少确认参数', hint: '请在删除确认弹窗中点击「确认删除」。' },
  'an install job is already running for this instance': {
    message: '当前实例已有安装任务正在运行',
    hint: '请等待当前下载/安装完成后再操作。',
  },
}

const statusFallbackMap: Record<number, { message: string; hint: string }> = {
  400: { message: '请求参数不符合要求', hint: '请检查表单必填项、路径或数值范围后重试。' },
  401: { message: '登录已过期或未授权', hint: '请重新登录控制台后再操作。' },
  403: { message: '当前账号无权限执行此操作', hint: '请使用管理员账号登录后重试。' },
  404: { message: '目标资源不存在', hint: '实例或文件可能已被移动或删除，请刷新后重试。' },
  409: { message: '当前状态冲突，操作被拦截', hint: '若涉及运行中的实例或重复任务，请先停止或等待任务结束。' },
  413: { message: '上传内容超出大小限制', hint: '请精简压缩包内容或改用本机目录关联方式导入。' },
  500: { message: '控制台后端处理失败', hint: '请复制错误详情并检查 RealmDeck 终端输出或日志文件。' },
  502: { message: '上游接口或远程服务响应异常', hint: '可能是 GitHub / Steam / Modrinth 网络波动，请稍后重试。' },
  503: { message: '服务暂时不可用', hint: '请稍后重试，或确认目标服务进程正常。' },
  504: { message: '上游服务或请求超时', hint: '请检查本机网络连接或代理设置后重试。' },
  507: { message: '目标磁盘剩余空间不足', hint: '请清理旧快照/无用文件，或将目录切换到剩余空间更充足的盘符。' },
}

function normalizeServerError(rawMsg: string, status: number, payload: Record<string, unknown>): ApiError {
  const trimmed = rawMsg.trim()
  const lower = trimmed.toLowerCase()
  const mapped = exactMessageMap[lower]
  const fallback = statusFallbackMap[status]
  const extraHint = typeof payload.hint === 'string' && payload.hint.trim() ? payload.hint.trim() : undefined

  if (mapped) {
    return new ApiError(mapped.message, { status, payload, hint: extraHint || mapped.hint })
  }
  if (!trimmed) {
    return new ApiError(fallback?.message || `请求失败（HTTP ${status}）`, {
      status,
      payload,
      hint: extraHint || fallback?.hint,
    })
  }
  const detail = typeof payload.detail === 'string' && payload.detail.trim() ? `（${payload.detail.trim()}）` : ''
  return new ApiError(`${trimmed}${detail}`, {
    status,
    payload,
    hint: extraHint || fallback?.hint,
  })
}

export function describeError(err: unknown, fallbackTitle = '操作失败'): ApiErrorInfo {
  if (err instanceof ApiError) {
    return {
      title: fallbackTitle,
      message: err.message,
      hint: err.hint,
      status: err.status,
      raw: err.status ? `[HTTP ${err.status}] ${err.message}` : err.message,
    }
  }
  const msg = err instanceof Error ? err.message : String(err || '')
  const trimmed = msg.trim()
  if (/failed to fetch|networkerror|load failed/i.test(trimmed)) {
    return {
      title: fallbackTitle,
      message: '无法连接到 RealmDeck 后端服务',
      hint: '请确认 RealmDeck 进程仍在运行，且浏览器访问的地址与监听端口正确。',
      raw: trimmed || 'Network error',
    }
  }
  return {
    title: fallbackTitle,
    message: trimmed || '发生未知错误，请稍后重试。',
    raw: trimmed || 'Unknown error',
  }
}

export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const isForm = init?.body instanceof FormData
  const headers: Record<string, string> = {
    ...(init?.headers as Record<string, string> | undefined),
  }
  if (!isForm && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json'
  }
  let res: Response
  try {
    res = await fetch(path, {
      credentials: 'same-origin',
      ...init,
      headers,
    })
  } catch (e) {
    const raw = e instanceof Error ? e.message : String(e)
    throw new ApiError('无法连接到 RealmDeck 后端服务', {
      payload: raw,
      hint: '请确认 RealmDeck 进程仍在运行，且浏览器访问的地址与监听端口正确。',
    })
  }
  const text = await res.text()
  let data: Record<string, unknown> = {}
  if (text) {
    try {
      const parsed = JSON.parse(text)
      if (parsed && typeof parsed === 'object') data = parsed as Record<string, unknown>
    } catch {
      if (!res.ok) {
        const snippet = text.replace(/\s+/g, ' ').trim().slice(0, 180)
        throw normalizeServerError(snippet, res.status, {})
      }
    }
  }
  if (!res.ok) {
    const rawErr = typeof data.error === 'string' ? data.error : typeof data.message === 'string' ? data.message : ''
    throw normalizeServerError(rawErr, res.status, data)
  }
  return data as T
}
