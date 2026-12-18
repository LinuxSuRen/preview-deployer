<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { login } from '@/auth'
import { ApiError, api } from '@/api'

const form = reactive({ username: '', password: '' })
const loading = ref(false)
const oidcEnabled = ref(false)
const oidcIssuer = ref('')

onMounted(async () => {
  const errText = new URLSearchParams(window.location.hash.replace(/^#/, '')).get('error')
  if (errText) {
    ElMessage.error(errText)
    window.history.replaceState(null, '', window.location.pathname)
  }
  try {
    const status = await api.oidcStatus()
    oidcEnabled.value = status.enabled
    oidcIssuer.value = status.issuer ?? ''
  } catch {
    oidcEnabled.value = false
  }
})

function loginWithPortal(): void {
  window.location.href = '/api/v1/auth/oidc/login'
}

async function submit(): Promise<void> {
  if (!form.username || !form.password) {
    ElMessage.warning('请填写账号和密码')
    return
  }
  loading.value = true
  try {
    await login(form.username, form.password)
    ElMessage.success('登录成功')
  } catch (err) {
    ElMessage.error(err instanceof ApiError ? err.message : '登录失败，请稍后重试')
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="login-wrap">
    <div class="login-card">
      <h2 style="margin-top: 0">Preview Deployer</h2>
      <p class="muted" style="margin-top: 0">每个 Pull Request 一个预览环境</p>
      <el-form label-position="top" @submit.prevent="submit">
        <el-form-item label="账号">
          <el-input v-model="form.username" autocomplete="username" />
        </el-form-item>
        <el-form-item label="密码">
          <el-input v-model="form.password" type="password" show-password autocomplete="current-password" />
        </el-form-item>
        <el-button type="primary" style="width: 100%" :loading="loading" @click="submit">登录</el-button>
      </el-form>
      <template v-if="oidcEnabled">
        <el-divider>或</el-divider>
        <el-button style="width: 100%" @click="loginWithPortal">使用门户登录</el-button>
        <p class="muted" style="margin: 8px 0 0; text-align: center">
          通过统一身份门户 <span class="mono">{{ oidcIssuer }}</span> 单点登录
        </p>
      </template>
    </div>
  </div>
</template>
