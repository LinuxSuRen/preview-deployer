<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api, ApiError } from '@/api'
import type { Target } from '@/types'

const rows = ref<Target[]>([])
const loading = ref(false)
const dialog = ref(false)
const editingID = ref<number | null>(null)

const form = reactive({
  name: '',
  host: '',
  ssh_user: 'deploy',
  ssh_port: 22,
  ssh_key_path: '',
  base_image: '/var/lib/libvirt/images/ubuntu-24.04-server-cloudimg-arm64.img',
  network: 'default',
  work_dir: '/home/deploy/preview-deployer',
  enabled: true,
})

async function load(): Promise<void> {
  loading.value = true
  try {
    rows.value = (await api.listTargets()).data
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '加载目标失败')
  } finally {
    loading.value = false
  }
}

function openCreate(): void {
  editingID.value = null
  Object.assign(form, {
    name: '', host: '', ssh_user: 'deploy', ssh_port: 22, ssh_key_path: '',
    base_image: '/var/lib/libvirt/images/ubuntu-24.04-server-cloudimg-arm64.img',
    network: 'default', work_dir: '/home/deploy/preview-deployer', enabled: true,
  })
  dialog.value = true
}

function openEdit(row: Target): void {
  editingID.value = row.id
  Object.assign(form, {
    name: row.name, host: row.host, ssh_user: row.ssh_user, ssh_port: row.ssh_port,
    ssh_key_path: row.ssh_key_path, base_image: row.base_image, network: row.network,
    work_dir: row.work_dir, enabled: row.enabled,
  })
  dialog.value = true
}

async function save(): Promise<void> {
  try {
    if (editingID.value) await api.updateTarget(editingID.value, form)
    else await api.createTarget(form)
    ElMessage.success('已保存')
    dialog.value = false
    await load()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '保存失败')
  }
}

async function remove(row: Target): Promise<void> {
  try {
    await ElMessageBox.confirm(`确认删除目标 ${row.name}？`, '删除目标', { type: 'warning' })
  } catch {
    return
  }
  try {
    await api.deleteTarget(row.id)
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
    <h2 class="page__title">虚拟机目标</h2>
    <div class="toolbar">
      <el-button type="primary" @click="openCreate">新增目标</el-button>
      <el-button :loading="loading" @click="load">刷新</el-button>
    </div>
    <div class="block">
      <el-table :data="rows" v-loading="loading" row-key="id" empty-text="还没有目标">
        <el-table-column prop="name" label="名称" width="160" />
        <el-table-column prop="host" label="主机" min-width="160">
          <template #default="{ row }"><span class="mono">{{ row.ssh_user }}@{{ row.host }}:{{ row.ssh_port }}</span></template>
        </el-table-column>
        <el-table-column prop="base_image" label="基础镜像" min-width="320">
          <template #default="{ row }"><span class="mono">{{ row.base_image }}</span></template>
        </el-table-column>
        <el-table-column prop="network" label="网络" width="120" />
        <el-table-column label="状态" width="90">
          <template #default="{ row }">
            <el-tag :type="row.enabled ? 'success' : 'info'">{{ row.enabled ? '启用' : '停用' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="150" fixed="right">
          <template #default="{ row }">
            <el-button size="small" @click="openEdit(row)">编辑</el-button>
            <el-button size="small" type="danger" plain @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="dialog" :title="editingID ? '编辑目标' : '新增目标'" width="620px">
      <el-form label-width="120px">
        <el-form-item label="名称"><el-input v-model="form.name" /></el-form-item>
        <el-form-item label="主机"><el-input v-model="form.host" placeholder="192.168.110.11" /></el-form-item>
        <el-form-item label="SSH 用户"><el-input v-model="form.ssh_user" /></el-form-item>
        <el-form-item label="SSH 端口"><el-input-number v-model="form.ssh_port" :min="1" :max="65535" /></el-form-item>
        <el-form-item label="私钥路径"><el-input v-model="form.ssh_key_path" placeholder="留空使用全局 VM_SSH_KEY_PATH" /></el-form-item>
        <el-form-item label="基础镜像"><el-input v-model="form.base_image" /></el-form-item>
        <el-form-item label="libvirt 网络"><el-input v-model="form.network" /></el-form-item>
        <el-form-item label="工作目录"><el-input v-model="form.work_dir" /></el-form-item>
        <el-form-item label="启用"><el-switch v-model="form.enabled" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialog = false">取消</el-button>
        <el-button type="primary" @click="save">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>
