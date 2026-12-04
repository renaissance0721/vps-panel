<script setup lang="ts">
import ErrorDialog from '../ErrorDialog.vue'
import {
  computed,
  ref,
  toRefs,
  watch,
} from 'vue'
import {
  NModal,
  NCard,
  NButton,
  NAlert,
  NInput,
  NEmpty,
  NDrawer,
  NDrawerContent,
  NRadioGroup,
  NRadioButton,
  NSpin,
  NSwitch,
  NTag,
} from 'naive-ui'
import type {
  ServersViewState,
} from '../../composables/useServers'
import type {
  DiagnosticCheck,
  DiagnosticStatus,
} from '../../types/server'
import {
  agentAPILabel,
  agentCapabilities,
  agentInstallCommandForVariant,
  type AgentInstallVariant,
  chinaInboundApplyState,
  chinaInboundSupported,
  chinaInboundUnsupportedReason,
  agentImplementationLabel,
  agentSupportsCapability,
  networkStackLabel,
} from '../../server'
import { countryLabel } from '../../country'
import ServerTraffic from './ServerTraffic.vue'
import ChinaInboundWhitelist from './ChinaInboundWhitelist.vue'
import ServerCategoryTags from './ServerCategoryTags.vue'
import type { ServerCategory } from '../../types/server'
type TrafficModel = InstanceType<typeof ServerTraffic>['$props']['model']
const props = withDefaults(defineProps<{
  categories?: ServerCategory[]
  model: TrafficModel & Pick<ServersViewState,
    | 'selectedServer'
    | 'serverModalOpen'
    | 'closeServerDetails'
    | 'statusLabel'
    | 'visibilityLabel'
    | 'accessUserNames'
    | 'submitting'
    | 'openBasicInfoModal'
    | 'formatExpirationDate'
    | 'renewalPeriodLabel'
    | 'formatTime'
    | 'state'
    | 'panelReleaseVersion'
    | 'upgradeAgent'
    | 'health'
    | 'agentUpgradeStatus'
    | 'bootstrapUpgradeCommand'
    | 'copyUpgradeCommand'
    | 'copiedUpgradeCommand'
    | 'setOutboundPreference'
    | 'setBlockChinaInbound'
    | 'chinaWhitelistSaved'
    | 'archiveServer'
    | 'forceRemoveServer'
    | 'regenerateEnrollment'
    | 'permanentlyDeleteServer'
    | 'createdServer'
    | 'copyAgentCommand'
    | 'copiedCommand'
    | 'diagnosticOpen'
    | 'diagnosticLoading'
    | 'diagnosticReport'
    | 'diagnosticError'
    | 'openDiagnostics'
    | 'runDiagnostics'
  >
}>(), { categories: () => [] })
const serverErrorDetail = ref('')
const {
  selectedServer,
  serverModalOpen,
  closeServerDetails,
  statusLabel,
  visibilityLabel,
  accessUserNames,
  submitting,
  openBasicInfoModal,
  formatExpirationDate,
  renewalPeriodLabel,
  formatTime,
  state,
  panelReleaseVersion,
  upgradeAgent,
  health,
  agentUpgradeStatus,
  bootstrapUpgradeCommand,
  copyUpgradeCommand,
  copiedUpgradeCommand,
  setOutboundPreference,
  setBlockChinaInbound,
  chinaWhitelistSaved,
  archiveServer,
  forceRemoveServer,
  regenerateEnrollment,
  permanentlyDeleteServer,
  createdServer,
  copyAgentCommand,
  copiedCommand,
  diagnosticOpen,
  diagnosticLoading,
  diagnosticReport,
  diagnosticError,
  openDiagnostics,
  runDiagnostics,
} = toRefs(props.model)

