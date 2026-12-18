import type {
  Deployment,
  EventItem,
  ImageCacheDetails,
  Page,
  PollerStatus,
  Project,
  Target,
  User,
  WebhookEndpoint,
} from './types'

const TIMEOUT_MS = 15000
const TOKEN_KEY = 'preview-deployer-token'

export class ApiError extends Error {
  code: string
  constructor(message: string, code = 'unknown') {
    super(message)
    this.code = code
  }
}

export function getToken(): string {
  return localStorage.getItem(TOKEN_KEY) ?? ''
}

export function setToken(token: string): void {
  if (token) localStorage.setItem(TOKEN_KEY, token)
  else localStorage.removeItem(TOKEN_KEY)
}

async function send(path: string, init: RequestInit = {}): Promise<unknown> {
  const controller = new AbortController()
  const timer = window.setTimeout(() => controller.abort(), TIMEOUT_MS)
  const headers: Record<string, string> = { ...(init.headers as Record<string, string>) }
  if (init.body) headers['Content-Type'] = 'application/json'
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`

  let resp: Response
  try {
    resp = await fetch(`/api/v1${path}`, { ...init, headers, signal: controller.signal })
  } catch {
    throw new ApiError('无法连接后端服务，请确认服务已启动', 'network')
  } finally {
    window.clearTimeout(timer)
  }
  if (resp.status === 401) {
    setToken('')
    throw new ApiError('登录状态已失效，请重新登录', 'unauthorized')
  }
  const text = await resp.text()
  const body = text ? safeJSON(text) : null
  if (!resp.ok) {
    const msg = (body as { error?: string } | null)?.error ?? `请求失败（HTTP ${resp.status}）`
    throw new ApiError(msg, (body as { code?: string } | null)?.code ?? 'http_error')
  }
  return body
}

// request unwraps a single ``{data: ...}`` envelope.
async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const body = await send(path, init)
  return (((body as { data?: T } | null)?.data ?? (body as T))) as T
}

// requestPage keeps the paging envelope. List views read `page.data` for rows
// and `page.total` for counts, so unwrapping here would set both to undefined
// (symptom: clicking 新增项目 threw "Cannot read properties of undefined
// (reading '0')" on `targets[0]`).
async function requestPage<T>(path: string): Promise<Page<T>> {
  const body = (await send(path)) as Partial<Page<T>> | null
  if (!body || !Array.isArray(body.data)) {
    return { data: [], total: 0, page: 1, page_size: 0 }
  }
  return {
    data: body.data,
    total: body.total ?? body.data.length,
    page: body.page ?? 1,
    page_size: body.page_size ?? body.data.length,
  }
}

function safeJSON(text: string): unknown {
  try {
    return JSON.parse(text)
  } catch {
    return null
  }
}

export const api = {
  login: (username: string, password: string) =>
    request<{ token: string; user: { id: number; username: string; role: 'admin' | 'user' } }>(
      '/auth/login',
      { method: 'POST', body: JSON.stringify({ username, password }) },
    ),
  me: () => request<{ id: number; username: string; role: 'admin' | 'user' }>('/auth/me'),
  oidcStatus: () => request<{ enabled: boolean; issuer?: string }>('/auth/oidc/status'),
  changePassword: (oldPassword: string, newPassword: string) =>
    request('/auth/password', {
      method: 'PUT',
      body: JSON.stringify({ old_password: oldPassword, new_password: newPassword }),
    }),
  listProjects: () => requestPage<Project>('/projects?page_size=100'),
  createProject: (body: unknown) => request('/projects', { method: 'POST', body: JSON.stringify(body) }),
  updateProject: (id: number, body: unknown) =>
    request(`/projects/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteProject: (id: number) => request(`/projects/${id}`, { method: 'DELETE' }),
  rotateSecret: (id: number) => request(`/projects/${id}/rotate-secret`, { method: 'POST' }),
  listTargets: () => requestPage<Target>('/targets?page_size=100'),
  createTarget: (body: unknown) => request('/targets', { method: 'POST', body: JSON.stringify(body) }),
  updateTarget: (id: number, body: unknown) =>
    request(`/targets/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteTarget: (id: number) => request(`/targets/${id}`, { method: 'DELETE' }),
  listDeployments: (
    filters: {
      q?: string
      status?: string
      source?: string
      vmStatus?: string
      appStatus?: string
      page?: number
      pageSize?: number
    } = {},
  ) => {
    const params = new URLSearchParams({
      page: String(filters.page ?? 1),
      page_size: String(filters.pageSize ?? 20),
    })
    if (filters.q) params.set('q', filters.q)
    if (filters.status) params.set('status', filters.status)
    if (filters.source) params.set('source', filters.source)
    if (filters.vmStatus) params.set('vm_status', filters.vmStatus)
    if (filters.appStatus) params.set('app_status', filters.appStatus)
    return requestPage<Deployment>(`/deployments?${params.toString()}`)
  },
  destroyDeployment: (id: number) => request(`/deployments/${id}/destroy`, { method: 'POST' }),
  redeployDeployment: (id: number, rebuild = false) =>
    request(`/deployments/${id}/redeploy${rebuild ? '?rebuild=1' : ''}`, { method: 'POST' }),
  listEvents: (params: { page?: number; pageSize?: number } = {}) =>
    requestPage<EventItem>(
      `/events?page=${params.page ?? 1}&page_size=${params.pageSize ?? 20}`,
    ),
  listUsers: () => requestPage<User>('/users?page_size=100'),
  createUser: (body: unknown) => request('/users', { method: 'POST', body: JSON.stringify(body) }),
  deleteUser: (id: number) => request(`/users/${id}`, { method: 'DELETE' }),
  listWebhookEndpoints: () => request<WebhookEndpoint[]>('/webhook-endpoints'),
  createWebhookEndpoint: (body: unknown) =>
    request('/webhook-endpoints', { method: 'POST', body: JSON.stringify(body) }),
  deleteWebhookEndpoint: (id: number) =>
    request(`/webhook-endpoints/${id}`, { method: 'DELETE' }),
  getSettings: () => request<PollerStatus>('/settings'),
  saveOutboundProxy: (proxy: string, noProxy: string) =>
    request<PollerStatus>('/settings', {
      method: 'PUT',
      body: JSON.stringify({ outbound_proxy: proxy, outbound_no_proxy: noProxy }),
    }),
  saveOIDC: (payload: {
    oidc_issuer: string
    oidc_client_id: string
    oidc_client_secret?: string
    oidc_redirect_url: string
    oidc_admin_groups: string
    oidc_default_role: string
    oidc_insecure_skip_verify?: boolean
    oidc_ca_pem?: string
  }) =>
    request<PollerStatus>('/settings', { method: 'PUT', body: JSON.stringify(payload) }),
  imageCacheDetails: () => request<ImageCacheDetails>('/settings/image-cache'),
  testOIDC: () =>
    request<{ ok: boolean; error?: string }>('/settings/oidc-test', {
      method: 'POST',
      body: JSON.stringify({}),
    }),
  testOutboundProxy: () =>
    request<{ ok: boolean; status?: number; ms: number; error?: string }>('/settings/proxy-test', {
      method: 'POST',
      body: JSON.stringify({}),
    }),
  updateSettings: (pollInterval: string, reclaimOnFailure?: boolean, imageCache?: boolean) =>
    request<PollerStatus>('/settings', {
      method: 'PUT',
      body: JSON.stringify({
        poll_interval: pollInterval,
        ...(reclaimOnFailure === undefined ? {} : { reclaim_on_failure: reclaimOnFailure }),
        ...(imageCache === undefined ? {} : { image_cache_enabled: imageCache }),
      }),
    }),
  pollNow: () => request('/settings/poll-now', { method: 'POST' }),
}
