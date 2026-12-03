<script setup lang="ts">
import ErrorDialog from '../ErrorDialog.vue'
import {
  onUnmounted,
  ref,
  watch,
  toRefs,
} from 'vue'
import {
  NAlert,
  NInput,
  NButton,
  NCard,
  NSpin,
  NEmpty,
  NTag,
} from 'naive-ui'
import type {
  ProxiesViewState,
} from '../../composables/useProxies'
import { proxyAddressLines } from '../../proxy'
import { relayEndpointLabel } from '../../relay'
import type { ProxyRecord } from '../../types/proxy'
import { proxyResourceAvailability } from '../../server'
import { beginDragPreview, endDragPreview } from '../../drag'
import { useResizableColumns, type ColumnSpec } from '../../composables/useResizableColumns'

type ProxyColumnKey = 'name' | 'server' | 'entry' | 'protocol' | 'status'
const PROXY_COLUMN_SPECS: Record<ProxyColumnKey, ColumnSpec> = {
  name: { defaultWidth: 196, minWidth: 130, maxWidth: 420 },
  server: { defaultWidth: 150, minWidth: 100, maxWidth: 300 },
  entry: { defaultWidth: 230, minWidth: 150, maxWidth: 420 },
  protocol: { defaultWidth: 164, minWidth: 110, maxWidth: 300 },
  status: { defaultWidth: 184, minWidth: 120, maxWidth: 340 },
}
const {
  widths: columnWidths,
  resizingKey,
  startResize,
  resetWidth,
} = useResizableColumns('vps-panel:proxy-table-widths:v1', PROXY_COLUMN_SPECS)

const props = defineProps<{
  model: Pick<ProxiesViewState,
    | 'error'
    | 'search'
    | 'nodeRole'
    | 'servers'
    | 'openCreateProxy'
    | 'loading'
    | 'filteredProxies'
    | 'reorderingID'
    | 'proxies'
    | 'reorderProxy'
    | 'proxyListProtocolFields'
    | 'showProxy'
    | 'openEditProxy'
    | 'toggleProxy'
    | 'removeProxy'
  >
}>()
const {
  error,
  search,
  nodeRole,
  servers,
  openCreateProxy,
  loading,
  filteredProxies,
  reorderingID,
  proxies,
  reorderProxy,
  proxyListProtocolFields,
  showProxy,
  toggleProxy,
  removeProxy,
} = toRefs(props.model)
const draggedID = ref<number | null>(null)
const dropTargetID = ref<number | null>(null)
const selectedError = ref('')

function runtimeStatus(value: ProxyRecord, statuses: Record<string, string>) {
  if (value.protocol === 'hysteria2') {
    return statuses.hy2_instances ?? (value.kernel === 'sing-box' ? statuses.singbox : undefined)
  }
  return statuses.xray
}

function proxyEntryLabel(value: ProxyRecord) {
  const [host] = proxyAddressLines(value)
  return host === '未检测' ? host : relayEndpointLabel(host ?? '', value.listen_port)
}

function kernelApplyStatus(value: ProxyRecord) {
	if (value.kernel_migration?.status === 'pending') return '内核切换中'
	if (value.kernel_migration?.status === 'failed') return '内核切换失败，保留原内核'
  const server = servers.value.find((item) => item.id === value.server_id)
  const components = server?.agent_config_components
  if (!server || !components || components.version !== server.desired_state_version) return '应用状态未知或待同步'
  if (value.protocol === 'hysteria2' && value.config.port_hopping_enabled && components.statuses.hy2_port_hopping === 'failed') return '端口跳跃应用失败'
  const status = runtimeStatus(value, components.statuses)
  return status === 'success' ? '内核配置已应用' : status === 'failed' ? '内核应用失败' : '应用状态未知'
}

function kernelApplyError(value: ProxyRecord) {
  const server = servers.value.find((item) => item.id === value.server_id)
  const components = server?.agent_config_components
  if (!server || !components || components.version !== server.desired_state_version ||
      (runtimeStatus(value, components.statuses) !== 'failed' &&
       !(value.protocol === 'hysteria2' && value.config.port_hopping_enabled && components.statuses.hy2_port_hopping === 'failed'))) return ''
  return server.agent_config_sync_error || ''
}

function startDrag(event: DragEvent, id: number) {
  if (reorderingID.value !== null || search.value.trim() || !event.dataTransfer) return
  const source = (event.currentTarget as HTMLElement | null)?.closest('tr') as HTMLElement | null
  if (!source || !beginDragPreview(event, source, String(id))) return
  draggedID.value = id
}

function endDrag() {
  endDragPreview()
  draggedID.value = null
  dropTargetID.value = null
}

function dragOver(event: DragEvent, id: number) {
  if (draggedID.value === null || draggedID.value === id || search.value.trim()) return
  event.preventDefault()
  dropTargetID.value = id
}

async function dropProxy(id: number) {
  const source = proxies.value.find((row) => row.id === draggedID.value)
  endDrag()
  if (source && !search.value.trim()) await reorderProxy.value(source, id)
}
watch(nodeRole, endDrag)
onUnmounted(() => { if (draggedID.value !== null) endDrag() })
</script>

