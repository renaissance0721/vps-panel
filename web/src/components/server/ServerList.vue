<script setup lang="ts">
import ErrorDialog from '../ErrorDialog.vue'
import {
  onUnmounted, computed, watch,
  ref,
  toRefs,
} from 'vue'
import {
  NCard,
  NEmpty,
  NButton,
  NTag,
} from 'naive-ui'
import type {
  ServersViewState,
} from '../../composables/useServers'
import { beginDragPreview, endDragPreview } from '../../drag'
import type { ServerCategory } from '../../types/server'
import ServerCategoryFilter from './ServerCategoryFilter.vue'
import ServerCategoryTags from './ServerCategoryTags.vue'

type ActiveColumnKey = 'name' | 'tags' | 'owner' | 'status' | 'traffic' | 'expiration'
type ArchivedColumnKey = 'name' | 'owner' | 'archivedAt' | 'createdAt'

type ColumnSpec = { defaultWidth: number; minWidth: number; maxWidth: number }

const ACTIVE_COLUMN_SPECS: Record<ActiveColumnKey, ColumnSpec> = {
  name: { defaultWidth: 210, minWidth: 140, maxWidth: 420 },
  tags: { defaultWidth: 240, minWidth: 176, maxWidth: 460 },
  owner: { defaultWidth: 108, minWidth: 76, maxWidth: 220 },
  status: { defaultWidth: 172, minWidth: 120, maxWidth: 340 },
  traffic: { defaultWidth: 132, minWidth: 96, maxWidth: 240 },
  expiration: { defaultWidth: 144, minWidth: 108, maxWidth: 260 },
}

const ARCHIVED_COLUMN_SPECS: Record<ArchivedColumnKey, ColumnSpec> = {
  name: { defaultWidth: 240, minWidth: 140, maxWidth: 420 },
  owner: { defaultWidth: 116, minWidth: 76, maxWidth: 220 },
  archivedAt: { defaultWidth: 180, minWidth: 130, maxWidth: 300 },
  createdAt: { defaultWidth: 180, minWidth: 130, maxWidth: 300 },
}

const ACTIVE_WIDTHS_STORAGE_KEY = 'vps-panel:server-table-widths:v1'
const ARCHIVED_WIDTHS_STORAGE_KEY = 'vps-panel:archived-server-table-widths:v1'

function clampWidth(value: number, spec: ColumnSpec): number {
  return Math.round(Math.min(spec.maxWidth, Math.max(spec.minWidth, value)))
}

function loadColumnWidths<K extends string>(storageKey: string, specs: Record<K, ColumnSpec>): Record<K, number> {
  const result = {} as Record<K, number>
  for (const key of Object.keys(specs) as K[]) {
    result[key] = specs[key].defaultWidth
  }
  if (typeof window === 'undefined' || !window.localStorage) return result
  try {
    const raw = window.localStorage.getItem(storageKey)
    if (!raw) return result
    const parsed = JSON.parse(raw) as Record<string, unknown>
    for (const key of Object.keys(specs) as K[]) {
      const value = parsed?.[key]
      if (typeof value === 'number' && Number.isFinite(value)) {
        result[key] = clampWidth(value, specs[key])
      }
    }
  } catch {
    // Ignore malformed stored column widths.
  }
  return result
}

function saveColumnWidths(storageKey: string, widths: Record<string, number>) {
  if (typeof window === 'undefined' || !window.localStorage) return
  try {
    window.localStorage.setItem(storageKey, JSON.stringify(widths))
  } catch {
    // Ignore storage quota or private-mode errors.
  }
}

