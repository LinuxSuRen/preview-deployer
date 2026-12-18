<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { api, ApiError, getToken } from '@/api'
import type { Deployment } from '@/types'

const rows = ref<Deployment[]>([])
const loading = ref(false)
const filterQ = ref('')
// 默认只看跑着机器的环境：回收掉/没起来的历史记录不该占满列表。
const filterVM = ref('running')
const filterApp = ref('')
const filterSource = ref('')
const live = ref(false)
const errorDialog = ref(false)
const errorTitle = ref('')
const errorText = ref('')
let stream: EventSource | null = null
let reloadTimer: number | null = null
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)

const logsOpen = ref(false)
const logsTitle = ref('')
const logsText = ref('')
const logsLoading = ref(false)
const logsAuto = ref(true)
const logsDeployment = ref<number | null>(null)
let logsTimer: number | null = null

const terminalOpen = ref(false)
const terminalFullscreen = ref(false)
const terminalMinimized = ref(false)
const terminalTitle = ref('SSH 终端')
const terminalEl = ref<HTMLDivElement | null>(null)
let term: Terminal | null = null
let fit: FitAddon | null = null
let socket: WebSocket | null = null

const vmText: Record<string, string> = {
  none: '未创建',
  creating: '创建中',
  running: '运行中',
  failed: '创建失败',
  destroyed: '已销毁',
}
const vmType: Record<string, string> = {
  running: 'success',
  creating: 'warning',
  failed: 'danger',
  destroyed: 'info',
}
const appText: Record<string, string> = {
  none: '未部署',
  pending: '待部署',
  applying: '部署中',
  healthy: '已就绪',
  failed: '失败',
  removed: '已移除',
}
const appType: Record<string, string> = {
  healthy: 'success',
  applying: 'warning',
  pending: 'warning',
  failed: 'danger',
  removed: 'info',
}

// Older rows have no separated statuses: fall back to the overall one.
function vmState(row: Deployment): string {
  if (row.vm_status) return row.vm_status
  if (row.status === 'provisioning') return 'creating'
  if (row.status === 'destroyed') return 'destroyed'
  return row.vm_ip ? 'running' : 'none'
}

function appState(row: Deployment): string {
  if (row.app_status) return row.app_status
  if (row.status === 'destroyed') return 'removed'
  if (row.status === 'healthy') return 'healthy'
  if (row.status === 'failed') return 'failed'
  if (row.status === 'deploying') return 'applying'
  return 'none'
}

async function load(): Promise<void> {
  loading.value = true
  try {
    const result = await api.listDeployments({
      q: filterQ.value.trim() || undefined,
      vmStatus: filterVM.value || undefined,
      appStatus: filterApp.value || undefined,
      source: filterSource.value || undefined,
      page: page.value,
      pageSize: pageSize.value,
    })
    rows.value = result.data
    total.value = result.total
    // A filter or a destroy can empty the last page; step back instead of
    // showing "no data" while earlier pages still have rows.
    if (rows.value.length === 0 && page.value > 1 && total.value > 0) {
      page.value -= 1
      await load()
    }
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '加载部署失败')
  } finally {
    loading.value = false
  }
}

// applyFilters resets to the first page, because a new filter has a new result set.
async function applyFilters(): Promise<void> {
  page.value = 1
  await load()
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

// vmExists reports whether the environment still owns a machine.
function vmExists(row: Deployment): boolean {
  const state = vmState(row)
  return state === 'running' || state === 'creating' || state === 'failed'
}

// 重新部署 waits for the current deployment to finish; 重建虚拟机 does not: it is
// the way out of a deployment that is stuck, so it only needs a machine.
function canRedeploy(row: Deployment): boolean {
  return vmExists(row) && !['provisioning', 'deploying', 'destroying'].includes(row.status)
}

function canRebuild(row: Deployment): boolean {
  return vmExists(row)
}

// redeploy reuses the VM when the environment runs the agent; rebuild always
// throws the machine away and starts from a clean one.
async function redeploy(row: Deployment, rebuild = false): Promise<void> {
  try {
    await api.redeployDeployment(row.id, rebuild)
    ElMessage.success(rebuild ? '已触重建虚拟机' : '已触发重新部署')
    await load()
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '重新部署失败')
  }
}

