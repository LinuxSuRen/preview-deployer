<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api, ApiError } from '@/api'
import type { User } from '@/types'

const rows = ref<User[]>([])
const loading = ref(false)
const dialog = ref(false)
const form = reactive({ username: '', password: '', role: 'user' as 'admin' | 'user' })

async function load(): Promise<void> {
  loading.value = true
  try {
    rows.value = (await api.listUsers()).data
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '加载用户失败')
  } finally {
    loading.value = false
  }
}

async function save(): Promise<void> {
  try {
    await api.createUser(form)
    ElMessage.success('已创建')
    dialog.value = false
    await load()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '创建失败')
  }
}

async function remove(row: User): Promise<void> {
  try {
    await ElMessageBox.confirm(`确认删除用户 ${row.username}？`, '删除用户', { type: 'warning' })
  } catch {
    return
  }
  try {
    await api.deleteUser(row.id)
    ElMessage.success('已删除')
    await load()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '删除失败')
  }
}

onMounted(load)
</script>

<template>
  <div class="page">
    <h2 class="page__title">用户</h2>
    <div class="toolbar">
      <el-button type="primary" @click="dialog = true">新增用户</el-button>
      <el-button :loading="loading" @click="load">刷新</el-button>
    </div>
    <div class="block">
      <el-table :data="rows" v-loading="loading" row-key="id" empty-text="还没有用户">
        <el-table-column prop="username" label="账号" min-width="160" />
        <el-table-column prop="role" label="角色" width="120">
          <template #default="{ row }">
            <el-tag :type="row.role === 'admin' ? 'danger' : 'info'">{{ row.role === 'admin' ? '管理员' : '普通用户' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="120" fixed="right">
          <template #default="{ row }">
            <el-button size="small" type="danger" plain @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="dialog" title="新增用户" width="420px">
      <el-form label-width="80px">
        <el-form-item label="账号"><el-input v-model="form.username" /></el-form-item>
        <el-form-item label="密码"><el-input v-model="form.password" type="password" show-password /></el-form-item>
        <el-form-item label="角色">
          <el-select v-model="form.role">
            <el-option label="普通用户" value="user" />
            <el-option label="管理员" value="admin" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialog = false">取消</el-button>
        <el-button type="primary" @click="save">创建</el-button>
      </template>
    </el-dialog>
  </div>
</template>
