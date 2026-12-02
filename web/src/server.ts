import type {
  RenewalPeriodMonths,
  ServerRecord,
} from './types/server'

export const renewalPeriodOptions: Array<{ label: string; value: RenewalPeriodMonths | 0 }> = [
  { label: '不设置', value: 0 },
  { label: '月付', value: 1 },
  { label: '季付', value: 3 },
  { label: '半年付', value: 6 },
  { label: '年付', value: 12 },
  { label: '两年付', value: 24 },
  { label: '三年付', value: 36 },
]

export const networkStackOptions = [
  { label: 'IPv4 单栈', value: 'ipv4' },
  { label: 'IPv6 单栈', value: 'ipv6' },
  { label: 'IPv4 + IPv6 双栈', value: 'dual' },
]

export function networkStackLabel(value: ServerRecord['network_stack']): string {
  return networkStackOptions.find(option => option.value === value)?.label ?? '未设置'
}

export function serverResourceAvailability(server: Pick<ServerRecord, 'status'> | undefined, endpointReady: boolean) {
  if (server?.status === 'offline') return { ready: false, label: '服务器离线' }
  if (server?.status === 'pending') return { ready: false, label: '等待 Agent 连接' }
  if (!endpointReady) return { ready: false, label: '入口地址不可用' }
  if (server?.status !== 'online') return { ready: false, label: '服务器状态未知' }
  return { ready: true, label: '服务器在线 · 地址可用' }
}

export function proxyResourceAvailability(value: {
  listen_family: 'ipv4' | 'ipv6'; entry_host_mode: 'auto' | 'manual'; entry_address: string
}, server: Pick<ServerRecord, 'status' | 'system_info'> | undefined) {
  const address = value.entry_host_mode === 'auto' && server?.system_info
    ? (value.listen_family === 'ipv6' ? server.system_info.public_ipv6 : server.system_info.public_ipv4)
    : value.entry_address
  return serverResourceAvailability(server, !!address)
}

export type ServerIPv6State = 'unknown' | 'none' | 'stack' | 'public'

export function serverIPv6State(server: Pick<ServerRecord, 'system_info'> | null | undefined): ServerIPv6State {
  const info = server?.system_info
  if (!info) return 'unknown'
  if (info.public_ipv6) return 'public'
  return (info.ipv6 ?? []).some((address) => address.trim() !== '') ? 'stack' : 'none'
}

export function serverHasIPv6Stack(server: Pick<ServerRecord, 'system_info'> | null | undefined): boolean {
  const state = serverIPv6State(server)
  return state === 'stack' || state === 'public'
}

export function serverSupportsIPv6Listener(server: Pick<ServerRecord, 'system_info'> | null | undefined): boolean {
  return serverIPv6State(server) !== 'none'
}

export function serverHasAutoPublicIPv6(server: Pick<ServerRecord, 'system_info'> | null | undefined): boolean {
  return serverIPv6State(server) === 'public'
}

export function serverIPv6StatusMessage(server: Pick<ServerRecord, 'system_info'> | null | undefined): string {
  switch (serverIPv6State(server)) {
    case 'unknown': return '尚未收到 Agent 网络信息，暂时无法确认 IPv6 状态。'
    case 'none': return '当前服务器未检测到 IPv6 地址。'
    case 'stack': return '已检测到 IPv6 网络，但无法自动检测公网 IPv6。仍可使用绑定域名或手动地址创建 IPv6 节点。'
    case 'public': return `公网 IPv6：${server?.system_info?.public_ipv6}`
  }
}

export function serverIPv6StatusLabel(server: Pick<ServerRecord, 'system_info'> | null | undefined): string {
  switch (serverIPv6State(server)) {
    case 'unknown': return '待 Agent 上报'
    case 'none': return '未检测到 IPv6 地址'
    case 'stack': return '已检测到 IPv6 网络 · 公网地址未自动检测'
    case 'public': return `公网 ${server?.system_info?.public_ipv6}`
  }
}

type AgentMetadata = Pick<ServerRecord, 'agent_implementation' | 'agent_api_version' | 'agent_capabilities'>

