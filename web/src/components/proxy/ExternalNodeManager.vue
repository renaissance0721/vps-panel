<script setup lang="ts">
import ErrorDialog from '../ErrorDialog.vue'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { NAlert, NButton, NCard, NEmpty, NInput, NModal, NSpin, NTag } from 'naive-ui'

import { api } from '../../api/client'
import { nodeRoleLabel, type NodeRole } from '../../node'
import { beginDragPreview, endDragPreview } from '../../drag'
import { useResizableColumns, type ColumnSpec } from '../../composables/useResizableColumns'

type ExternalColumnKey = 'name' | 'protocol' | 'host' | 'port' | 'visibility' | 'ownerStatus'
const EXTERNAL_COLUMN_SPECS: Record<ExternalColumnKey, ColumnSpec> = {
  name: { defaultWidth: 196, minWidth: 130, maxWidth: 420 },
  protocol: { defaultWidth: 112, minWidth: 84, maxWidth: 220 },
  host: { defaultWidth: 230, minWidth: 140, maxWidth: 420 },
  port: { defaultWidth: 92, minWidth: 72, maxWidth: 160 },
  visibility: { defaultWidth: 92, minWidth: 76, maxWidth: 160 },
  ownerStatus: { defaultWidth: 180, minWidth: 120, maxWidth: 320 },
}
const {
  widths: columnWidths,
  resizingKey,
  startResize,
  resetWidth,
} = useResizableColumns('vps-panel:external-node-table-widths:v1', EXTERNAL_COLUMN_SPECS)
import { moveRow, persistMove } from '../../reorder'
import { relayEndpointLabel } from '../../relay'
import {
  autofillExternalNodeName,
  landingProtocolLabel,
  landingVisibilityLabel,
  type LandingRecord,
  type LandingVisibility,
} from '../../landing'
import QRCodeModal from '../share/QRCodeModal.vue'

type ExternalNodeShare = {
  landing: LandingRecord
  uri: string
}

const landings = ref<LandingRecord[]>([])
const category = ref<NodeRole>('direct')
const nodeRole = ref<NodeRole>('direct')
const filteredLandings = computed(() => landings.value.filter(value => value.node_role === category.value))
const draggedID = ref<number | null>(null)
const dropTargetID = ref<number | null>(null)
const reorderingID = ref<number | null>(null)
const loading = ref(true)
const submitting = ref(false)
const error = ref('')
const formOpen = ref(false)
const editingID = ref<number | null>(null)
const name = ref('')
const visibility = ref<LandingVisibility>('private')
const uri = ref('')
const detailOpen = ref(false)
const detailLoading = ref(false)
const detailError = ref('')
const selectedShare = ref<ExternalNodeShare | null>(null)
const copiedShareURI = ref(false)
const qrOpen = ref(false)
const qrURI = ref('')
const qrTitle = ref('')
const qrSubtitle = ref('')
let copiedResetTimer: ReturnType<typeof setTimeout> | null = null
let detailRequest = 0
const detailEditing = ref(false)
const selectedLanding = ref<LandingRecord | null>(null)

function resetForm() {
  editingID.value = null
  name.value = ''
  visibility.value = 'private'
  nodeRole.value = 'direct'
  uri.value = ''
}

function openCreate() {
  resetForm()
  error.value = ''
  formOpen.value = true
}

function populateEditForm(value: LandingRecord) {
  editingID.value = value.id
  name.value = value.name
  visibility.value = value.visibility
  nodeRole.value = value.node_role
  uri.value = ''
  error.value = ''
}

function openEdit(value: LandingRecord) {
  populateEditForm(value)
  formOpen.value = true
}

function startDetailEdit(value: LandingRecord) {
  populateEditForm(value)
  detailEditing.value = true
}

function cancelDetailEdit() {
  if (submitting.value) return
  detailEditing.value = false
  resetForm()
  error.value = ''
}

function closeForm() {
  if (submitting.value) return
  formOpen.value = false
  resetForm()
  error.value = ''
}

