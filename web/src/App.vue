<script setup lang="ts">
import ErrorDialog from './components/ErrorDialog.vue'
import {
  computed,
  onMounted,
  onUnmounted,
  reactive,
  ref,
} from 'vue'
import {
  darkTheme,
  NConfigProvider,
  NCard,
  NSpin,
  NAlert,
  NInput,
  NButton,
  NModal,
  type GlobalThemeOverrides,
} from 'naive-ui'
import {
  api,
  APIError,
} from './api/client'
import type {
  AuthState,
  AccessUser,
} from './types/auth'
import type {
  Health,
} from './types/overview'
import {
  useServers,
} from './composables/useServers'
import {
  useOverview,
} from './composables/useOverview'
import OverviewView from './views/OverviewView.vue'
import MonitorView from './views/MonitorView.vue'
import ServersView from './views/ServersView.vue'
import ProxiesView from './views/ProxiesView.vue'
import RelaysView from './views/RelaysView.vue'
import CarpoolPortalView from './views/CarpoolPortalView.vue'
import SubscriberPortalView from './views/SubscriberPortalView.vue'
import VerifyEmailView from './views/VerifyEmailView.vue'
import ResetPasswordView from './views/ResetPasswordView.vue'
import AccountManagementView from './views/AccountManagementView.vue'
import CarpoolPanelView from './views/CarpoolPanelView.vue'
import SubscriptionManagementView from './views/SubscriptionManagementView.vue'
import AuditLogView from './views/AuditLogView.vue'
import MailSettingsView from './views/MailSettingsView.vue'
import MCPSettingsView from './views/MCPSettingsView.vue'
import SortSettingsView from './views/SortSettingsView.vue'
import AccountMenu from './components/AccountMenu.vue'
import { userRoleLabel } from './format'
import { createNavigation, type AdminPage, type SubscriptionTab } from './navigation'
import { listServerCategories } from './api/serverCategories'
import type { ServerCategory } from './types/server'

const THEME_STORAGE_KEY = 'vps-panel:theme:v1'
type ThemeMode = 'light' | 'dark'

function loadInitialTheme(): ThemeMode {
  if (typeof window === 'undefined' || !window.localStorage) return 'light'
  try {
    return window.localStorage.getItem(THEME_STORAGE_KEY) === 'dark' ? 'dark' : 'light'
  } catch {
    return 'light'
  }
}

const themeMode = ref<ThemeMode>(loadInitialTheme())
const naiveTheme = computed(() => (themeMode.value === 'dark' ? darkTheme : null))

function applyDocumentTheme(mode: ThemeMode) {
  if (typeof document !== 'undefined') {
    document.documentElement.setAttribute('data-theme', mode)
  }
}

function toggleThemeMode() {
  themeMode.value = themeMode.value === 'dark' ? 'light' : 'dark'
  applyDocumentTheme(themeMode.value)
  if (typeof window !== 'undefined' && window.localStorage) {
    try {
      window.localStorage.setItem(THEME_STORAGE_KEY, themeMode.value)
    } catch {
      // Ignore storage errors.
    }
  }
}

applyDocumentTheme(themeMode.value)

const lightThemeOverrides: GlobalThemeOverrides = {
  common: {
    primaryColor: '#2563eb',
    primaryColorHover: '#3b82f6',
    primaryColorPressed: '#1d4ed8',
    primaryColorSuppl: '#2563eb',
    bodyColor: '#f6f7fb',
    cardColor: '#ffffff',
    modalColor: '#ffffff',
    popoverColor: '#ffffff',
    borderColor: '#e5e7eb',
    textColorBase: '#111827',
    textColor2: '#4b5563',
    textColor3: '#6b7280',
    borderRadius: '6px',
    borderRadiusSmall: '6px',
  },
  Tag: {
    borderRadius: '9999px',
  },
  Card: {
    borderRadius: '24px',
  },
  Dialog: {
    borderRadius: '24px',
  },
}

