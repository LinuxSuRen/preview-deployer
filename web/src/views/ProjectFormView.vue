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
  deploy_mode: props.project?.deploy_mode ?? 'compose',
  compose_file: props.project?.compose_file ?? 'docker-compose.yml',
  image_tag_template: props.project?.image_tag_template ?? 'pr-{number}-{sha}',
  image_tag_env: props.project?.image_tag_env ?? '',
  http_proxy: props.project?.http_proxy ?? '',
  no_proxy: props.project?.no_proxy ?? '',
  registry_host: props.project?.registry_host ?? '',
  registry_user: props.project?.registry_user ?? '',
  registry_password: '',
  labels: props.project?.labels ?? '',
  branches: props.project?.branches ?? '',
  preview_port: props.project?.preview_port ?? 8080,
  deploy_latest_tag: props.project?.deploy_latest_tag ?? false,
  app_port: props.project?.app_port ?? 0,
  app_path: props.project?.app_path ?? '/',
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
        <el-form-item label="部署方式">
          <el-select v-model="form.deploy_mode" style="width: 100%">
            <el-option label="compose（控制面 SSH 进虚拟机执行）" value="compose" />
            <el-option label="agent（虚拟机内 agent 拉取期望状态执行）" value="agent" />
          </el-select>
          <span class="muted">
            agent 模式下虚拟机内会以 systemd 方式常驻 preview-agent：它轮询期望状态、执行
            docker compose、做本地健康检查，并在 <span class="mono">:8099</span> 提供状态页。
            需要服务端配置 <span class="mono">AGENT_SERVER_URL</span>。
          </span>
        </el-form-item>
        <el-form-item label="compose 文件"><el-input v-model="form.compose_file" /></el-form-item>
        <el-form-item label="镜像 Tag 模板">
          <el-input v-model="form.image_tag_template" placeholder="pr-{number}-{sha}" />
          <span class="muted">
            只注入 tag，不写死镜像：compose 里用 PREVIEW_TAG 引用，一个项目可以有多个镜像。
            可用占位符：{number}、{sha}、{branch}、{ref}；另有 PREVIEW_SHA / PREVIEW_SHORT_SHA /
            PREVIEW_BRANCH / PREVIEW_PR / PREVIEW_REF / PREVIEW_REGISTRY 可直接使用。
          </span>
        </el-form-item>
        <el-form-item label="最新 Tag 环境">
          <el-switch v-model="form.deploy_latest_tag" />
          <span class="muted">
            开启后为仓库的最新 git tag 建一个环境（tag 更新时自动换成新环境，关闭后回收）。
            镜像 tag 默认直接用该 tag 名，可用「Tag 变量名」与模板调整。
          </span>
        </el-form-item>
        <el-form-item label="Tag 变量名">
          <el-input v-model="form.image_tag_env" placeholder="IMAGE_TAG" />
          <span class="muted">
            渲染出的 tag（例如 <span class="mono">pr-12-e2138026</span>）会写进这个环境变量，
            供 compose 里的多个镜像复用；留空即 <span class="mono">IMAGE_TAG</span>，
            <span class="mono">PREVIEW_TAG</span> 始终可用。
          </span>
        </el-form-item>
        <el-form-item label="HTTP 代理">
          <div style="width: 100%">
            <el-input v-model="form.http_proxy" placeholder="http://proxy.example.com:3128（留空表示不使用代理）" />
            <el-input
              v-model="form.no_proxy"
              placeholder="不走代理的地址，逗号分隔，留空使用默认内网段"
              style="margin-top: 8px"
            />
            <span class="muted">
              会写入虚拟机：登录 shell 环境、apt，以及 <span class="mono">docker.service</span> 的
              drop-in（拉镜像走代理）；agent 模式也会把它注入自己的 docker 命令。
            </span>
          </div>
        </el-form-item>
        <el-form-item label="镜像认证">
          <div style="width: 100%">
            <el-input v-model="form.registry_host" placeholder="仓库地址，例如 ghcr.io（留空表示无需认证）" />
            <el-input v-model="form.registry_user" placeholder="用户名" style="margin-top: 8px" />
            <el-input
              v-model="form.registry_password"
              type="password"
              show-password
              style="margin-top: 8px"
              :placeholder="project?.registry_configured ? '凭据已配置，留空表示不修改' : '密码或 Token（仅用于 docker login）'"
            />
          </div>
        </el-form-item>
        <el-form-item label="触发标签">
          <el-input v-model="form.labels" placeholder="留空表示全部 PR；多个用逗号分隔，需同时具备" />
        </el-form-item>
        <el-form-item label="监控分支">
          <el-input v-model="form.branches" placeholder="分支有新提交就重建环境；多个用逗号分隔，留空表示不跟踪分支" />
        </el-form-item>
        <el-form-item label="预览端口">
          <el-input-number v-model="form.preview_port" :min="1" :max="65535" />
          <span class="muted">健康检查探这个端口的「健康路径」</span>
        </el-form-item>
        <el-form-item label="应用端口">
          <el-input-number v-model="form.app_port" :min="0" :max="65535" />
          <span class="muted">浏览器访问的端口，留 0 表示与预览端口相同</span>
        </el-form-item>
        <el-form-item label="应用路径">
          <el-input v-model="form.app_path" placeholder="/" />
        </el-form-item>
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