const diagnosticsSupported = computed(() => selectedServer.value !== null && agentSupportsCapability(selectedServer.value, agentCapabilities.diagnosticsV1))
const agentInstallVariant = ref<AgentInstallVariant>('standard')
watch(createdServer, (value) => {
  const implementation = value?.server.agent_implementation
  if (implementation === 'vps-panel-agent-lite') {
    agentInstallVariant.value = 'lite'
  } else if (implementation === 'vps-panel-agent-probe') {
    agentInstallVariant.value = 'probe'
  } else {
    agentInstallVariant.value = 'standard'
  }
}, { immediate: true })
const agentInstallCommand = computed(() => (
  createdServer.value
    ? agentInstallCommandForVariant(createdServer.value.agent_installation_command, agentInstallVariant.value)
    : ''
))
const outboundPreferenceSupported = computed(() => selectedServer.value !== null && agentSupportsCapability(selectedServer.value, agentCapabilities.outboundPreference))
const serverReadOnly = computed(() => selectedServer.value === null || !!selectedServer.value.archived_at || !!selectedServer.value.decommission_status)
const chinaInboundState = computed(() => selectedServer.value ? chinaInboundApplyState(selectedServer.value) : null)
const chinaInboundSwitchDisabled = computed(() => {
  const server = selectedServer.value
  return server === null || !!server.archived_at || !!server.decommission_status || submitting.value ||
    (!server.block_china_inbound && !chinaInboundSupported(server))
})
const chinaInboundSwitchTitle = computed(() => {
  const server = selectedServer.value
  if (!server) return ''
  if (server.archived_at) return '已移除服务器不能修改设置。'
  if (server.decommission_status) return '服务器正在删除，不能继续修改配置。'
  if (!server.block_china_inbound && !chinaInboundSupported(server)) return chinaInboundUnsupportedReason(server)
  return '仅限制中国大陆 IP 访问 VPS Panel 管理的 Proxy 和 Relay 入站端口。'
})

const diagnosticGroupDefinitions = [
  { title: 'Agent', prefixes: ['agent.'] },
  { title: '配置同步', prefixes: ['config.'] },
  { title: 'Xray', prefixes: ['xray.'] },
  { title: 'Realm', prefixes: ['realm.'] },
  { title: '中转目标', prefixes: ['relay.'] },
  { title: 'TLS', prefixes: ['tls.'] },
  { title: 'Panel → 入口', prefixes: ['panel.'] },
  { title: '协议端到端', prefixes: ['protocol.'] },
  { title: '其他', prefixes: ['diagnostic.'] },
]

const diagnosticGroups = computed(() => diagnosticGroupDefinitions
  .map((group) => ({
    title: group.title,
    checks: diagnosticReport.value?.checks.filter((check) =>
      group.prefixes.some((prefix) => check.code.startsWith(prefix)),
    ) ?? [],
  }))
  .filter((group) => group.checks.length > 0))

function diagnosticStatusIcon(status: DiagnosticStatus) {
  if (status === 'pass') return '✓'
  if (status === 'warning') return '!'
  if (status === 'fail') return '✕'
  return '—'
}

function diagnosticStatusType(status: DiagnosticStatus): 'success' | 'warning' | 'error' | 'default' {
  if (status === 'pass') return 'success'
  if (status === 'warning') return 'warning'
  if (status === 'fail') return 'error'
  return 'default'
}

function diagnosticCheckTitle(check: DiagnosticCheck) {
  if (check.label) return check.label
  const labels: Record<string, string> = {
    'agent.connected': 'Agent 在线',
    'config.version': '配置版本',
    'config.sync': '最近一次配置同步',
    'config.desired_state': 'Desired State 获取',
    'xray.service': 'Xray service',
    'xray.config': 'Xray 当前配置',
    'hy2.service': 'Hysteria2 服务',
    'hy2.config': 'Hysteria2 当前配置',
    'hy2.listener': 'Hysteria2 监听',
    'realm.service': 'Realm service',
    'protocol.end_to_end': 'VLESS / Shadowsocks 协议握手',
    'diagnostic.truncated': '诊断结果限制',
  }
  return labels[check.code] ?? check.code
}

function diagnosticCheckMeta(check: DiagnosticCheck) {
  const values = []
  if (check.endpoint) values.push(check.endpoint)
  if (check.protocol) values.push(check.protocol.toUpperCase())
  if (check.latency_ms !== undefined) values.push(`${check.latency_ms} ms`)
  return values.join(' · ')
}
</script>

