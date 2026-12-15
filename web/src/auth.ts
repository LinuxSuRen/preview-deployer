import { reactive } from 'vue'
import { api, getToken, setToken } from './api'
import type { User } from './types'

export const auth = reactive<{ user: User | null; ready: boolean }>({ user: null, ready: false })

export async function boot(): Promise<void> {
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
