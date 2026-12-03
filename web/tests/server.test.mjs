import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'

import {
  agentAPILabel,
  agentCapabilities,
  agentDeclaresCapability,
  agentImplementationLabel,
  agentInstallCommandForVariant,
  agentSupportsCapability,
  canBulkUpgradeAgent,
  chinaInboundApplyState,
  chinaInboundConfigNeedsPolling,
  chinaInboundSupported,
  formatServerExpiration,
  renewalPeriodLabel,
  serverHasAutoPublicIPv6,
  serverHasIPv6Stack,
  serverIPv6State,
  serverIPv6StatusLabel,
  serverIPv6StatusMessage,
  serverSupportsIPv6Listener,
} from '../src/server.ts'

test('Server IPv6 状态区分未知、无栈、ULA 栈和公网地址', () => {
  const unknown = { system_info: null }
  const none = { system_info: { ipv6: [], public_ipv6: '' } }
  const ula = { system_info: { ipv6: ['fd00::1'], public_ipv6: '' } }
  const publicIPv6 = { system_info: { ipv6: ['2606:4700:4700::1111'], public_ipv6: '2606:4700:4700::1111' } }

  assert.equal(serverIPv6State(unknown), 'unknown')
  assert.equal(serverIPv6State(none), 'none')
  assert.equal(serverIPv6State(ula), 'stack')
  assert.equal(serverIPv6State(publicIPv6), 'public')
  assert.equal(serverSupportsIPv6Listener(unknown), true)
  assert.equal(serverSupportsIPv6Listener(none), false)
  assert.equal(serverHasIPv6Stack(ula), true)
  assert.equal(serverHasAutoPublicIPv6(ula), false)
  assert.equal(serverHasAutoPublicIPv6(publicIPv6), true)
  assert.match(serverIPv6StatusMessage(unknown), /尚未收到/)
  assert.match(serverIPv6StatusMessage(none), /未检测到 IPv6/)
  assert.match(serverIPv6StatusMessage(ula), /无法自动检测公网 IPv6/)
  assert.match(serverIPv6StatusMessage(publicIPv6), /2606:4700/)
  assert.equal(serverIPv6StatusLabel(ula), '已检测到 IPv6 网络 · 公网地址未自动检测')
})

test('服务器列表到期时间只显示日期', () => {
  assert.equal(formatServerExpiration('2026-09-12T12:00:00Z'), '2026-09-12')
})

test('服务器未设置到期时间时显示不限', () => {
  assert.equal(formatServerExpiration(null), '不限')
})

test('服务器续费周期使用固定中文标签', () => {
  assert.equal(renewalPeriodLabel(null), '不设置')
  assert.equal(renewalPeriodLabel(1), '月付')
  assert.equal(renewalPeriodLabel(3), '季付')
  assert.equal(renewalPeriodLabel(6), '半年付')
  assert.equal(renewalPeriodLabel(12), '年付')
  assert.equal(renewalPeriodLabel(24), '两年付')
  assert.equal(renewalPeriodLabel(36), '三年付')
})

test('Server 续费字段在统一基本信息表单编辑且列表不增加独立列', async () => {
  const [types, form, detail, list, composable, serverHelper] = await Promise.all([
    'types/server.ts', 'components/server/ServerBasicInfoForm.vue',
    'components/server/ServerDetail.vue', 'components/server/ServerList.vue',
    'composables/useServers.ts', 'server.ts',
  ].map(path => readFile(new URL('../src/' + path, import.meta.url), 'utf8')))
  assert.match(types, /renewal_period_months: RenewalPeriodMonths \| null/)
  assert.match(types, /auto_renew: boolean/)
  assert.doesNotMatch(types, /renewal_anchor_day/)
  assert.equal((serverHelper.match(/label: '(?:月付|季付|半年付|年付|两年付|三年付)'/g) ?? []).length, 6)
  assert.match(form, /renewalPeriodOptions/)
  assert.match(form, /自动续费/)
  assert.match(form, /请先设置到期日期和续费周期/)
  assert.match(detail, /selectedServer\.auto_renew \? '已开启' : '已关闭'/)
  assert.doesNotMatch(detail, /setAutoRenew/)
  assert.match(list, /renewalPeriodLabel\(value\.renewal_period_months\)/)
  assert.doesNotMatch(list, /<th>续费周期<\/th>/)
  assert.match(composable, /renewal_period_months: renewalPeriod/)
  assert.match(composable, /auto_renew: autoRenew/)
})

