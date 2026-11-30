<script setup lang="ts">
import ErrorDialog from '../components/ErrorDialog.vue'
import CountryFlag from '../components/common/CountryFlag.vue'
import { computed, onUnmounted, ref } from 'vue'
import { NAlert, NButton, NSelect } from 'naive-ui'
import { api } from '../api/client'
import { countryOptions, effectiveCountryCode, filterCountry } from '../country'
import { beginDragPreview, endDragPreview } from '../drag'
import {
  DEFAULT_COUNTRY_ORDER,
  countryDisplayName,
  loadCountryOrder,
  planReorderSteps,
  saveCountryOrder,
  sortIDsByCountry,
  sortIDsByName,
  sortServerIDsByExpiration,
  sortServerIDsByTraffic,
  type SortCriterion,
  type SortDirection,
  type SortTarget,
} from '../batchSort'
import type { ServerRecord } from '../types/server'
import type { ProxyRecord } from '../types/proxy'

type RelaySummary = {
  id: number
  name: string
  server_id: number
  target_type: 'proxy' | 'landing' | 'manual'
  target_proxy_id: number | null
  subscription_published: boolean
}

type PublishedNodeSummary = {
  id: number
  name: string
  target_server_id: number
  source_server_id: number | null
}

const props = defineProps<{ servers: ServerRecord[] }>()
const emit = defineEmits<{ sorted: [] }>()

const criterion = ref<SortCriterion>('country')
const direction = ref<SortDirection>('asc')
const countryOrder = ref<string[]>(loadCountryOrder())
const addCountryCode = ref<string | null>(null)
const selectedTargets = ref<SortTarget[]>(['servers', 'proxies', 'relays', 'published_nodes'])

const sorting = ref(false)
const progressText = ref('')
const error = ref('')
const success = ref('')

const draggedCode = ref<string | null>(null)
const dropTargetCode = ref<string | null>(null)

const serverOnlyCriterion = computed(() => criterion.value === 'expiration' || criterion.value === 'traffic')

const availableCountryOptions = computed(() => {
  const chosen = new Set(countryOrder.value)
  return countryOptions.filter((option) => !chosen.has(option.value))
})

const currentServerCountries = computed(() => {
  const codes: string[] = []
  const seen = new Set<string>()
  for (const server of props.servers) {
    const code = effectiveCountryCode(server)
    if (code && !seen.has(code)) {
      seen.add(code)
      codes.push(code)
    }
  }
  return codes
})

const missingCurrentCountries = computed(() => {
  const chosen = new Set(countryOrder.value)
  return currentServerCountries.value.filter((code) => !chosen.has(code))
})

const effectiveTargets = computed<SortTarget[]>(() => (
  serverOnlyCriterion.value
    ? selectedTargets.value.filter((target) => target === 'servers')
    : selectedTargets.value
))

const criterionOptions: Array<{ value: SortCriterion; label: string; desc: string }> = [
  { value: 'country', label: '按国家 / 地区', desc: '按下方自定义国家顺序排列，同地区内按名称自然排序' },
  { value: 'name', label: '按名称', desc: '按中英文与数字自然顺序排列（如 02 排在 10 前）' },
  { value: 'expiration', label: '按到期时间', desc: '仅作用于服务器，无到期限制排最后' },
  { value: 'traffic', label: '按流量使用', desc: '仅作用于服务器，按已用比例与已用字节排列' },
]

const targetOptions: Array<{ value: SortTarget; label: string }> = [
  { value: 'servers', label: '服务器' },
  { value: 'proxies', label: '受管代理节点' },
  { value: 'relays', label: '本地中转' },
  { value: 'published_nodes', label: '订阅发布节点' },
]

function selectCriterion(next: SortCriterion) {
  criterion.value = next
  if (next === 'traffic') direction.value = 'desc'
  else if (next === 'expiration' || next === 'name') direction.value = 'asc'
  if ((next === 'expiration' || next === 'traffic') && !selectedTargets.value.includes('servers')) {
    selectedTargets.value = [...selectedTargets.value, 'servers']
  }
}

function toggleTarget(target: SortTarget, checked: boolean) {
  if (checked) {
    if (!selectedTargets.value.includes(target)) selectedTargets.value = [...selectedTargets.value, target]
  } else {
    selectedTargets.value = selectedTargets.value.filter((item) => item !== target)
  }
}

function updateCountryOrder(next: string[]) {
  countryOrder.value = saveCountryOrder(next)
}