const props = withDefaults(defineProps<{
  categories?: ServerCategory[]
  model: Pick<ServersViewState,
    | 'serverListMode'
    | 'servers'
    | 'serverReorderingID'
    | 'openCreateServerModal'
    | 'reorderServer'
    | 'visibilityLabel'
    | 'statusType'
    | 'statusLabel'
    | 'trafficWarningLevel'
    | 'trafficUsageLabel'
    | 'formatServerExpiration'
    | 'renewalPeriodLabel'
    | 'submitting'
    | 'viewServer'
    | 'archiveServer'
    | 'archivedServers'
    | 'formatTime'
  >
}>(), { categories: () => [] })
const {
  serverListMode,
  servers,
  serverReorderingID,
  openCreateServerModal,
  reorderServer,
  visibilityLabel,
  statusType,
  statusLabel,
  trafficWarningLevel,
  trafficUsageLabel,
  formatServerExpiration,
  renewalPeriodLabel,
  submitting,
  viewServer,
  archiveServer,
  archivedServers,
  formatTime,
} = toRefs(props.model)
const draggedID = ref<number | null>(null)
const dropTargetID = ref<number | null>(null)
const draggedArchived = ref(false)
const selectedError = ref('')
const categoryFilter = ref<number | 'all' | 'uncategorized'>('all')
const filteredServers = computed(() => servers.value.filter(server => categoryFilter.value === 'all' || (categoryFilter.value === 'uncategorized' ? !(server.category_ids ?? []).length : (server.category_ids ?? []).includes(categoryFilter.value))))
watch(categoryFilter, () => { if (draggedID.value !== null) endDrag() })

const activeColumnWidths = ref<Record<ActiveColumnKey, number>>(
  loadColumnWidths(ACTIVE_WIDTHS_STORAGE_KEY, ACTIVE_COLUMN_SPECS),
)
const archivedColumnWidths = ref<Record<ArchivedColumnKey, number>>(
  loadColumnWidths(ARCHIVED_WIDTHS_STORAGE_KEY, ARCHIVED_COLUMN_SPECS),
)
const resizingColumn = ref<string | null>(null)

let activeResizeCleanup: (() => void) | null = null

function stopColumnResize() {
  if (activeResizeCleanup) {
    activeResizeCleanup()
    activeResizeCleanup = null
  }
  resizingColumn.value = null
}

function startColumnResize(
  event: PointerEvent,
  table: 'active' | 'archived',
  key: ActiveColumnKey | ArchivedColumnKey,
) {
  if (event.button !== 0 || typeof window === 'undefined') return
  event.preventDefault()
  event.stopPropagation()
  stopColumnResize()

  const startX = event.clientX
  const isArchived = table === 'archived'
  const spec = isArchived
    ? ARCHIVED_COLUMN_SPECS[key as ArchivedColumnKey]
    : ACTIVE_COLUMN_SPECS[key as ActiveColumnKey]
  const startWidth = isArchived
    ? archivedColumnWidths.value[key as ArchivedColumnKey]
    : activeColumnWidths.value[key as ActiveColumnKey]

  resizingColumn.value = `${table}:${key}`
  const previousCursor = document.body.style.cursor
  const previousUserSelect = document.body.style.userSelect
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'

  const onMove = (moveEvent: PointerEvent) => {
    const nextWidth = clampWidth(startWidth + (moveEvent.clientX - startX), spec)
    if (isArchived) {
      archivedColumnWidths.value = { ...archivedColumnWidths.value, [key]: nextWidth }
    } else {
      activeColumnWidths.value = { ...activeColumnWidths.value, [key]: nextWidth }
    }
  }

  const onEnd = () => {
    saveColumnWidths(
      isArchived ? ARCHIVED_WIDTHS_STORAGE_KEY : ACTIVE_WIDTHS_STORAGE_KEY,
      isArchived ? archivedColumnWidths.value : activeColumnWidths.value,
    )
    stopColumnResize()
  }

  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onEnd)
  window.addEventListener('pointercancel', onEnd)

  activeResizeCleanup = () => {
    window.removeEventListener('pointermove', onMove)
    window.removeEventListener('pointerup', onEnd)
    window.removeEventListener('pointercancel', onEnd)
    document.body.style.cursor = previousCursor
    document.body.style.userSelect = previousUserSelect
  }
}

