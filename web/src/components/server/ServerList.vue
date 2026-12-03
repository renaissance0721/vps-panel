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
              <table class="server-table server-list-table fixed-list-table">
                <colgroup>
                  <col style="width: 36px" />
                  <col style="width: 21%" />
                  <col style="width: 25%" />
                  <col style="width: 18%" />
                  <col style="width: 14%" />
                  <col style="width: 14%" />
                  <col style="width: 124px" />
                </colgroup>
                <thead>
                  <tr>
                    <th class="reorder-cell" aria-label="排序"></th>
                    <th class="col-name">名称</th>
                    <th>标签</th>
                    <th>状态</th>
                    <th>本周期流量</th>
                    <th>到期时间</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <TransitionGroup :key="categoryFilter" tag="tbody" name="table-row-order">
                  <tr v-for="value in filteredServers" :key="value.id" :class="{ 'row-dragging': draggedID === value.id, 'row-drop-target': dropTargetID === value.id }" @dragover="dragOver($event, value.id, false)" @dragleave="dropTargetID === value.id && (dropTargetID = null)" @drop.prevent="dropServer(value.id, false)">
                    <td class="reorder-cell">
                      <span class="drag-handle" :class="{ 'drag-handle--disabled': serverReorderingID !== null || categoryFilter !== 'all' }" :draggable="serverReorderingID === null && categoryFilter === 'all'" :title="categoryFilter === 'all' ? '拖动排序' : '请先选择全部分类后排序'" @dragstart="startDrag($event, value.id, false)" @dragend="endDrag"><span></span><span></span><span></span></span>
                    </td>
                    <td class="server-list-cell col-name">
                      <div class="server-name-cell">
                        <span class="server-name-text" :title="value.name">{{ value.name }}</span>
                      </div>
                      <small v-if="value.bound_domain_ipv4" class="secondary-text server-bound-domain" :title="value.bound_domain_ipv4">v4 · {{ value.bound_domain_ipv4 }}</small>
                      <small v-if="value.bound_domain_ipv6" class="secondary-text server-bound-domain" :title="value.bound_domain_ipv6">v6 · {{ value.bound_domain_ipv6 }}</small>
                    </td>
                    <td class="server-list-cell server-tags-cell">
                      <ServerCategoryTags :ids="value.category_ids" :categories="categories" :limit="4" grid empty-text="—" />
                    </td>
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
              <table class="server-table server-list-table fixed-list-table">
                <colgroup>
                  <col style="width: 36px" />
                  <col style="width: 36%" />
                  <col style="width: 28%" />
                  <col style="width: 28%" />
                  <col style="width: 92px" />
                </colgroup>
                <thead>
                  <tr>
                    <th class="reorder-cell" aria-label="排序"></th>
                    <th class="col-name">名称</th>
                    <th>移除时间</th>
                    <th>创建时间</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <TransitionGroup tag="tbody" name="table-row-order">
                  <tr v-for="value in archivedServers" :key="value.id" :class="{ 'row-dragging': draggedID === value.id, 'row-drop-target': dropTargetID === value.id }" @dragover="dragOver($event, value.id, true)" @dragleave="dropTargetID === value.id && (dropTargetID = null)" @drop.prevent="dropServer(value.id, true)">
                    <td class="reorder-cell">
                      <span class="drag-handle" :class="{ 'drag-handle--disabled': serverReorderingID !== null }" :draggable="serverReorderingID === null" title="拖动排序" @dragstart="startDrag($event, value.id, true)" @dragend="endDrag"><span></span><span></span><span></span></span>
                    </td>
                    <td class="server-list-cell col-name">
                      <div class="server-name-cell">
                        <span class="server-name-text" :title="value.name">{{ value.name }}</span>
                      </div>
                      <small v-if="value.bound_domain_ipv4" class="secondary-text server-bound-domain" :title="value.bound_domain_ipv4">v4 · {{ value.bound_domain_ipv4 }}</small>
                      <small v-if="value.bound_domain_ipv6" class="secondary-text server-bound-domain" :title="value.bound_domain_ipv6">v6 · {{ value.bound_domain_ipv6 }}</small>
                    </td>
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
