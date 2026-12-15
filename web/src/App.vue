<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { auth, boot, logout } from '@/auth'
import { isAdmin } from '@/permission'
import LoginView from '@/views/LoginView.vue'
import DashboardView from '@/views/DashboardView.vue'
import ProjectsView from '@/views/ProjectsView.vue'
import TargetsView from '@/views/TargetsView.vue'
import EventsView from '@/views/EventsView.vue'
import UsersView from '@/views/UsersView.vue'
import SettingsView from '@/views/SettingsView.vue'

const active = ref('dashboard')

const tabs = computed(() => {
  const base = [
    { key: 'dashboard', label: '预览环境', view: DashboardView },
    { key: 'projects', label: '项目', view: ProjectsView },
    { key: 'events', label: '事件', view: EventsView },
  ]
  if (isAdmin()) {
    base.push({ key: 'targets', label: '目标', view: TargetsView })
    base.push({ key: 'users', label: '用户', view: UsersView })
    base.push({ key: 'settings', label: '设置', view: SettingsView })
  } else {
    base.push({ key: 'settings', label: '设置', view: SettingsView })
  }
  return base
})

const current = computed(() => tabs.value.find((t) => t.key === active.value)?.view ?? DashboardView)

function signOut(): void {
  logout()
  ElMessage.success('已退出登录')
}

onMounted(boot)
</script>

<template>
  <div v-if="!auth.ready" class="muted" style="padding: 24px">加载中…</div>
  <LoginView v-else-if="!auth.user" />
  <div v-else class="app-shell">
    <header class="app-header">
      <span class="app-header__brand">Preview Deployer</span>
      <el-menu :default-active="active" mode="horizontal" :ellipsis="false" @select="active = $event">
        <el-menu-item v-for="tab in tabs" :key="tab.key" :index="tab.key">{{ tab.label }}</el-menu-item>
      </el-menu>
      <span class="app-header__spacer" />
      <span class="app-header__user">{{ auth.user.username }}（{{ isAdmin() ? '管理员' : '普通用户' }}）</span>
      <el-button link @click="signOut">退出</el-button>
    </header>
    <main class="app-body">
      <component :is="current" />
    </main>
  </div>
</template>