function resetColumnWidth(table: 'active' | 'archived', key: ActiveColumnKey | ArchivedColumnKey) {
  if (table === 'archived') {
    const columnKey = key as ArchivedColumnKey
    archivedColumnWidths.value = { ...archivedColumnWidths.value, [columnKey]: ARCHIVED_COLUMN_SPECS[columnKey].defaultWidth }
    saveColumnWidths(ARCHIVED_WIDTHS_STORAGE_KEY, archivedColumnWidths.value)
  } else {
    const columnKey = key as ActiveColumnKey
    activeColumnWidths.value = { ...activeColumnWidths.value, [columnKey]: ACTIVE_COLUMN_SPECS[columnKey].defaultWidth }
    saveColumnWidths(ACTIVE_WIDTHS_STORAGE_KEY, activeColumnWidths.value)
  }
}

function startDrag(event: DragEvent, id: number, archived: boolean) {
  if ((!archived && categoryFilter.value !== 'all') || serverReorderingID.value !== null || !event.dataTransfer) return
  const source = (event.currentTarget as HTMLElement | null)?.closest('tr') as HTMLElement | null
  if (!source || !beginDragPreview(event, source, String(id))) return
  draggedID.value = id
  draggedArchived.value = archived
}

function endDrag() {
  endDragPreview()
  draggedID.value = null
  dropTargetID.value = null
}

function dragOver(event: DragEvent, id: number, archived: boolean) {
  if (draggedID.value === null || draggedArchived.value !== archived || draggedID.value === id) return
  event.preventDefault()
  dropTargetID.value = id
}

async function dropServer(id: number, archived: boolean) {
  const sourceID = draggedID.value
  if (sourceID === null || draggedArchived.value !== archived) return
  const source = (archived ? archivedServers.value : servers.value).find((row) => row.id === sourceID)
  endDrag()
  if (source) await reorderServer.value(source, id)
}
onUnmounted(() => {
  if (draggedID.value !== null) endDrag()
  stopColumnResize()
})
</script>

