<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api, ApiError } from '@/api'
import type { WebhookEndpoint } from '@/types'

const rows = ref<WebhookEndpoint[]>([])
const loading = ref(false)
const form = reactive({ url: '', secret: '', events: '*', enabled: true })
const passwordForm = reactive({ old_password: '', new_password: '' })
const poll = reactive({
  interval: '',
  enabled: false,
  running: false,
  lastRun: '',
  lastError: '',
  reclaimOnFailure: false,
  imageCacheEnabled: false,
  imageCacheAddr: '',
  imageCacheStatus: '',
  outboundProxy: '',
  outboundProxySet: false,
  outboundNoProxy: '',
  proxyTesting: false,
  proxyResult: '',
  oidcEnabled: false,
  oidcIssuer: '',
  oidcClientId: '',
  oidcClientSecret: '',
  oidcSecretSet: false,
  oidcRedirectUrl: '',
  oidcAdminGroups: '',
  oidcDefaultRole: '',
  oidcInsecureSkipVerify: false,
  oidcCAPEM: '',
  oidcTesting: false,
  oidcResult: '',
  cacheOpen: false,
  cacheLoading: false,
  cacheError: '',
  cacheMirror: '',
  cacheUptime: '',
  cacheDisk: '',
  cacheRepos: [] as { name: string; tags: string[]; tagCount: number; size: string }[],
  cacheTruncated: false,
})

const imageCacheText = (status: string): string =>
  ({ running: '运行中', stopped: '已停止', absent: '未创建' })[status] ?? (status || '未知')

async function loadPoll(): Promise<void> {
  try {
    const st = await api.getSettings()
    poll.interval = st.poll_interval === '0s' ? '' : st.poll_interval
    poll.enabled = st.poll_enabled
    poll.running = st.poll_running
    poll.lastRun = st.poll_last_run ? new Date(st.poll_last_run).toLocaleString() : ''
    poll.lastError = st.poll_last_error
    poll.reclaimOnFailure = st.reclaim_on_failure
    poll.imageCacheEnabled = st.image_cache_enabled
    poll.imageCacheAddr = st.image_cache_mirror || st.image_cache_addr
    poll.imageCacheStatus = st.image_cache_status
    poll.outboundProxySet = st.outbound_proxy_set
    poll.outboundNoProxy = st.outbound_no_proxy
    poll.outboundProxy = st.outbound_proxy
    poll.oidcEnabled = st.oidc_enabled
    poll.oidcIssuer = st.oidc_issuer
    poll.oidcClientId = st.oidc_client_id
    poll.oidcSecretSet = st.oidc_secret_set
    poll.oidcRedirectUrl = st.oidc_redirect_url
    poll.oidcAdminGroups = st.oidc_admin_groups
    poll.oidcDefaultRole = st.oidc_default_role
    poll.oidcInsecureSkipVerify = st.oidc_insecure_skip_verify
    poll.oidcCAPEM = st.oidc_ca_pem
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '加载轮询设置失败')
  }
}

function humanBytes(bytes: number): string {
  if (!bytes) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit++
  }
  return `${value.toFixed(value >= 10 || unit === 0 ? 0 : 1)} ${units[unit]}`
}

async function openCacheDetails(): Promise<void> {
  poll.cacheOpen = true
  await loadCacheDetails()
}

async function loadCacheDetails(): Promise<void> {
  poll.cacheLoading = true
  poll.cacheError = ''
  try {
    const d = await api.imageCacheDetails()
    poll.cacheMirror = d.mirror
    poll.cacheUptime = d.uptime || '-'
    poll.cacheDisk = humanBytes(d.disk_bytes)
    poll.cacheTruncated = d.truncated
    poll.cacheRepos = (d.repositories ?? []).map((r) => ({
      name: r.name,
      tags: r.tags ?? [],
      tagCount: r.tag_count ?? (r.tags ?? []).length,
      size: humanBytes(r.size_bytes),
    }))
    if (!d.running) {
      poll.cacheError = d.error || '缓存容器未运行'
    } else if (d.error) {
      poll.cacheError = d.error
    }
  } catch (err) {
    poll.cacheError = err instanceof ApiError ? err.message : '读取镜像缓存详情失败'
  } finally {
    poll.cacheLoading = false
  }
}