export const agentCapabilities = {
  proxyVLESSReality: 'proxy.vless.reality',
  proxyVLESSTLSACME: 'proxy.vless.tls.acme',
  proxyVLESSTLSManual: 'proxy.vless.tls.manual',
  proxyShadowsocks: 'proxy.shadowsocks',
  proxyHysteria2: 'proxy.hysteria2.singbox',
  proxyHysteria2Xray: 'proxy.hysteria2.xray',
  proxyHysteria2Isolated: 'proxy.hysteria2.isolated',
  proxyHysteria2PortHopping: 'proxy.hysteria2.port_hopping',
  proxyHysteria2HoppingIPv4: 'proxy.hysteria2.port_hopping.ipv4',
  proxyHysteria2HoppingIPv6: 'proxy.hysteria2.port_hopping.ipv6',
  relayRealm: 'relay.realm',
  outboundPreference: 'outbound_preference',
  diagnosticsV1: 'diagnostics_v1',
  firewallCNBlock: 'firewall.cn_block',
  firewallCNWhitelist: 'firewall.cn_whitelist',
  managedRuntimePurge: 'managed_runtime_purge',
  selfDecommission: 'self_decommission',
} as const

export function agentSupportsCapability(server: AgentMetadata, capability: string): boolean {
  const implementation = server.agent_implementation ?? ''
  const apiVersion = server.agent_api_version ?? 0
  if (implementation === '' && apiVersion === 0) return true
  if (implementation === '' || apiVersion !== 1) return false
  return (server.agent_capabilities ?? []).includes(capability)
}

export function agentDeclaresCapability(server: AgentMetadata, capability: string): boolean {
  const implementation = server.agent_implementation ?? ''
  const apiVersion = server.agent_api_version ?? 0
  return implementation !== ''
    && apiVersion === 1
    && (server.agent_capabilities ?? []).includes(capability)
}

export type ChinaInboundApplyState = {
  key: 'readonly' | 'not_enabled' | 'unsupported' | 'unsupported_enabled' | 'waiting_enable' | 'waiting_disable' | 'applying' | 'disabling' | 'applied_enabled' | 'applied_disabled' | 'failed'
  label: string
  type: 'default' | 'success' | 'warning' | 'error'
  detail: string
}

export function chinaInboundSupported(server: AgentMetadata): boolean {
  return agentDeclaresCapability(server, agentCapabilities.firewallCNBlock)
}

export function chinaInboundUnsupportedReason(server: ServerRecord): string {
  if (server.agent_version_status === 'unregistered') return '服务器尚未注册支持该功能的 Agent。'
  if (server.agent_api_version === 0) return '当前 Agent 不支持中国 IP 入站限制，请先升级 Agent。'
  return '当前 Agent 未提供中国 IP 入站过滤能力。请检查 nftables、CAP_NET_ADMIN 和容器权限。'
}