<template>
<ErrorDialog v-model:message="selectedError" />
<n-card v-if="serverListMode === 'active'" :bordered="true">
      <template #header>正常服务器</template>
      <template #header-extra>
        <n-button type="primary" size="small" :disabled="submitting" @click="openCreateServerModal">新增服务器</n-button>
      </template>
            <ServerCategoryFilter v-model="categoryFilter" :categories="categories" :servers="servers" />
            <n-empty v-if="servers.length === 0" description="当前没有服务器" />
            <n-empty v-else-if="filteredServers.length === 0" description="没有匹配的服务器" />
            <div v-else class="server-table-wrap">
              <table class="server-table server-list-table">
                <colgroup>
                  <col style="width: 36px" />
                  <col :style="{ width: `${activeColumnWidths.name}px` }" />
                  <col :style="{ width: `${activeColumnWidths.tags}px` }" />
                  <col :style="{ width: `${activeColumnWidths.owner}px` }" />
                  <col :style="{ width: `${activeColumnWidths.status}px` }" />
                  <col :style="{ width: `${activeColumnWidths.traffic}px` }" />
                  <col :style="{ width: `${activeColumnWidths.expiration}px` }" />
                  <col style="width: 124px" />
                </colgroup>
                <thead>
                  <tr>
                    <th class="reorder-cell" aria-label="排序"></th>
                    <th class="resizable-th">
                      <span>名称</span>
                      <span
                        class="col-resizer"
                        :class="{ 'col-resizer--active': resizingColumn === 'active:name' }"
                        title="拖动调整列宽，双击恢复默认"
                        @pointerdown="startColumnResize($event, 'active', 'name')"
                        @dblclick="resetColumnWidth('active', 'name')"
                      ></span>
                    </th>
                    <th class="resizable-th">
                      <span>标签</span>
                      <span
                        class="col-resizer"
                        :class="{ 'col-resizer--active': resizingColumn === 'active:tags' }"
                        title="拖动调整列宽，双击恢复默认"
                        @pointerdown="startColumnResize($event, 'active', 'tags')"
                        @dblclick="resetColumnWidth('active', 'tags')"
                      ></span>
                    </th>
                    <th class="resizable-th">
                      <span>所有者</span>
                      <span
                        class="col-resizer"
                        :class="{ 'col-resizer--active': resizingColumn === 'active:owner' }"
                        title="拖动调整列宽，双击恢复默认"
                        @pointerdown="startColumnResize($event, 'active', 'owner')"
                        @dblclick="resetColumnWidth('active', 'owner')"
                      ></span>
                    </th>
                    <th class="resizable-th">
                      <span>状态</span>
                      <span
                        class="col-resizer"
                        :class="{ 'col-resizer--active': resizingColumn === 'active:status' }"
                        title="拖动调整列宽，双击恢复默认"
                        @pointerdown="startColumnResize($event, 'active', 'status')"
                        @dblclick="resetColumnWidth('active', 'status')"
                      ></span>
                    </th>
                    <th class="resizable-th">
                      <span>本周期流量</span>
                      <span
                        class="col-resizer"
                        :class="{ 'col-resizer--active': resizingColumn === 'active:traffic' }"
                        title="拖动调整列宽，双击恢复默认"
                        @pointerdown="startColumnResize($event, 'active', 'traffic')"
                        @dblclick="resetColumnWidth('active', 'traffic')"
                      ></span>
                    </th>
                    <th class="resizable-th">
                      <span>到期时间</span>
                      <span
                        class="col-resizer"
                        :class="{ 'col-resizer--active': resizingColumn === 'active:expiration' }"
                        title="拖动调整列宽，双击恢复默认"
                        @pointerdown="startColumnResize($event, 'active', 'expiration')"
                        @dblclick="resetColumnWidth('active', 'expiration')"
                      ></span>
                    </th>
                    <th>操作</th>
                  </tr>
                </thead>
                <TransitionGroup tag="tbody" name="table-row-order">
                  <tr v-for="value in filteredServers" :key="value.id" :class="{ 'row-dragging': draggedID === value.id, 'row-drop-target': dropTargetID === value.id }" @dragover="dragOver($event, value.id, false)" @dragleave="dropTargetID === value.id && (dropTargetID = null)" @drop.prevent="dropServer(value.id, false)">
                    <td class="reorder-cell">
                      <span class="drag-handle" :class="{ 'drag-handle--disabled': serverReorderingID !== null || categoryFilter !== 'all' }" :draggable="serverReorderingID === null && categoryFilter === 'all'" :title="categoryFilter === 'all' ? '拖动排序' : '请先选择全部分类后排序'" @dragstart="startDrag($event, value.id, false)" @dragend="endDrag"><span></span><span></span><span></span></span>
                    </td>
                    <td class="server-list-cell">
                      <div class="server-name-cell">
                        <span class="server-name-text" :title="value.name">{{ value.name }}</span>
                        <n-tag :type="value.visibility === 'private' ? 'warning' : 'default'" size="small">
                          {{ visibilityLabel(value.visibility) }}
                        </n-tag>
                      </div>
                      <small v-if="value.bound_domain_ipv4" class="secondary-text server-bound-domain" :title="value.bound_domain_ipv4">v4 · {{ value.bound_domain_ipv4 }}</small>
                      <small v-if="value.bound_domain_ipv6" class="secondary-text server-bound-domain" :title="value.bound_domain_ipv6">v6 · {{ value.bound_domain_ipv6 }}</small>
                    </td>
                    <td class="server-list-cell server-tags-cell">
                      <ServerCategoryTags :ids="value.category_ids" :categories="categories" :limit="3" grid empty-text="—" />
                    </td>
                    <td class="server-list-cell" :title="value.owner_username || '—'">{{ value.owner_username || '—' }}</td>
                    <td class="server-list-cell">
                      <div class="server-status-tags">
                        <n-tag :type="statusType(value.status)" size="small">
                          {{ statusLabel(value.status) }}
                        </n-tag>
                        <n-tag v-if="value.agent_config_sync_status === 'success'" type="success" size="small">
                          已应用
                        </n-tag>
                        <n-tag v-else-if="value.agent_config_sync_status === 'pending'" type="warning" size="small">
                          同步中
                        </n-tag>
                        <n-tag
                          v-else-if="value.agent_config_sync_status === 'failed'"
                          type="error"
                          size="small"
                          :title="value.agent_config_sync_error"
                        >
                          应用失败
                        </n-tag>
                        <n-button v-if="value.agent_config_sync_status === 'failed' && value.agent_config_sync_error" size="tiny" text type="error" @click="selectedError = value.agent_config_sync_error">查看报错</n-button>
                        <n-tag v-if="value.decommission_status === 'pending'" type="warning" size="small">
                          {{ value.status === 'offline' ? '等待 Agent 上线清理' : '正在删除' }}
                        </n-tag>
                        <n-tag v-else-if="value.decommission_status === 'failed'" type="error" size="small">
                          删除失败
                        </n-tag>
                        <n-tag
                          v-if="trafficWarningLevel(value.traffic_used_bytes, value.monthly_traffic_limit_bytes) === 'warning'"
                          type="warning"
                          size="small"
                        >
                          流量预警
                        </n-tag>
                        <n-tag
                          v-else-if="trafficWarningLevel(value.traffic_used_bytes, value.monthly_traffic_limit_bytes) === 'exhausted'"
                          type="error"
                          size="small"
                        >
                          流量已用完
                        </n-tag>
                      </div>
                    </td>
                    <td class="server-list-cell" :title="trafficUsageLabel(value)">{{ trafficUsageLabel(value) }}</td>
                    <td class="server-list-cell">
                      <div>{{ formatServerExpiration(value.expires_at) }}</div>
                      <small v-if="value.expires_at && value.renewal_period_months" class="secondary-text">
                        {{ renewalPeriodLabel(value.renewal_period_months) }}<template v-if="value.auto_renew"> · 自动续费</template>
                      </small>
                    </td>
                    <td class="server-actions">
                      <div class="server-action-buttons">
                      <n-button
                        size="small"
                        secondary
                        :disabled="submitting"
                        @click="viewServer(value)"
                      >
                        查看
                      </n-button>
                      <n-button
                        size="small"
                        type="error"
                        secondary
                        :disabled="submitting || !!value.decommission_status"
                        @click="archiveServer(value)"
                      >
                        {{ value.decommission_status ? '删除中' : '删除' }}
                      </n-button>
                      </div>
                    </td>
                  </tr>
                </TransitionGroup>
              </table>
            </div>
          </n-card>

          <n-card v-if="serverListMode === 'archived'" title="已移除服务器" :bordered="true">
            <n-empty v-if="archivedServers.length === 0" description="当前没有已移除服务器" />
            <div v-else class="server-table-wrap">
              <table class="server-table server-list-table">
                <colgroup>
                  <col style="width: 36px" />
                  <col :style="{ width: `${archivedColumnWidths.name}px` }" />
                  <col :style="{ width: `${archivedColumnWidths.owner}px` }" />
                  <col :style="{ width: `${archivedColumnWidths.archivedAt}px` }" />
                  <col :style="{ width: `${archivedColumnWidths.createdAt}px` }" />
                  <col style="width: 92px" />
                </colgroup>
                <thead>
                  <tr>
                    <th class="reorder-cell" aria-label="排序"></th>
                    <th class="resizable-th">
                      <span>名称</span>
                      <span
                        class="col-resizer"
                        :class="{ 'col-resizer--active': resizingColumn === 'archived:name' }"
                        title="拖动调整列宽，双击恢复默认"
                        @pointerdown="startColumnResize($event, 'archived', 'name')"
                        @dblclick="resetColumnWidth('archived', 'name')"
                      ></span>
                    </th>
                    <th class="resizable-th">
                      <span>所有者</span>
                      <span
                        class="col-resizer"
                        :class="{ 'col-resizer--active': resizingColumn === 'archived:owner' }"
                        title="拖动调整列宽，双击恢复默认"
                        @pointerdown="startColumnResize($event, 'archived', 'owner')"
                        @dblclick="resetColumnWidth('archived', 'owner')"
                      ></span>
                    </th>
                    <th class="resizable-th">
                      <span>移除时间</span>
                      <span
                        class="col-resizer"
                        :class="{ 'col-resizer--active': resizingColumn === 'archived:archivedAt' }"
                        title="拖动调整列宽，双击恢复默认"
                        @pointerdown="startColumnResize($event, 'archived', 'archivedAt')"
                        @dblclick="resetColumnWidth('archived', 'archivedAt')"
                      ></span>
                    </th>
                    <th class="resizable-th">
                      <span>创建时间</span>
                      <span
                        class="col-resizer"
                        :class="{ 'col-resizer--active': resizingColumn === 'archived:createdAt' }"
                        title="拖动调整列宽，双击恢复默认"
                        @pointerdown="startColumnResize($event, 'archived', 'createdAt')"
                        @dblclick="resetColumnWidth('archived', 'createdAt')"
                      ></span>
                    </th>
                    <th>操作</th>
                  </tr>
                </thead>
                <TransitionGroup tag="tbody" name="table-row-order">
                  <tr v-for="value in archivedServers" :key="value.id" :class="{ 'row-dragging': draggedID === value.id, 'row-drop-target': dropTargetID === value.id }" @dragover="dragOver($event, value.id, true)" @dragleave="dropTargetID === value.id && (dropTargetID = null)" @drop.prevent="dropServer(value.id, true)">
                    <td class="reorder-cell">
                      <span class="drag-handle" :class="{ 'drag-handle--disabled': serverReorderingID !== null }" :draggable="serverReorderingID === null" title="拖动排序" @dragstart="startDrag($event, value.id, true)" @dragend="endDrag"><span></span><span></span><span></span></span>
                    </td>
                    <td class="server-list-cell">
                      <div class="server-name-cell">
                        <span class="server-name-text" :title="value.name">{{ value.name }}</span>
                        <n-tag :type="value.visibility === 'private' ? 'warning' : 'default'" size="small">
                          {{ visibilityLabel(value.visibility) }}
                        </n-tag>
                      </div>
                      <small v-if="value.bound_domain_ipv4" class="secondary-text server-bound-domain" :title="value.bound_domain_ipv4">v4 · {{ value.bound_domain_ipv4 }}</small>
                      <small v-if="value.bound_domain_ipv6" class="secondary-text server-bound-domain" :title="value.bound_domain_ipv6">v6 · {{ value.bound_domain_ipv6 }}</small>
                    </td>
                    <td class="server-list-cell" :title="value.owner_username || '—'">{{ value.owner_username || '—' }}</td>
                    <td class="server-list-cell">{{ value.archived_at ? formatTime(value.archived_at) : '—' }}</td>
                    <td class="server-list-cell">{{ formatTime(value.created_at) }}</td>
                    <td class="server-actions">
                      <div class="server-action-buttons">
                      <n-button
                        size="small"
                        secondary
                        :disabled="submitting"
                        @click="viewServer(value)"
                      >
                        查看
                      </n-button>
                      </div>
                    </td>
                  </tr>
                </TransitionGroup>
              </table>
            </div>
          </n-card>
</template>