async function saveOIDC(): Promise<void> {
  try {
    await api.saveOIDC({
      oidc_issuer: poll.oidcIssuer.trim(),
      oidc_client_id: poll.oidcClientId.trim(),
      // 非空=更新；空串=清除已保存的 secret；未填写时保留
      ...(poll.oidcClientSecret !== '' || poll.oidcSecretSet
        ? { oidc_client_secret: poll.oidcClientSecret }
        : {}),
      oidc_redirect_url: poll.oidcRedirectUrl.trim(),
      oidc_admin_groups: poll.oidcAdminGroups.trim(),
      oidc_default_role: poll.oidcDefaultRole.trim(),
      oidc_insecure_skip_verify: poll.oidcInsecureSkipVerify,
      oidc_ca_pem: poll.oidcCAPEM,
    })
    poll.oidcClientSecret = ''
    poll.oidcResult = ''
    ElMessage.success('统一登录配置已保存并立即生效')
    await loadPoll()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '保存统一登录配置失败')
  }
}

async function testOIDC(): Promise<void> {
  poll.oidcTesting = true
  try {
    const res = await api.testOIDC()
    poll.oidcResult = res.ok ? '发现文档读取正常' : '失败：' + (res.error ?? '')
  } catch (err) {
    poll.oidcResult = err instanceof ApiError ? err.message : '测试失败'
  } finally {
    poll.oidcTesting = false
  }
}

async function saveOutboundProxy(): Promise<void> {
  try {
    await api.saveOutboundProxy(poll.outboundProxy.trim(), poll.outboundNoProxy.trim())
    ElMessage.success('出站代理已保存并立即生效')
    poll.proxyResult = ''
    await loadPoll()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '保存出站代理失败')
  }
}

async function testOutboundProxy(): Promise<void> {
  poll.proxyTesting = true
  try {
    const res = await api.testOutboundProxy()
    poll.proxyResult = res.ok
      ? `连接成功（HTTP ${res.status}，${res.ms}ms）`
      : `连接失败${res.status ? `（HTTP ${res.status}）` : ''}：${res.error ?? ''}`
  } catch (err) {
    poll.proxyResult = err instanceof ApiError ? err.message : '测试失败'
  } finally {
    poll.proxyTesting = false
  }
}

async function savePoll(): Promise<void> {
  try {
    await api.updateSettings(poll.interval.trim(), poll.reclaimOnFailure, poll.imageCacheEnabled)
    ElMessage.success('轮询设置已保存')
    await loadPoll()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '保存轮询设置失败')
  }
}

async function pollNow(): Promise<void> {
  try {
    await api.pollNow()
    ElMessage.success('已开始一次对账，稍后查看状态')
    window.setTimeout(loadPoll, 2000)
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '触发对账失败')
  }
}

