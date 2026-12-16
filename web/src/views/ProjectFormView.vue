<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { api, ApiError } from '@/api'
import type { Project, Target } from '@/types'

const props = defineProps<{ project?: Project | null }>()
const emit = defineEmits<{ (e: 'saved'): void; (e: 'cancel'): void }>()

const targets = ref<Target[]>([])
const loading = ref(false)
const saving = ref(false)

const form = reactive({
  name: props.project?.name ?? '',
  repo_full_name: props.project?.repo_full_name ?? '',
  target_id: props.project?.target_id ?? 0,
  compose_file: props.project?.compose_file ?? 'docker-compose.yml',
  image_repo: props.project?.image_repo ?? '',
  image_tag_template: props.project?.image_tag_template ?? 'pr-{number}-{sha}',
  labels: props.project?.labels ?? '',
  branches: props.project?.branches ?? '',
  preview_port: props.project?.preview_port ?? 8080,
  health_path: props.project?.health_path ?? '/healthz',
  cpu: props.project?.cpu ?? 2,
  memory_mb: props.project?.memory_mb ?? 4096,
  disk_gb: props.project?.disk_gb ?? 40,
  enabled: props.project?.enabled ?? true,
})

async function loadTargets(): Promise<void> {
  loading.value = true
  try {
    targets.value = (await api.listTargets()).data
    if (!form.target_id) {
      form.target_id = targets.value[0]?.id ?? 0
    }
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '加载目标失败')
  } finally {
    loading.value = false
  }
}

async function save(): Promise<void> {
  saving.value = true
  try {
    if (props.project) {
      await api.updateProject(props.project.id, form)
    } else {
      await api.createProject(form)
    }
    ElMessage.success('已保存')
    emit('saved')
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '保存失败')
  } finally {
    saving.value = false
  }
}

onMounted(loadTargets)
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <el-button @click="emit('cancel')">← 返回列表</el-button>
    </div>
    <h2 class="page__title">
      {{ project ? `编辑项目 · ${project.repo_full_name}` : '新增项目' }}
    </h2>
    <div class="block" v-loading="loading">
      <el-form label-width="120px" style="max-width: 760px">
        <el-form-item label="项目名称"><el-input v-model="form.name" /></el-form-item>
        <el-form-item label="仓库"><el-input v-model="form.repo_full_name" placeholder="owner/repo" /></el-form-item>
        <el-form-item label="目标">
          <el-select v-model="form.target_id" placeholder="选择 VM 目标" style="width: 100%">
            <el-option v-for="t in targets" :key="t.id" :label="t.name" :value="t.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="compose 文件"><el-input v-model="form.compose_file" /></el-form-item>
        <el-form-item label="镜像仓库"><el-input v-model="form.image_repo" placeholder="ghcr.io/owner/repo" /></el-form-item>
        <el-form-item label="镜像 Tag">
          <el-input v-model="form.image_tag_template" placeholder="pr-{number}-{sha}" />
          <span class="muted">可用占位符：{number}、{sha}、{branch}</span>
        </el-form-item>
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
        <el-form-item>
          <el-button type="primary" :loading="saving" @click="save">保存</el-button>
          <el-button @click="emit('cancel')">取消</el-button>
        </el-form-item>
      </el-form>
    </div>
  </div>
</template>