<template>
<ErrorDialog v-model:message="serverErrorDetail" />
<ErrorDialog v-if="serverModalOpen && diagnosticOpen" v-model:message="diagnosticError" />
<n-modal
          v-if="selectedServer"
          v-model:show="serverModalOpen"
          :mask-closable="true"
          @after-leave="closeServerDetails"
        >
          <n-card
            class="server-modal-card"
            title="服务器详情"
            :bordered="false"
            closable
            @close="serverModalOpen = false"
          >
            <n-alert v-if="selectedServer.decommission_status === 'pending'" type="warning" class="form-alert" title="正在删除">
              {{ selectedServer.status === 'offline' ? '等待 Agent 上线清理。' : 'Agent 正在清理 VPS Panel 管理的资源。' }}
            </n-alert>
            <n-alert v-else-if="selectedServer.decommission_status === 'failed'" type="warning" class="form-alert" title="删除失败">
              <n-button size="tiny" text @click="serverErrorDetail = selectedServer.decommission_error || '服务器删除清理失败'">查看报错</n-button>
              <p>Agent 将自动重试清理。</p>
            </n-alert>
            <div class="server-detail-grid">
              <section class="server-detail-section">
                <div class="section-heading server-section-header">
                  <h3 class="system-info-title">基本信息</h3>
                  <n-button
                    v-if="!selectedServer.archived_at"
                    size="small"
                    secondary
                    :disabled="submitting || !!selectedServer.decommission_status"
                    @click="openBasicInfoModal"
                  >
                    修改
                  </n-button>
                </div>
                <dl class="server-details server-details--compact">
                  <div><dt>名称</dt><dd>{{ selectedServer.name }}</dd></div>
                  <div><dt>商家</dt><dd>{{ selectedServer.vendor || '未设置' }}</dd></div>
                  <div><dt>地区</dt><dd>{{ countryLabel(selectedServer) }}</dd></div>
                  <div><dt>带宽</dt><dd>{{ selectedServer.bandwidth_mbps == null ? '未设置' : `${selectedServer.bandwidth_mbps} Mbps` }}</dd></div>
                  <div><dt>网络栈</dt><dd>{{ networkStackLabel(selectedServer.network_stack) }}</dd></div>
                  <div v-if="selectedServer.bound_domain_ipv4 && selectedServer.network_stack !== 'ipv6'"><dt>IPv4 已绑定域名</dt><dd>{{ selectedServer.bound_domain_ipv4 }}</dd></div>
                  <div v-if="selectedServer.bound_domain_ipv6 && selectedServer.network_stack !== 'ipv4'"><dt>IPv6 已绑定域名</dt><dd>{{ selectedServer.bound_domain_ipv6 }}</dd></div>
                  <div><dt>状态</dt><dd>{{ statusLabel(selectedServer.status) }}</dd></div>
                  <div><dt>分类</dt><dd><ServerCategoryTags v-if="selectedServer.category_ids?.length" :ids="selectedServer.category_ids" :categories="categories" :limit="100" /><template v-else>—</template></dd></div>
                  <div><dt>所有者</dt><dd>{{ selectedServer.owner_username || '—' }}</dd></div>
                  <div>
                    <dt>访问范围</dt>
                    <dd>
                      {{ visibilityLabel(selectedServer.visibility) }}
                      <template v-if="selectedServer.visibility === 'private'">
                        · {{ accessUserNames(selectedServer.access_user_ids) }}
                      </template>
                    </dd>
                  </div>
                  <div>
                    <dt>到期日期</dt>
                    <dd>{{ selectedServer.expires_at ? formatExpirationDate(selectedServer.expires_at) : '不限' }}</dd>
                  </div>
                  <div><dt>续费周期</dt><dd>{{ renewalPeriodLabel(selectedServer.renewal_period_months) }}</dd></div>
                  <div><dt>自动续费</dt><dd>{{ selectedServer.auto_renew ? '已开启' : '已关闭' }}</dd></div>
                  <div v-if="selectedServer.archived_at">
                    <dt>移除时间</dt><dd>{{ formatTime(selectedServer.archived_at) }}</dd>
                  </div>
                </dl>
              </section>

              <section class="server-detail-section">
                <div class="section-heading server-section-header">
                  <h3 class="system-info-title">Agent</h3>
                  <div class="section-heading-actions">
                    <n-button
                      size="small"
                      secondary
                      :loading="diagnosticLoading"
                      :disabled="!!selectedServer.archived_at || !diagnosticsSupported"
                      :title="diagnosticsSupported ? undefined : '当前 Agent 不支持一键诊断'"
                      @click="openDiagnostics(selectedServer)"
                    >
                      一键诊断
                    </n-button>
                    <n-button
                      v-if="state?.user?.role === 'admin' && selectedServer.agent_can_self_upgrade && selectedServer.agent_version_status === 'upgrade_available'"
                      size="small"
                      type="primary"
                      secondary
                      :loading="submitting || selectedServer.agent_upgrade_status === 'upgrading'"
                      :disabled="!panelReleaseVersion || selectedServer.status !== 'online' || selectedServer.agent_upgrade_status === 'upgrading' || (!!selectedServer.decommission_status && selectedServer.decommission_status !== 'failed')"
                      @click="upgradeAgent(selectedServer)"
                    >
                      {{ panelReleaseVersion ? `升级 Agent 到 ${panelReleaseVersion}` : '开发版本不可升级' }}
                    </n-button>
                  </div>
                </div>
                <dl class="server-details server-details--compact">
                  <div><dt>Agent 类型</dt><dd>{{ agentImplementationLabel(selectedServer.agent_implementation) }}</dd></div>
                  <div><dt>Agent 版本</dt><dd>{{ selectedServer.agent_version || '—' }}</dd></div>
                  <div><dt>Agent API</dt><dd>{{ agentAPILabel(selectedServer.agent_api_version) }}</dd></div>
                  <div><dt>Panel 版本</dt><dd>{{ health?.version || 'dev' }}</dd></div>
                  <div><dt>升级状态</dt><dd>{{ agentUpgradeStatus(selectedServer) }}</dd></div>
                  <div v-if="selectedServer.agent_upgrade_status === 'failed'"><dt>失败原因</dt><dd><n-button size="small" type="error" secondary @click="serverErrorDetail = selectedServer.agent_upgrade_error || '升级失败'">查看报错</n-button></dd></div>
                </dl>
                <div v-if="selectedServer.agent_config_components?.version === selectedServer.desired_state_version" class="agent-components-block">
                  <span class="agent-components-title">运行组件状态</span>
                  <div class="agent-component-pills">
                    <n-tag size="small" :type="selectedServer.agent_config_components.statuses.xray === 'success' ? 'success' : 'error'">Xray：{{ selectedServer.agent_config_components.statuses.xray === 'success' ? '已应用' : '应用失败' }}</n-tag>
                    <n-tag v-if="selectedServer.agent_config_components.statuses.singbox" size="small" :type="selectedServer.agent_config_components.statuses.singbox === 'success' ? 'success' : selectedServer.agent_config_components.statuses.singbox === 'failed' ? 'error' : 'default'">Sing-box：{{ ({ success: '已应用', failed: '应用失败', unknown: '未知' } as Record<string, string>)[selectedServer.agent_config_components.statuses.singbox] || '未知' }}</n-tag>
                    <template v-for="key in ['hy2_instances', 'hy2_port_hopping']" :key="key">
                      <n-tag v-if="selectedServer.agent_config_components.statuses[key]" size="small" :type="selectedServer.agent_config_components.statuses[key] === 'success' ? 'success' : selectedServer.agent_config_components.statuses[key] === 'failed' ? 'error' : 'default'">{{ key === 'hy2_instances' ? 'Hy2 实例' : 'Hy2 端口跳跃' }}：{{ ({ success: '已应用', failed: '应用失败', unsupported: '不支持', unknown: '未知' } as Record<string, string>)[selectedServer.agent_config_components.statuses[key] || ''] || '未知' }}</n-tag>
                    </template>
                    <n-tag size="small" :type="selectedServer.agent_config_components.statuses.realm === 'success' ? 'success' : 'error'">Realm：{{ selectedServer.agent_config_components.statuses.realm === 'success' ? '已应用' : '应用失败' }}</n-tag>
                    <n-tag v-if="selectedServer.agent_config_components.statuses.firewall_environment" size="small" :type="selectedServer.agent_config_components.statuses.firewall_environment === 'supported' ? 'success' : 'warning'">防火墙：{{ ({ supported: '支持', unsupported: '不支持', unknown: '未知', temporarily_unavailable: '暂时不可用' } as Record<string, string>)[selectedServer.agent_config_components.statuses.firewall_environment] }}</n-tag>
                  </div>
                </div>
                <small v-if="!diagnosticsSupported" class="secondary-text">当前 Agent 不支持一键诊断</small>
                <n-alert v-if="selectedServer.agent_version_status === 'agent_newer'" type="warning" class="form-alert">
                  当前 Agent {{ selectedServer.agent_version }} 高于 Panel {{ health?.version || 'dev' }}，请先升级 Panel；不支持自动降级 Agent。
                </n-alert>
                <div v-if="state?.user?.role === 'admin' && bootstrapUpgradeCommand && selectedServer.agent_can_self_upgrade && selectedServer.agent_version_status === 'upgrade_available'" class="secret-field">
                  <strong>旧版 Agent 引导升级命令（无需 Token）</strong>
                  <n-input :value="bootstrapUpgradeCommand" readonly />
                  <n-button size="small" secondary @click="copyUpgradeCommand">{{ copiedUpgradeCommand ? '已复制' : '复制命令' }}</n-button>
                </div>
              </section>
            </div>

            <section class="server-detail-section server-detail-section--wide">
              <div class="section-heading server-section-header">
                <h3 class="system-info-title">出入站管理</h3>
              </div>

              <div class="traffic-policy-row">
                <div class="traffic-policy-label">
                  <h4>出站</h4>
                  <span class="server-detail-setting-label">当前出站策略</span>
                </div>
                <div class="traffic-policy-control">
                  <span class="outbound-preference-buttons">
                    <n-button size="small" :type="selectedServer.outbound_preference === 'auto' ? 'primary' : 'default'" :secondary="selectedServer.outbound_preference === 'auto'" :quaternary="selectedServer.outbound_preference !== 'auto'" :disabled="serverReadOnly || submitting" @click="setOutboundPreference(selectedServer, 'auto')">系统默认</n-button>
                    <n-button size="small" :type="selectedServer.outbound_preference === 'prefer_ipv4' ? 'primary' : 'default'" :secondary="selectedServer.outbound_preference === 'prefer_ipv4'" :quaternary="selectedServer.outbound_preference !== 'prefer_ipv4'" :disabled="serverReadOnly || submitting || !outboundPreferenceSupported" @click="setOutboundPreference(selectedServer, 'prefer_ipv4')">优先 IPv4</n-button>
                    <n-button size="small" :type="selectedServer.outbound_preference === 'prefer_ipv6' ? 'primary' : 'default'" :secondary="selectedServer.outbound_preference === 'prefer_ipv6'" :quaternary="selectedServer.outbound_preference !== 'prefer_ipv6'" :disabled="serverReadOnly || submitting || !outboundPreferenceSupported" @click="setOutboundPreference(selectedServer, 'prefer_ipv6')">优先 IPv6</n-button>
                  </span>
                  <small v-if="!outboundPreferenceSupported" class="outbound-preference-note">当前 Agent 不支持出站 IPv4 / IPv6 偏好。</small>
                  <small v-else-if="!selectedServer.archived_at && selectedServer.status !== 'online'" class="outbound-preference-note">设置会保存，待 Agent 下次上线自动应用。</small>
                </div>
              </div>

              <div class="traffic-policy-divider"></div>

              <div class="inbound-policy-block">
                <div class="inbound-policy-header">
                  <div class="inbound-policy-title">
                    <h4>入站</h4>
                    <strong>中国 IP 入站限制</strong>
                    <n-tag :type="chinaInboundState?.type ?? 'default'" size="small">
                      {{ chinaInboundState?.label }}
                    </n-tag>
                  </div>
                  <n-switch
                    :value="selectedServer.block_china_inbound"
                    :disabled="chinaInboundSwitchDisabled"
                    :title="chinaInboundSwitchTitle"
                    @update:value="setBlockChinaInbound(selectedServer, $event)"
                  />
                </div>
                <p class="inbound-policy-hint">
                  <template v-if="chinaInboundState && chinaInboundState.key !== 'failed' && chinaInboundState.key !== 'unsupported_enabled'">{{ chinaInboundState.detail }} </template>仅限制中国大陆 IP 访问受管 Proxy / Relay 端口（APNIC，支持 IPv4 和 IPv6），SSH 和其他服务不受影响。
                </p>
                <n-alert v-if="chinaInboundState?.key === 'unsupported_enabled'" type="warning" class="form-alert">
                  {{ chinaInboundState.detail }}
                </n-alert>
                <n-alert v-else-if="chinaInboundState?.key === 'failed'" type="warning" class="form-alert">
                  <strong>配置应用失败</strong>
                  <p>{{ chinaInboundState.detail }}</p>
                  <n-button v-if="selectedServer.agent_config_sync_error" size="small" type="error" secondary @click="serverErrorDetail = selectedServer.agent_config_sync_error">查看报错</n-button>
                </n-alert>
                <ChinaInboundWhitelist v-if="state?.user?.role === 'admin'" :server="selectedServer" :readonly="serverReadOnly" @saved="chinaWhitelistSaved" />
              </div>
            </section>

            <section class="server-detail-section server-detail-section--wide"><ServerTraffic :model="model" /></section>

            <div v-if="state?.user?.role === 'admin'" class="server-modal-actions">
              <div class="server-modal-actions-group">
                <n-button
                  v-if="!selectedServer.archived_at"
                  size="small"
                  type="primary"
                  secondary
                  :loading="submitting"
                  :disabled="!!selectedServer.decommission_status"
                  @click="regenerateEnrollment(selectedServer)"
                >
                  重新生成 Agent 安装令牌
                </n-button>
              </div>
              <div class="server-modal-actions-group">
                <n-button
                  v-if="!selectedServer.archived_at"
                  size="small"
                  type="error"
                  secondary
                  :disabled="submitting || !!selectedServer.decommission_status"
                  @click="archiveServer(selectedServer)"
                >
                  {{ selectedServer.decommission_status ? '删除中' : '删除' }}
                </n-button>
                <n-button
                  v-if="!selectedServer.archived_at"
                  size="small"
                  type="error"
                  secondary
                  :disabled="submitting"
                  @click="forceRemoveServer(selectedServer)"
                >
                  强制从 Panel 移除
                </n-button>
                <n-button
                  v-if="selectedServer.archived_at"
                  size="small"
                  type="error"
                  secondary
                  :disabled="submitting"
                  @click="permanentlyDeleteServer(selectedServer)"
                >
                  彻底删除
                </n-button>
              </div>
            </div>

            <div v-if="createdServer" class="modal-enrollment">
              <n-alert
                type="warning"
                title="Agent 安装命令仅显示一次，请立即保存。"
              >
                请在目标 Debian/Ubuntu VPS 上以 root 用户执行下方安装命令。
              </n-alert>
              <dl class="server-details enrollment-summary">
                <div>
                  <dt>过期时间</dt>
                  <dd>{{ formatTime(createdServer.enrollment_token_expires_at) }}</dd>
                </div>
              </dl>
              <div class="secret-field">
                <strong>Agent 版本</strong>
                <n-radio-group v-model:value="agentInstallVariant" size="small">
                  <n-radio-button value="standard">标准版</n-radio-button>
                  <n-radio-button value="lite">Agent Lite</n-radio-button>
                  <n-radio-button value="probe">探针</n-radio-button>
                </n-radio-group>
                <strong>Agent 安装命令</strong>
                <n-input
                  :value="agentInstallCommand"
                  readonly
                />
                <n-button
                  size="small"
                  secondary
                  @click="copyAgentCommand(agentInstallCommand)"
                >
                  {{ copiedCommand ? '已复制' : '复制命令' }}
                </n-button>
              </div>
            </div>
          </n-card>
        </n-modal>

        <n-drawer v-if="selectedServer" v-model:show="diagnosticOpen" width="min(720px, 100vw)" placement="right">
          <n-drawer-content title="服务器一键诊断" closable>
            <n-alert type="info" class="diagnostic-notice">
              TCP 检查只表示指定网络位置可以建立连接，不代表 VLESS / Shadowsocks 协议端到端可用；UDP 仅检查节点本地 listener，不判断远端可达性。
            </n-alert>
            <div v-if="diagnosticLoading && !diagnosticReport" class="loading-row">
              <n-spin size="small" /><span>正在诊断...</span>
            </div>
            <n-empty
              v-if="!diagnosticLoading && !diagnosticReport && !diagnosticError"
              description="尚未诊断"
            />
            <template v-if="diagnosticReport">
              <p class="diagnostic-summary">
                完成于 {{ formatTime(diagnosticReport.started_at) }} · 用时 {{ diagnosticReport.duration_ms }} ms
              </p>
              <section v-for="group in diagnosticGroups" :key="group.title" class="diagnostic-group">
                <h3>{{ group.title }}</h3>
                <div v-for="(check, index) in group.checks" :key="`${check.code}-${check.resource_id ?? 0}-${index}`" class="diagnostic-check">
                  <n-tag :type="diagnosticStatusType(check.status)" size="small" round>
                    {{ diagnosticStatusIcon(check.status) }}
                  </n-tag>
                  <div>
                    <strong>{{ diagnosticCheckTitle(check) }}</strong>
                    <span v-if="diagnosticCheckMeta(check)" class="diagnostic-meta">{{ diagnosticCheckMeta(check) }}</span>
                    <p v-if="check.detail">{{ check.detail }}</p>
                  </div>
                </div>
              </section>
            </template>
            <template #footer>
              <n-button type="primary" :loading="diagnosticLoading" @click="runDiagnostics()">
                {{ diagnosticReport ? '重新诊断' : '开始诊断' }}
              </n-button>
            </template>
          </n-drawer-content>
        </n-drawer>
</template>
