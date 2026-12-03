import {
  computed,
  getCurrentScope,
  onScopeDispose,
  ref,
  watch,
  type Ref,
  type UnwrapNestedRefs,
} from 'vue'
import {
  api,
  APIError,
} from '../api/client'
import type {
  AuthState,
  AccessUser,
} from '../types/auth'
import type {
  Health,
} from '../types/overview'
import type {
  ServerRecord,
  CreatedServer,
  CreateServerPayload,
  DiagnosticReport,
  RenewalPeriodMonths,
} from '../types/server'
import {
  formatTime,
} from '../format'
import { moveRow, persistMove } from '../reorder'
import { formatServerName, loadServerNamingTemplate, saveServerNamingTemplate } from '../serverNaming'
import { adminFirst } from '../adminFirst'
import {
  formatPercent,
  formatBytes,
  formatTrafficBytes,
  trafficUsageLabel,
  trafficCountModeLabel,
  measuredTrafficUsed,
  trafficAdjustmentLabel,
  trafficUsagePercentLabel,
  formatUptime,
  visibilityLabel,
  agentUpgradeStatus,
  statusType,
  statusLabel,
  formatExpirationDate,
  formatServerExpiration,
  renewalPeriodLabel,
  canBulkUpgradeAgent,
  chinaInboundConfigNeedsPolling,
  serverHasIPv6Stack,
} from '../server'
import {
  formatTrafficLimitInput,
  parseTrafficLimit,
  trafficWarningLevel,
  useTrafficForm,
  type TrafficLimitUnit,
  type TrafficCountMode,
} from '../traffic'

const bulkAgentUpgradeConcurrency = 3
const bulkAgentUpgradePollMs = 2_000
const bulkAgentUpgradeTimeoutMs = 180_000
const chinaInboundConfigPollMs = 2_000
const chinaInboundConfigPollTimeoutMs = 30_000

type BulkAgentUpgradeStatus =
  | 'waiting'
  | 'starting'
  | 'upgrading'
  | 'success'
  | 'failed'
  | 'timeout'

type BulkAgentUpgradeItem = {
  serverId: number
  serverName: string
  fromVersion: string
  targetVersion: string
  status: BulkAgentUpgradeStatus
  error: string
  startedAt?: number
}

type AgentUpgradeResponse = {
  status: 'upgrading' | 'already_current'
  version: string
}

type ServerDependencySummary = {
  proxy_count: number
  client_count: number
  owned_relay_count: number
  published_node_count: number
  personal_node_count: number
  subscriber_client_count: number
  referencing_relays: Array<{ name: string; source_server_name: string }>
}

function isBulkAgentUpgradeActive(item: BulkAgentUpgradeItem): boolean {
  return item.status === 'starting' || item.status === 'upgrading'
}

function validDateInput(value: string): boolean {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value)
  if (!match) return false
  const year = Number(match[1])
  const month = Number(match[2])
  const day = Number(match[3])
  const date = new Date(Date.UTC(year, month - 1, day))
  return date.getUTCFullYear() === year && date.getUTCMonth() === month - 1 && date.getUTCDate() === day
}

