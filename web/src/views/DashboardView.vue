<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api, ApiError } from '@/api'
import type { Deployment } from '@/types'

const rows = ref<Deployment[]>([])
const loading = ref(false)

const statusText: Record<string, string> = {
  pending: '等待中',
  provisioning: '创建虚拟机',
  deploying: '部署中',
  healthy: '运行中',
  failed: '失败',
  destroying: '销毁中',
  destroyed: '已销毁',
}
const statusType: Record<string, string> = {
  healthy: 'success',
  failed: 'danger',
  destroyed: 'info',
  destroying: 'warning',
}

async function load(): Promise<void> {
  loading.value = true
  try {
    rows.value = (await api.listDeployments()).data
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '加载部署失败')
  } finally {
    loading.value = false
  }
}

async function destroy(row: Deployment): Promise<void> {
  try {
    await ElMessageBox.confirm(`确认销毁 PR #${row.pr_number} 的预览环境？`, '销毁预览环境', { type: 'warning' })
  } catch {
    return
  }
  try {
    await api.destroyDeployment(row.id)
    ElMessage.success('已提交销毁')
    await load()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '销毁失败')
  }
}

onMounted(load)
</script>

<template>
  <div class="page">
    <h2 class="page__title">预览环境</h2>
    <div class="toolbar">
      <el-button :loading="loading" @click="load">刷新</el-button>
    </div>
    <div class="block">
      <el-table :data="rows" v-loading="loading" row-key="id" empty-text="还没有预览环境">
        <el-table-column prop="pr_number" label="PR" width="110">
          <template #default="{ row }">
            <a v-if="row.pull_url" :href="row.pull_url" target="_blank" rel="noreferrer">#{{ row.pr_number }}</a>
            <span v-else>#{{ row.pr_number }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="repo_full_name" label="仓库" min-width="200">
          <template #default="{ row }">
            <span class="mono">{{ row.repo_full_name || '-' }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="status" label="状态" width="130">
          <template #default="{ row }">
            <el-tag :type="statusType[row.status] ?? 'info'">{{ statusText[row.status] ?? row.status }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="image_ref" label="镜像" min-width="240">
          <template #default="{ row }"><span class="mono">{{ row.image_ref || '-' }}</span></template>
        </el-table-column>
        <el-table-column prop="health_url" label="地址" min-width="220">
          <template #default="{ row }">
            <a v-if="row.health_url" :href="row.health_url" target="_blank" rel="noreferrer" class="mono">
              {{ row.health_url }}
            </a>
            <span v-else class="muted">-</span>
          </template>
        </el-table-column>
        <el-table-column prop="error" label="错误" min-width="200">
          <template #default="{ row }">
            <span v-if="row.error" class="muted">{{ row.error }}</span>
            <span v-else class="muted">-</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="110" fixed="right">
          <template #default="{ row }">
            <el-button
              v-if="row.status !== 'destroyed'"
              size="small"
              type="danger"
              plain
              @click="destroy(row)"
            >
              销毁
            </el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </div>
</template>