function onAddCountry(code: string | null) {
  if (!code) return
  updateCountryOrder([...countryOrder.value, code])
  addCountryCode.value = null
}

function appendCurrentCountries() {
  if (!missingCurrentCountries.value.length) return
  updateCountryOrder([...countryOrder.value, ...missingCurrentCountries.value])
}

function resetCountryOrder() {
  updateCountryOrder(DEFAULT_COUNTRY_ORDER)
}

function clearCountryOrder() {
  updateCountryOrder([])
}

function removeCountry(code: string) {
  updateCountryOrder(countryOrder.value.filter((item) => item !== code))
}

function moveCountry(index: number, delta: -1 | 1) {
  const nextIndex = index + delta
  if (nextIndex < 0 || nextIndex >= countryOrder.value.length) return
  const next = [...countryOrder.value]
  ;[next[index], next[nextIndex]] = [next[nextIndex]!, next[index]!]
  updateCountryOrder(next)
}

function startCountryDrag(event: DragEvent, code: string) {
  if (sorting.value || !event.dataTransfer) return
  const source = (event.currentTarget as HTMLElement | null)?.closest('.sort-country-item') as HTMLElement | null
  if (!source || !beginDragPreview(event, source, code)) return
  draggedCode.value = code
}

function endCountryDrag() {
  endDragPreview()
  draggedCode.value = null
  dropTargetCode.value = null
}

function dragOverCountry(event: DragEvent, code: string) {
  if (draggedCode.value === null || draggedCode.value === code) return
  event.preventDefault()
  dropTargetCode.value = code
}

function dropCountry(targetCode: string) {
  const sourceCode = draggedCode.value
  endCountryDrag()
  if (!sourceCode || sourceCode === targetCode) return
  const next = [...countryOrder.value]
  const from = next.indexOf(sourceCode)
  const to = next.indexOf(targetCode)
  if (from < 0 || to < 0) return
  const [item] = next.splice(from, 1)
  next.splice(to, 0, item!)
  updateCountryOrder(next)
}

async function applyReorderSteps(
  steps: Array<{ id: number; direction: 'up' | 'down' }>,
  endpointFor: (id: number) => string,
) {
  for (const step of steps) {
    await api(endpointFor(step.id), {
      method: 'POST',
      body: JSON.stringify({ direction: step.direction }),
    })
  }
}

