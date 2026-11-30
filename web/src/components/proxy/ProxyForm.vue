<script setup lang="ts">
import {
  defineComponent,
  h,
  toRefs,
} from 'vue'
import {
  NModal,
  NCard,
  NInput,
  NButton,
  NAlert,
  NSwitch,
} from 'naive-ui'
import type {
  ProxiesViewState,
} from '../../composables/useProxies'
import TLSForm from './TLSForm.vue'
import RealityForm from './RealityForm.vue'
import ShadowsocksForm from './ShadowsocksForm.vue'
type ProtocolForms = InstanceType<typeof TLSForm>['$props']['model'] & InstanceType<typeof RealityForm>['$props']['model'] & InstanceType<typeof ShadowsocksForm>['$props']['model']
const props = defineProps<{
  inline?: boolean
  model: ProtocolForms & Pick<ProxiesViewState,
    | 'proxyFormOpen'
    | 'submitting'
    | 'proxyFormMode'
    | 'saveProxy'
    | 'proxyName'
    | 'proxyNodeRole'
    | 'proxyRoleOnlyUpdate'
    | 'proxyServerID'
    | 'servers'
    | 'proxyProtocol'
    | 'proxyKernel'
    | 'proxyKernelChange'
    | 'proxyKernelMigrationPending'
    | 'proxyHysteria2XraySupported'
    | 'onProxyProtocolChange'
    | 'proxyPort'
	| 'proxyListenFamily'
    | 'proxyEntryHostMode'
    | 'proxyEntryHost'
	| 'selectedServerPublicAddress'
	| 'selectedServerSupportsIPv6Listener'
	| 'selectedServerHasAutoPublicIPv6'
	| 'selectedServerIPv6State'
	| 'selectedServerIPv6Status'
    | 'selectedServerBoundDomain'
    | 'onProxyServerChange'
	| 'onProxyFamilyChange'
    | 'proxySecurity'
    | 'proxyServerName'
    | 'proxyEnabled'
    | 'firstClientName'
    | 'firstClientUDP443'
    | 'proxyVLESSSupported'
    | 'proxyVLESSRealitySupported'
    | 'proxyTLSSupported'
    | 'proxyShadowsocksSupported'
    | 'proxyHysteria2Supported'
    | 'proxyUpMbps'
    | 'proxyDownMbps'
    | 'proxyObfsEnabled'
    | 'proxyObfsPassword'
    | 'proxyPortHoppingEnabled'
    | 'proxyPortHoppingStart'
    | 'proxyPortHoppingEnd'
    | 'proxyPortHoppingSupported'
    | 'proxyCapabilityWarning'
  >
}>()
const {
  proxyFormOpen,
  submitting,
  proxyFormMode,
  saveProxy,
  proxyName,
  proxyNodeRole,
  proxyRoleOnlyUpdate,
  proxyServerID,
  servers,
  proxyProtocol,
  proxyKernel,
  proxyKernelChange,
  proxyKernelMigrationPending,
  proxyHysteria2XraySupported,
  onProxyProtocolChange,
  proxyPort,
	proxyListenFamily,
  proxyEntryHostMode,
  proxyEntryHost,
	selectedServerPublicAddress,
	selectedServerSupportsIPv6Listener,
	selectedServerHasAutoPublicIPv6,
	selectedServerIPv6State,
	selectedServerIPv6Status,
  selectedServerBoundDomain,
  onProxyServerChange,
	onProxyFamilyChange,
  proxySecurity,
  proxyServerName,
  proxyEnabled,
  firstClientName,
  firstClientUDP443,
  proxyVLESSSupported,
  proxyVLESSRealitySupported,
  proxyTLSSupported,
  proxyShadowsocksSupported,
  proxyHysteria2Supported,
  proxyUpMbps,
  proxyDownMbps,
  proxyObfsEnabled,
  proxyObfsPassword,
  proxyPortHoppingEnabled,
  proxyPortHoppingStart,
  proxyPortHoppingEnd,
  proxyPortHoppingSupported,
  proxyCapabilityWarning,
} = toRefs(props.model)
const emit = defineEmits<{ cancel: [] }>()
function cancelForm() {
  if (props.inline) emit('cancel')
  else proxyFormOpen.value = false
}
const ModalWrapper = defineComponent({
  setup(_, { slots }) {
    return () => props.inline
      ? slots.default?.()
      : h(NModal, {
          show: proxyFormOpen.value,
          'onUpdate:show': (value: boolean) => { proxyFormOpen.value = value },
          maskClosable: !submitting.value,
        }, {
          default: () => h(NCard, {
            class: 'proxy-form-card',
            title: proxyFormMode.value === 'create' ? '新增代理节点' : '编辑代理节点',
            bordered: false,
            closable: true,
            onClose: () => { proxyFormOpen.value = false },
          }, { default: () => slots.default?.() }),
        })
  },
})
</script>