async function loadExternalNodes() {
  const response = await api<{ landings: LandingRecord[] }>('/api/landings')
  landings.value = response.landings
}

function clearCopiedState() {
  if (copiedResetTimer !== null) clearTimeout(copiedResetTimer)
  copiedResetTimer = null
  copiedShareURI.value = false
}

function setQRCodeOpen(show: boolean) {
  qrOpen.value = show
  if (!show) {
    qrURI.value = ''
    qrTitle.value = ''
    qrSubtitle.value = ''
  }
}

function setDetailOpen(show: boolean) {
  if (!show && detailEditing.value && submitting.value) return
  detailOpen.value = show
  if (!show) {
    detailRequest++
    detailLoading.value = false
    detailEditing.value = false
    detailError.value = ''
    selectedShare.value = null
    selectedLanding.value = null
    clearCopiedState()
    setQRCodeOpen(false)
  }
}

async function showExternalNode(value: LandingRecord) {
  const request = ++detailRequest
  setQRCodeOpen(false)
  clearCopiedState()
  selectedLanding.value = value
  selectedShare.value = null
  detailEditing.value = false
  detailError.value = ''
  detailLoading.value = true
  detailOpen.value = true
  try {
    const response = await api<ExternalNodeShare>(`/api/landings/${value.id}/share`)
    if (request === detailRequest) selectedShare.value = response
  } catch (reason) {
    if (request === detailRequest) detailError.value = reason instanceof Error ? reason.message : '无法加载外部节点链接'
  } finally {
    if (request === detailRequest) detailLoading.value = false
  }
}

async function copyExternalNodeURI() {
  if (!selectedShare.value) return
  detailError.value = ''
  try {
    await navigator.clipboard.writeText(selectedShare.value.uri)
    clearCopiedState()
    copiedShareURI.value = true
    copiedResetTimer = setTimeout(() => {
      copiedShareURI.value = false
      copiedResetTimer = null
    }, 2000)
  } catch {
    detailError.value = '复制链接失败，请手动复制'
  }
}

function showExternalNodeQRCode() {
  if (!selectedShare.value) return
  qrURI.value = selectedShare.value.uri
  qrTitle.value = selectedShare.value.landing.name
  qrSubtitle.value = `${landingProtocolLabel(selectedShare.value.landing.protocol)} · 外部节点`
  qrOpen.value = true
}

async function saveExternalNode() {
  submitting.value = true
  error.value = ''
  const wasDetailEditing = detailEditing.value
  const savedID = editingID.value
  try {
    const creating = savedID === null
    const payload = {
      name: name.value,
      visibility: visibility.value,
      node_role: nodeRole.value,
      ...((creating || uri.value.trim()) ? { uri: uri.value } : {}),
    }
    await api(creating ? '/api/landings' : `/api/landings/${savedID}`, {
      method: creating ? 'POST' : 'PATCH',
      body: JSON.stringify(payload),
    })
    formOpen.value = false
    detailEditing.value = false
    resetForm()
    await loadExternalNodes()
    if (wasDetailEditing && savedID !== null) {
      const updated = landings.value.find((item) => item.id === savedID)
      if (updated) await showExternalNode(updated)
    }
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '保存外部节点失败'
  } finally {
    submitting.value = false
  }
}

async function removeExternalNode(value: LandingRecord) {
  if (!window.confirm(`确定删除外部节点“${value.name}”吗？`)) return
  submitting.value = true
  error.value = ''
  try {
    await api(`/api/landings/${value.id}`, { method: 'DELETE' })
    await loadExternalNodes()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '删除外部节点失败'
  } finally {
    submitting.value = false
  }
}

watch(uri, (value) => {
  name.value = autofillExternalNodeName(name.value, value)
})

onMounted(async () => {
  try {
    await loadExternalNodes()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '无法加载外部节点'
  } finally {
    loading.value = false
  }
})