async function rebuild(row: Deployment): Promise<void> {
  try {
    await ElMessageBox.confirm(`重建将销毁虚拟机 ${row.vm_name || ''} 并重新创建，确认继续？`, '重建虚拟机', { type: 'warning' })
  } catch {
    return
  }
  await redeploy(row, true)
}

async function runAction(command: string, row: Deployment): Promise<void> {
  switch (command) {
    case 'redeploy':
      await redeploy(row, false)
      break
    case 'rebuild':
      await rebuild(row)
      break
    case 'key':
      await downloadKey(row)
      break
    case 'logs':
      await openLogs(row)
      break
    case 'agent':
      if (row.vm_ip) window.open(`http://${row.vm_ip}:8099`, '_blank', 'noreferrer')
      break
    case 'destroy':
      await destroy(row)
      break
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

// downloadKey fetches the environment's private key with the bearer token, then
// hands it to the browser as a file.
async function downloadKey(row: Deployment): Promise<void> {
  try {
    const resp = await fetch(`/api/v1/deployments/${row.id}/key`, {
      headers: { Authorization: `Bearer ${getToken()}` },
    })
    if (!resp.ok) {
      const body = (await resp.json().catch(() => null)) as { error?: string } | null
      throw new ApiError(body?.error ?? `下载失败（HTTP ${resp.status}）`)
    }
    const blob = await resp.blob()
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `${row.vm_name || `pr-${row.pr_number}`}.key`
    a.click()
    URL.revokeObjectURL(url)
    ElMessage.success('私钥已下载，使用方式见文档')
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '下载私钥失败')
  }
}

// openTerminal connects an xterm.js instance to the WebSocket shell, which logs
// in with the environment's own key.
// 终端尺寸兜底：对话框刚展开时容器可能还没有宽度，FitAddon 最小会算出 2x1，
// 那样的 pty 会让 vim 这类全屏程序看起来卡死。
const MIN_COLS = 20
const MIN_ROWS = 5
const FALLBACK_COLS = 120
const FALLBACK_ROWS = 40

function safeTerminalSize(): { cols: number; rows: number } {
  const cols = term?.cols ?? FALLBACK_COLS
  const rows = term?.rows ?? FALLBACK_ROWS
  if (cols < MIN_COLS || rows < MIN_ROWS) {
    return { cols: FALLBACK_COLS, rows: FALLBACK_ROWS }
  }
  return { cols, rows }
}

function sendTerminalResize(): void {
  if (socket?.readyState !== WebSocket.OPEN) {
    return
  }
  const { cols, rows } = safeTerminalSize()
  socket.send(JSON.stringify({ type: 'resize', rows, cols }))
}

// 等对话框真正完成布局再 fit（Element Plus 打开动画结束会触发 opened）。
function fitTerminalSoon(): void {
  requestAnimationFrame(() => {
    setTimeout(() => {
      fit?.fit()
      sendTerminalResize()
    }, 60)
  })
}

function onWindowResize(): void {
  if (!terminalOpen.value) {
    return
  }
  fit?.fit()
  sendTerminalResize()
}

async function openTerminal(row: Deployment): Promise<void> {
  terminalTitle.value = `SSH 终端 · ${row.repo_full_name || ''} #${row.pr_number}`
  terminalOpen.value = true
  await nextTick()
  if (!terminalEl.value) {
    return
  }
  fit = new FitAddon()
  term = new Terminal({ fontSize: 13, cursorBlink: true, scrollback: 2000 })
  term.loadAddon(fit)
  term.open(terminalEl.value)
  fit.fit()

  const { cols, rows } = safeTerminalSize()
  const proto = window.location.protocol === 'https:' ? 'wss' : 'ws'
  const token = encodeURIComponent(getToken())
  socket = new WebSocket(
    `${proto}://${window.location.host}/api/v1/deployments/${row.id}/terminal?token=${token}&cols=${cols}&rows=${rows}`,
  )
  socket.binaryType = 'arraybuffer'
  socket.onopen = () => {
    fit?.fit()
    // 以打开后的真实尺寸为准再校正一次，避免 URL 里的初始值偏小。
    sendTerminalResize()
    term?.focus()
  }
  socket.onmessage = (event) => term?.write(new Uint8Array(event.data as ArrayBuffer))
  socket.onclose = () => term?.writeln('\r\n\x1b[33m[连接已关闭]\x1b[0m')
  socket.onerror = () => term?.writeln('\r\n\x1b[31m[连接失败]\x1b[0m')

  term.onData((data) => {
    if (socket?.readyState === WebSocket.OPEN) socket.send(data)
  })
  term.onResize(({ cols: nextCols, rows: nextRows }) => {
    // 太小就不上报，避免把 pty 缩成不可用的尺寸。
    if (nextCols < MIN_COLS || nextRows < MIN_ROWS) {
      return
    }
    if (socket?.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({ type: 'resize', rows: nextRows, cols: nextCols }))
    }
  })
  fitTerminalSoon()
  window.addEventListener('resize', onWindowResize)
}