export function chinaInboundApplyState(server: ServerRecord): ChinaInboundApplyState {
  if (server.archived_at) {
    return { key: 'readonly', label: '只读', type: 'default', detail: '服务器已移除，仅显示最后保存的设置和配置同步记录。' }
  }
  if (server.agent_version_status === 'unregistered') {
    return server.block_china_inbound
      ? { key: 'waiting_enable', label: '等待 Agent', type: 'warning', detail: '已配置开启，但服务器尚未注册 Agent，尚未应用。' }
      : { key: 'not_enabled', label: '未启用', type: 'default', detail: '服务器尚未注册支持该功能的 Agent。' }
  }
  const components = server.agent_config_components
  if (components?.version === server.desired_state_version && components.statuses.china_firewall === 'unknown') {
    return { key: 'unsupported_enabled', label: '无法确认', type: 'warning', detail: '无法检查当前网络命名空间中的历史防火墙规则。' }
  }
  if (components?.version === server.desired_state_version && components.statuses.china_firewall === 'unsupported') {
    return { key: 'unsupported_enabled', label: '当前环境不支持', type: 'warning', detail: '请检查 nftables、CAP_NET_ADMIN 和容器权限。' }
  }
  if (components?.version === server.desired_state_version && components.statuses.china_firewall === 'failed') {
    return { key: 'failed', label: '配置应用失败', type: 'error', detail: '无法确认当前网络命名空间中的防火墙规则已正确应用或清理。' }
  }
  if (components?.version === server.desired_state_version && components.statuses.china_firewall === 'success') {
    return server.block_china_inbound
      ? { key: 'applied_enabled', label: '已生效', type: 'success', detail: '规则已应用于 Agent 当前网络命名空间。' }
      : { key: 'applied_disabled', label: '已关闭', type: 'default', detail: '当前网络命名空间中的受管规则已清理。' }
  }
  if (!chinaInboundSupported(server)) {
    return server.block_china_inbound
      ? { key: 'unsupported_enabled', label: '无法确认', type: 'warning', detail: '已配置禁止中国 IP 入站，但当前 Agent 不支持该功能，无法确认规则仍然生效。' }
      : { key: 'unsupported', label: '当前 Agent 不支持', type: 'default', detail: chinaInboundUnsupportedReason(server) }
  }
  if (server.block_china_inbound && server.china_inbound_whitelist_configured && !agentDeclaresCapability(server, agentCapabilities.firewallCNWhitelist)) {
    return { key: 'unsupported_enabled', label: '无法确认', type: 'warning', detail: '已保存白名单，但当前 Agent 不支持白名单，无法确认配置生效，请升级 Agent。' }
  }
  const currentVersionApplied = server.agent_config_sync_status === 'success'
    && server.agent_applied_config_version >= server.desired_state_version
  if (currentVersionApplied) {
    return server.block_china_inbound
      ? { key: 'applied_enabled', label: '已生效', type: 'success', detail: server.status === 'online' ? '当前配置已由 Agent 成功应用。' : 'Agent 当前离线，以上为最近一次成功应用状态。' }
      : { key: 'applied_disabled', label: '已关闭', type: 'default', detail: server.status === 'online' ? '关闭配置已由 Agent 成功应用。' : 'Agent 当前离线，以上为最近一次成功应用状态。' }
  }
  if (server.agent_config_sync_status === 'failed') {
    return {
      key: 'failed',
      label: '配置应用失败',
      type: 'error',
      detail: server.block_china_inbound
        ? '最近一次服务器配置应用失败，无法确认中国 IP 入站限制已生效。'
        : '最近一次服务器配置应用失败，无法确认中国 IP 入站限制已关闭。',
    }
  }
  if (server.status !== 'online') {
    return server.block_china_inbound
      ? { key: 'waiting_enable', label: '等待 Agent 上线', type: 'warning', detail: '设置已保存，Agent 上线后会自动应用。' }
      : { key: 'waiting_disable', label: '等待 Agent 上线关闭', type: 'warning', detail: '关闭设置已保存，Agent 上线后会自动应用。' }
  }
  return server.block_china_inbound
    ? { key: 'applying', label: '应用中', type: 'warning', detail: '设置已保存，正在等待 Agent 应用当前配置。' }
    : { key: 'disabling', label: '关闭中', type: 'warning', detail: '关闭设置已保存，正在等待 Agent 应用当前配置。' }
}

export function chinaInboundConfigNeedsPolling(server: ServerRecord): boolean {
  const state = chinaInboundApplyState(server)
  return state.key === 'applying' || state.key === 'disabling'
}

export function canBulkUpgradeAgent(server: ServerRecord): boolean {
  return (
    server.status === 'online'
    && server.agent_can_self_upgrade === true
    && server.agent_version_status === 'upgrade_available'
    && server.agent_upgrade_status !== 'upgrading'
  )
}

export function formatExpirationDate(value: string): string {
  const formatter = new Intl.DateTimeFormat('en-CA', {
    timeZone: 'Asia/Shanghai',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  })
  const parts = Object.fromEntries(
    formatter.formatToParts(new Date(value)).map((part) => [part.type, part.value]),
  )
  return `${parts.year}-${parts.month}-${parts.day}`
}

export function formatServerExpiration(value: string | null): string {
  return value ? formatExpirationDate(value) : '不限'
}

export function renewalPeriodLabel(value: ServerRecord['renewal_period_months']): string {
  switch (value) {
    case 1: return '月付'
    case 3: return '季付'
    case 6: return '半年付'
    case 12: return '年付'
    case 24: return '两年付'
    case 36: return '三年付'
    default: return '不设置'
  }
}

export function formatPercent(value: number) {
  return `${value.toFixed(1).replace(/\.0$/, '')}%`
}

export function formatBytes(value: number) {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let unitIndex = 0
  let scaled = value
  while (scaled >= 1024 && unitIndex < units.length - 1) {
    scaled /= 1024
    unitIndex++
  }
  const digits = unitIndex > 0 && scaled < 10 ? 1 : 0
  return `${scaled.toFixed(digits).replace(/\.0$/, '')} ${units[unitIndex]}`
}