test('批量 Agent 升级候选只使用服务端能力判断和当前升级状态', () => {
  const eligible = {
    status: 'online',
    agent_can_self_upgrade: true,
    agent_version_status: 'upgrade_available',
  }
  assert.equal(canBulkUpgradeAgent(eligible), true)
  assert.equal(canBulkUpgradeAgent({ ...eligible, status: 'offline' }), false)
  assert.equal(canBulkUpgradeAgent({ ...eligible, agent_can_self_upgrade: false }), false)
  assert.equal(canBulkUpgradeAgent({ ...eligible, agent_version_status: 'up_to_date' }), false)
  assert.equal(canBulkUpgradeAgent({ ...eligible, agent_version_status: 'agent_newer' }), false)
  assert.equal(canBulkUpgradeAgent({ ...eligible, agent_upgrade_status: 'upgrading' }), false)
  assert.equal(canBulkUpgradeAgent({ ...eligible, agent_upgrade_status: 'failed' }), true)
})

test('服务器详情展示 Agent 原地升级状态和 bootstrap 命令', async () => {
  const source = (await Promise.all(["composables/useServers.ts","components/server/ServerDetail.vue"].map(path => readFile(new URL('../src/' + path, import.meta.url), 'utf8')))).join('\n')
  assert.match(source, /Agent 版本/)
  assert.match(source, /Panel 版本/)
  assert.match(source, /升级状态/)
  assert.match(source, /\/api\/servers\/\$\{value\.id\}\/agent-upgrade/)
  assert.match(source, /\/upgrade-agent\.sh/)
  assert.match(source, /\/upgrade-agent\.sh \| sh/)
  assert.doesNotMatch(source, /\/upgrade-agent\.sh \| bash/)
  assert.match(source, /state\?\.user\?\.role === 'admin'/)
})

test('高于 Panel 的 Agent 不能展示或触发降级按钮', async () => {
  const source = (await Promise.all(["composables/useServers.ts","components/server/ServerDetail.vue"].map(path => readFile(new URL('../src/' + path, import.meta.url), 'utf8')))).join('\n')
  assert.match(source, /selectedServer\.agent_version_status === 'upgrade_available'/)
  assert.match(source, /value\.agent_version_status !== 'upgrade_available'/)
  assert.match(source, /selectedServer\.agent_version_status === 'agent_newer'/)
  assert.match(source, /请先升级 Panel；不支持自动降级 Agent/)
  assert.doesNotMatch(source, /selectedServer\.agent_version !== panelReleaseVersion/)
})

test('Agent 身份显示区分官方、Agent Lite、探针、BoardRay 和 Legacy', () => {
  assert.equal(agentImplementationLabel('vps-panel-agent'), 'VPS Panel Agent')
  assert.equal(agentImplementationLabel('vps-panel-agent-lite'), 'VPS Panel Agent Lite')
  assert.equal(agentImplementationLabel('vps-panel-agent-probe'), '探针')
  assert.equal(agentImplementationLabel('io.github.matthewlu070111.boardray'), 'BoardRay')
  assert.equal(agentImplementationLabel(''), '旧版 / 未声明')
  assert.equal(agentImplementationLabel('example.agent'), 'example.agent')
  assert.equal(agentAPILabel(0), 'Legacy')
  assert.equal(agentAPILabel(1), 'v1')
})

