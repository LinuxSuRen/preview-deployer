import { auth } from './auth'

export const PERMISSIONS = {
  manageTargets: 'admin',
  manageProjects: 'admin',
  manageUsers: 'admin',
  manageWebhooks: 'admin',
} as const

export function isAdmin(): boolean {
  return auth.user?.role === 'admin'
}
