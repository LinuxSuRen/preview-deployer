<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api, ApiError } from '@/api'
import type { WebhookEndpoint } from '@/types'

const rows = ref<WebhookEndpoint[]>([])
const loading = ref(false)
const form = reactive({ url: '', secret: '', events: '*', enabled: true })
const passwordForm = reactive({ old_password: '', new_password: '' })

async function load(): Promise<void> {
  loading.value = true
  try {
    rows.value = await api.listWebhookEndpoints()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '加载回调失败')
  } finally {
    loading.value = false
  }
}

async function createEndpoint(): Promise<void> {
  try {
    await api.createWebhookEndpoint(form)
    ElMessage.success('已添加')
    form.url = ''
    form.secret = ''
    await load()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '添加失败')
  }
}

async function removeEndpoint(row: WebhookEndpoint): Promise<void> {
  try {
    await ElMessageBox.confirm(`确认删除回调 ${row.url}？`, '删除回调', { type: 'warning' })
  } catch {
    return
  }
  try {
    await api.deleteWebhookEndpoint(row.id)
    await load()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '删除失败')
  }
}

async function changePassword(): Promise<void> {
  try {
    await api.changePassword(passwordForm.old_password, passwordForm.new_password)
    ElMessage.success('密码已更新')
    passwordForm.old_password = ''
    passwordForm.new_password = ''
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '修改密码失败')
  }
}

onMounted(load)
</script>

<template>
  <div class="page">
    <h2 class="page__title">设置</h2>

    <div class="block">
      <h3 style="margin-top: 0">出站回调</h3>
      <p class="muted">
        事件包括：vm.created、vm.destroyed、deploy.started、deploy.succeeded、deploy.failed、environment.destroyed。
      </p>
      <el-form inline>
        <el-form-item label="地址"><el-input v-model="form.url" style="width: 320px" /></el-form-item>
        <el-form-item label="密钥"><el-input v-model="form.secret" style="width: 200px" /></el-form-item>
        <el-form-item label="事件"><el-input v-model="form.events" style="width: 200px" placeholder="* 或逗号分隔" /></el-form-item>
        <el-button type="primary" @click="createEndpoint">添加</el-button>
      </el-form>
      <el-table :data="rows" v-loading="loading" row-key="id" empty-text="还没有回调">
        <el-table-column prop="url" label="地址" min-width="320">
          <template #default="{ row }"><span class="mono">{{ row.url }}</span></template>
        </el-table-column>
        <el-table-column prop="events" label="事件" width="220" />
        <el-table-column label="操作" width="100">
          <template #default="{ row }">
            <el-button size="small" type="danger" plain @click="removeEndpoint(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div class="block">
      <h3 style="margin-top: 0">修改密码</h3>
      <el-form label-width="90px" style="max-width: 420px">
        <el-form-item label="当前密码">
          <el-input v-model="passwordForm.old_password" type="password" show-password />
        </el-form-item>
        <el-form-item label="新密码">
          <el-input v-model="passwordForm.new_password" type="password" show-password />
        </el-form-item>
        <el-button type="primary" @click="changePassword">保存</el-button>
      </el-form>
    </div>
  </div>
</template>