test('Agent 安装命令按变体切换 --variant', () => {
  const base = 'curl -fsSL https://panel.example.com/install-agent.sh | sh -s -- --server https://panel.example.com --token tok --version v1.0.0'
  assert.equal(agentInstallCommandForVariant(base, 'standard'), base)
  assert.equal(agentInstallCommandForVariant(base, 'lite'), `${base} --variant lite`)
  assert.equal(agentInstallCommandForVariant(base, 'probe'), `${base} --variant probe`)
  assert.equal(agentInstallCommandForVariant(`${base} --variant lite`, 'standard'), base)
  assert.equal(agentInstallCommandForVariant(`${base} --variant lite`, 'lite'), `${base} --variant lite`)
  assert.equal(agentInstallCommandForVariant(`${base} --variant lite`, 'probe'), `${base} --variant probe`)
  assert.equal(agentInstallCommandForVariant(`${base} --variant probe`, 'standard'), base)
  assert.equal(agentInstallCommandForVariant(`${base} --variant probe`, 'probe'), `${base} --variant probe`)
})

test('Agent 升级 UI 使用服务端安全判断并展示 metadata', async () => {
  const [composable, detail, types, helper] = await Promise.all([
    'composables/useServers.ts', 'components/server/ServerDetail.vue', 'types/server.ts', 'server.ts',
  ].map(path => readFile(new URL('../src/' + path, import.meta.url), 'utf8')))
  const source = `${composable}\n${detail}`
  assert.match(source, /agent_can_self_upgrade/)
  assert.match(source, /Agent 类型/)
  assert.match(source, /Agent API/)
  assert.match(types, /agent_capabilities: string\[\]/)
  assert.match(helper, /server\.agent_capabilities/)
  assert.doesNotMatch(source, /<dt>能力<\/dt>/)
  assert.doesNotMatch(source, /agent_implementation === 'vps-panel-agent'/)
})

test('Agent capability helper 保持 Legacy 兼容并严格限制 API v1', () => {
  assert.equal(agentSupportsCapability({
    agent_implementation: '', agent_api_version: 0, agent_capabilities: [],
  }, agentCapabilities.relayRealm), true)
  assert.equal(agentSupportsCapability({
    agent_implementation: 'third-party-agent', agent_api_version: 1, agent_capabilities: ['diagnostics_v1'],
  }, agentCapabilities.diagnosticsV1), true)
  assert.equal(agentSupportsCapability({
    agent_implementation: 'third-party-agent', agent_api_version: 1, agent_capabilities: ['metrics'],
  }, agentCapabilities.diagnosticsV1), false)
})

test('中国入站防火墙 capability 只接受 API v1 显式声明', () => {
  assert.equal(agentDeclaresCapability({
    agent_implementation: '', agent_api_version: 0, agent_capabilities: [],
  }, agentCapabilities.firewallCNBlock), false)
  assert.equal(agentDeclaresCapability({
    agent_implementation: 'vps-panel-agent', agent_api_version: 1, agent_capabilities: ['firewall.cn_block'],
  }, agentCapabilities.firewallCNBlock), true)
  assert.equal(agentDeclaresCapability({
    agent_implementation: 'third-party-agent', agent_api_version: 1, agent_capabilities: ['metrics'],
  }, agentCapabilities.firewallCNBlock), false)
})

test('Agent capability 常量集中定义当前 Phase 2 能力', () => {
  assert.deepEqual(agentCapabilities, {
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
  })
})