// The dialog chrome (drag, maximize, minimize) only affects the window: the
// socket keeps running while minimized so the shell is not killed by a stray
// close button.
function toggleTerminalFullscreen(): void {
  terminalFullscreen.value = !terminalFullscreen.value
  nextTick(() => setTimeout(() => fit?.fit(), 60))
}

function minimizeTerminal(): void {
  terminalMinimized.value = true
  terminalOpen.value = false
}

function restoreTerminal(): void {
  terminalMinimized.value = false
  terminalOpen.value = true
  nextTick(() => setTimeout(() => fit?.fit(), 60))
}

function onTerminalClose(): void {
  if (!terminalMinimized.value) {
    closeTerminal()
  }
}

function hideTerminal(): void {
  terminalMinimized.value = false
  terminalOpen.value = false
  closeTerminal()
}

function onTerminalOpened(): void {
  fitTerminalSoon()
  term?.focus()
}

function closeTerminal(): void {
  window.removeEventListener('resize', onWindowResize)
  socket?.close()
  socket = null
  term?.dispose()
  term = null
  fit = null
}

async function loadLogs(): Promise<void> {
  if (logsDeployment.value === null) {
    return
  }
  logsLoading.value = true
  try {
    const res = await api.deploymentLogs(logsDeployment.value, 300)
    logsText.value = res.text || '(没有日志)'
    if (res.truncated) {
      logsText.value = '…（日志较长，只显示末尾部分）\n' + logsText.value
    }
  } catch (err) {
    logsText.value = err instanceof ApiError ? err.message : '读取日志失败'
  } finally {
    logsLoading.value = false
  }
}

function startLogsTimer(): void {
  stopLogsTimer()
  logsTimer = window.setInterval(() => {
    if (logsAuto.value && !logsLoading.value) {
      void loadLogs()
    }
  }, 2000)
}

function stopLogsTimer(): void {
  if (logsTimer !== null) {
    window.clearInterval(logsTimer)
    logsTimer = null
  }
}

async function openLogs(row: Deployment): Promise<void> {
  logsDeployment.value = row.id
  logsTitle.value = `部署 #${row.id} · ${row.repo_full_name || ''} #${row.pr_number} 日志`
  logsText.value = ''
  logsOpen.value = true
  await loadLogs()
  startLogsTimer()
}

function closeLogs(): void {
  stopLogsTimer()
  logsOpen.value = false
  logsDeployment.value = null
}

// commitURL links a deployment to the commit it was built from, so clicking the
// short sha opens the exact revision.
function commitURL(row: Deployment): string {
  const repo = row.repo_full_name || ''
  if (!repo || !row.head_sha) {
    return '#'
  }
  return `https://github.com/${repo}/commit/${row.head_sha}`
}

// oneLine flattens a multi-line error for the table cell; the full text stays
// available in the dialog.
function oneLine(text: string): string {
  return text.replace(/\s+/g, ' ').trim()
}

function showError(row: Deployment): void {
  if (!row.error) {
    return
  }
  errorTitle.value = `部署 #${row.id} · 错误详情`
  errorText.value = row.error
  errorDialog.value = true
}

// reloadSoon collapses bursts of changes (a deploy writes several rows) into one
// refetch of the current filters and page.
function reloadSoon(): void {
  if (reloadTimer) {
    return
  }
  reloadTimer = window.setTimeout(() => {
    reloadTimer = null
    load()
  }, 300)
}