export function useServers(state: Ref<AuthState | null>, users: Ref<AccessUser[]>, health: Ref<Health | null>, submitting: Ref<boolean>, error: Ref<string>, submit: (action: () => Promise<void>) => Promise<void>) {
  const servers = ref<ServerRecord[]>([])
  const archivedServers = ref<ServerRecord[]>([])
  const selectedServer = ref<ServerRecord | null>(null)
  const createdServer = ref<CreatedServer | null>(null)
  const serverModalOpen = ref(false)
  const createServerModalOpen = ref(false)
  const createServerFormError = ref('')
  const basicInfoModalOpen = ref(false)
  const basicInfoFormError = ref('')
  const trafficAdjustmentModalOpen = ref(false)
  const diagnosticOpen = ref(false)
  const diagnosticLoading = ref(false)
  const diagnosticReport = ref<DiagnosticReport | null>(null)
  const diagnosticError = ref('')
  const createServerName = ref('')
  const createServerCategoryIDs = ref<number[]>([])
  const categoryIDsInput = ref<number[]>([])
  const createServerVendor = ref('')
  const createServerCountryCode = ref<string | null>(null)
  const serverNamingTemplate = ref(loadServerNamingTemplate())
  const createServerBoundDomainIPv4 = ref('')
  const createServerBoundDomainIPv6 = ref('')
  const createServerVisibility = ref<ServerRecord['visibility']>('public')
  const createServerAccessUserIDs = ref<number[]>([])
  const createServerExpiration = ref('')
  const createServerRenewalPeriod = ref<RenewalPeriodMonths | 0>(0)
  const createServerAutoRenew = ref(false)
  const createServerTrafficLimit = ref<string | number>('')
  const createServerTrafficUnit = ref<TrafficLimitUnit>('G')
  const createServerTrafficCountMode = ref<TrafficCountMode>('single')
  const createServerTrafficResetDay = ref(1)
  const createServerTrafficResetTime = ref('00:00')
  const accessVisibility = ref<ServerRecord['visibility']>('public')
  const accessUserIDs = ref<number[]>([])
  const orderedUsers = computed(() => adminFirst(users.value))
  const serverAccessUsers = computed(() => adminFirst(users.value.filter(user => user.role === 'admin' || user.role === 'vip')))
  const serverListMode = ref<'active' | 'archived'>('active')
  const serverReorderingID = ref<number | null>(null)
  const copiedCommand = ref(false)
  const copiedUpgradeCommand = ref(false)
  const expirationInput = ref('')
  const renewalPeriodInput = ref<RenewalPeriodMonths | 0>(0)
  const autoRenewInput = ref(false)
  const nameInput = ref('')
  const vendorInput = ref('')
  const bandwidthMbpsInput = ref<number | null>(null)
  const networkStackInput = ref<ServerRecord['network_stack']>(null)
  const countryOverrideCodeInput = ref<string | null>(null)
  const boundDomainIPv4Input = ref('')
  const boundDomainIPv6Input = ref('')
  const ownerUserID = ref(0)
  const trafficAdjustmentInput = ref<string | number>('')
  const trafficAdjustmentUnit = ref<TrafficLimitUnit>('G')
  const bulkUpgradeModalOpen = ref(false)
  const bulkUpgradePhase = ref<'confirm' | 'running' | 'done'>('confirm')
  const bulkUpgradeItems = ref<BulkAgentUpgradeItem[]>([])
  const bulkUpgradeTargetVersion = ref('')
  const bulkUpgradeStarting = ref(false)
  const bulkUpgradeError = ref('')
  let diagnosticRequest = 0
  let bulkUpgradeRunID = 0
  let bulkUpgradeTimer: ReturnType<typeof setTimeout> | undefined
  let chinaInboundConfigPollTimer: ReturnType<typeof setTimeout> | undefined
  let chinaInboundConfigPollServerID: number | null = null
  let chinaInboundConfigPollDeadline = 0

  let serverLoadPromise: Promise<void> | null = null

  watch([createServerExpiration, createServerRenewalPeriod], ([expiration, period]) => {
    if (!expiration || period === 0) createServerAutoRenew.value = false
  })

  watch(serverListMode, (mode) => {
    if (mode === 'archived' && !submitting.value) closeCreateServerModal()
  })

  const {
    trafficModalOpen,
    trafficFormError,
    trafficLimitInput,
    trafficLimitUnit,
    trafficCountMode,
    trafficResetDay,
    trafficResetTime,
    openTrafficModal,
    closeTrafficModal,
    resetTrafficForm,
    saveTrafficConfig,
  } = useTrafficForm(
    selectedServer,
    submitting,
    async (serverID, payload) => {
      const response = await api<{ server: ServerRecord }>(`/api/servers/${serverID}`, {
        method: 'PATCH',
        body: JSON.stringify(payload),
      })
      return response.server
    },
    loadServers,
    (message) => {
      error.value = message
    },
  )

  const panelReleaseVersion = computed(() => {
    const value = health.value?.version ?? ''
    return /^v\d+\.\d+\.\d+$/.test(value) ? value : ''
  })

  const bootstrapUpgradeCommand = computed(() =>
    panelReleaseVersion.value
      ? `curl -fsSL ${window.location.origin}/upgrade-agent.sh | sh`
      : '',
  )

  const bulkUpgradeCandidates = computed(() => servers.value.filter(canBulkUpgradeAgent))
  const bulkUpgradeSkippedSummary = computed(() => {
    const counts = new Map<string, number>()
    for (const server of servers.value) {
      if (canBulkUpgradeAgent(server)) continue
      let label = '其他不可升级'
      if (server.agent_upgrade_status === 'upgrading') label = '正在升级'
      else if (server.agent_version_status === 'up_to_date') label = '已是最新版'
      else if (server.agent_version_status === 'unregistered') label = '尚未注册'
      else if (server.status !== 'online') label = '离线'
      else if (!server.agent_can_self_upgrade) label = '不支持官方自动升级'
      counts.set(label, (counts.get(label) ?? 0) + 1)
    }
    return [...counts].map(([label, count]) => ({ label, count }))
  })
  const bulkUpgradeProgress = computed(() => {
    const result = {
      total: bulkUpgradeItems.value.length,
      successCount: 0,
      failedCount: 0,
      timeoutCount: 0,
      runningCount: 0,
      waitingCount: 0,
      handledCount: 0,
    }
    for (const item of bulkUpgradeItems.value) {
      if (item.status === 'success') result.successCount++
      else if (item.status === 'failed') result.failedCount++
      else if (item.status === 'timeout') result.timeoutCount++
      else if (item.status === 'waiting') result.waitingCount++
      else result.runningCount++
    }
    result.handledCount = result.successCount + result.failedCount + result.timeoutCount
    return result
  })
  const bulkUpgradeRunning = computed(() => bulkUpgradePhase.value === 'running')
  const bulkUpgradeHasBatch = computed(() => bulkUpgradeItems.value.length > 0)

  async function loadServers() {
    if (serverLoadPromise) return serverLoadPromise
    serverLoadPromise = (async () => {
      const [activeResponse, archivedResponse] = await Promise.all([
        api<{ servers: ServerRecord[] }>('/api/servers'),
        api<{ servers: ServerRecord[] }>('/api/servers?archived=true'),
      ])
      if (!state.value?.authenticated) return
      servers.value = activeResponse.servers
      archivedServers.value = archivedResponse.servers
      if (selectedServer.value) {
        const selected = [...servers.value, ...archivedServers.value].find(
          (value) => value.id === selectedServer.value?.id,
        )
        if (selected) {
          selectedServer.value = selected
        } else {
          selectedServer.value = null
          stopChinaInboundConfigPolling()
          createdServer.value = null
          serverModalOpen.value = false
          basicInfoModalOpen.value = false
          basicInfoFormError.value = ''
          ownerUserID.value = 0
          trafficModalOpen.value = false
          trafficAdjustmentModalOpen.value = false
          error.value = '服务器不存在或当前账号无权访问'
        }
      }
    })()
    try {
      await serverLoadPromise
    } finally {
      serverLoadPromise = null
    }
  }

  function setServerNamingTemplate(template: string) {
    serverNamingTemplate.value = saveServerNamingTemplate(template)
  }

  function applyGeneratedServerName() {
    const generated = formatServerName(serverNamingTemplate.value, createServerCountryCode.value, createServerVendor.value)
    if (generated) createServerName.value = generated
  }

  async function createServerRecord() {
    if (submitting.value) return
    const name = createServerName.value.trim()
      || formatServerName(serverNamingTemplate.value, createServerCountryCode.value, createServerVendor.value)
    if (!name || [...name].length > 100) {
      createServerFormError.value = '服务器名称不能为空且不能超过 100 个字符'
      return
    }
    const expiration = createServerExpiration.value.trim()
    if (expiration && !validDateInput(expiration)) {
      createServerFormError.value = '请选择有效的到期日期'
      return
    }
    const monthlyLimit = parseTrafficLimit(createServerTrafficLimit.value, createServerTrafficUnit.value)
    if (monthlyLimit === undefined) {
      createServerFormError.value = '月流量额度格式无效，请输入大于 0 的数值，或留空表示不限'
      return
    }
    if (!Number.isInteger(createServerTrafficResetDay.value) || createServerTrafficResetDay.value < 1 || createServerTrafficResetDay.value > 31) {
      createServerFormError.value = '流量重置日期必须在 1–31 之间'
      return
    }
    if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(createServerTrafficResetTime.value)) {
      createServerFormError.value = '流量重置时间格式无效'
      return
    }
    const renewalPeriod = expiration ? (createServerRenewalPeriod.value || null) : null
    const vendor = createServerVendor.value.trim()
    if ([...vendor].length > 60) {
      createServerFormError.value = '商家名称不能超过 60 个字符'
      return
    }
    const payload: CreateServerPayload = {
      name,
      category_ids: createServerCategoryIDs.value,
      ...(vendor ? { vendor } : {}),
      bound_domain_ipv4: createServerBoundDomainIPv4.value,
      bound_domain_ipv6: createServerBoundDomainIPv6.value,
      visibility: createServerVisibility.value,
      user_ids: createServerVisibility.value === 'private' ? withCurrentUser(createServerAccessUserIDs.value) : [],
      expires_at: expiration || null,
      renewal_period_months: renewalPeriod,
      auto_renew: expiration !== '' && renewalPeriod !== null && createServerAutoRenew.value,
      monthly_traffic_limit_bytes: monthlyLimit,
      traffic_count_mode: createServerTrafficCountMode.value,
      traffic_reset_day: createServerTrafficResetDay.value,
      traffic_reset_time: createServerTrafficResetTime.value,
    }
    createServerFormError.value = ''
    submitting.value = true
    try {
      const selectedCountry = createServerCountryCode.value
      createdServer.value = await api<CreatedServer>('/api/servers', {
        method: 'POST',
        body: JSON.stringify(payload),
      })
      if (selectedCountry) {
        try {
          const updated = await api<{ server: ServerRecord }>(`/api/servers/${createdServer.value.server.id}`, {
            method: 'PATCH',
            body: JSON.stringify({ country_override_code: selectedCountry }),
          })
          createdServer.value = { ...createdServer.value, server: updated.server }
        } catch {
          // Server is already created; keep going and let user adjust region in detail if needed.
        }
      }
      selectedServer.value = createdServer.value.server
      createServerModalOpen.value = false
      resetCreateServerForm()
      serverModalOpen.value = true
      copiedCommand.value = false
      basicInfoModalOpen.value = false
      basicInfoFormError.value = ''
      ownerUserID.value = 0
      trafficModalOpen.value = false
      trafficAdjustmentModalOpen.value = false
      await loadServers().catch((reason) => {
        error.value = reason instanceof Error ? reason.message : '服务器列表刷新失败'
      })
    } catch (reason) {
      createServerFormError.value = reason instanceof Error ? reason.message : '新增服务器失败'
    } finally {
      submitting.value = false
    }
  }

  function resetCreateServerForm() {
    createServerFormError.value = ''
    createServerName.value = ''
    createServerCategoryIDs.value = []
    createServerVendor.value = ''
    createServerCountryCode.value = null
    createServerBoundDomainIPv4.value = ''
    createServerBoundDomainIPv6.value = ''
    createServerVisibility.value = 'public'
    createServerAccessUserIDs.value = []
    createServerExpiration.value = ''
    createServerRenewalPeriod.value = 0
    createServerAutoRenew.value = false
    createServerTrafficLimit.value = ''
    createServerTrafficUnit.value = 'G'
    createServerTrafficCountMode.value = 'single'
    createServerTrafficResetDay.value = 1
    createServerTrafficResetTime.value = '00:00'
  }

  function openCreateServerModal() {
    if (serverListMode.value !== 'active' || submitting.value) return
    resetCreateServerForm()
    createServerModalOpen.value = true
  }

  function closeCreateServerModal() {
    if (submitting.value) return
    createServerModalOpen.value = false
    resetCreateServerForm()
  }

  function viewServer(value: ServerRecord) {
    diagnosticRequest++
    stopChinaInboundConfigPolling()
    selectedServer.value = value
    createdServer.value = null
    copiedCommand.value = false
    copiedUpgradeCommand.value = false
    basicInfoModalOpen.value = false
    basicInfoFormError.value = ''
    ownerUserID.value = 0
    trafficModalOpen.value = false
    trafficAdjustmentModalOpen.value = false
    diagnosticOpen.value = false
    diagnosticLoading.value = false
    diagnosticReport.value = null
    diagnosticError.value = ''
    expirationInput.value = ''
    renewalPeriodInput.value = 0
    autoRenewInput.value = false
    serverModalOpen.value = true
  }

  function withCurrentUser(userIDs: number[]): number[] {
    const result = new Set(userIDs)
    if (state.value?.user?.id) result.add(state.value.user.id)
    return [...result]
  }

  function ensureCreateCurrentUser() {
    if (createServerVisibility.value === 'private') {
      createServerAccessUserIDs.value = withCurrentUser(createServerAccessUserIDs.value)
    }
  }

  function accessUserNames(userIDs: number[]): string {
    const names = users.value.filter((user) => userIDs.includes(user.id)).map((user) => user.username)
    return names.length > 0 ? names.join('、') : '—'
  }

  function ensureAccessCurrentUser() {
    if (accessVisibility.value === 'private') {
      accessUserIDs.value = withCurrentUser(accessUserIDs.value)
    }
  }

  async function upgradeAgent(value: ServerRecord) {
    if (!value.agent_can_self_upgrade || !panelReleaseVersion.value || value.status !== 'online' || value.agent_version_status !== 'upgrade_available') return
    if (!window.confirm(`确定将 Agent 升级到 ${panelReleaseVersion.value} 吗？升级会短暂断开连接，但不会重新注册。`)) return
    await submit(async () => {
      await api(`/api/servers/${value.id}/agent-upgrade`, { method: 'POST' })
      await loadServers()
    })
  }

  function openBulkAgentUpgrade() {
    if (state.value?.user?.role !== 'admin') return
    if (!bulkUpgradeHasBatch.value) {
      bulkUpgradePhase.value = 'confirm'
      bulkUpgradeTargetVersion.value = panelReleaseVersion.value
      bulkUpgradeError.value = ''
    }
    bulkUpgradeModalOpen.value = true
  }

  async function startBulkAgentUpgrade() {
    if (
      state.value?.user?.role !== 'admin'
      || bulkUpgradeStarting.value
      || bulkUpgradeRunning.value
      || !panelReleaseVersion.value
    ) return
    bulkUpgradeStarting.value = true
    bulkUpgradeError.value = ''
    try {
      await loadServers()
      const candidates = servers.value.filter(canBulkUpgradeAgent)
      if (candidates.length === 0) {
        bulkUpgradeError.value = '当前没有可升级 Agent'
        return
      }
      const targetVersion = panelReleaseVersion.value
      if (!targetVersion) {
        bulkUpgradeError.value = '开发版本不可批量升级'
        return
      }
      bulkUpgradeRunID++
      const runID = bulkUpgradeRunID
      bulkUpgradeTargetVersion.value = targetVersion
      bulkUpgradeItems.value = candidates.map((server) => ({
        serverId: server.id,
        serverName: server.name,
        fromVersion: server.agent_version,
        targetVersion,
        status: 'waiting',
        error: '',
      }))
      bulkUpgradePhase.value = 'running'
      fillBulkUpgradeSlots(runID)
      scheduleBulkUpgradePoll(runID)
    } catch (reason) {
      bulkUpgradeError.value = reason instanceof Error ? reason.message : '无法刷新服务器状态'
    } finally {
      bulkUpgradeStarting.value = false
    }
  }

  function fillBulkUpgradeSlots(runID: number) {
    if (runID !== bulkUpgradeRunID || !bulkUpgradeRunning.value) return
    const active = bulkUpgradeItems.value.filter(isBulkAgentUpgradeActive).length
    const available = bulkAgentUpgradeConcurrency - active
    if (available <= 0) return
    for (const item of bulkUpgradeItems.value.filter((value) => value.status === 'waiting').slice(0, available)) {
      void startBulkUpgradeItem(item, runID)
    }
  }

  async function startBulkUpgradeItem(item: BulkAgentUpgradeItem, runID: number) {
    item.status = 'starting'
    item.startedAt = Date.now()
    try {
      const response = await api<AgentUpgradeResponse>(`/api/servers/${item.serverId}/agent-upgrade`, {
        method: 'POST',
      })
      if (runID !== bulkUpgradeRunID || !bulkUpgradeRunning.value || !isBulkAgentUpgradeActive(item)) return
      if (response.status === 'already_current') {
        item.status = 'success'
        item.error = ''
      } else if (response.status === 'upgrading') {
        item.status = 'upgrading'
      } else {
        item.status = 'failed'
        item.error = 'Agent 升级响应无效'
      }
    } catch (reason) {
      if (runID !== bulkUpgradeRunID || !bulkUpgradeRunning.value || !isBulkAgentUpgradeActive(item)) return
      item.status = 'failed'
      item.error = reason instanceof Error ? reason.message : '无法启动 Agent 升级'
    }
    advanceBulkAgentUpgrade(runID)
  }

  function reconcileBulkAgentUpgrade(now = Date.now()) {
    if (!bulkUpgradeRunning.value) return
    for (const item of bulkUpgradeItems.value) {
      if (item.status !== 'starting' && item.status !== 'upgrading') continue
      const server = servers.value.find((value) => value.id === item.serverId)
      if (!server) {
        item.status = 'failed'
        item.error = '服务器已不存在或当前账号无权访问'
        continue
      }
      if (item.status === 'upgrading' && server.agent_upgrade_status === 'failed') {
        item.status = 'failed'
        item.error = server.agent_upgrade_error || 'Agent 升级失败'
        continue
      }
      if (
        server.agent_version === item.targetVersion
        && server.agent_upgrade_status !== 'upgrading'
      ) {
        item.status = 'success'
        item.error = ''
        continue
      }
      if (item.status === 'starting' && server.agent_upgrade_status === 'upgrading') {
        item.status = 'upgrading'
      }
      if (item.startedAt !== undefined && now - item.startedAt >= bulkAgentUpgradeTimeoutMs) {
        item.status = 'timeout'
        item.error = '等待 Agent 升级完成超时'
      }
    }
    advanceBulkAgentUpgrade(bulkUpgradeRunID)
  }

  function advanceBulkAgentUpgrade(runID: number) {
    if (runID !== bulkUpgradeRunID || !bulkUpgradeRunning.value) return
    if (bulkUpgradeProgress.value.handledCount === bulkUpgradeProgress.value.total) {
      bulkUpgradePhase.value = 'done'
      stopBulkUpgradePolling()
      return
    }
    fillBulkUpgradeSlots(runID)
  }

  function scheduleBulkUpgradePoll(runID: number) {
    if (bulkUpgradeTimer !== undefined || runID !== bulkUpgradeRunID || !bulkUpgradeRunning.value) return
    bulkUpgradeTimer = setTimeout(async () => {
      bulkUpgradeTimer = undefined
      if (runID !== bulkUpgradeRunID || !bulkUpgradeRunning.value) return
      try {
        await loadServers()
      } catch {
        // A temporary refresh failure is not an Agent upgrade failure.
      }
      if (runID !== bulkUpgradeRunID || !bulkUpgradeRunning.value) return
      reconcileBulkAgentUpgrade()
      scheduleBulkUpgradePoll(runID)
    }, bulkAgentUpgradePollMs)
  }

  function stopBulkUpgradePolling() {
    if (bulkUpgradeTimer !== undefined) {
      clearTimeout(bulkUpgradeTimer)
      bulkUpgradeTimer = undefined
    }
  }

  function closeBulkAgentUpgrade() {
    bulkUpgradeModalOpen.value = false
    if (!bulkUpgradeRunning.value) resetBulkAgentUpgrade()
  }

  function resetBulkAgentUpgrade() {
    bulkUpgradeRunID++
    stopBulkUpgradePolling()
    bulkUpgradeModalOpen.value = false
    bulkUpgradeItems.value = []
    bulkUpgradePhase.value = 'confirm'
    bulkUpgradeTargetVersion.value = ''
    bulkUpgradeStarting.value = false
    bulkUpgradeError.value = ''
  }

  async function copyUpgradeCommand() {
    try {
      await navigator.clipboard.writeText(bootstrapUpgradeCommand.value)
      copiedUpgradeCommand.value = true
    } catch {
      error.value = '无法自动复制，请手动复制升级命令'
    }
  }

  async function archiveServer(value: ServerRecord) {
    if (value.decommission_status || value.archived_at) return
    const summary = await loadServerDependencySummary(value)
    if (!summary) return
    if (
      !window.confirm(
        serverDeletionMessage(value, summary, false),
      )
    )
      return
    await submit(async () => {
      await api(`/api/servers/${value.id}`, { method: 'DELETE' })
      if (createdServer.value?.server.id === value.id) createdServer.value = null
      await loadServers()
    })
  }

  async function forceRemoveServer(value: ServerRecord) {
    if (state.value?.user?.role !== 'admin' || value.archived_at) return
    const summary = await loadServerDependencySummary(value)
    if (!summary) return
    if (!window.confirm(serverDeletionMessage(value, summary, true))) return
    await submit(async () => {
      await api(`/api/servers/${value.id}/force`, { method: 'DELETE' })
      if (selectedServer.value?.id === value.id) selectedServer.value = null
      if (createdServer.value?.server.id === value.id) createdServer.value = null
      await loadServers()
    })
  }

  async function loadServerDependencySummary(value: ServerRecord): Promise<ServerDependencySummary | null> {
    try {
      return await api<ServerDependencySummary>(`/api/servers/${value.id}/dependencies`)
    } catch (reason) {
      error.value = reason instanceof Error ? reason.message : '无法读取服务器依赖关系'
      return null
    }
  }

  function serverDeletionMessage(value: ServerRecord, summary: ServerDependencySummary, force: boolean): string {
    const lines = [
      `${force ? '强制从 Panel 移除' : '删除'}服务器“${value.name}”`,
      '',
      `该服务器包含：${summary.proxy_count} 个 Proxy、${summary.client_count} 个 Client、${summary.owned_relay_count} 个 Relay。`,
    ]
    if (summary.referencing_relays.length > 0) {
      lines.push('', `有 ${summary.referencing_relays.length} 个其他服务器 Relay 引用这里的 Proxy：`)
      for (const relay of summary.referencing_relays) lines.push(`• ${relay.name}（来源：${relay.source_server_name}）`)
    }
    if (summary.published_node_count > 0 || summary.personal_node_count > 0 || summary.subscriber_client_count > 0) {
      lines.push('', `相关订阅：${summary.published_node_count} 个发布节点、${summary.personal_node_count} 个个人订阅节点、${summary.subscriber_client_count} 个订阅客户端。`)
    }
    lines.push('', '删除后：', '• 本服务器的 Proxy 与 Relay 将停用。', '• 依赖此服务器的 Relay 和订阅节点将自动停用。', '• 其他服务器上的 Proxy 与外部节点不受影响。')
    if (force) {
      lines.push('', '无法确认该服务器上的实际 Xray / Realm runtime 已清理；此操作仅从 Panel 侧归档服务器并清理依赖关系。')
    } else {
      lines.push('', 'Panel 会先让 Agent 清理本机 Xray、Realm、防火墙和证书状态；清理成功后才会归档。')
    }
    return lines.join('\n')
  }

  async function regenerateEnrollment(value: ServerRecord) {
    if (
      !window.confirm(
        '重新生成后，当前 Agent 凭据将立即失效；如果服务器在线，现有 Agent 连接也会断开。服务器资料和历史数据不会删除。是否继续？',
      )
    )
      return
    await submit(async () => {
      createdServer.value = await api<CreatedServer>(`/api/servers/${value.id}/enrollment`, {
        method: 'POST',
      })
      selectedServer.value = createdServer.value.server
      copiedCommand.value = false
      basicInfoModalOpen.value = false
      basicInfoFormError.value = ''
      trafficModalOpen.value = false
      trafficAdjustmentModalOpen.value = false
      await loadServers()
    })
  }

  function closeServerDetails() {
    diagnosticRequest++
    stopChinaInboundConfigPolling()
    selectedServer.value = null
    createdServer.value = null
    copiedCommand.value = false
    basicInfoModalOpen.value = false
    basicInfoFormError.value = ''
    expirationInput.value = ''
    renewalPeriodInput.value = 0
    autoRenewInput.value = false
    trafficModalOpen.value = false
    resetTrafficForm()
    trafficAdjustmentModalOpen.value = false
    diagnosticOpen.value = false
    diagnosticLoading.value = false
    diagnosticReport.value = null
    diagnosticError.value = ''
    nameInput.value = ''
    countryOverrideCodeInput.value = null
    bandwidthMbpsInput.value = null
    networkStackInput.value = null
    boundDomainIPv4Input.value = ''
    boundDomainIPv6Input.value = ''
    ownerUserID.value = 0
    accessVisibility.value = 'public'
    accessUserIDs.value = []
    resetTrafficAdjustmentForm()
  }

  function openBasicInfoModal() {
    if (!selectedServer.value || selectedServer.value.archived_at) return
    nameInput.value = selectedServer.value.name
    categoryIDsInput.value = [...(selectedServer.value.category_ids ?? [])]
    vendorInput.value = selectedServer.value.vendor ?? ''
    countryOverrideCodeInput.value = selectedServer.value.country_override_code ?? null
    bandwidthMbpsInput.value = selectedServer.value.bandwidth_mbps ?? null
    networkStackInput.value = selectedServer.value.network_stack ?? null
    boundDomainIPv4Input.value = selectedServer.value.bound_domain_ipv4 ?? ''
    boundDomainIPv6Input.value = selectedServer.value.bound_domain_ipv6 ?? ''
    ownerUserID.value = selectedServer.value.owner_user_id ?? 0
    accessVisibility.value = selectedServer.value.visibility
    accessUserIDs.value = selectedServer.value.visibility === 'private'
      ? withCurrentUser(selectedServer.value.access_user_ids)
      : []
    expirationInput.value = selectedServer.value.expires_at
      ? formatExpirationDate(selectedServer.value.expires_at)
      : ''
    renewalPeriodInput.value = selectedServer.value.renewal_period_months ?? 0
    autoRenewInput.value = selectedServer.value.auto_renew
    basicInfoFormError.value = ''
    basicInfoModalOpen.value = true
  }

  function closeBasicInfoModal() {
    basicInfoModalOpen.value = false
    basicInfoFormError.value = ''
    nameInput.value = ''
    vendorInput.value = ''
    countryOverrideCodeInput.value = null
    bandwidthMbpsInput.value = null
    networkStackInput.value = null
    boundDomainIPv4Input.value = ''
    boundDomainIPv6Input.value = ''
    ownerUserID.value = 0
    accessVisibility.value = 'public'
    accessUserIDs.value = []
    expirationInput.value = ''
    renewalPeriodInput.value = 0
    autoRenewInput.value = false
  }

  function sameUserIDs(left: number[], right: number[]): boolean {
    const leftSorted = [...left].sort((a, b) => a - b)
    const rightSorted = [...right].sort((a, b) => a - b)
    return leftSorted.length === rightSorted.length && leftSorted.every((value, index) => value === rightSorted[index])
  }

  function applyBasicInfoGeneratedName() {
    const code = countryOverrideCodeInput.value || selectedServer.value?.system_info?.country_code || null
    const generated = formatServerName(serverNamingTemplate.value, code, vendorInput.value)
    if (generated) nameInput.value = generated
  }

  async function saveBasicInfo() {
    if (!selectedServer.value || submitting.value) return
    const name = nameInput.value.trim()
    const vendor = vendorInput.value.trim()
    const boundDomainIPv4 = boundDomainIPv4Input.value.trim()
    const boundDomainIPv6 = boundDomainIPv6Input.value.trim()
    const bandwidthMbps = bandwidthMbpsInput.value
    const networkStack = networkStackInput.value
    if (bandwidthMbps !== null && (!Number.isInteger(bandwidthMbps) || bandwidthMbps < 1 || bandwidthMbps > 10_000_000)) {
      basicInfoFormError.value = '带宽必须为 1–10000000 Mbps 的整数或留空'
      return
    }
    if (!name || [...name].length > 100) {
      basicInfoFormError.value = '服务器名称不能为空且不能超过 100 个字符'
      return
    }
    if ([...vendor].length > 60) {
      basicInfoFormError.value = '商家名称不能超过 60 个字符'
      return
    }
    if (boundDomainIPv6 && boundDomainIPv6 !== (selectedServer.value.bound_domain_ipv6 ?? '') &&
      selectedServer.value.system_info !== null && !serverHasIPv6Stack(selectedServer.value)) {
	  basicInfoFormError.value = '当前服务器未检测到 IPv6 地址'
      return
    }
    const expiration = expirationInput.value.trim()
    if (expiration && !/^\d{4}-\d{2}-\d{2}$/.test(expiration)) {
      basicInfoFormError.value = '请选择有效的到期日期'
      return
    }

    const id = selectedServer.value.id
    const ownerID = ownerUserID.value > 0 ? ownerUserID.value : null
    const expiresAt = expiration || null
    const renewalPeriod = expiresAt ? (renewalPeriodInput.value || null) : null
    const autoRenew = expiresAt !== null && renewalPeriod !== null && autoRenewInput.value
    const accessIDs = accessVisibility.value === 'private' ? withCurrentUser(accessUserIDs.value) : []
    let current = selectedServer.value

    basicInfoFormError.value = ''
    submitting.value = true
    try {
      if (!sameUserIDs(categoryIDsInput.value, current.category_ids ?? [])) {
        const response = await api<{ server: ServerRecord }>(`/api/servers/${id}`, {
          method: 'PATCH', body: JSON.stringify({ category_ids: categoryIDsInput.value }),
        })
        current = response.server
      }
      if (bandwidthMbps !== (current.bandwidth_mbps ?? null) || networkStack !== (current.network_stack ?? null)) {
        const response = await api<{ server: ServerRecord }>(`/api/servers/${id}`, {
          method: 'PATCH',
          body: JSON.stringify({ bandwidth_mbps: bandwidthMbps, network_stack: networkStack }),
        })
        current = response.server
      }
      if (countryOverrideCodeInput.value !== (current.country_override_code ?? null)) {
        const response = await api<{ server: ServerRecord }>(`/api/servers/${id}`, {
          method: 'PATCH',
          body: JSON.stringify({ country_override_code: countryOverrideCodeInput.value }),
        })
        current = response.server
      }
      if (name !== current.name) {
        const response = await api<{ server: ServerRecord }>(`/api/servers/${id}`, {
          method: 'PATCH',
          body: JSON.stringify({ name }),
        })
        current = response.server
      }
      if (vendor !== (current.vendor ?? '')) {
        const response = await api<{ server: ServerRecord }>(`/api/servers/${id}`, {
          method: 'PATCH',
          body: JSON.stringify({ vendor }),
        })
        current = response.server
      }
      if (boundDomainIPv4 !== (current.bound_domain_ipv4 ?? '') || boundDomainIPv6 !== (current.bound_domain_ipv6 ?? '')) {
        const response = await api<{ server: ServerRecord }>(`/api/servers/${id}`, {
          method: 'PATCH',
          body: JSON.stringify({ bound_domain_ipv4: boundDomainIPv4, bound_domain_ipv6: boundDomainIPv6 }),
        })
        current = response.server
      }
      if (ownerID !== (current.owner_user_id ?? null)) {
        const response = await api<{ server: ServerRecord }>(`/api/servers/${id}`, {
          method: 'PATCH',
          body: JSON.stringify({ owner_user_id: ownerID }),
        })
        current = response.server
      }
      const currentExpiration = current.expires_at ? formatExpirationDate(current.expires_at) : null
      if (expiresAt !== currentExpiration || renewalPeriod !== current.renewal_period_months || autoRenew !== current.auto_renew) {
        const response = await api<{ server: ServerRecord }>(`/api/servers/${id}`, {
          method: 'PATCH',
          body: JSON.stringify({
            expires_at: expiresAt,
            renewal_period_months: renewalPeriod,
            auto_renew: autoRenew,
          }),
        })
        current = response.server
      }
      if (accessVisibility.value !== current.visibility || !sameUserIDs(accessIDs, current.access_user_ids)) {
        const response = await api<{ access: { visibility: ServerRecord['visibility']; user_ids: number[] } }>(
          `/api/servers/${id}/access`,
          {
            method: 'PATCH',
            body: JSON.stringify({ visibility: accessVisibility.value, user_ids: accessIDs }),
          },
        )
        current = {
          ...current,
          visibility: response.access.visibility,
          access_user_ids: response.access.user_ids,
        }
      }
      selectedServer.value = current
      closeBasicInfoModal()
      await loadServers()
    } catch (reason) {
      selectedServer.value = current
      basicInfoFormError.value = reason instanceof Error ? reason.message : '基本信息保存失败'
      if (reason instanceof APIError && reason.status === 404) {
        basicInfoModalOpen.value = false
        await handleMissingServer()
      } else {
        await loadServers().catch(() => undefined)
      }
    } finally {
      submitting.value = false
    }
  }

  async function setOutboundPreference(server: ServerRecord, preference: ServerRecord['outbound_preference']) {
    if (submitting.value || server.archived_at || server.outbound_preference === preference) return
    if (!window.confirm('切换出站 IP 优先级会重新应用 Xray 配置，现有代理连接可能短暂中断。是否继续？')) return
    await submit(async () => {
      const response = await api<{ server: ServerRecord }>(`/api/servers/${server.id}`, {
        method: 'PATCH',
        body: JSON.stringify({ outbound_preference: preference }),
      })
      selectedServer.value = response.server
      await loadServers()
    })
  }

  async function setBlockChinaInbound(server: ServerRecord, enabled: boolean) {
    if (submitting.value || server.archived_at || server.block_china_inbound === enabled) return
    await submit(async () => {
      const response = await api<{ server: ServerRecord }>(`/api/servers/${server.id}`, {
        method: 'PATCH',
        body: JSON.stringify({ block_china_inbound: enabled }),
      })
      servers.value = servers.value.map((value) => value.id === server.id ? response.server : value)
      if (selectedServer.value?.id === server.id) {
        selectedServer.value = response.server
        startChinaInboundConfigPolling(response.server)
      }
    })
  }

  function chinaWhitelistSaved(server: ServerRecord) {
    servers.value = servers.value.map(value => value.id === server.id ? server : value)
    if (selectedServer.value?.id === server.id) {
      selectedServer.value = server
      startChinaInboundConfigPolling(server)
    }
  }

  function stopChinaInboundConfigPolling() {
    if (chinaInboundConfigPollTimer !== undefined) clearTimeout(chinaInboundConfigPollTimer)
    chinaInboundConfigPollTimer = undefined
    chinaInboundConfigPollServerID = null
    chinaInboundConfigPollDeadline = 0
  }

  function startChinaInboundConfigPolling(server: ServerRecord) {
    stopChinaInboundConfigPolling()
    if (!serverModalOpen.value || selectedServer.value?.id !== server.id || !chinaInboundConfigNeedsPolling(server)) return
    chinaInboundConfigPollServerID = server.id
    chinaInboundConfigPollDeadline = Date.now() + chinaInboundConfigPollTimeoutMs
    chinaInboundConfigPollTimer = setTimeout(pollChinaInboundConfig, chinaInboundConfigPollMs)
  }

  async function pollChinaInboundConfig() {
    chinaInboundConfigPollTimer = undefined
    const serverID = chinaInboundConfigPollServerID
    const current = selectedServer.value
    if (serverID === null || !serverModalOpen.value || current?.id !== serverID ||
      Date.now() >= chinaInboundConfigPollDeadline || !chinaInboundConfigNeedsPolling(current)) {
      stopChinaInboundConfigPolling()
      return
    }
    try {
      const response = await api<{ server: ServerRecord }>(`/api/servers/${serverID}`)
      if (chinaInboundConfigPollServerID !== serverID || !serverModalOpen.value || selectedServer.value?.id !== serverID) {
        stopChinaInboundConfigPolling()
        return
      }
      selectedServer.value = response.server
      servers.value = servers.value.map((value) => value.id === serverID ? response.server : value)
      if (Date.now() >= chinaInboundConfigPollDeadline || !chinaInboundConfigNeedsPolling(response.server)) {
        stopChinaInboundConfigPolling()
        return
      }
      chinaInboundConfigPollTimer = setTimeout(pollChinaInboundConfig, chinaInboundConfigPollMs)
    } catch (reason) {
      stopChinaInboundConfigPolling()
      if (reason instanceof APIError && reason.status === 404) await handleMissingServer()
    }
  }

  function openTrafficAdjustmentModal() {
    if (!selectedServer.value || selectedServer.value.archived_at) return
    const target = formatTrafficLimitInput(selectedServer.value.traffic_used_bytes)
    trafficAdjustmentInput.value = target.value || '0'
    trafficAdjustmentUnit.value = target.unit
    trafficAdjustmentModalOpen.value = true
  }

  function closeTrafficAdjustmentModal() {
    trafficAdjustmentModalOpen.value = false
    resetTrafficAdjustmentForm()
  }

  function resetTrafficAdjustmentForm() {
    trafficAdjustmentInput.value = ''
    trafficAdjustmentUnit.value = 'G'
  }

  async function saveTrafficAdjustment() {
    if (!selectedServer.value) return
    if (String(trafficAdjustmentInput.value).trim() === '') {
      error.value = '请输入目标已用流量'
      return
    }
    const parsed = parseTrafficLimit(trafficAdjustmentInput.value, trafficAdjustmentUnit.value)
    if (parsed === undefined) {
      error.value = '目标已用流量格式无效，请输入不小于 0 的数值'
      return
    }
    const serverID = selectedServer.value.id
    await submit(async () => {
      const response = await api<{ server: ServerRecord }>(
        `/api/servers/${serverID}/traffic-adjustment`,
        {
          method: 'PATCH',
          body: JSON.stringify({ target_used_bytes: parsed ?? 0 }),
        },
      )
      selectedServer.value = response.server
      closeTrafficAdjustmentModal()
      await loadServers()
    })
  }

  async function clearTrafficAdjustment() {
    if (!selectedServer.value) return
    const serverID = selectedServer.value.id
    await submit(async () => {
      const response = await api<{ server: ServerRecord }>(
        `/api/servers/${serverID}/traffic-adjustment`,
        { method: 'DELETE' },
      )
      selectedServer.value = response.server
      closeTrafficAdjustmentModal()
      await loadServers()
    })
  }

  async function permanentlyDeleteServer(value: ServerRecord) {
    if (
      !window.confirm(
        `确定彻底删除服务器“${value.name}”吗？\n\n这将永久删除该服务器及全部历史数据，无法通过重新安装 Agent 恢复。`,
      )
    )
      return
    await submit(async () => {
      await api(`/api/servers/${value.id}/permanent`, { method: 'DELETE' })
      serverModalOpen.value = false
      await loadServers()
    })
  }

  async function openDiagnostics(value: ServerRecord) {
    diagnosticOpen.value = true
    diagnosticReport.value = null
    diagnosticError.value = ''
    await runDiagnostics(value)
  }

  async function runDiagnostics(value?: ServerRecord) {
    const server = value ?? selectedServer.value
    if (!server || diagnosticLoading.value) return
    diagnosticLoading.value = true
    diagnosticError.value = ''
    const request = ++diagnosticRequest
    try {
      const report = await api<DiagnosticReport>(`/api/servers/${server.id}/diagnostics`, {
        method: 'POST',
      })
      if (request === diagnosticRequest && serverModalOpen.value && selectedServer.value?.id === server.id)
        diagnosticReport.value = report
    } catch (reason) {
      if (request !== diagnosticRequest || !serverModalOpen.value || selectedServer.value?.id !== server.id) return
      diagnosticError.value = reason instanceof Error ? reason.message : '服务器诊断失败'
      if (reason instanceof APIError && reason.status === 404) {
        diagnosticOpen.value = false
        await handleMissingServer()
      }
    } finally {
      if (request === diagnosticRequest) diagnosticLoading.value = false
    }
  }

  async function copyAgentCommand(value: string) {
    try {
      await navigator.clipboard.writeText(value)
      copiedCommand.value = true
    } catch {
      error.value = '无法自动复制，请手动复制内容'
    }
  }

  async function reorderServer(value: ServerRecord, targetID: number) {
    if (serverReorderingID.value !== null) return
    const rows = value.archived_at ? archivedServers.value : servers.value
    const move = moveRow(rows, value.id, targetID)
    if (!move) return
    serverReorderingID.value = value.id
    error.value = ''
    try {
      await persistMove(move, (direction) =>
        api(`/api/servers/${value.id}/reorder`, {
          method: 'POST',
          body: JSON.stringify({ direction }),
        }),
        loadServers,
      )
    } catch (reason) {
      error.value = reason instanceof Error ? reason.message : '调整服务器顺序失败'
    } finally {
      serverReorderingID.value = null
    }
  }

  function resetSession() {
    diagnosticRequest++
    resetBulkAgentUpgrade()
    stopChinaInboundConfigPolling()
    servers.value = []
    archivedServers.value = []
    selectedServer.value = null
    createdServer.value = null
    serverModalOpen.value = false
    basicInfoModalOpen.value = false
    basicInfoFormError.value = ''
    nameInput.value = ''
    countryOverrideCodeInput.value = null
    bandwidthMbpsInput.value = null
    networkStackInput.value = null
    boundDomainIPv4Input.value = ''
    boundDomainIPv6Input.value = ''
    ownerUserID.value = 0
    trafficAdjustmentModalOpen.value = false
    accessVisibility.value = 'public'
    accessUserIDs.value = []
    diagnosticOpen.value = false
    diagnosticLoading.value = false
    diagnosticReport.value = null
    diagnosticError.value = ''
    expirationInput.value = ''
    renewalPeriodInput.value = 0
    autoRenewInput.value = false
  }

  if (getCurrentScope()) onScopeDispose(() => {
    resetBulkAgentUpgrade()
    stopChinaInboundConfigPolling()
  })

  async function handleMissingServer() {
    if (!serverModalOpen.value) return
    stopChinaInboundConfigPolling()
    serverModalOpen.value = false
    basicInfoModalOpen.value = false
    basicInfoFormError.value = ''
    ownerUserID.value = 0
    selectedServer.value = null
    createdServer.value = null
    await loadServers().catch(() => undefined)
  }

  return {
    servers,
    archivedServers,
    selectedServer,
    createdServer,
    serverModalOpen,
    createServerModalOpen,
    createServerFormError,
    basicInfoModalOpen,
    basicInfoFormError,
    nameInput,
    vendorInput,
    applyBasicInfoGeneratedName,
    bandwidthMbpsInput,
    networkStackInput,
    countryOverrideCodeInput,
    boundDomainIPv4Input,
    boundDomainIPv6Input,
    ownerUserID,
    trafficAdjustmentModalOpen,
    diagnosticOpen,
    diagnosticLoading,
    diagnosticReport,
    diagnosticError,
    createServerName,
    createServerCategoryIDs,
    categoryIDsInput,
    createServerVendor,
    createServerCountryCode,
    serverNamingTemplate,
    setServerNamingTemplate,
    applyGeneratedServerName,
    createServerBoundDomainIPv4,
    createServerBoundDomainIPv6,
    createServerVisibility,
    createServerAccessUserIDs,
    createServerExpiration,
    createServerRenewalPeriod,
    createServerAutoRenew,
    createServerTrafficLimit,
    createServerTrafficUnit,
    createServerTrafficCountMode,
    createServerTrafficResetDay,
    createServerTrafficResetTime,
    accessVisibility,
    accessUserIDs,
    serverListMode,
    serverReorderingID,
    copiedCommand,
    copiedUpgradeCommand,
    expirationInput,
    renewalPeriodInput,
    autoRenewInput,
    trafficAdjustmentInput,
    trafficAdjustmentUnit,
    bulkUpgradeModalOpen,
    bulkUpgradePhase,
    bulkUpgradeItems,
    bulkUpgradeTargetVersion,
    bulkUpgradeStarting,
    bulkUpgradeError,
    bulkUpgradeCandidates,
    bulkUpgradeSkippedSummary,
    bulkUpgradeProgress,
    bulkUpgradeRunning,
    bulkUpgradeHasBatch,
    trafficModalOpen,
    trafficFormError,
    trafficLimitInput,
    trafficLimitUnit,
    trafficCountMode,
    trafficResetDay,
    trafficResetTime,
    openTrafficModal,
    closeTrafficModal,
    resetTrafficForm,
    saveTrafficConfig,
    panelReleaseVersion,
    bootstrapUpgradeCommand,
    loadServers,
    createServerRecord,
    openCreateServerModal,
    closeCreateServerModal,
    resetCreateServerForm,
    viewServer,
    withCurrentUser,
    ensureCreateCurrentUser,
    accessUserNames,
    ensureAccessCurrentUser,
    upgradeAgent,
    openBulkAgentUpgrade,
    startBulkAgentUpgrade,
    reconcileBulkAgentUpgrade,
    closeBulkAgentUpgrade,
    resetBulkAgentUpgrade,
    copyUpgradeCommand,
    archiveServer,
    forceRemoveServer,
    regenerateEnrollment,
    closeServerDetails,
    openBasicInfoModal,
    closeBasicInfoModal,
    saveBasicInfo,
    setOutboundPreference,
    setBlockChinaInbound,
    chinaWhitelistSaved,
    openTrafficAdjustmentModal,
    closeTrafficAdjustmentModal,
    resetTrafficAdjustmentForm,
    saveTrafficAdjustment,
    clearTrafficAdjustment,
    permanentlyDeleteServer,
    openDiagnostics,
    runDiagnostics,
    copyAgentCommand,
    reorderServer,
    state,
    users,
    orderedUsers,
    serverAccessUsers,
    health,
    submitting,
    formatTime,
    formatPercent,
    formatBytes,
    formatTrafficBytes,
    trafficUsageLabel,
    trafficCountModeLabel,
    measuredTrafficUsed,
    trafficAdjustmentLabel,
    trafficUsagePercentLabel,
    formatUptime,
    visibilityLabel,
    agentUpgradeStatus,
    statusType,
    statusLabel,
    formatExpirationDate,
    formatServerExpiration,
    renewalPeriodLabel,
    trafficWarningLevel,
    resetSession,
    handleMissingServer,
  }
}

export type ServersViewState = UnwrapNestedRefs<ReturnType<typeof useServers>>
