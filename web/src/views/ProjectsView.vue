<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api, ApiError } from '@/api'
import { isAdmin } from '@/permission'
import ProjectFormView from '@/views/ProjectFormView.vue'
import type { Project } from '@/types'

const rows = ref<Project[]>([])
const loading = ref(false)
// The form is a page of its own: either creating a new project or editing one.
const creating = ref(false)
const editing = ref<Project | null>(null)
const webhookURL = `${window.location.origin}/hooks/github`

async function load(): Promise<void> {
  loading.value = true
  try {
    const projects = await api.listProjects()
    rows.value = projects.data
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '加载项目失败')
  } finally {
    loading.value = false
  }
}

function openCreate(): void {
  creating.value = true
  editing.value = null
}

function openEdit(row: Project): void {
  creating.value = false
  editing.value = row
}

function backToList(): void {
  creating.value = false
  editing.value = null
}

async function onSaved(): Promise<void> {
  backToList()
  await load()
}

async function remove(row: Project): Promise<void> {
  try {
    await ElMessageBox.confirm(`删除项目 ${row.repo_full_name} 后将不再监听其 PR。`, '删除项目', { type: 'warning' })
  } catch {
    return
  }
  try {
    await api.deleteProject(row.id)
    ElMessage.success('已删除')
    await load()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '删除失败')
  }
}

async function copy(text: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success('已复制')
  } catch {
    ElMessage.warning('复制失败，请手动选择文本')
  }
}

onMounted(load)
</script>

<template>
  <ProjectFormView
    v-if="creating || editing"
    :project="editing"
    @saved="onSaved"
    @cancel="backToList"
  />
  <div v-else class="page">
    <h2 class="page__title">监听的仓库</h2>
    <div class="toolbar">
      <el-button v-if="isAdmin()" type="primary" @click="openCreate">新增项目</el-button>
      <el-button :loading="loading" @click="load">刷新</el-button>
    </div>
    <div class="block">
      <el-table :data="rows" v-loading="loading" row-key="id" empty-text="还没有项目">
        <el-table-column prop="repo_full_name" label="仓库" min-width="200" />
        <el-table-column label="镜像认证" min-width="180">
          <template #default="{ row }">
            <span v-if="row.registry_configured" class="mono">{{ row.registry_host }}</span>
            <span v-else class="muted">未配置</span>
          </template>
        </el-table-column>
        <el-table-column label="规格" width="180">
          <template #default="{ row }">{{ row.cpu }}c / {{ row.memory_mb }}MB / {{ row.disk_gb }}G</template>
        </el-table-column>
        <el-table-column prop="health_path" label="健康检查" width="140">
          <template #default="{ row }"><span class="mono">{{ row.health_path }}</span></template>
        </el-table-column>
        <el-table-column label="监控分支" min-width="160">
          <template #default="{ row }">
            <span v-if="row.branches" class="mono">{{ row.branches }}</span>
            <span v-else class="muted">-</span>
          </template>
        </el-table-column>
        <el-table-column label="触发标签" min-width="180">
          <template #default="{ row }">
            <span v-if="row.labels" class="mono">{{ row.labels }}</span>
            <span v-else class="muted">全部 PR</span>
          </template>
        </el-table-column>
        <el-table-column label="Webhook" min-width="240">
          <template #default="{ row }">
            <el-button link @click="copy(webhookURL)">复制地址</el-button>
            <el-button link @click="copy(row.webhook_secret)">复制密钥</el-button>
          </template>
        </el-table-column>
        <el-table-column v-if="isAdmin()" label="操作" width="150" fixed="right">
          <template #default="{ row }">
            <el-button size="small" @click="openEdit(row)">编辑</el-button>
            <el-button size="small" type="danger" plain @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

  </div>
</template>