// The stream only signals "something changed"; the list keeps its own filters and
// pagination, so it refetches instead of trying to apply deltas.
function connectStream(): void {
  const token = encodeURIComponent(getToken())
  stream = new EventSource(`/api/v1/deployments/stream?token=${token}`)
  stream.addEventListener('ready', () => {
    live.value = true
  })
  stream.addEventListener('changed', reloadSoon)
  stream.onopen = () => {
    live.value = true
  }
  // EventSource reconnects by itself; only the indicator changes.
  stream.onerror = () => {
    live.value = false
  }
}

onMounted(() => {
  load()
  connectStream()
})

onUnmounted(() => {
  stream?.close()
  if (reloadTimer) {
    clearTimeout(reloadTimer)
  }
})
</script>

<template>
  <div class="page">
    <h2 class="page__title">预览环境</h2>
    <div class="toolbar">
      <el-input
        v-model="filterQ"
        placeholder="搜索分支 / PR 号 / 镜像 / 提交"
        clearable
        style="width: 260px"
        @keyup.enter="applyFilters"
        @clear="applyFilters"
      />
      <el-select v-model="filterVM" placeholder="虚拟机状态" clearable style="width: 140px" @change="applyFilters">
        <el-option label="创建中" value="creating" />
        <el-option label="运行中" value="running" />
        <el-option label="创建失败" value="failed" />
        <el-option label="已销毁" value="destroyed" />
      </el-select>
      <el-select v-model="filterApp" placeholder="应用状态" clearable style="width: 140px" @change="applyFilters">
        <el-option label="待部署" value="pending" />
        <el-option label="部署中" value="applying" />
        <el-option label="已就绪" value="healthy" />
        <el-option label="失败" value="failed" />
        <el-option label="已移除" value="removed" />
      </el-select>
      <el-select v-model="filterSource" placeholder="全部来源" clearable style="width: 120px" @change="applyFilters">
        <el-option label="PR" value="pr" />
        <el-option label="分支" value="branch" />
      </el-select>
      <el-button :loading="loading" @click="applyFilters">查询</el-button>
      <span class="muted" style="align-self: center">
        {{ live ? '实时更新已连接' : '实时更新断开（可手动刷新）' }}
      </span>
    </div>
    <div class="block">
      <el-table :data="rows" v-loading="loading" row-key="id" empty-text="还没有预览环境">
        <el-table-column prop="id" label="ID" width="80">
          <template #default="{ row }"><span class="mono">{{ row.id }}</span></template>
        </el-table-column>
        <el-table-column label="来源" width="180">
          <template #default="{ row }">
            <template v-if="row.source === 'tag'">
              <el-tag size="small" type="success">标签</el-tag>
              <span class="mono" style="margin-left: 6px">{{ row.head_ref }}</span>
            </template>
            <template v-else-if="row.source === 'branch'">
              <el-tag size="small" type="warning">分支</el-tag>
              <span class="mono" style="margin-left: 6px">{{ row.branch }}</span>
            </template>
            <template v-else>
              <el-tag size="small">PR</el-tag>
              <a v-if="row.pull_url" :href="row.pull_url" target="_blank" rel="noreferrer" style="margin-left: 6px">
                #{{ row.pr_number }}
              </a>
              <span v-else style="margin-left: 6px">#{{ row.pr_number }}</span>
            </template>
          </template>
        </el-table-column>
        <el-table-column prop="repo_full_name" label="仓库" min-width="200">
          <template #default="{ row }">
            <span class="mono">{{ row.repo_full_name || '-' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="提交" width="130">
          <template #default="{ row }">
            <a
              v-if="row.head_sha"
              :href="commitURL(row)"
              target="_blank"
              rel="noreferrer"
              class="mono"
              :title="row.head_sha"
            >
              {{ row.head_sha.slice(0, 8) }}
            </a>
            <span v-else class="muted">-</span>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="230">
          <template #default="{ row }">
            <el-tag size="small" :type="vmType[vmState(row)] ?? 'info'">
              虚拟机 {{ vmText[vmState(row)] ?? vmState(row) }}
            </el-tag>
            <el-tag
              size="small"
              style="margin-left: 6px"
              :type="appType[appState(row)] ?? 'info'"
            >
              应用 {{ appText[appState(row)] ?? appState(row) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="应用地址" min-width="240">
          <template #default="{ row }">
            <a
              v-if="row.app_url || row.health_url"
              :href="row.app_url || row.health_url"
              target="_blank"
              rel="noreferrer"
              class="mono"
              :title="row.health_url ? `健康检查：${row.health_url}` : ''"
            >
              {{ row.app_url || row.health_url }}
            </a>
            <span v-else class="muted">-</span>
          </template>
        </el-table-column>
        <el-table-column prop="error" label="错误" min-width="220">
          <template #default="{ row }">
            <a v-if="row.error" class="error-cell" :title="oneLine(row.error)" @click="showError(row)">
              {{ oneLine(row.error) }}
            </a>
            <span v-else class="muted">-</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="150" fixed="right">
          <template #default="{ row }">
            <el-button
              v-if="row.terminal_ready"
              size="small"
              type="primary"
              plain
              @click="openTerminal(row)"
            >
              终端
            </el-button>
            <el-dropdown trigger="click" style="margin-left: 8px" @command="(cmd: string) => runAction(cmd, row)">
              <el-button size="small" text aria-label="更多操作">⋯</el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="redeploy" :disabled="!canRedeploy(row)">重新部署</el-dropdown-item>
                  <el-dropdown-item command="rebuild" :disabled="!canRebuild(row)">重建虚拟机</el-dropdown-item>
                  <el-dropdown-item command="key" :disabled="!row.has_key">下载密钥</el-dropdown-item>
                  <el-dropdown-item command="logs" :disabled="!row.vm_ip || !row.has_key">查看日志</el-dropdown-item>
                  <el-dropdown-item command="agent" :disabled="!row.agent_phase || !row.vm_ip">Agent 状态页</el-dropdown-item>
                  <el-dropdown-item command="destroy" :disabled="row.status === 'destroyed'" divided>销毁</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </template>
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

    <el-dialog v-model="logsOpen" :title="logsTitle" width="880px" @close="closeLogs">
      <div style="display: flex; align-items: center; gap: 12px; margin-bottom: 8px">
        <el-button size="small" :loading="logsLoading" @click="loadLogs">刷新</el-button>
        <el-switch v-model="logsAuto" active-text="自动刷新（2 秒）" />
        <span class="muted">只读，来自虚拟机内的 agent.log 与 docker compose logs</span>
      </div>
      <pre class="log-view">{{ logsText }}</pre>
      <template #footer>
        <el-button @click="closeLogs">关闭</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="errorDialog" :title="errorTitle" width="720px">
      <pre class="error-full">{{ errorText }}</pre>
      <template #footer>
        <el-button @click="errorDialog = false">关闭</el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="terminalOpen"
      :fullscreen="terminalFullscreen"
      width="900px"
      draggable
      overflow
      :show-close="false"
      :close-on-click-modal="false"
      class="terminal-dialog"
      @opened="onTerminalOpened"
      @close="onTerminalClose"
    >
      <template #header>
        <div class="terminal-head">
          <span class="terminal-title" :title="terminalTitle">{{ terminalTitle }}</span>
          <span class="terminal-actions">
            <el-button link @click="minimizeTerminal">最小化</el-button>
            <el-button link @click="toggleTerminalFullscreen">
              {{ terminalFullscreen ? '还原' : '最大化' }}
            </el-button>
            <el-button link @click="hideTerminal">关闭</el-button>
          </span>
        </div>
      </template>
      <div
        ref="terminalEl"
        :style="{ height: terminalFullscreen ? 'calc(100vh - 190px)' : '460px' }"
        style="background: #000; padding: 6px"
      />
      <p class="muted" style="margin: 8px 0 0">
        已用该环境的独立私钥自动登录（用户 <span class="mono">preview</span>，免密 sudo）。
      </p>
    </el-dialog>

    <!-- 最小化后停在这里：会话仍在，点「还原」回到终端 -->
    <div v-if="terminalMinimized" class="terminal-chip">
      <span class="terminal-chip-title">{{ terminalTitle }}</span>
      <el-button size="small" @click="restoreTerminal">还原</el-button>
      <el-button size="small" text @click="hideTerminal">关闭</el-button>
    </div>
  </div>
</template>