async function load(): Promise<void> {
  loading.value = true
  try {
    rows.value = await api.listWebhookEndpoints()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '加载回调失败')
  } finally {
    loading.value = false
  }
  await loadPoll()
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
      <h3 style="margin-top: 0">轮询（webhook 不可达时的兜底）</h3>
      <p class="muted">
        服务跑在局域网里时通常收不到 GitHub webhook，可开启轮询：按间隔拉取各项目的 open PR 并对账，
        发现新提交就部署、PR 关闭或不再满足标签就回收。留空或填 0 表示关闭，最小 30s（如 1m、5m、1h）。
      </p>
      <el-form inline>
        <el-form-item label="间隔">
          <el-input v-model="poll.interval" style="width: 160px" placeholder="如 5m，留空关闭" />
        </el-form-item>
        <el-form-item label="失败回收">
          <el-switch v-model="poll.reclaimOnFailure" />
          <span class="muted" style="margin-left: 8px">部署失败后销毁虚拟机与密钥</span>
        </el-form-item>
        <el-button type="primary" @click="savePoll">保存</el-button>
        <el-button :loading="poll.running" @click="pollNow">立即执行一次</el-button>
      </el-form>
      <p class="muted">
        状态：{{ poll.enabled ? '已启用' : '已关闭' }}
        <span v-if="poll.lastRun">，最近执行 {{ poll.lastRun }}</span>
        <span v-if="poll.lastError">，最近错误：{{ poll.lastError }}</span>
      </p>
    </div>

    <div class="block">
      <h3 style="margin-top: 0">统一登录（OIDC）</h3>
      <p class="muted">
        接入 home-gate 这类 OIDC 门户：管理员用注册令牌在门户做 DCR 注册，回调地址填
        <span class="mono">{{ poll.oidcRedirectUrl || 'http://<本服务>/api/v1/auth/oidc/callback' }}</span>，
        再把 Issuer / Client ID / Secret 填在这里。保存即生效，密码登录保留。
      </p>
      <el-form label-position="top">
        <el-form-item label="Issuer">
          <el-input v-model="poll.oidcIssuer" placeholder="https://gate.example.com" />
        </el-form-item>
        <el-form-item label="Client ID">
          <el-input v-model="poll.oidcClientId" placeholder="gate-xxxx" />
        </el-form-item>
        <el-form-item label="Client Secret">
          <el-input
            v-model="poll.oidcClientSecret"
            type="password"
            show-password
            :placeholder="poll.oidcSecretSet ? '已配置，留空表示不修改' : '门户显示的 client secret'"
          />
        </el-form-item>
        <el-form-item label="回调地址（选填，留空自动推导）">
          <el-input v-model="poll.oidcRedirectUrl" placeholder="http://<本服务>/api/v1/auth/oidc/callback" />
        </el-form-item>
        <el-form-item label="管理员组">
          <el-input v-model="poll.oidcAdminGroups" placeholder="admin（逗号分隔）" />
        </el-form-item>
        <el-form-item label="默认角色">
          <el-input v-model="poll.oidcDefaultRole" placeholder="user" />
        </el-form-item>
        <el-form-item label="自签名证书">
          <el-switch v-model="poll.oidcInsecureSkipVerify" />
          <span class="muted" style="margin-left: 8px">
            跳过证书校验（仅内网自签名门户；会失去中间人防护）
          </span>
        </el-form-item>
        <el-form-item label="自定义 CA（PEM，可选）">
          <el-input
            v-model="poll.oidcCAPEM"
            type="textarea"
            :rows="4"
            placeholder="-----BEGIN CERTIFICATE----- … 填了就用它校验，验证仍然开启"
          />
        </el-form-item>
      </el-form>
      <el-button type="primary" @click="saveOIDC">保存</el-button>
      <el-button :loading="poll.oidcTesting" @click="testOIDC">测试连接</el-button>
      <p class="muted" style="margin-top: 8px">
        状态：{{ poll.oidcEnabled ? '已启用' : '未启用' }}
        <span v-if="poll.oidcResult">，{{ poll.oidcResult }}</span>
      </p>
    </div>

    <div class="block">
      <h3 style="margin-top: 0">控制面出站代理</h3>
      <p class="muted">
        只影响**控制面自己**的出网（拉仓库源码包、GitHub API、webhook 回调）。虚拟机内的镜像拉取请用项目里的
        「HTTP 代理」设置。留空表示直连（或使用进程环境变量里的代理）。
      </p>
      <el-form inline>
        <el-form-item label="代理地址">
          <el-input v-model="poll.outboundProxy" style="width: 320px" placeholder="http://host:port 或 socks5://host:port" />
        </el-form-item>
        <el-form-item label="不走代理">
          <el-input v-model="poll.outboundNoProxy" style="width: 320px" placeholder="留空使用默认内网段" />
        </el-form-item>
        <el-button type="primary" @click="saveOutboundProxy">保存</el-button>
        <el-button :loading="poll.proxyTesting" @click="testOutboundProxy">测试连接</el-button>
      </el-form>
      <p class="muted">
        状态：{{ poll.outboundProxySet ? '已启用' : '未启用' }}
        <span v-if="poll.outboundProxy">，当前 {{ poll.outboundProxy }}</span>
        <span v-if="poll.proxyResult">，{{ poll.proxyResult }}</span>
      </p>
    </div>

    <div class="block">
      <h3 style="margin-top: 0">镜像缓存</h3>
      <p class="muted">
        开启后在本机启动一个 <span class="mono">registry:2</span> 作为拉取缓存（Docker Hub 代理），
        并把每个预览虚拟机的 docker daemon 指向它。多台虚拟机拉同一镜像时，只有第一次走外网。
        关闭后容器会停止，缓存数据保留在 <span class="mono">preview-registry-data</span> 卷里。
      </p>
      <el-form inline>
        <el-form-item label="启用">
          <el-switch v-model="poll.imageCacheEnabled" />
        </el-form-item>
        <el-form-item label="缓存地址">
          <span class="mono">{{ poll.imageCacheAddr || '-' }}</span>
        </el-form-item>
        <el-form-item label="状态">
          <el-tag :type="poll.imageCacheStatus === 'running' ? 'success' : 'info'" size="small">
            {{ imageCacheText(poll.imageCacheStatus) }}
          </el-tag>
        </el-form-item>
        <el-button type="primary" @click="savePoll">保存</el-button>
        <el-button :disabled="!poll.imageCacheEnabled" @click="openCacheDetails">查看详情</el-button>
      </el-form>
      <p class="muted">
        保存时会立刻启动/停止缓存容器；启用状态下每次部署都会确认它还在运行。
      </p>
    </div>

    <el-dialog v-model="poll.cacheOpen" title="镜像缓存详情" width="820px">
      <div class="muted" style="margin-bottom: 8px">
        缓存地址：<span class="mono">{{ poll.cacheMirror || '-' }}</span>
        ，已运行：<span class="mono">{{ poll.cacheUptime }}</span>
        ，磁盘占用：<span class="mono">{{ poll.cacheDisk }}</span>
      </div>
      <p v-if="poll.cacheError" style="color: #d14343">{{ poll.cacheError }}</p>
      <el-table :data="poll.cacheRepos" v-loading="poll.cacheLoading" size="small" max-height="420">
        <el-table-column prop="name" label="仓库" min-width="260">
          <template #default="{ row }"><span class="mono">{{ row.name }}</span></template>
        </el-table-column>
        <el-table-column label="标签" min-width="240">
          <template #default="{ row }">
            <el-tag v-for="tag in row.tags" :key="tag" size="small" style="margin-right: 6px">{{ tag }}</el-tag>
            <span v-if="row.tagCount > row.tags.length" class="muted">+{{ row.tagCount - row.tags.length }}</span>
            <span v-if="!row.tags.length" class="muted">-</span>
          </template>
        </el-table-column>
        <el-table-column prop="size" label="体积" width="110" />
        <template #empty>
          <span class="muted">缓存里还没有镜像</span>
        </template>
      </el-table>
      <p v-if="poll.cacheTruncated" class="muted">只显示前 {{ poll.cacheRepos.length }} 个仓库</p>
      <template #footer>
        <el-button :loading="poll.cacheLoading" @click="loadCacheDetails">刷新</el-button>
        <el-button @click="poll.cacheOpen = false">关闭</el-button>
      </template>
    </el-dialog>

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