<template>
<ModalWrapper>
      <form class="proxy-form" @submit.prevent="saveProxy">
        <label><span>名称</span><n-input v-model:value="proxyName" maxlength="100" /></label>
        <label><span>节点用途</span><select v-model="proxyNodeRole" class="settings-input"><option value="direct">直连节点</option><option value="landing">落地节点</option></select></label>
        <label>
          <span>服务器</span>
          <select v-model.number="proxyServerID" class="settings-input" :disabled="proxyFormMode === 'edit'" @change="onProxyServerChange">
            <option v-for="server in servers" :key="server.id" :value="server.id">{{ server.name }}</option>
          </select>
        </label>
		<label v-if="proxyFormMode === 'create'">
			<span>协议</span>
			<select v-model="proxyProtocol" class="settings-input" @change="onProxyProtocolChange">
				<option value="vless" :disabled="!proxyVLESSSupported">VLESS</option><option value="shadowsocks" :disabled="!proxyShadowsocksSupported">Shadowsocks</option><option value="hysteria2" :disabled="!proxyHysteria2Supported && !proxyHysteria2XraySupported">Hysteria2</option>
			</select>
		</label>
		<div v-else class="fixed-fields"><span>协议：{{ proxyProtocol === 'vless' ? 'VLESS' : proxyProtocol === 'hysteria2' ? 'Hysteria2' : 'Shadowsocks' }}</span></div>
		<label v-if="proxyProtocol === 'hysteria2'"><span>内核</span>
		  <select v-model="proxyKernel" class="settings-input" :disabled="proxyKernelMigrationPending">
		    <option value="sing-box" :disabled="!proxyHysteria2Supported">Sing-box</option>
		    <option value="xray" :disabled="!proxyHysteria2XraySupported">Xray</option>
		  </select>
		</label>
		<div v-else class="fixed-fields"><span>内核：Xray</span></div>
		<n-alert v-if="proxyKernelChange" type="warning">切换期间此节点可能短暂断线；首次转换旧共享服务时，其他旧 Hysteria2 节点也可能短暂断线。请单独提交内核切换。</n-alert>
		<n-alert v-if="proxyKernelMigrationPending" type="info">内核切换正在等待 Agent 确认。</n-alert>
		<label>
		  <span>监听 IP 类型</span>
		  <select v-model="proxyListenFamily" class="settings-input" @change="onProxyFamilyChange">
			<option value="ipv4">IPv4</option><option value="ipv6" :disabled="!selectedServerSupportsIPv6Listener">IPv6</option>
		  </select>
		</label>
		<n-alert v-if="proxyListenFamily === 'ipv6'" :type="selectedServerIPv6State === 'none' ? 'warning' : 'info'">{{ selectedServerIPv6Status }}</n-alert>
        <label><span>监听端口</span><input v-model.number="proxyPort" class="settings-input" type="number" min="1" max="65535" /></label>
        <label>
          <span>入口地址模式</span>
          <select v-model="proxyEntryHostMode" class="settings-input">
            <option v-if="selectedServerBoundDomain" value="bound">已绑定域名：{{ selectedServerBoundDomain }}</option>
			<option value="auto" :disabled="proxyListenFamily === 'ipv6' && !selectedServerHasAutoPublicIPv6">自动检测公网 {{ proxyListenFamily === 'ipv6' ? 'IPv6' : 'IPv4' }}</option><option value="manual">手动输入</option>
          </select>
        </label>
		<n-alert v-if="proxyListenFamily === 'ipv6' && !selectedServerHasAutoPublicIPv6" type="warning">无法自动检测公网 IPv6，请使用绑定域名或手动填写。</n-alert>
        <label v-if="proxyEntryHostMode === 'manual'"><span>入口 IP / 域名</span><n-input v-model:value="proxyEntryHost" placeholder="例如：1.2.3.4 或 jp.example.com" /></label>
        <p v-else-if="proxyEntryHostMode === 'bound'">使用服务器绑定域名：{{ selectedServerBoundDomain }}</p>
		<p v-else>自动使用服务器公网 {{ proxyListenFamily === 'ipv6' ? 'IPv6' : 'IPv4' }}。当前地址：{{ selectedServerPublicAddress || '未检测到' }}</p>
		<div v-if="proxyProtocol === 'vless'" class="fixed-fields"><span>传输：TCP</span><span>流控：XTLS Vision</span></div>
		<template v-if="proxyProtocol === 'vless'">
		<label>
          <span>安全层</span>
          <select v-model="proxySecurity" class="settings-input">
			<option value="reality" :disabled="!proxyVLESSRealitySupported">REALITY</option><option value="tls" :disabled="!proxyTLSSupported">TLS</option>
          </select>
        </label>
        <label><span>SNI / Server Name</span><n-input v-model:value="proxyServerName" placeholder="例如：www.example.com" /></label>
        <TLSForm v-if="proxySecurity === 'tls'" :model="model" />
		<RealityForm v-else :model="model" />
		</template>
		<template v-else-if="proxyProtocol === 'hysteria2'">
		  <n-alert type="info">Hysteria2 使用 UDP。NAT 服务器还需要服务商转发对应的公网 UDP 端口；本地启动成功不代表公网可达。</n-alert>
		  <label><span>证书域名 / SNI</span><n-input v-model:value="proxyServerName" placeholder="例如：hy2.example.com" /></label>
		  <TLSForm :model="model" />
		  <label><span>上传带宽参数（Mbps，0 为不设置）</span><input v-model.number="proxyUpMbps" class="settings-input" type="number" min="0" /></label>
		  <label><span>下载带宽参数（Mbps，0 为不设置）</span><input v-model.number="proxyDownMbps" class="settings-input" type="number" min="0" /></label>
		  <p>带宽参数用于 Hysteria2 拥塞控制，不是 VPS 网卡带宽上限。</p>
		  <div class="switch-row"><span>Salamander 混淆</span><n-switch v-model:value="proxyObfsEnabled" /></div>
		  <label v-if="proxyObfsEnabled"><span>混淆密码</span><n-input v-model:value="proxyObfsPassword" type="password" show-password-on="click" :placeholder="proxyFormMode === 'edit' ? '留空保留现有密码' : '填写混淆密码'" /></label>
		  <div class="switch-row"><span>UDP 端口跳跃</span><n-switch v-model:value="proxyPortHoppingEnabled" :disabled="!proxyPortHoppingSupported && !proxyPortHoppingEnabled" /></div>
		  <template v-if="proxyPortHoppingEnabled">
		    <p>基础监听端口：{{ proxyPort }}/UDP</p>
		    <label><span>跳跃起始端口</span><input v-model.number="proxyPortHoppingStart" class="settings-input" type="number" min="1024" max="65535" /></label>
		    <label><span>跳跃结束端口</span><input v-model.number="proxyPortHoppingEnd" class="settings-input" type="number" min="1024" max="65535" /></label>
		    <n-alert type="warning">请在云厂商安全组和其他主机防火墙中开放整个 UDP 范围；Agent 无法自动配置云安全组。</n-alert>
		  </template>
		  <p v-if="!proxyPortHoppingSupported">当前 Agent 未声明端口跳跃能力。</p>
		</template>
		<ShadowsocksForm v-else :model="model" />
		<n-alert v-if="proxyCapabilityWarning" type="warning">{{ proxyCapabilityWarning }}</n-alert>
        <div class="switch-row"><span>启用代理节点</span><n-switch v-model:value="proxyEnabled" /></div>
        <fieldset v-if="proxyFormMode === 'create'" class="client-fieldset">
          <legend>首个客户端</legend>
          <label><span>客户端名称</span><n-input v-model:value="firstClientName" maxlength="100" /></label>
			<p>客户端凭据由系统安全生成。</p>
			<div v-if="proxyProtocol === 'vless'" class="switch-row"><span>允许 UDP/443 / QUIC</span><n-switch v-model:value="firstClientUDP443" /></div>
        </fieldset>
        <div class="modal-actions"><n-button size="small" secondary :disabled="submitting" @click="cancelForm">取消</n-button><n-button size="small" type="primary" attr-type="submit" :loading="submitting" :disabled="proxyKernelMigrationPending || (!proxyRoleOnlyUpdate && (proxyFormMode === 'create' || proxyEnabled || proxyKernelChange || proxyPortHoppingEnabled) && !!proxyCapabilityWarning)">保存</n-button></div>
      </form>
</ModalWrapper>
</template>