async function runBatchSort() {
  if (sorting.value) return
  const targets = effectiveTargets.value
  if (targets.length === 0) {
    error.value = '请至少选择一个需要排序的列表。'
    return
  }
  const criterionLabel = criterionOptions.find((item) => item.value === criterion.value)?.label ?? criterion.value
  const targetLabels = targets.map((t) => targetOptions.find((item) => item.value === t)?.label ?? t).join('、')
  if (!window.confirm(`确定按「${criterionLabel}」一键排序：${targetLabels}？\n\n这将覆盖所选列表当前的手动排序，排序完成后仍可继续拖拽微调。`)) {
    return
  }

  sorting.value = true
  error.value = ''
  success.value = ''
  progressText.value = '正在读取最新列表…'

  try {
    const serverRes = await api<{ servers: ServerRecord[] }>('/api/servers')
    const activeServers = serverRes.servers.filter((server) => !server.archived_at)
    const serverCountryMap = new Map<number, string>()
    for (const server of serverRes.servers) {
      serverCountryMap.set(server.id, effectiveCountryCode(server))
    }

    const summary: string[] = []
    let proxiesCache: ProxyRecord[] | null = null

    const loadProxiesOnce = async () => {
      if (proxiesCache === null) {
        const res = await api<{ proxies: ProxyRecord[] }>('/api/proxies')
        proxiesCache = res.proxies
      }
      return proxiesCache
    }

    if (targets.includes('servers')) {
      progressText.value = '正在排序服务器…'
      const currentIDs = activeServers.map((server) => server.id)
      let targetIDs: number[]
      if (criterion.value === 'country') {
        targetIDs = sortIDsByCountry(
          activeServers.map((server) => ({ id: server.id, name: server.name, countryCode: effectiveCountryCode(server) })),
          countryOrder.value,
        )
      } else if (criterion.value === 'name') {
        targetIDs = sortIDsByName(activeServers, direction.value)
      } else if (criterion.value === 'expiration') {
        targetIDs = sortServerIDsByExpiration(activeServers, direction.value)
      } else {
        targetIDs = sortServerIDsByTraffic(activeServers, direction.value)
      }
      const steps = planReorderSteps(currentIDs, targetIDs)
      await applyReorderSteps(steps, (id) => `/api/servers/${id}/reorder`)
      summary.push(steps.length ? `服务器（调整 ${steps.length} 步）` : '服务器（无需变动）')
    }

    if (targets.includes('proxies')) {
      progressText.value = '正在排序受管代理节点…'
      const proxies = await loadProxiesOnce()
      const currentIDs = proxies.map((proxy) => proxy.id)
      const targetIDs = criterion.value === 'country'
        ? sortIDsByCountry(
          proxies.map((proxy) => ({
            id: proxy.id,
            name: proxy.name,
            countryCode: serverCountryMap.get(proxy.server_id) ?? '',
          })),
          countryOrder.value,
        )
        : sortIDsByName(proxies, direction.value)
      const steps = planReorderSteps(currentIDs, targetIDs)
      await applyReorderSteps(steps, (id) => `/api/proxies/${id}/reorder`)
      summary.push(steps.length ? `受管代理节点（调整 ${steps.length} 步）` : '受管代理节点（无需变动）')
    }

    if (targets.includes('relays')) {
      progressText.value = '正在排序本地中转…'
      const [relayRes, proxies] = await Promise.all([
        api<{ relays: RelaySummary[] }>('/api/relays'),
        criterion.value === 'country' ? loadProxiesOnce() : Promise.resolve<ProxyRecord[]>([]),
      ])
      const localRelays = relayRes.relays.filter((relay) => !relay.subscription_published)
      const proxyServerMap = new Map<number, number>(proxies.map((proxy) => [proxy.id, proxy.server_id]))
      const currentIDs = localRelays.map((relay) => relay.id)
      const targetIDs = criterion.value === 'country'
        ? sortIDsByCountry(
          localRelays.map((relay) => {
            const targetServerID = relay.target_type === 'proxy' && relay.target_proxy_id !== null
              ? proxyServerMap.get(relay.target_proxy_id)
              : undefined
            const code = (targetServerID !== undefined ? serverCountryMap.get(targetServerID) : '')
              || serverCountryMap.get(relay.server_id)
              || ''
            return { id: relay.id, name: relay.name, countryCode: code }
          }),
          countryOrder.value,
        )
        : sortIDsByName(localRelays, direction.value)
      const steps = planReorderSteps(currentIDs, targetIDs)
      await applyReorderSteps(steps, (id) => `/api/relays/${id}/reorder`)
      summary.push(steps.length ? `本地中转（调整 ${steps.length} 步）` : '本地中转（无需变动）')
    }

    if (targets.includes('published_nodes')) {
      progressText.value = '正在排序订阅发布节点…'
      const nodeRes = await api<{ nodes: PublishedNodeSummary[] }>('/api/admin/subscription/nodes')
      const nodes = nodeRes.nodes
      const currentIDs = nodes.map((node) => node.id)
      const targetIDs = criterion.value === 'country'
        ? sortIDsByCountry(
          nodes.map((node) => ({
            id: node.id,
            name: node.name,
            countryCode: serverCountryMap.get(node.target_server_id)
              || (node.source_server_id !== null ? serverCountryMap.get(node.source_server_id) : '')
              || '',
          })),
          countryOrder.value,
        )
        : sortIDsByName(nodes, direction.value)
      const steps = planReorderSteps(currentIDs, targetIDs)
      await applyReorderSteps(steps, (id) => `/api/admin/subscription/nodes/${id}/reorder`)
      summary.push(steps.length ? `订阅发布节点（调整 ${steps.length} 步）` : '订阅发布节点（无需变动）')
    }

    emit('sorted')
    success.value = `已完成一键排序：${summary.join('；')}。`
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '一键排序失败'
  } finally {
    sorting.value = false
    progressText.value = ''
  }
}

onUnmounted(() => {
  if (draggedCode.value !== null) endCountryDrag()
})
</script>