test('Server owner 与删除 UI 保持列表简洁并在详情保留管理员强制移除', async () => {
  const [types, composable, list, detail] = await Promise.all([
    'types/server.ts', 'composables/useServers.ts', 'components/server/ServerList.vue', 'components/server/ServerDetail.vue',
  ].map(path => readFile(new URL('../src/' + path, import.meta.url), 'utf8')))
  assert.match(types, /owner_user_id: number \| null/)
  assert.match(types, /owner_username: string/)
  assert.match(types, /decommission_status: '' \| 'pending' \| 'failed'/)
  assert.match(composable, /\/api\/servers\/\$\{value\.id\}\/dependencies/)
  assert.match(composable, /依赖此服务器的 Relay 和订阅节点将自动停用/)
  assert.match(composable, /Panel 会先让 Agent 清理本机 Xray、Realm、防火墙和证书状态；清理成功后才会归档/)
  assert.match(composable, /无法确认该服务器上的实际 Xray \/ Realm runtime 已清理；此操作仅从 Panel 侧归档服务器并清理依赖关系/)
  assert.match(composable, /\/api\/servers\/\$\{value\.id\}\/force/)
  assert.match(list, /<th[^>]*>[\s\S]*?所有者[\s\S]*?<\/th>/)
  assert.match(list, /value\.owner_username \|\| '—'/)
  assert.match(list, /等待 Agent 上线清理/)
  assert.match(list, /正在删除/)
  assert.match(list, /删除失败/)
  assert.match(list, /删除中/)
  assert.doesNotMatch(list, /开始退役|强制从 Panel 移除/)
  assert.match(detail, /<dt>所有者<\/dt>/)
  assert.match(detail, /selectedServer\.owner_username \|\| '—'/)
  assert.match(detail, /正在删除/)
  assert.match(detail, /删除失败/)
  assert.match(detail, /Agent 将自动重试清理/)
  assert.match(detail, /强制从 Panel 移除/)
  assert.doesNotMatch(detail, /正在退役|退役失败|退役清理失败|开始退役/)
})

test('Agent 配置同步状态位于正常服务器列表，节点失败时显示服务器错误', async () => {
  const [serverList, proxyList, relayList, proxyTypes] = await Promise.all([
    'components/server/ServerList.vue', 'components/proxy/ProxyList.vue',
    'views/RelaysView.vue', 'types/proxy.ts',
  ].map(path => readFile(new URL('../src/' + path, import.meta.url), 'utf8')))
  const activeList = serverList.slice(
    serverList.indexOf('<n-card v-if="serverListMode === \'active\'"'),
    serverList.indexOf('<n-card v-if="serverListMode === \'archived\'"'),
  )
  const archivedList = serverList.slice(serverList.indexOf('<n-card v-if="serverListMode === \'archived\'"'))
  const statusTags = activeList.slice(
    activeList.indexOf('<div class="server-status-tags">'),
    activeList.indexOf('</div>', activeList.indexOf('<div class="server-status-tags">')),
  )

  assert.match(statusTags, /statusType\(value\.status\)[\s\S]*statusLabel\(value\.status\)/)
  assert.match(statusTags, /agent_config_sync_status === 'success'[\s\S]*type="success"[\s\S]*已应用/)
  assert.match(statusTags, /agent_config_sync_status === 'pending'[\s\S]*type="warning"[\s\S]*同步中/)
  assert.match(statusTags, /agent_config_sync_status === 'failed'[\s\S]*type="error"[\s\S]*:title="value\.agent_config_sync_error"[\s\S]*应用失败/)
  assert.match(statusTags, /查看报错/)
  assert.doesNotMatch(statusTags, /v-else(?!-if)/)
  assert.doesNotMatch(archivedList, /agent_config_sync_status|agent_config_sync_error|已应用|同步中|应用失败/)

  for (const source of [proxyList, relayList, proxyTypes]) {
    assert.doesNotMatch(source, /syncState|agent_config_sync_status/)
  }
  assert.match(proxyList, /查看报错/)
  assert.doesNotMatch(relayList, /agent_config_sync_error/)
  assert.doesNotMatch(proxyList, />已应用<|>同步中<|>应用失败</)
  assert.doesNotMatch(relayList, />已应用<|>同步中<|>应用失败</)
})