const darkThemeOverrides: GlobalThemeOverrides = {
  common: {
    primaryColor: '#3b82f6',
    primaryColorHover: '#60a5fa',
    primaryColorPressed: '#2563eb',
    primaryColorSuppl: '#3b82f6',
    bodyColor: '#0b0f17',
    cardColor: '#111827',
    modalColor: '#111827',
    popoverColor: '#161f30',
    borderColor: '#1f2937',
    textColorBase: '#f3f4f6',
    textColor2: '#d1d5db',
    textColor3: '#9ca3af',
    borderRadius: '6px',
    borderRadiusSmall: '6px',
  },
  Tag: {
    borderRadius: '9999px',
  },
  Card: {
    borderRadius: '24px',
  },
  Dialog: {
    borderRadius: '24px',
  },
}

const themeOverrides = computed<GlobalThemeOverrides>(() => (
  themeMode.value === 'dark' ? darkThemeOverrides : lightThemeOverrides
))
const state = ref<AuthState | null>(null)
const health = ref<Health | null>(null)
const users = ref<AccessUser[]>([])
const serverCategories = ref<ServerCategory[]>([])
async function loadServerCategories() { serverCategories.value = (await listServerCategories()).categories ?? [] }
async function refreshServerCategories() { await Promise.all([loadServerCategories(), loadServers()]) }
const sidebarOpen = ref(false)
const pageTitles: Record<AdminPage, string> = {
  overview: '概览',
  monitor: '探针',
  servers: '服务器',
  proxies: '代理节点',
  relays: '中转',
  subscriptions: '订阅管理',
  accounts: '用户管理',
  carpool: '拼车面板',
  settings: '系统设置',
  audit: '操作日志',
}
const currentPage = ref<AdminPage>('overview')
const currentSubscriptionTab = ref<SubscriptionTab>('personal')
const loading = ref(true)
const submitting = ref(false)
const error = ref('')
const username = ref('')
const password = ref('')
const confirmPassword = ref('')
const invitationRole = ref<'vip' | 'carpool' | 'subscriber' | null>(null)
const passwordResetOpen = ref(false)
const passwordResetMode = ref<'email' | 'admin'>('email')
const passwordResetUsername = ref('')
const passwordResetPassword = ref('')
const passwordResetConfirm = ref('')
const passwordResetError = ref('')
const passwordResetStatus = ref('')
const passwordResetBusy = ref(false)

const serverState = useServers(state, users, health, submitting, error, submit)
const serverView = reactive(serverState)
const { servers, loadServers, serverReorderingID } = serverState
const overviewState = useOverview(state, health, submitting, error, submit)
const overviewView = reactive(overviewState)
const { loadOverview, loadInvitations, loadPasswordChangeRequests } = overviewState

let serverPollTimer: number | undefined

const invitationToken = new URLSearchParams(window.location.search).get('token') ?? ''
const emailVerificationToken = new URLSearchParams(window.location.search).get('token') ?? ''

const isInvitationPage = computed(
  () => window.location.pathname === '/register' && invitationToken !== '',
)
const isVerifyEmailPage = computed(() => window.location.pathname === '/verify-email')
const isResetPasswordPage = computed(() => window.location.pathname === '/reset-password')

async function loadState() {
  state.value = await api<AuthState>('/api/auth/state')
  if (state.value.authenticated && window.location.pathname === '/register') {
    window.history.replaceState({}, '', '/')
  }
  navigation.authenticate(state.value.authenticated ? state.value.user?.role : undefined)
  if (!state.value.authenticated && isInvitationPage.value) {
    const response = await api<{ invitation: { role: 'vip' | 'carpool' | 'subscriber' } }>(
      `/api/auth/invitation?token=${encodeURIComponent(invitationToken)}`,
    )
    invitationRole.value = response.invitation.role
  }
  if (state.value.authenticated) {
    if (state.value.user?.role === 'carpool' || state.value.user?.role === 'subscriber') {
      stopServerPolling()
      return
    }
    const requests = [loadHealth(), loadServers(), loadUsers(), loadOverview(), loadServerCategories()]
    if (state.value.user?.role === 'admin') {
      requests.push(loadInvitations(), loadPasswordChangeRequests())
    }
    await Promise.all(requests)
    startServerPolling()
  }
}