function startDrag(event: DragEvent, id: number) {
  if (reorderingID.value !== null || !event.dataTransfer) return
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
  if (draggedID.value === null || draggedID.value === id || reorderingID.value !== null) return
  event.preventDefault()
  dropTargetID.value = id
}

async function dropExternalNode(id: number) {
  const sourceID = draggedID.value
  endDrag()
  if (sourceID === null || reorderingID.value !== null) return
  if (!filteredLandings.value.some(row => row.id === sourceID) || !filteredLandings.value.some(row => row.id === id)) return
  const move = moveRow(landings.value, sourceID, id)
  if (!move) return
  reorderingID.value = sourceID
  error.value = ''
  try {
    await persistMove(move, (direction) => api(`/api/landings/${sourceID}/reorder`, {
      method: 'POST', body: JSON.stringify({ direction }),
    }), loadExternalNodes)
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '调整外部节点顺序失败'
  } finally {
    reorderingID.value = null
  }
}

watch(category, endDrag)

onUnmounted(() => {
  clearCopiedState()
  if (draggedID.value !== null) endDrag()
})
</script>

<template>
  <ErrorDialog v-model:message="error" />
  <ErrorDialog v-model:message="detailError" />
  <n-card class="external-node-card" title="外部节点" :bordered="true">
    <template #header-extra>
      <n-button type="primary" @click="openCreate">导入外部节点</n-button>
    </template>

    <div class="subscription-tabs" role="tablist" aria-label="外部节点用途">
      <n-button v-for="role in (['direct', 'landing'] as const)" :key="role" role="tab" :aria-selected="category === role" :type="category === role ? 'primary' : 'default'" :disabled="reorderingID !== null" @click="category = role">{{ nodeRoleLabel(role) }} {{ landings.filter(value => value.node_role === role).length }}</n-button>
    </div>
    <div v-if="loading" class="loading-row"><n-spin size="small" /><span>正在加载外部节点…</span></div>
    <n-empty v-else-if="filteredLandings.length === 0" description="当前没有外部节点" />
    <div v-else class="server-table-wrap">
      <table class="server-table external-node-table resizable-table">
        <colgroup>
          <col style="width: 42px" />
          <col :style="{ width: `${columnWidths.name}px` }" />
          <col :style="{ width: `${columnWidths.protocol}px` }" />
          <col :style="{ width: `${columnWidths.host}px` }" />
          <col :style="{ width: `${columnWidths.port}px` }" />
          <col :style="{ width: `${columnWidths.visibility}px` }" />
          <col :style="{ width: `${columnWidths.ownerStatus}px` }" />
          <col style="width: 136px" />
        </colgroup>
        <thead>
          <tr>
            <th class="reorder-cell" aria-label="排序"></th>
            <th class="resizable-th col-name">
              <span>名称</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'name' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'name')" @dblclick="resetWidth('name')"></span>
            </th>
            <th class="resizable-th">
              <span>协议</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'protocol' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'protocol')" @dblclick="resetWidth('protocol')"></span>
            </th>
            <th class="resizable-th">
              <span>地址</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'host' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'host')" @dblclick="resetWidth('host')"></span>
            </th>
            <th class="resizable-th">
              <span>端口</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'port' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'port')" @dblclick="resetWidth('port')"></span>
            </th>
            <th class="resizable-th">
              <span>可见性</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'visibility' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'visibility')" @dblclick="resetWidth('visibility')"></span>
            </th>
            <th class="resizable-th">
              <span>所有者状态</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'ownerStatus' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'ownerStatus')" @dblclick="resetWidth('ownerStatus')"></span>
            </th>
            <th>操作</th>
          </tr>
        </thead>
        <TransitionGroup :key="category" tag="tbody" name="table-row-order">
          <tr v-for="value in filteredLandings" :key="value.id" :class="{ 'row-dragging': draggedID === value.id, 'row-drop-target': dropTargetID === value.id }" @dragover="dragOver($event, value.id)" @dragleave="dropTargetID === value.id && (dropTargetID = null)" @drop.prevent="dropExternalNode(value.id)">
            <td class="reorder-cell">
              <span class="drag-handle" :class="{ 'drag-handle--disabled': reorderingID !== null }" :draggable="reorderingID === null" title="拖动排序" aria-label="拖动外部节点排序" @dragstart="startDrag($event, value.id)" @dragend="endDrag"><span></span><span></span><span></span></span>
            </td>
            <td class="resizable-cell col-name" :title="value.name">{{ value.name }}</td>
            <td class="resizable-cell">{{ landingProtocolLabel(value.protocol) }}</td>
            <td class="resizable-cell" :title="value.host">{{ value.host }}</td>
            <td class="resizable-cell">{{ value.port }}</td>
            <td class="resizable-cell"><n-tag :type="value.visibility === 'public' ? 'success' : 'default'" size="small">{{ landingVisibilityLabel(value.visibility) }}</n-tag></td>
            <td class="resizable-cell">{{ value.owned_by_me ? '我的节点' : '公开节点 · 仅所有者可编辑' }}</td>
            <td class="server-actions">
              <div class="server-action-buttons">
              <n-button size="small" secondary @click="showExternalNode(value)">查看</n-button>
              <n-button v-if="value.owned_by_me" size="small" type="error" secondary @click="removeExternalNode(value)">删除</n-button>
              </div>
            </td>
          </tr>
        </TransitionGroup>
      </table>
    </div>
  </n-card>

  <n-modal :show="formOpen" :mask-closable="!submitting" @update:show="(show) => !show && closeForm()">
    <n-card class="external-node-form-card" :title="editingID === null ? '导入外部节点' : '编辑外部节点'" :bordered="false" closable @close="closeForm">
      <form class="relay-form" @submit.prevent="saveExternalNode">
        <label>
          <span>{{ editingID === null ? '节点链接' : '替换节点链接（可选）' }}</span>
          <n-input v-model:value="uri" type="textarea" :autosize="{ minRows: 3 }" :placeholder="editingID === null ? 'vless://...、ss://... 或 socks5://用户名:密码@主机:端口' : '留空保持当前节点链接不变'" />
        </label>
        <label><span>名称</span><n-input v-model:value="name" maxlength="100" placeholder="可留空，将从链接名称自动读取" /></label>
        <label>
          <span>节点用途</span>
          <select v-model="nodeRole" class="settings-input"><option value="direct">直连节点</option><option value="landing">落地节点</option></select>
        </label>
        <label>
          <span>可见性</span>
          <select v-model="visibility" class="settings-input">
            <option value="private">私有（仅自己可见和使用）</option>
            <option value="public">公开（其他 Panel 用户可看到并作为中转目标使用）</option>
          </select>
        </label>
        <n-alert v-if="visibility === 'public'" type="warning">公开外部节点后，其他 Panel 用户可以查看、复制完整节点链接并生成二维码，支持的节点还可以作为中转目标；SOCKS5 不支持服务端中转。公开即意味着其他登录用户能够获得完整连接凭据。</n-alert>
        <div class="modal-actions">
          <n-button attr-type="button" @click="closeForm">取消</n-button>
          <n-button type="primary" attr-type="submit" :loading="submitting" :disabled="editingID === null && !uri.trim()">{{ editingID === null ? '导入' : '保存修改' }}</n-button>
        </div>
      </form>
    </n-card>
  </n-modal>

  <n-modal :show="detailOpen" :mask-closable="!detailLoading && (!detailEditing || !submitting)" @update:show="setDetailOpen">
    <n-card class="external-node-detail-card" :title="detailEditing ? '编辑外部节点' : '外部节点详情'" :bordered="false" closable @close="setDetailOpen(false)">
      <template #header-extra>
        <n-button v-if="!detailEditing && (selectedShare?.landing.owned_by_me || selectedLanding?.owned_by_me)" size="small" secondary @click="startDetailEdit(selectedShare?.landing ?? selectedLanding!)">编辑</n-button>
      </template>
      <form v-if="detailEditing" class="relay-form" @submit.prevent="saveExternalNode">
        <label>
          <span>替换节点链接（可选）</span>
          <n-input v-model:value="uri" type="textarea" :autosize="{ minRows: 3 }" placeholder="留空保持当前节点链接不变" />
        </label>
        <label><span>名称</span><n-input v-model:value="name" maxlength="100" placeholder="可留空，将从链接名称自动读取" /></label>
        <label>
          <span>节点用途</span>
          <select v-model="nodeRole" class="settings-input"><option value="direct">直连节点</option><option value="landing">落地节点</option></select>
        </label>
        <label>
          <span>可见性</span>
          <select v-model="visibility" class="settings-input">
            <option value="private">私有（仅自己可见和使用）</option>
            <option value="public">公开（其他 Panel 用户可看到并作为中转目标使用）</option>
          </select>
        </label>
        <n-alert v-if="visibility === 'public'" type="warning">公开外部节点后，其他 Panel 用户可以查看、复制完整节点链接并生成二维码，支持的节点还可以作为中转目标；SOCKS5 不支持服务端中转。公开即意味着其他登录用户能够获得完整连接凭据。</n-alert>
        <div class="modal-actions">
          <n-button size="small" secondary attr-type="button" :disabled="submitting" @click="cancelDetailEdit">取消</n-button>
          <n-button size="small" type="primary" attr-type="submit" :loading="submitting">保存修改</n-button>
        </div>
      </form>
      <template v-else>
        <div v-if="detailLoading" class="loading-row"><n-spin size="small" /><span>正在加载外部节点链接…</span></div>
        <template v-if="selectedShare">
          <section class="server-detail-section server-detail-section--wide">
            <dl class="server-details server-details--two-col">
              <div><dt>名称</dt><dd>{{ selectedShare.landing.name }}</dd></div>
              <div><dt>节点用途</dt><dd>{{ nodeRoleLabel(selectedShare.landing.node_role) }}</dd></div>
              <div><dt>协议</dt><dd>{{ landingProtocolLabel(selectedShare.landing.protocol) }}</dd></div>
              <div><dt>地址</dt><dd>{{ relayEndpointLabel(selectedShare.landing.host, selectedShare.landing.port) }}</dd></div>
              <div><dt>可见性</dt><dd>{{ landingVisibilityLabel(selectedShare.landing.visibility) }}</dd></div>
            </dl>
          </section>
          <section class="server-detail-section server-detail-section--wide">
            <div class="section-heading server-section-header">
              <h3 class="system-info-title">节点链接</h3>
            </div>
            <n-input :value="selectedShare.uri" type="textarea" readonly :autosize="{ minRows: 3 }" />
            <div class="modal-actions">
              <n-button size="small" secondary @click="showExternalNodeQRCode">二维码</n-button>
              <n-button size="small" type="primary" @click="copyExternalNodeURI">{{ copiedShareURI ? '链接已复制' : '复制节点链接' }}</n-button>
            </div>
          </section>
          <div class="modal-actions">
            <n-button size="small" secondary @click="setDetailOpen(false)">关闭</n-button>
          </div>
        </template>
        <div v-else-if="!detailLoading" class="modal-actions"><n-button size="small" secondary @click="setDetailOpen(false)">关闭</n-button></div>
      </template>
    </n-card>
  </n-modal>

  <QRCodeModal :show="qrOpen" :uri="qrURI" :title="qrTitle" :subtitle="qrSubtitle" @update:show="setQRCodeOpen" />
</template>

<style scoped>
.external-node-card {
  margin-top: 20px;
}

.external-node-alert {
  margin-bottom: 16px;
}

.external-node-table {
  min-width: 800px;
}

.external-node-form-card,
.external-node-detail-card {
  width: min(640px, calc(100vw - 32px));
  max-height: calc(100vh - 48px);
  overflow: auto;
}

@media (max-width: 720px) {
  .external-node-form-card,
  .external-node-detail-card {
    width: calc(100vw - 24px);
  }
}
</style>