<template>
  <section class="sort-settings-card">
    <ErrorDialog v-model:message="error" />
    <header class="sort-settings-header">
      <div>
        <h2>一键排序</h2>
        <p>按选定准则批量重排列表并持久化保存，排序完成后仍可随时在各页面手动拖拽微调。</p>
      </div>
    </header>

    <n-alert v-if="success" type="success" class="sort-settings-alert" closable @close="success = ''">
      {{ success }}
    </n-alert>

    <div class="sort-settings-body">
      <div class="sort-block">
        <span class="sort-block-label">排序准则</span>
        <div class="sort-criterion-grid">
          <button
            v-for="item in criterionOptions"
            :key="item.value"
            type="button"
            class="sort-criterion-card"
            :class="{ 'sort-criterion-card--active': criterion === item.value }"
            :disabled="sorting"
            @click="selectCriterion(item.value)"
          >
            <strong>{{ item.label }}</strong>
            <span>{{ item.desc }}</span>
          </button>
        </div>
      </div>

      <div v-if="criterion !== 'country'" class="sort-block">
        <span class="sort-block-label">排序方向</span>
        <div class="outbound-preference-buttons">
          <n-button
            size="small"
            :type="direction === 'asc' ? 'primary' : 'default'"
            :secondary="direction === 'asc'"
            :quaternary="direction !== 'asc'"
            :disabled="sorting"
            @click="direction = 'asc'"
          >
            {{ criterion === 'name' ? '正序（A → Z）' : criterion === 'expiration' ? '即将到期优先' : '使用率低优先' }}
          </n-button>
          <n-button
            size="small"
            :type="direction === 'desc' ? 'primary' : 'default'"
            :secondary="direction === 'desc'"
            :quaternary="direction !== 'desc'"
            :disabled="sorting"
            @click="direction = 'desc'"
          >
            {{ criterion === 'name' ? '倒序（Z → A）' : criterion === 'expiration' ? '最晚到期优先' : '使用率高优先' }}
          </n-button>
        </div>
      </div>

      <div v-else class="sort-block">
        <div class="sort-country-toolbar">
          <div>
            <span class="sort-block-label">自定义国家 / 地区顺序</span>
            <p class="sort-block-hint">可自由搜索并添加任意国家或地区（含冷门地区），拖动调整先后顺序；未加入的地区排在后面，未识别地区排最后。</p>
          </div>
          <div class="sort-country-quick-actions">
            <n-button
              v-if="missingCurrentCountries.length"
              size="small"
              secondary
              :disabled="sorting"
              @click="appendCurrentCountries"
            >
              加入当前服务器国家 (+{{ missingCurrentCountries.length }})
            </n-button>
            <n-button size="small" secondary :disabled="sorting" @click="resetCountryOrder">恢复默认</n-button>
            <n-button size="small" secondary :disabled="sorting || countryOrder.length === 0" @click="clearCountryOrder">清空</n-button>
          </div>
        </div>

        <div class="sort-country-picker">
          <n-select
            :value="addCountryCode"
            filterable
            clearable
            :disabled="sorting"
            :options="availableCountryOptions"
            :filter="filterCountry"
            placeholder="搜索并添加任意国家或地区（如：塞舌尔、日本、SC、JP）"
            aria-label="搜索并添加国家或地区"
            @update:value="onAddCountry"
          />
        </div>

        <p v-if="countryOrder.length === 0" class="sort-block-hint">当前未指定优先国家，将按国家中文名称排序。</p>
        <div v-else class="sort-country-list">
          <div
            v-for="(code, index) in countryOrder"
            :key="code"
            class="sort-country-item"
            :class="{ 'row-dragging': draggedCode === code, 'row-drop-target': dropTargetCode === code }"
            @dragover="dragOverCountry($event, code)"
            @dragleave="dropTargetCode === code && (dropTargetCode = null)"
            @drop.prevent="dropCountry(code)"
          >
            <span
              class="drag-handle"
              :class="{ 'drag-handle--disabled': sorting }"
              :draggable="!sorting"
              title="拖动调整国家顺序"
              aria-label="拖动调整国家顺序"
              @dragstart="startCountryDrag($event, code)"
              @dragend="endCountryDrag"
            ><span></span><span></span><span></span></span>
            <span class="sort-country-index">{{ index + 1 }}</span>
            <CountryFlag :code="code" />
            <span class="sort-country-name">{{ countryDisplayName(code) }}</span>
            <small class="sort-country-code">{{ code }}</small>
            <span class="sort-country-item-actions">
              <button type="button" class="sort-mini-btn" :disabled="sorting || index === 0" title="上移" aria-label="上移" @click="moveCountry(index, -1)">↑</button>
              <button type="button" class="sort-mini-btn" :disabled="sorting || index === countryOrder.length - 1" title="下移" aria-label="下移" @click="moveCountry(index, 1)">↓</button>
              <button type="button" class="sort-mini-btn sort-mini-btn--danger" :disabled="sorting" title="移除" aria-label="移除" @click="removeCountry(code)">×</button>
            </span>
          </div>
        </div>
      </div>

      <div class="sort-block">
        <span class="sort-block-label">应用范围</span>
        <div class="sort-target-list">
          <label
            v-for="item in targetOptions"
            :key="item.value"
            class="sort-target-checkbox"
            :class="{ 'sort-target-checkbox--disabled': serverOnlyCriterion && item.value !== 'servers' }"
          >
            <input
              type="checkbox"
              :checked="effectiveTargets.includes(item.value)"
              :disabled="sorting || (serverOnlyCriterion && item.value !== 'servers')"
              @change="toggleTarget(item.value, ($event.target as HTMLInputElement).checked)"
            />
            <span>{{ item.label }}</span>
          </label>
        </div>
        <p v-if="serverOnlyCriterion" class="sort-block-hint">当前排序准则仅适用于服务器列表。</p>
      </div>

      <div class="sort-actions">
        <n-button type="primary" :loading="sorting" :disabled="sorting || effectiveTargets.length === 0" @click="runBatchSort">
          {{ sorting ? (progressText || '正在排序…') : '立即一键排序' }}
        </n-button>
      </div>
    </div>
  </section>