async function loadHealth() {
  health.value = await api<Health>('/api/health')
}

async function loadUsers() {
  const response = await api<{ users: AccessUser[] }>('/api/users')
  users.value = response.users
}

function startServerPolling() {
  stopServerPolling()
  serverPollTimer = window.setInterval(() => {
    if (!state.value?.authenticated || submitting.value || serverReorderingID.value !== null) return
    void loadServers().catch(() => undefined)
  }, 5_000)
}

function stopServerPolling() {
  if (serverPollTimer !== undefined) {
    window.clearInterval(serverPollTimer)
    serverPollTimer = undefined
  }
}

function validatePasswords(): boolean {
  const passwordBytes = new TextEncoder().encode(password.value).length
  if (passwordBytes < 6 || passwordBytes > 72) {
    error.value = '密码长度需为 6–72 字节'
    return false
  }
  if (password.value !== confirmPassword.value) {
    error.value = '两次输入的密码不一致'
    return false
  }
  return true
}

async function initialize() {
  if (!validatePasswords()) return
  await submit(async () => {
    await api('/api/auth/initialize', {
      method: 'POST',
      body: JSON.stringify({ username: username.value, password: password.value }),
    })
    clearCredentials()
    await loadState()
  })
}

async function login() {
  await submit(async () => {
    await api('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username: username.value, password: password.value }),
    })
    clearCredentials()
    await loadState()
  })
}

function openPasswordReset() {
  passwordResetMode.value = 'email'
  passwordResetUsername.value = username.value
  passwordResetPassword.value = ''
  passwordResetConfirm.value = ''
  passwordResetError.value = ''
  passwordResetStatus.value = ''
  passwordResetOpen.value = true
}

async function requestPasswordReset() {
  if (passwordResetBusy.value) return
  if (passwordResetMode.value === 'email') {
    passwordResetBusy.value = true
    passwordResetError.value = ''
    passwordResetStatus.value = ''
    try {
      await api('/api/auth/password-reset/email/request', {
        method: 'POST',
        body: JSON.stringify({ identifier: passwordResetUsername.value }),
      })
      passwordResetStatus.value = '如果该账号存在且已绑定验证邮箱，我们已经发送密码重置邮件，请检查邮箱。'
    } catch (reason) {
      passwordResetError.value = reason instanceof Error ? reason.message : '密码重置邮件申请失败'
    } finally {
      passwordResetBusy.value = false
    }
    return
  }
  const passwordBytes = new TextEncoder().encode(passwordResetPassword.value).length
  if (passwordBytes < 6 || passwordBytes > 72) {
    passwordResetError.value = '新密码长度需为 6–72 字节'
    return
  }
  if (passwordResetPassword.value !== passwordResetConfirm.value) {
    passwordResetError.value = '两次输入的新密码不一致'
    return
  }
  passwordResetBusy.value = true
  passwordResetError.value = ''
  passwordResetStatus.value = ''
  try {
    await api('/api/auth/password-reset-request', {
      method: 'POST',
      body: JSON.stringify({
        username: passwordResetUsername.value,
        new_password: passwordResetPassword.value,
      }),
    })
    passwordResetStatus.value = '如果该账号存在，重置申请已提交，请等待管理员审核。'
    passwordResetPassword.value = ''
    passwordResetConfirm.value = ''
  } catch (reason) {
    passwordResetError.value = reason instanceof Error ? reason.message : '密码重置申请提交失败'
  } finally {
    passwordResetBusy.value = false
  }
}

async function register() {
  if (!validatePasswords()) return
  await submit(async () => {
    await api('/api/auth/register', {
      method: 'POST',
      body: JSON.stringify({
        token: invitationToken,
        username: username.value,
        password: password.value,
      }),
    })
    clearCredentials()
    window.history.replaceState({}, '', '/')
    await loadState()
  })
}