export function formatTrafficBytes(value: number) {
  const units = ['B', 'K', 'M', 'G', 'T']
  let unitIndex = 0
  let scaled = value
  while (scaled >= 1024 && unitIndex < units.length - 1) {
    scaled /= 1024
    unitIndex++
  }
  const digits = unitIndex > 0 && scaled < 100 ? 1 : 0
  return `${scaled.toFixed(digits).replace(/\.0$/, '')}${units[unitIndex]}`
}

export function trafficUsageLabel(value: ServerRecord) {
  const total = value.monthly_traffic_limit_bytes
  return `${formatTrafficBytes(value.traffic_used_bytes)} / ${total ? formatTrafficBytes(total) : '不限'}`
}

export function trafficCountModeLabel(mode: ServerRecord['traffic_count_mode']) {
  return mode === 'bidirectional' ? '双向（RX + TX）' : '单向（TX）'
}

export function measuredTrafficUsed(value: ServerRecord) {
  const tx = value.metrics?.cycle_tx_bytes ?? 0
  return value.traffic_count_mode === 'bidirectional'
    ? (value.metrics?.cycle_rx_bytes ?? 0) + tx
    : tx
}

export function trafficAdjustmentLabel(value: ServerRecord) {
  const adjustment = value.metrics?.traffic_adjustment_bytes ?? 0
  if (adjustment === 0) return '未校准'
  const formatted = formatTrafficBytes(Math.abs(adjustment))
  return adjustment > 0 ? `+${formatted}` : `-${formatted}`
}

export function trafficUsagePercentLabel(value: ServerRecord) {
  if (!value.monthly_traffic_limit_bytes) return '—'
  return formatPercent((value.traffic_used_bytes / value.monthly_traffic_limit_bytes) * 100)
}

export function formatUptime(value: number) {
  const days = Math.floor(value / 86_400)
  const hours = Math.floor((value % 86_400) / 3_600)
  const minutes = Math.floor((value % 3_600) / 60)
  const seconds = Math.floor(value % 60)
  if (days > 0) return `${days} 天${hours > 0 ? ` ${hours} 小时` : ''}`
  if (hours > 0) return `${hours} 小时${minutes > 0 ? ` ${minutes} 分钟` : ''}`
  if (minutes > 0) return `${minutes} 分钟`
  return `${seconds} 秒`
}
export function visibilityLabel(value: ServerRecord['visibility']): string {
  return value === 'private' ? '私有' : '公开'
}

export function agentUpgradeStatus(value: ServerRecord) {
  if (value.agent_version_status === 'not_applicable') return '不适用'
  if (value.agent_version_status === 'agent_newer') return 'Agent 版本高于 Panel'
  if (value.agent_upgrade_status === 'upgrading') return '升级中'
  if (value.agent_upgrade_status === 'failed') return '升级失败'
  switch (value.agent_version_status) {
    case 'unregistered': return '尚未注册'
    case 'upgrade_available': return '可升级'
    case 'up_to_date': return '已是最新'
    default: return '版本未知或开发版本不可升级'
  }
}

export function agentImplementationLabel(implementation: string) {
  if (implementation === 'vps-panel-agent') return 'VPS Panel Agent'
  if (implementation === 'vps-panel-agent-lite') return 'VPS Panel Agent Lite'
  if (implementation === 'vps-panel-agent-probe') return '探针'
  if (implementation === 'io.github.matthewlu070111.boardray') return 'BoardRay'
  return implementation || '旧版 / 未声明'
}

export type AgentInstallVariant = 'standard' | 'lite' | 'probe'

export function agentInstallCommandForVariant(command: string, variant: AgentInstallVariant): string {
  const normalized = command.replace(/\s+--variant\s+(?:standard|lite|probe)(?=\s|$)/g, '').trim()
  if (!normalized || variant === 'standard') return normalized
  return `${normalized} --variant ${variant}`
}

export function agentAPILabel(apiVersion: number) {
  return apiVersion === 0 ? 'Legacy' : `v${apiVersion}`
}

export function statusType(status: ServerRecord['status']): 'warning' | 'success' | 'default' {
  if (status === 'online') return 'success'
  if (status === 'pending') return 'warning'
  return 'default'
}

export function statusLabel(status: ServerRecord['status']): string {
  if (status === 'pending') return '待注册'
  if (status === 'online') return '在线'
  return '离线'
}