test('中国 IP 入站限制按 desired/apply 状态和 capability 准确展示', () => {
  const server = overrides => ({
    status: 'online', archived_at: null, block_china_inbound: true,
    desired_state_version: 21, agent_applied_config_version: 20,
    agent_config_sync_status: 'pending', agent_config_sync_error: '', agent_config_synced_at: null,
    agent_implementation: 'vps-panel-agent', agent_api_version: 1,
    agent_capabilities: ['firewall.cn_block'], agent_version_status: 'up_to_date',
    ...overrides,
  })
  assert.equal(chinaInboundApplyState(server({ agent_applied_config_version: 21, agent_config_sync_status: 'success' })).label, '已生效')
  assert.equal(chinaInboundApplyState(server({ block_china_inbound: false, agent_applied_config_version: 21, agent_config_sync_status: 'success' })).label, '已关闭')
  assert.equal(chinaInboundApplyState(server({})).label, '应用中')
  assert.equal(chinaInboundApplyState(server({ block_china_inbound: false })).label, '关闭中')
  assert.equal(chinaInboundApplyState(server({ status: 'offline' })).label, '等待 Agent 上线')
  assert.equal(chinaInboundApplyState(server({ status: 'offline', block_china_inbound: false })).label, '等待 Agent 上线关闭')
  assert.equal(chinaInboundApplyState(server({ agent_config_sync_status: 'failed' })).label, '配置应用失败')
  assert.equal(chinaInboundApplyState(server({ block_china_inbound: false, agent_config_sync_status: 'success', agent_applied_config_version: 21, agent_config_components: { version: 21, statuses: { china_firewall: 'unknown' } } })).label, '无法确认')
  assert.equal(chinaInboundApplyState(server({ agent_config_components: { version: 21, statuses: { china_firewall: 'unsupported' } } })).label, '当前环境不支持')
  assert.equal(chinaInboundApplyState(server({ agent_config_sync_status: 'success', agent_applied_config_version: 21, agent_config_components: { version: 21, statuses: { china_firewall: 'failed' } } })).label, '配置应用失败')
  assert.equal(chinaInboundApplyState(server({ agent_config_sync_status: 'failed', agent_config_components: { version: 21, statuses: { china_firewall: 'success' } } })).label, '已生效')
  assert.equal(chinaInboundApplyState(server({ agent_config_sync_status: 'success', agent_applied_config_version: 21, agent_config_components: { version: 20, statuses: { china_firewall: 'failed' } } })).label, '已生效')
  assert.equal(chinaInboundApplyState(server({ china_inbound_whitelist_configured: true, agent_applied_config_version: 21, agent_config_sync_status: 'success' })).label, '无法确认')
  assert.equal(chinaInboundApplyState(server({ china_inbound_whitelist_configured: true, agent_capabilities: ['firewall.cn_block', 'firewall.cn_whitelist'], agent_applied_config_version: 21, agent_config_sync_status: 'success' })).label, '已生效')

  const legacyDisabled = server({
    block_china_inbound: false, agent_implementation: '', agent_api_version: 0,
    agent_capabilities: [], agent_version_status: 'unknown',
  })
  assert.equal(chinaInboundSupported(legacyDisabled), false)
  assert.equal(chinaInboundApplyState(legacyDisabled).label, '当前 Agent 不支持')
  assert.equal(chinaInboundApplyState({ ...legacyDisabled, block_china_inbound: true }).label, '无法确认')
  const missingCapability = server({ block_china_inbound: false, agent_capabilities: [] })
  assert.equal(chinaInboundSupported(missingCapability), false)
  assert.equal(chinaInboundApplyState(missingCapability).label, '当前 Agent 不支持')
  assert.equal(chinaInboundApplyState(server({ archived_at: '2026-09-24T00:00:00Z' })).label, '只读')

  assert.equal(chinaInboundConfigNeedsPolling(server({})), true)
  assert.equal(chinaInboundConfigNeedsPolling(server({ block_china_inbound: false })), true)
  assert.equal(chinaInboundConfigNeedsPolling(server({ agent_applied_config_version: 21, agent_config_sync_status: 'success' })), false)
  assert.equal(chinaInboundConfigNeedsPolling(server({ agent_config_sync_status: 'failed' })), false)
  assert.equal(chinaInboundConfigNeedsPolling(server({ status: 'offline' })), false)
})