async function logout() {
  await submit(async () => {
    await api('/api/auth/logout', { method: 'POST' })
    stopServerPolling()
    state.value = {
      requires_initialization: false,
      authenticated: false,
    }
    health.value = null
    serverState.resetSession()
    overviewState.resetSession()
    users.value = []
    sidebarOpen.value = false
    navigation.logout()
  })
}

async function submit(action: () => Promise<void>) {
  submitting.value = true
  error.value = ''
  try {
    await action()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '操作失败'
    if (reason instanceof APIError && reason.status === 404) {
      await serverState.handleMissingServer()
    }
  } finally {
    submitting.value = false
  }
}

function clearCredentials() {
  username.value = ''
  password.value = ''
  confirmPassword.value = ''
}

function updateCurrentUser(user: NonNullable<AuthState['user']>) {
  if (state.value) {
    navigation.authenticate(user.role)
    state.value.user = user
  }
}

function refreshOverview() {
  const requests: Promise<void>[] = [loadOverview()]
  if (state.value?.user?.role === 'admin') requests.push(loadPasswordChangeRequests())
  void Promise.all(requests).catch((reason) => {
    error.value = reason instanceof Error ? reason.message : '无法加载概览'
  })
}

const navigation = createNavigation(window, (route, refresh) => {
  const pageChanged = currentPage.value !== route.page
  if (pageChanged || currentSubscriptionTab.value !== route.tab) error.value = ''
  currentPage.value = route.page
  currentSubscriptionTab.value = route.tab
  if (refresh && pageChanged && route.page === 'overview') {
    refreshOverview()
  }
})

function selectPage(page: AdminPage) {
  if (page === 'overview' && currentPage.value === 'overview') refreshOverview()
  navigation.navigate({ page, tab: page === currentPage.value ? currentSubscriptionTab.value : 'personal' })
  sidebarOpen.value = false
}

function selectSubscriptionTab(tab: SubscriptionTab) {
  navigation.navigate({ page: 'subscriptions', tab })
}

onMounted(async () => {
  if (isVerifyEmailPage.value || isResetPasswordPage.value) return
  try {
    await loadState()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '无法连接管理面板 API'
  } finally {
    loading.value = false
  }
})

onUnmounted(() => {
  stopServerPolling()
  navigation.dispose()
})
</script>

