import type { Deployment, EventItem, Page, Project, Target, User, WebhookEndpoint } from './types'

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

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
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
  return ((body as { data?: T } | null)?.data ?? (body as T)) as T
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
  changePassword: (oldPassword: string, newPassword: string) =>
    request('/auth/password', {
      method: 'PUT',
      body: JSON.stringify({ old_password: oldPassword, new_password: newPassword }),
    }),
  listProjects: () => request<Page<Project>>('/projects?page_size=100'),
  createProject: (body: unknown) => request('/projects', { method: 'POST', body: JSON.stringify(body) }),
  updateProject: (id: number, body: unknown) =>
    request(`/projects/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteProject: (id: number) => request(`/projects/${id}`, { method: 'DELETE' }),
  rotateSecret: (id: number) => request(`/projects/${id}/rotate-secret`, { method: 'POST' }),
  listTargets: () => request<Page<Target>>('/targets?page_size=100'),
  createTarget: (body: unknown) => request('/targets', { method: 'POST', body: JSON.stringify(body) }),
  updateTarget: (id: number, body: unknown) =>
    request(`/targets/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteTarget: (id: number) => request(`/targets/${id}`, { method: 'DELETE' }),
  listDeployments: () => request<Page<Deployment>>('/deployments?page_size=100'),
  destroyDeployment: (id: number) => request(`/deployments/${id}/destroy`, { method: 'POST' }),
  listEvents: () => request<Page<EventItem>>('/events?page_size=100'),
  listUsers: () => request<Page<User>>('/users?page_size=100'),
  createUser: (body: unknown) => request('/users', { method: 'POST', body: JSON.stringify(body) }),
  deleteUser: (id: number) => request(`/users/${id}`, { method: 'DELETE' }),
  listWebhookEndpoints: () => request<WebhookEndpoint[]>('/webhook-endpoints'),
  createWebhookEndpoint: (body: unknown) =>
    request('/webhook-endpoints', { method: 'POST', body: JSON.stringify(body) }),
  deleteWebhookEndpoint: (id: number) =>
    request(`/webhook-endpoints/${id}`, { method: 'DELETE' }),
}
