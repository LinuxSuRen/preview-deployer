<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api, ApiError } from '@/api'
import { isAdmin } from '@/permission'
import type { Project, Target } from '@/types'

const rows = ref<Project[]>([])
const targets = ref<Target[]>([])
const loading = ref(false)
const dialog = ref(false)
const editingID = ref<number | null>(null)
const webhookURL = `${window.location.origin}/hooks/github`

const form = reactive({
  name: '',
  repo_full_name: '',
  target_id: 0,
  compose_file: 'docker-compose.yml',
  image_repo: '',
  image_tag_template: 'pr-{number}-{sha}',
  labels: '',
  branches: '',
  preview_port: 8080,
  health_path: '/healthz',
  cpu: 2,
  memory_mb: 4096,
  disk_gb: 40,
  enabled: true,
})

async function load(): Promise<void> {
  loading.value = true
  try {
    const [projects, targetPage] = await Promise.all([api.listProjects(), api.listTargets()])
    rows.value = projects.data
    targets.value = targetPage.data
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '加载项目失败')
  } finally {
    loading.value = false
  }
}

function openCreate(): void {
  editingID.value = null
  Object.assign(form, {
    name: '', repo_full_name: '', target_id: targets.value[0]?.id ?? 0,
    compose_file: 'docker-compose.yml', image_repo: '',
    image_tag_template: 'pr-{number}-{sha}', labels: '', branches: '', preview_port: 8080,
    health_path: '/healthz', cpu: 2, memory_mb: 4096, disk_gb: 40, enabled: true,
  })
  dialog.value = true
}

function openEdit(row: Project): void {
  editingID.value = row.id
  Object.assign(form, {
    name: row.name, repo_full_name: row.repo_full_name, target_id: row.target_id,
    compose_file: row.compose_file, image_repo: row.image_repo,
    image_tag_template: row.image_tag_template, preview_port: row.preview_port,
    health_path: row.health_path, cpu: row.cpu, memory_mb: row.memory_mb,
    labels: row.labels ?? '', branches: row.branches ?? '', disk_gb: row.disk_gb, enabled: row.enabled,
  })
  dialog.value = true
}

async function save(): Promise<void> {
  try {
    if (editingID.value) await api.updateProject(editingID.value, form)
    else await api.createProject(form)
    ElMessage.success('已保存')
    dialog.value = false
    await load()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '保存失败')
  }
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
  <div class="page">
    <h2 class="page__title">监听的仓库</h2>
    <div class="toolbar">
      <el-button v-if="isAdmin()" type="primary" @click="openCreate">新增项目</el-button>
      <el-button :loading="loading" @click="load">刷新</el-button>
    </div>
    <div class="block">
      <el-table :data="rows" v-loading="loading" row-key="id" empty-text="还没有项目">
        <el-table-column prop="repo_full_name" label="仓库" min-width="200" />
        <el-table-column prop="image_repo" label="镜像仓库" min-width="200">
          <template #default="{ row }"><span class="mono">{{ row.image_repo }}</span></template>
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

    <el-dialog v-model="dialog" :title="editingID ? '编辑项目' : '新增项目'" width="620px">
      <el-form label-width="120px">
        <el-form-item label="项目名称"><el-input v-model="form.name" /></el-form-item>
        <el-form-item label="仓库"><el-input v-model="form.repo_full_name" placeholder="owner/repo" /></el-form-item>
        <el-form-item label="目标">
          <el-select v-model="form.target_id" placeholder="选择 VM 目标">
            <el-option v-for="t in targets" :key="t.id" :label="t.name" :value="t.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="compose 文件"><el-input v-model="form.compose_file" /></el-form-item>
        <el-form-item label="镜像仓库"><el-input v-model="form.image_repo" placeholder="ghcr.io/owner/repo" /></el-form-item>
        <el-form-item label="镜像 Tag"><el-input v-model="form.image_tag_template" placeholder="pr-{number}-{sha}" /></el-form-item>
        <el-form-item label="触发标签">
          <el-input v-model="form.labels" placeholder="留空表示全部 PR；多个用逗号分隔，需同时具备" />
        </el-form-item>
        <el-form-item label="监控分支">
          <el-input v-model="form.branches" placeholder="分支有新提交就重建环境；多个用逗号分隔，留空表示不跟踪分支" />
        </el-form-item>
        <el-form-item label="预览端口"><el-input-number v-model="form.preview_port" :min="1" :max="65535" /></el-form-item>
        <el-form-item label="健康路径"><el-input v-model="form.health_path" /></el-form-item>
        <el-form-item label="CPU"><el-input-number v-model="form.cpu" :min="1" :max="64" /></el-form-item>
        <el-form-item label="内存 MB"><el-input-number v-model="form.memory_mb" :min="512" :step="512" /></el-form-item>
        <el-form-item label="磁盘 GB"><el-input-number v-model="form.disk_gb" :min="10" :step="10" /></el-form-item>
        <el-form-item label="启用"><el-switch v-model="form.enabled" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialog = false">取消</el-button>
        <el-button type="primary" @click="save">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>