test('中国 IP 入站开关只出现在详情并保留原 PATCH API', async () => {
  const list = await readFile(new URL('../src/components/server/ServerList.vue', import.meta.url), 'utf8')
  const detail = await readFile(new URL('../src/components/server/ServerDetail.vue', import.meta.url), 'utf8')
  const composable = await readFile(new URL('../src/composables/useServers.ts', import.meta.url), 'utf8')
  const types = await readFile(new URL('../src/types/server.ts', import.meta.url), 'utf8')
  assert.match(types, /block_china_inbound: boolean/)
  assert.doesNotMatch(list, /禁止中国 IP 入站|NSwitch|setBlockChinaInbound/)
  for (const column of ['排序', '名称', '所有者', '状态', '本周期流量', '到期时间', '操作']) assert.match(list, new RegExp(column))
  assert.match(detail, /中国 IP 入站限制/)
  assert.match(detail, /Proxy 和 Relay/)
  assert.match(detail, /IPv4 和 IPv6/)
  assert.match(detail, /APNIC/)
  assert.match(detail, /SSH 和其他服务不受影响/)
  assert.match(detail, /!server\.block_china_inbound && !chinaInboundSupported\(server\)/)
  assert.match(composable, /JSON\.stringify\(\{ block_china_inbound: enabled \}\)/)
  const requestIndex = composable.indexOf("await api<{ server: ServerRecord }>(`/api/servers/${server.id}`")
  const updateIndex = composable.indexOf('servers.value = servers.value.map', requestIndex)
  assert.ok(requestIndex >= 0 && updateIndex > requestIndex, '成功响应前不应乐观更新开关状态')
})

test('中国 IP 入站配置轮询只读取当前 Server 并在各终止条件清理', async () => {
  const source = await readFile(new URL('../src/composables/useServers.ts', import.meta.url), 'utf8')
  assert.match(source, /chinaInboundConfigPollMs = 2_000/)
  assert.match(source, /chinaInboundConfigPollTimeoutMs = 30_000/)
  assert.match(source, /api<\{ server: ServerRecord \}>\(`\/api\/servers\/\$\{serverID\}`\)/)
  assert.match(source, /startChinaInboundConfigPolling\(response\.server\)/)
  assert.match(source, /!chinaInboundConfigNeedsPolling\(response\.server\)/)
  assert.match(source, /function closeServerDetails\(\)[\s\S]*?stopChinaInboundConfigPolling\(\)/)
  assert.match(source, /function resetSession\(\)[\s\S]*?stopChinaInboundConfigPolling\(\)/)
  assert.match(source, /onScopeDispose\(\(\) => \{[\s\S]*?stopChinaInboundConfigPolling\(\)/)
})

test('服务器详情按 capability 控制诊断和出站偏好且始终允许系统默认', async () => {
  const source = await readFile(new URL('../src/components/server/ServerDetail.vue', import.meta.url), 'utf8')
  assert.match(source, /agentSupportsCapability\(selectedServer\.value, agentCapabilities\.diagnosticsV1\)/)
  assert.match(source, /agentSupportsCapability\(selectedServer\.value, agentCapabilities\.outboundPreference\)/)
  assert.match(source, /当前 Agent 不支持一键诊断/)
  assert.match(source, /当前 Agent 不支持出站 IPv4 \/ IPv6 偏好/)
  assert.match(source, /<small v-if="!outboundPreferenceSupported"[^>]*>/)
  assert.match(source, /<small v-else-if="!selectedServer\.archived_at && selectedServer\.status !== 'online'"[^>]*>/)
  const autoButton = source.match(/<n-button[^>]+setOutboundPreference\(selectedServer, 'auto'\)[^>]*>/)?.[0] ?? ''
  assert.doesNotMatch(autoButton, /outboundPreferenceSupported/)
})