<template>
<ErrorDialog v-model:message="error" />
  <ErrorDialog v-model:message="selectedError" />

  <n-card class="managed-node-card" title="受管节点" :bordered="true">
    <template #header-extra>
      <div class="proxy-header-actions">
        <n-input v-model:value="search" class="proxy-header-search" clearable placeholder="搜索名称、服务器、入口地址或安全层" />
        <n-button type="primary" :disabled="servers.length === 0" @click="openCreateProxy">
          新增代理节点
        </n-button>
      </div>
    </template>
    <div class="subscription-tabs" role="tablist" aria-label="受管节点用途">
      <n-button role="tab" :aria-selected="nodeRole === 'direct'" :type="nodeRole === 'direct' ? 'primary' : 'default'" :disabled="reorderingID !== null" @click="nodeRole = 'direct'">直连节点 {{ proxies.filter(value => value.node_role === 'direct').length }}</n-button>
      <n-button role="tab" :aria-selected="nodeRole === 'landing'" :type="nodeRole === 'landing' ? 'primary' : 'default'" :disabled="reorderingID !== null" @click="nodeRole = 'landing'">落地节点 {{ proxies.filter(value => value.node_role === 'landing').length }}</n-button>
    </div>
    <div v-if="loading" class="loading-row"><n-spin size="small" /><span>正在加载代理节点…</span></div>
    <n-empty v-else-if="filteredProxies.length === 0" description="当前没有代理节点" />
    <div v-else class="server-table-wrap">
      <table class="server-table proxy-table resizable-table">
        <colgroup>
          <col style="width: 42px" />
          <col :style="{ width: `${columnWidths.name}px` }" />
          <col :style="{ width: `${columnWidths.server}px` }" />
          <col :style="{ width: `${columnWidths.entry}px` }" />
          <col :style="{ width: `${columnWidths.protocol}px` }" />
          <col :style="{ width: `${columnWidths.status}px` }" />
          <col style="width: 184px" />
        </colgroup>
        <thead>
          <tr>
            <th class="reorder-cell" aria-label="排序"></th>
            <th class="resizable-th col-name">
              <span>名称</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'name' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'name')" @dblclick="resetWidth('name')"></span>
            </th>
            <th class="resizable-th">
              <span>服务器</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'server' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'server')" @dblclick="resetWidth('server')"></span>
            </th>
            <th class="resizable-th">
              <span>入口</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'entry' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'entry')" @dblclick="resetWidth('entry')"></span>
            </th>
            <th class="resizable-th">
              <span>协议</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'protocol' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'protocol')" @dblclick="resetWidth('protocol')"></span>
            </th>
            <th class="resizable-th">
              <span>状态</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'status' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'status')" @dblclick="resetWidth('status')"></span>
            </th>
            <th>操作</th>
          </tr>
        </thead>
        <TransitionGroup :key="nodeRole" tag="tbody" name="table-row-order">
          <tr v-for="value in filteredProxies" :key="value.id" :class="{ 'row-dragging': draggedID === value.id, 'row-drop-target': dropTargetID === value.id }" @dragover="dragOver($event, value.id)" @dragleave="dropTargetID === value.id && (dropTargetID = null)" @drop.prevent="dropProxy(value.id)">
            <td class="reorder-cell">
              <span class="drag-handle" :class="{ 'drag-handle--disabled': reorderingID !== null || !!search.trim() }" :title="search.trim() ? '清除搜索后可调整顺序' : '拖动排序'" :draggable="reorderingID === null && !search.trim()" aria-label="拖动代理节点排序" @dragstart="startDrag($event, value.id)" @dragend="endDrag"><span></span><span></span><span></span></span>
            </td>
            <td class="resizable-cell col-name" :title="value.name">{{ value.name }}</td>
            <td class="resizable-cell" :title="value.server_name">{{ value.server_name }}</td>
            <td class="resizable-cell">
              <span>{{ proxyEntryLabel(value) }}</span>
              <small v-if="proxyAddressLines(value)[1]" class="secondary-text">{{ proxyAddressLines(value)[1] }}</small>
            </td>
            <td class="resizable-cell">{{ proxyListProtocolFields(value.protocol, value.config.security).protocol }}<small class="secondary-text">{{ value.kernel === 'sing-box' ? 'Sing-box' : 'Xray' }}<template v-if="value.protocol === 'hysteria2'"> · UDP {{ value.listen_port }}</template></small></td>
            <td class="resizable-cell">
              <n-tag :type="value.enabled ? 'success' : 'default'" size="small">{{ value.enabled ? '启用' : '禁用' }}</n-tag>
              <small class="secondary-text" title="当前连接与地址信息，不代表连通性探测结果">{{ proxyResourceAvailability(value, servers.find(server => server.id === value.server_id)).label }}</small>
              <small class="secondary-text">{{ kernelApplyStatus(value) }}</small>
              <n-button v-if="kernelApplyError(value)" size="tiny" text type="error" @click="selectedError = kernelApplyError(value)">查看报错</n-button>
            </td>
            <td class="server-actions">
              <div class="server-action-buttons">
              <n-button size="small" secondary @click="showProxy(value.id)">查看</n-button>
              <n-button size="small" secondary @click="toggleProxy(value)">{{ value.enabled ? '禁用' : '启用' }}</n-button>
              <n-button size="small" type="error" secondary @click="removeProxy(value)">删除</n-button>
              </div>
            </td>
          </tr>
        </TransitionGroup>
      </table>
    </div>
  </n-card>
</template>

<style scoped>
.managed-node-card :deep(.n-card-header) {
  flex-wrap: wrap;
  gap: 12px;
}

.managed-node-card :deep(.n-card-header__extra) {
  min-width: 0;
}

.proxy-header-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.proxy-header-search {
  width: min(360px, 35vw);
}

@media (max-width: 720px) {
  .proxy-header-actions {
    flex-wrap: wrap;
    justify-content: flex-end;
  }

  .proxy-header-search {
    flex: 1 1 220px;
    width: min(280px, 55vw);
    min-width: 180px;
  }
}
</style>
