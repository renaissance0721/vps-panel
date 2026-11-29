<script setup lang="ts">
import {
  computed,
  toRefs,
} from 'vue'
import {
  NModal,
  NCard,
  NButton,
} from 'naive-ui'
import type {
  ProxiesViewState,
} from '../../composables/useProxies'
import ClientList from './ClientList.vue'
import { nodeRoleLabel } from '../../node'
import { proxyResourceAvailability } from '../../server'
type ClientListModel = InstanceType<typeof ClientList>['$props']['model']
const props = defineProps<{
  model: ClientListModel & Pick<ProxiesViewState,
    | 'selectedProxy'
    | 'proxyDetailOpen'
    | 'openEditProxy'
    | 'error'
    | 'servers'
  >
}>()
const {
  selectedProxy,
  proxyDetailOpen,
  openEditProxy,
  servers,
} = toRefs(props.model)
const runtimeComponents = computed(() => {
  const proxy = selectedProxy.value
  const server = servers.value.find(item => item.id === proxy?.server_id)
  const components = server?.agent_config_components
  return server && components?.version === server.desired_state_version ? components.statuses : null
})
function componentStatus(value: string | undefined) {
  return value === 'success' ? '已应用' : value === 'failed' ? '应用失败' : value === 'unsupported' ? '不支持' : '未知或待同步'
}
</script>

<template>
<n-modal v-if="selectedProxy" v-model:show="proxyDetailOpen">
    <n-card class="proxy-detail-card" title="代理节点详情" :bordered="false" closable @close="proxyDetailOpen = false">

      <h3>基础</h3>
      <dl class="server-details">
        <div><dt>节点用途</dt><dd>{{ nodeRoleLabel(selectedProxy.node_role) }}</dd></div>
        <div><dt>名称</dt><dd>{{ selectedProxy.name }}</dd></div><div><dt>服务器</dt><dd>{{ selectedProxy.server_name }}</dd></div>
		<div><dt>内核</dt><dd>{{ selectedProxy.kernel === 'sing-box' ? 'Sing-box' : 'Xray' }}</dd></div>
        <div><dt>入口模式</dt><dd>{{ selectedProxy.entry_host_mode === 'auto' ? '自动检测' : '手动输入' }}</dd></div><div><dt>入口地址</dt><dd>{{ selectedProxy.entry_address || '未检测' }}</dd></div>
        <div><dt>监听地址</dt><dd>{{ selectedProxy.listen_family === 'ipv6' ? '[::]' : '0.0.0.0' }}:{{ selectedProxy.listen_port }}</dd></div><div><dt>配置状态</dt><dd>{{ selectedProxy.enabled ? '启用' : '禁用' }}</dd></div>
        <div><dt>当前可用情况</dt><dd title="当前连接与地址信息，不代表连通性探测结果">{{ proxyResourceAvailability(selectedProxy, servers.find(server => server.id === selectedProxy?.server_id)).label }}</dd></div>
      </dl>
      <h3>协议</h3>
		<dl v-if="selectedProxy.protocol === 'vless'" class="server-details"><div><dt>协议</dt><dd>VLESS</dd></div><div><dt>传输</dt><dd>TCP</dd></div><div><dt>流控</dt><dd>XTLS Vision</dd></div><div><dt>安全层</dt><dd>{{ selectedProxy.config.security === 'tls' ? 'TLS' : 'REALITY' }}</dd></div></dl>
		<dl v-else-if="selectedProxy.protocol === 'hysteria2'" class="server-details"><div><dt>协议</dt><dd>Hysteria2</dd></div><div><dt>网络</dt><dd>UDP</dd></div><div><dt>SNI</dt><dd>{{ selectedProxy.config.server_name }}</dd></div><div><dt>TLS 证书</dt><dd>{{ selectedProxy.config.tls_mode === 'manual' ? '手动证书' : 'ACME 自动证书' }}</dd></div><div><dt>上传带宽</dt><dd>{{ selectedProxy.config.up_mbps || '未设置' }}<template v-if="selectedProxy.config.up_mbps"> Mbps</template></dd></div><div><dt>下载带宽</dt><dd>{{ selectedProxy.config.down_mbps || '未设置' }}<template v-if="selectedProxy.config.down_mbps"> Mbps</template></dd></div><div><dt>混淆</dt><dd>{{ selectedProxy.config.obfs_enabled ? 'Salamander' : '关闭' }}</dd></div></dl>
		<dl v-if="selectedProxy.protocol === 'hysteria2'" class="server-details"><div><dt>基础监听端口</dt><dd>{{ selectedProxy.listen_port }}/UDP</dd></div><div><dt>端口跳跃</dt><dd>{{ selectedProxy.config.port_hopping_enabled ? `${selectedProxy.config.port_hopping_start}–${selectedProxy.config.port_hopping_end}/UDP` : '关闭' }}</dd></div><div><dt>{{ selectedProxy.kernel === 'xray' ? 'Xray' : 'Sing-box' }} 配置状态</dt><dd>{{ componentStatus(runtimeComponents?.hy2_instances ?? (selectedProxy.kernel === 'sing-box' ? runtimeComponents?.singbox : undefined)) }}</dd></div><div v-if="selectedProxy.kernel_migration?.status === 'pending'"><dt>内核切换</dt><dd>正在切换到 {{ selectedProxy.kernel_migration.target_kernel }}</dd></div><div v-else-if="selectedProxy.kernel_migration?.status === 'failed'"><dt>内核切换</dt><dd>切换失败，保留原内核</dd></div><div v-if="selectedProxy.config.port_hopping_enabled"><dt>端口跳跃规则状态</dt><dd>{{ componentStatus(runtimeComponents?.hy2_port_hopping) }}</dd></div></dl>
		<dl v-if="selectedProxy.protocol === 'shadowsocks'" class="server-details"><div><dt>协议</dt><dd>Shadowsocks</dd></div><div><dt>加密方法</dt><dd>{{ selectedProxy.config.method }}</dd></div><div><dt>网络</dt><dd>TCP + UDP</dd></div></dl>
		<h3 v-if="selectedProxy.protocol === 'vless'">{{ selectedProxy.config.security === 'tls' ? 'TLS' : 'REALITY' }}</h3>
		<dl v-if="selectedProxy.protocol === 'vless'" class="server-details">
        <div><dt>SNI</dt><dd>{{ selectedProxy.config.server_name }}</dd></div>
        <div><dt>指纹</dt><dd>{{ selectedProxy.config.fingerprint }}</dd></div>
		<div v-if="selectedProxy.config.security === 'tls'"><dt>证书来源</dt><dd>{{ selectedProxy.config.tls_mode === 'acme' ? '自动 ACME' : '手动证书' }}</dd></div>
		<div v-if="selectedProxy.config.security === 'tls'"><dt>证书</dt><dd>{{ selectedProxy.config.tls_mode === 'acme' ? 'Agent 自动管理' : (selectedProxy.config.tls_certificate_configured ? '已配置' : '未配置') }}</dd></div>
		<template v-else><div><dt>目标地址</dt><dd>{{ selectedProxy.config.reality_target }}</dd></div></template>
      </dl>
      <ClientList :model="model" />
<div class="modal-actions"><n-button secondary @click="openEditProxy(selectedProxy)">编辑节点</n-button><n-button @click="proxyDetailOpen = false">关闭</n-button></div>
    </n-card>
  </n-modal>
</template>
