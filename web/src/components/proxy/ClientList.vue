<script setup lang="ts">
import {
  computed,
  ref,
  toRefs,
  watch,
} from 'vue'
import {
  NButton,
  NEmpty,
  NTag,
} from 'naive-ui'
import type {
  ProxiesViewState,
} from '../../composables/useProxies'

const props = defineProps<{
  model: Pick<ProxiesViewState,
    | 'selectedProxy'
    | 'openCreateClient'
    | 'showsVLESSClientFields'
    | 'clientStatusTagType'
    | 'clientStatusLabel'
    | 'clientTrafficUsageLabel'
    | 'clientTrafficCycleLabel'
    | 'formatClientExpiration'
    | 'formatTime'
    | 'copyClientURI'
    | 'showClientQRCode'
    | 'copiedClientID'
    | 'showClient'
    | 'openEditClient'
    | 'toggleClient'
    | 'removeClient'
  >
}>()
const {
  selectedProxy,
  openCreateClient,
  showsVLESSClientFields,
  clientStatusTagType,
  clientStatusLabel,
  clientTrafficUsageLabel,
  clientTrafficCycleLabel,
  formatClientExpiration,
  formatTime,
  copyClientURI,
  showClientQRCode,
  copiedClientID,
  showClient,
  openEditClient,
  toggleClient,
  removeClient,
} = toRefs(props.model)

const clientCategory = ref<'personal' | 'subscription'>('personal')
watch(() => selectedProxy.value?.id, () => {
  clientCategory.value = 'personal'
})
const personalClients = computed(() => (selectedProxy.value?.clients ?? []).filter(client => !client.subscription_managed))
const subscriptionClients = computed(() => (selectedProxy.value?.clients ?? []).filter(client => !!client.subscription_managed))
const visibleClients = computed(() => (clientCategory.value === 'subscription' ? subscriptionClients.value : personalClients.value))
</script>

<template>
<template v-if="selectedProxy">
  <div class="section-heading client-list-heading">
    <div class="client-list-heading-left">
      <h3>客户端</h3>
      <div class="subscription-tabs client-category-tabs" role="tablist" aria-label="客户端分类">
        <n-button size="small" role="tab" :aria-selected="clientCategory === 'personal'" :type="clientCategory === 'personal' ? 'primary' : 'default'" @click="clientCategory = 'personal'">个人 {{ personalClients.length }}</n-button>
        <n-button size="small" role="tab" :aria-selected="clientCategory === 'subscription'" :type="clientCategory === 'subscription' ? 'primary' : 'default'" @click="clientCategory = 'subscription'">订阅 {{ subscriptionClients.length }}</n-button>
      </div>
    </div>
    <n-button v-if="clientCategory === 'personal'" size="small" type="primary" @click="openCreateClient">新增客户端</n-button>
  </div>
      <n-empty v-if="visibleClients.length === 0" size="small" :description="clientCategory === 'subscription' ? '暂无订阅托管客户端' : '暂无个人客户端'" />
      <div v-else class="server-table-wrap">
		<table class="server-table client-table"><thead><tr><th>名称</th><th>状态</th><th>已用 / 总量</th><th>周期</th><th>到期时间</th><th>最近活动</th><th v-if="showsVLESSClientFields(selectedProxy.protocol)">UDP/443</th><th>操作</th></tr></thead>
			<tbody><tr v-for="client in visibleClients" :key="client.id"><td>{{ client.name }} <n-tag v-if="client.subscription_managed" type="warning" size="small">订阅托管</n-tag></td><td><n-tag :type="clientStatusTagType(client.status)" size="small">{{ clientStatusLabel(client.status) }}</n-tag></td><td>{{ selectedProxy.protocol === 'hysteria2' && selectedProxy.kernel !== 'xray' ? '不统计' : clientTrafficUsageLabel(client.metrics, client.traffic_limit_bytes) }}</td><td>{{ selectedProxy.protocol === 'hysteria2' ? '—' : clientTrafficCycleLabel(client.traffic_reset_mode, client.traffic_reset_weekday, client.traffic_reset_day, client.traffic_reset_time) }}</td><td>{{ formatClientExpiration(client.expires_at) }}</td><td>{{ client.metrics?.last_activity_at ? formatTime(client.metrics.last_activity_at) : '—' }}</td><td v-if="showsVLESSClientFields(selectedProxy.protocol)">{{ client.client_udp443 ? '开启' : '关闭' }}</td><td class="server-actions"><div class="server-action-buttons"><n-button size="tiny" secondary @click="copyClientURI(client)">{{ copiedClientID === client.id ? '已复制' : '复制链接' }}</n-button><n-button size="tiny" secondary @click="showClientQRCode(client)">二维码</n-button><n-button size="tiny" secondary @click="showClient(client)">查看</n-button><template v-if="!client.subscription_managed"><n-button size="tiny" secondary @click="openEditClient(client)">编辑</n-button><n-button size="tiny" secondary @click="toggleClient(client)">{{ client.enabled ? '禁用' : '启用' }}</n-button><n-button size="tiny" type="error" secondary @click="removeClient(client)">删除</n-button></template></div></td></tr></tbody>
        </table>
      </div>
      </template>
</template>
