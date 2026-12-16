<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { api, ApiError } from '@/api'
import type { EventItem } from '@/types'

const rows = ref<EventItem[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)

async function load(): Promise<void> {
  loading.value = true
  try {
    const result = await api.listEvents({ page: page.value, pageSize: pageSize.value })
    rows.value = result.data
    total.value = result.total
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '加载事件失败')
  } finally {
    loading.value = false
  }
}

function changePage(value: number): void {
  page.value = value
  load()
}

function changePageSize(value: number): void {
  pageSize.value = value
  page.value = 1
  load()
}

onMounted(load)
</script>

<template>
  <div class="page">
    <h2 class="page__title">事件</h2>
    <div class="toolbar">
      <el-button :loading="loading" @click="load">刷新</el-button>
    </div>
    <div class="block">
      <el-table :data="rows" v-loading="loading" row-key="id" empty-text="还没有事件">
        <el-table-column prop="type" label="类型" width="200">
          <template #default="{ row }"><span class="mono">{{ row.type }}</span></template>
        </el-table-column>
        <el-table-column prop="message" label="说明" min-width="260" />
        <el-table-column prop="deployment_id" label="部署" width="90">
          <template #default="{ row }">{{ row.deployment_id ?? '-' }}</template>
        </el-table-column>
        <el-table-column prop="created_at" label="时间" width="200">
          <template #default="{ row }"><span class="mono">{{ new Date(row.created_at).toLocaleString() }}</span></template>
        </el-table-column>
      </el-table>
      <div class="pager">
        <span class="muted">共 {{ total }} 条</span>
        <el-pagination
          :current-page="page"
          :page-size="pageSize"
          :page-sizes="[10, 20, 50, 100]"
          :total="total"
          layout="sizes, prev, pager, next, jumper"
          background
          @current-change="changePage"
          @size-change="changePageSize"
        />
      </div>
    </div>
  </div>
</template>