<template>
<n-config-provider :theme="naiveTheme" :theme-overrides="themeOverrides">
    <ErrorDialog v-model:message="error" />
    <ErrorDialog v-model:message="passwordResetError" />
    <div class="page-shell" :class="{ 'admin-shell': state?.authenticated }">
      <VerifyEmailView v-if="isVerifyEmailPage" :token="emailVerificationToken" />
      <ResetPasswordView v-else-if="isResetPasswordPage" :token="emailVerificationToken" />

      <n-card v-else-if="loading" class="auth-card" :bordered="true">
        <div class="loading-row">
          <n-spin size="small" />
          <span>正在连接管理面板…</span>
        </div>
      </n-card>

      <n-card v-else-if="!state" class="auth-card" :bordered="true">
        <n-alert title="管理面板暂不可用" type="warning">请检查连接后重试。</n-alert>
      </n-card>

      <n-card
        v-else-if="isInvitationPage && !state.authenticated"
        class="auth-card"
        :bordered="true"
      >
        <p class="eyebrow">账号邀请</p>
        <h1>创建受邀账户</h1>
        <p class="description">此邀请将创建{{ invitationRole ? userRoleLabel(invitationRole) : '' }}账号，仅可使用一次。</p>
        <form class="auth-form" @submit.prevent="register">
          <label>
            <span>用户名</span>
            <n-input
              v-model:value="username"
              :input-props="{ autocomplete: 'username' }"
              placeholder="3–64 位字符"
            />
          </label>
          <label>
            <span>密码</span>
            <n-input
              v-model:value="password"
              type="password"
              show-password-on="click"
              :input-props="{ autocomplete: 'new-password' }"
              placeholder="6–72 字节"
            />
          </label>
          <label>
            <span>确认密码</span>
            <n-input
              v-model:value="confirmPassword"
              type="password"
              show-password-on="click"
              :input-props="{ autocomplete: 'new-password' }"
            />
          </label>
          <n-button type="primary" attr-type="submit" block :loading="submitting">
            接受邀请
          </n-button>
        </form>
      </n-card>

      <n-card v-else-if="state.requires_initialization" class="auth-card" :bordered="true">
        <p class="eyebrow">首次初始化</p>
        <h1>初始化夕凪云</h1>
        <p class="description">创建首个管理员。完成后，此入口将永久关闭。</p>
        <form class="auth-form" @submit.prevent="initialize">
          <label>
            <span>管理员用户名</span>
            <n-input
              v-model:value="username"
              :input-props="{ autocomplete: 'username' }"
              placeholder="例如：管理员"
            />
          </label>
          <label>
            <span>密码</span>
            <n-input
              v-model:value="password"
              type="password"
              show-password-on="click"
              :input-props="{ autocomplete: 'new-password' }"
              placeholder="6–72 字节"
            />
          </label>
          <label>
            <span>确认密码</span>
            <n-input
              v-model:value="confirmPassword"
              type="password"
              show-password-on="click"
              :input-props="{ autocomplete: 'new-password' }"
            />
          </label>
          <n-button type="primary" attr-type="submit" block :loading="submitting">
            创建管理员并进入面板
          </n-button>
        </form>
      </n-card>

      <n-card v-else-if="!state.authenticated" class="auth-card" :bordered="true">
        <p class="eyebrow">夕凪云</p>
        <h1>登录管理面板</h1>
        <p class="description">请使用已注册账号登录。</p>
        <form class="auth-form" @submit.prevent="login">
          <label>
            <span>用户名或邮箱</span>
            <n-input v-model:value="username" :input-props="{ autocomplete: 'username' }" placeholder="用户名 / 已验证邮箱" />
          </label>
          <label>
            <span>密码</span>
            <n-input
              v-model:value="password"
              type="password"
              show-password-on="click"
              :input-props="{ autocomplete: 'current-password' }"
            />
          </label>
          <n-button type="primary" attr-type="submit" block :loading="submitting">
            登录
          </n-button>
          <n-button text type="primary" attr-type="button" @click="openPasswordReset">忘记密码？</n-button>
        </form>
      </n-card>

      <CarpoolPortalView v-else-if="state.user?.role === 'carpool'" :user="state.user" @user-updated="updateCurrentUser" @logout="logout" />
      <SubscriberPortalView v-else-if="state.user?.role === 'subscriber'" :user="state.user" @user-updated="updateCurrentUser" @logout="logout" />

      <div v-else class="app-layout">
        <aside class="sidebar" :class="{ 'is-open': sidebarOpen }">
          <strong class="app-brand app-brand--sidebar">夕凪云</strong>
          <nav class="sidebar-nav" aria-label="管理导航">
            <button
              type="button"
              :class="{ active: currentPage === 'overview' }"
              @click="selectPage('overview')"
            >
              <svg class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><rect x="3" y="3" width="7" height="7" rx="1.5" /><rect x="14" y="3" width="7" height="7" rx="1.5" /><rect x="3" y="14" width="7" height="7" rx="1.5" /><rect x="14" y="14" width="7" height="7" rx="1.5" /></svg>
              <span>概览</span>
            </button>
            <button
              type="button"
              :class="{ active: currentPage === 'monitor' }"
              @click="selectPage('monitor')"
            >
              <svg class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M3 12h4l2.5-6 4 12 2.5-6H21" /></svg>
              <span>探针</span>
            </button>
            <button
              type="button"
              :class="{ active: currentPage === 'servers' }"
              @click="selectPage('servers')"
            >
              <svg class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><rect x="3" y="4" width="18" height="6" rx="1.5" /><rect x="3" y="14" width="18" height="6" rx="1.5" /><circle cx="7" cy="7" r="0.8" fill="currentColor" /><circle cx="7" cy="17" r="0.8" fill="currentColor" /></svg>
              <span>服务器</span>
            </button>
            <button
              type="button"
              :class="{ active: currentPage === 'proxies' }"
              @click="selectPage('proxies')"
            >
              <svg class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="6" cy="6" r="2.5" /><circle cx="18" cy="6" r="2.5" /><circle cx="12" cy="18" r="2.5" /><path d="M8.2 7.2 10.8 15.8M15.8 7.2 13.2 15.8M8.5 6h7" /></svg>
              <span>代理节点</span>
            </button>
            <button
              type="button"
              :class="{ active: currentPage === 'relays' }"
              @click="selectPage('relays')"
            >
              <svg class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M5 12h14M13 6l6 6-6 6" /></svg>
              <span>中转</span>
            </button>
            <button
              v-if="state.user?.role === 'admin' || state.user?.role === 'vip'"
              type="button"
              :class="{ active: currentPage === 'subscriptions' }"
              @click="selectPage('subscriptions')"
            >
              <svg class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M4 6h16M4 12h16M4 18h10" /></svg>
              <span>订阅管理</span>
            </button>
            <button
              v-if="state.user?.role === 'admin'"
              type="button"
              :class="{ active: currentPage === 'accounts' }"
              @click="selectPage('accounts')"
            >
              <svg class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="9" cy="8" r="3" /><path d="M3 19a6 6 0 0 1 12 0" /><circle cx="17" cy="9" r="2" /><path d="M16 14.5a4.5 4.5 0 0 1 5 4.5" /></svg>
              <span>用户管理</span>
            </button>
            <button
              v-if="state.user?.role === 'admin'"
              type="button"
              :class="{ active: currentPage === 'carpool' }"
              @click="selectPage('carpool')"
            >
              <svg class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M5 17h14M6 17l1.5-5h9L18 17" /><circle cx="8" cy="17" r="1.5" /><circle cx="16" cy="17" r="1.5" /></svg>
              <span>拼车面板</span>
            </button>
            <button
              v-if="state.user?.role === 'admin'"
              type="button"
              :class="{ active: currentPage === 'settings' }"
              @click="selectPage('settings')"
            >
              <svg class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="12" cy="12" r="3" /><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z" /></svg>
              <span>系统设置</span>
            </button>
            <button
              v-if="state.user?.role === 'admin'"
              type="button"
              :class="{ active: currentPage === 'audit' }"
              @click="selectPage('audit')"
            >
              <svg class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8Z" /><path d="M14 2v6h6M8 13h8M8 17h6" /></svg>
              <span>操作日志</span>
            </button>
          </nav>
          <div class="sidebar-footer">
            <button type="button" class="theme-toggle-btn" :aria-label="themeMode === 'dark' ? '切换浅色模式' : '切换暗黑模式'" @click="toggleThemeMode">
              <svg v-if="themeMode === 'dark'" class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="12" cy="12" r="4" /><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" /></svg>
              <svg v-else class="sidebar-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8Z" /></svg>
              <span>{{ themeMode === 'dark' ? '浅色模式' : '暗黑模式' }}</span>
            </button>
          </div>
        </aside>
        <button
          v-if="sidebarOpen"
          class="sidebar-backdrop"
          type="button"
          aria-label="关闭菜单"
          @click="sidebarOpen = false"
        />

        <main class="admin-main">
          <header class="mobile-header">
            <button type="button" aria-label="打开菜单" @click="sidebarOpen = true">☰</button>
            <strong class="app-brand app-brand--sidebar">夕凪云</strong>
          </header>
          <div class="admin-page">
            <header class="page-heading" :class="{ 'page-heading--settings': currentPage === 'settings' }">
              <h1>{{ pageTitles[currentPage] }}</h1>
              <AccountMenu v-if="state.user" :user="state.user" @updated="updateCurrentUser" @logout="logout" />
            </header>

            <transition name="page-fade" mode="out-in" appear>
              <div :key="currentPage" class="admin-page-content">

                <OverviewView v-if="currentPage === 'overview'" :model="overviewView" />
                <MonitorView v-if="currentPage === 'monitor'" :servers="servers" :categories="serverCategories" :role="state.user?.role" />
                <ProxiesView v-if="currentPage === 'proxies'" :servers="servers" :users="users" :role="state.user?.role" />
                <RelaysView v-if="currentPage === 'relays'" :servers="servers" />
                <SubscriptionManagementView
                  v-if="currentPage === 'subscriptions' && (state.user?.role === 'admin' || state.user?.role === 'vip')"
                  :role="state.user?.role"
                  :current-tab="currentSubscriptionTab"
                  @select-tab="selectSubscriptionTab"
                />
                <AccountManagementView v-if="currentPage === 'accounts' && state.user?.role === 'admin'" />
                <CarpoolPanelView v-if="currentPage === 'carpool' && state.user?.role === 'admin'" />
                <div v-if="currentPage === 'settings' && state.user?.role === 'admin'" class="settings-page">
                  <SortSettingsView :servers="servers" @sorted="loadServers" />
                  <MailSettingsView />
                  <MCPSettingsView />
                </div>
                <AuditLogView v-if="currentPage === 'audit' && state.user?.role === 'admin'" />
                <ServersView :active="currentPage === 'servers'" :model="serverView" :categories="serverCategories" @categories-changed="refreshServerCategories" />
              </div>
            </transition>
          </div>
        </main>
      </div>
    </div>
    <n-modal v-model:show="passwordResetOpen">
      <n-card class="account-modal-card" title="忘记密码" closable @close="passwordResetOpen = false">
        <div class="modal-actions">
          <n-button :type="passwordResetMode === 'email' ? 'primary' : 'default'" :disabled="passwordResetBusy" @click="passwordResetMode = 'email'; passwordResetError = ''; passwordResetStatus = ''">邮箱找回</n-button>
          <n-button :type="passwordResetMode === 'admin' ? 'primary' : 'default'" :disabled="passwordResetBusy" @click="passwordResetMode = 'admin'; passwordResetError = ''; passwordResetStatus = ''">管理员审核</n-button>
        </div>
        <form class="auth-form" @submit.prevent="requestPasswordReset">
          <n-alert v-if="passwordResetMode === 'email'" type="info">系统只会向账号已经验证的邮箱发送邮件。如果邮件服务不可用或没有可用的已验证邮箱，请使用管理员审核。</n-alert>
          <n-alert v-else type="info">提交后当前密码不会立即改变。管理员审核通过后，新密码才会生效。为保护账号信息，系统不会确认用户名是否存在。</n-alert>
          <n-alert v-if="passwordResetStatus" type="success">{{ passwordResetStatus }}</n-alert>
          <label><span>{{ passwordResetMode === 'email' ? '用户名或邮箱' : '用户名' }}</span><n-input v-model:value="passwordResetUsername" :input-props="{ autocomplete: 'username' }" /></label>
          <template v-if="passwordResetMode === 'admin'">
            <label><span>新密码</span><n-input v-model:value="passwordResetPassword" type="password" show-password-on="click" :input-props="{ autocomplete: 'new-password' }" /></label>
            <label><span>确认新密码</span><n-input v-model:value="passwordResetConfirm" type="password" show-password-on="click" :input-props="{ autocomplete: 'new-password' }" /></label>
          </template>
          <div class="modal-actions"><n-button @click="passwordResetOpen = false">关闭</n-button><n-button type="primary" attr-type="submit" :loading="passwordResetBusy">{{ passwordResetMode === 'email' ? '发送密码重置邮件' : '提交管理员审核' }}</n-button></div>
        </form>
      </n-card>
    </n-modal>
  </n-config-provider>
</template>
