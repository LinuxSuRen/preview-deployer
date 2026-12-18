import { reactive } from 'vue'
import { api, getToken, setToken } from './api'
import type { User } from './types'

export const auth = reactive<{ user: User | null; ready: boolean }>({ user: null, ready: false })

// takeTokenFromURL picks up the token handed back by the portal login callback.
// It travels in the fragment, so it never reached a server or a referer header.
export function takeTokenFromURL(): void {
  const raw = window.location.hash.replace(/^#/, '')
  if (!raw) {
    return
  }
  const params = new URLSearchParams(raw)
  const token = params.get('token')
  if (!token) {
    return
  }
  setToken(token)
  const next = params.get('next') || '/'
  window.history.replaceState(null, '', next.startsWith('/') ? next : '/')
}

export async function boot(): Promise<void> {
  takeTokenFromURL()
  if (getToken()) {
    try {
      auth.user = await api.me()
    } catch {
      setToken('')
    }
  }
  auth.ready = true
}

export async function login(username: string, password: string): Promise<void> {
  const res = await api.login(username, password)
  setToken(res.token)
  auth.user = res.user as User
}

export function logout(): void {
  setToken('')
  auth.user = null
}