</template>

<style scoped>
.sort-settings-card {
  width: 100%;
  padding: 24px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius-card);
  background: var(--color-surface);
  box-shadow: var(--shadow-card);
}
.sort-settings-header h2 {
  margin: 0;
  font-size: 20px;
}
.sort-settings-header p {
  margin: 6px 0 0;
  color: var(--color-text-secondary);
  font-size: 13px;
}
.sort-settings-alert {
  margin-top: 14px;
}
.sort-settings-body {
  display: grid;
  gap: 18px;
  margin-top: 18px;
}
.sort-block {
  display: grid;
  gap: 10px;
}
.sort-block-label {
  font-size: 13px;
  font-weight: 600;
  color: var(--color-text);
}
.sort-block-hint {
  margin: 0;
  font-size: 12px;
  color: var(--color-text-secondary);
  line-height: 1.5;
}
.sort-criterion-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}
.sort-criterion-card {
  display: grid;
  gap: 4px;
  padding: 12px 14px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius-control);
  background: var(--color-surface-muted);
  text-align: left;
  cursor: pointer;
  transition: border-color var(--motion-fast) var(--ease-standard), background var(--motion-fast) var(--ease-standard);
}
.sort-criterion-card strong {
  font-size: 14px;
  color: var(--color-text);
}
.sort-criterion-card span {
  font-size: 12px;
  color: var(--color-text-secondary);
  line-height: 1.4;
}
.sort-criterion-card--active {
  border-color: var(--color-primary);
  background: var(--color-primary-soft);
}
.sort-country-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 12px;
  flex-wrap: wrap;
}
.sort-country-quick-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.sort-country-picker {
  max-width: 460px;
}
.sort-country-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.sort-country-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 8px 4px 4px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius-control);
  background: var(--color-surface-muted);
  font-size: 13px;
}
.sort-country-index {
  min-width: 18px;
  text-align: center;
  font-size: 11px;
  color: var(--color-text-secondary);
}
.sort-country-name {
  font-weight: 500;
}
.sort-country-code {
  font-size: 11px;
  color: var(--color-text-secondary);
}
.sort-country-item-actions {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  margin-left: 2px;
}
.sort-mini-btn {
  width: 20px;
  height: 20px;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--color-text-secondary);
  cursor: pointer;
  font-size: 12px;
  line-height: 1;
}
.sort-mini-btn:hover:not(:disabled) {
  background: var(--color-border);
  color: var(--color-text);
}
.sort-mini-btn--danger:hover:not(:disabled) {
  background: rgba(208, 48, 80, 0.12);
  color: #d03050;
}
.sort-mini-btn:disabled {
  opacity: 0.3;
  cursor: not-allowed;
}
.sort-target-list {
  display: flex;
  flex-wrap: wrap;
  gap: 16px;
}
.sort-target-checkbox {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  cursor: pointer;
}
.sort-target-checkbox--disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.sort-actions {
  display: flex;
  justify-content: flex-start;
  padding-top: 6px;
}
@media (max-width: 640px) {
  .sort-criterion-grid {
    grid-template-columns: 1fr;
  }
}
</style>
