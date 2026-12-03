<script setup lang="ts">
import ErrorDialog from '../components/ErrorDialog.vue'
import { onUnmounted, computed, onMounted, ref, useId, watch } from 'vue'
import { NAlert, NButton, NCard, NEmpty, NInput, NInputNumber, NModal, NRadio, NRadioGroup, NSpin, NSwitch, NTag } from 'naive-ui'
import { api } from '../api/client'
import RoutingBindingEditor, { type RoutingBindings, type ShadowrocketDefaults, type ShadowrocketPolicyOptions, type ShadowrocketPolicyTarget } from '../components/subscription/RoutingBindingEditor.vue'
import RoutingGroupEditor, { type RoutingGroup } from '../components/subscription/RoutingGroupEditor.vue'
import QRCodeModal from '../components/share/QRCodeModal.vue'
import { beginDragPreview, endDragPreview } from '../drag'
import { formatTime } from '../format'
import { formatClientExpirationInput, formatClientTrafficBytes } from '../proxy'
import { moveRow, persistMove } from '../reorder'
import {
  cloneRoutingGroups,
  cloneRoutingProviders,
  createRoutingPresetCopyPayload,
  type RoutingPreset,
  type RoutingRuleProvider,
} from '../subscriptionRouting'
import type { ProxyRecord } from '../types/proxy'
import type { SubscriptionTab } from '../navigation'
import RemoteSubscriptionsView from './RemoteSubscriptionsView.vue'

const props = defineProps<{ role?: 'admin' | 'vip'; currentTab: SubscriptionTab }>()
const emit = defineEmits<{ selectTab: [tab: SubscriptionTab] }>()

type PublishedNode = {
  id: number
  name: string
  mode: 'direct' | 'relay'
  target_proxy_id: number
  target_proxy_name: string
  target_server_name: string
  source_server_id?: number
  source_server_name?: string
  entry_host_mode: 'inherit' | 'auto' | 'manual'
  entry_host: string
  entry_port_mode: 'inherit' | 'auto' | 'manual'
  entry_address: string
  entry_port: number
  traffic_multiplier: number
  enabled: boolean
  distributable: boolean
  position?: number
}
type RelayServer = { id: number; name: string }
type EntryAddressChoice = 'inherit' | 'auto' | 'existing' | 'manual'
type EntryPortChoice = 'inherit' | 'auto' | 'manual'
type EntryAddressCandidate = { host: string; sources: string[] }
type Plan = {
  id: number
  name: string
  subscription_title: string
  enabled: boolean
  traffic_limit_bytes: number | null
  routing_preset_id: number
  mihomo_template_id: number | null
  shadowrocket_template_id: number | null
  nodes: PublishedNode[]
  routing_bindings: RoutingBindings
}
type TemplateType = 'mihomo' | 'shadowrocket'
type SubscriptionTemplate = { id: number; name: string; type: TemplateType; enabled: boolean; content: string }
type MihomoConfiguration = {
  name: string
  yaml: string
}
type PasswordRequest = { id: number; status: 'pending' | 'approved' | 'rejected' }
type SubscriberNodeUsage = {
  published_node_id: number
  name: string
  mode: 'direct' | 'relay'
  traffic_multiplier: number
  used_bytes: number
}
type Subscriber = {
  user_id: number
  username: string
  plan_id: number | null
  plan_name: string
  plan_enabled: boolean
  enabled: boolean
  expires_at: string | null
  traffic_reset_mode: 'never' | 'monthly'
  traffic_reset_day: number
  traffic_reset_time: string
  enabled_node_count: number
  traffic_limit_bytes: number | null
  used_bytes: number
  cycle_started_at: string
  next_reset_at: string | null
  billing_period_months: number | null
  active: boolean
  status: string
  subscription_url?: string
  subscription_base64_url?: string
  subscription_mihomo_url?: string
  subscription_shadowrocket_url?: string
  subscription_auto_url?: string
  node_usage?: SubscriberNodeUsage[]
  password_request?: PasswordRequest
}

type PersonalNode = {
  id: number
  source_type: 'proxy' | 'relay' | 'landing' | 'remote_source' | 'remote_node'
  source_id: number
  source_name: string
  source_detail: string
  custom_name: string
  display_name: string
  enabled: boolean
  position: number
  entry_host: string | null
  entry_port: number | null
  dialer_proxy: string
  chain_enabled?: boolean
  requires_client: boolean
  status: string
  status_detail: string
}
type PersonalSubscription = {
  id: number
  airport_dns_source_id: number | null
  name: string
  subscription_title: string
  enabled: boolean
  client_name: string
  routing_preset_id: number
  routing_preset_name: string
  mihomo_template_id: number | null
  mihomo_template_name: string
  shadowrocket_template_id: number | null
  shadowrocket_template_name: string
  nodes: PersonalNode[]
  routing_bindings: RoutingBindings
  shadowrocket_defaults?: ShadowrocketDefaults
  subscription_base64_url: string
  subscription_mihomo_url: string
  subscription_mihomo_provider_url: string
  subscription_shadowrocket_url: string
  subscription_auto_url: string
}
type SubscriptionLinkFormat = 'auto' | 'mihomo' | 'mihomo-provider' | 'shadowrocket' | 'base64'
type SubscriptionLinks = Pick<PersonalSubscription, 'name' | 'subscription_auto_url' | 'subscription_base64_url' | 'subscription_mihomo_url' | 'subscription_shadowrocket_url'> & { subscription_mihomo_provider_url?: string; nodes?: PersonalNode[] }
type PersonalSource = {
  source_type: 'proxy' | 'relay' | 'landing' | 'remote_source' | 'remote_node'
  source_id: number
  name: string
  detail: string
  default_name: string
  status: string
  status_detail: string
  requires_client: boolean
}

const personalSubscriptions = ref<PersonalSubscription[]>([])
const users = ref<Subscriber[]>([])
const plans = ref<Plan[]>([])
const nodes = ref<PublishedNode[]>([])
const proxies = ref<ProxyRecord[]>([])
const relayServers = ref<RelayServer[]>([])
const routingPresets = ref<RoutingPreset[]>([])
const templates = ref<SubscriptionTemplate[]>([])
const builtinShadowrocket = ref<{ name: string; conf: string } | null>(null)
const builtinMihomo = ref<MihomoConfiguration | null>(null)
const loading = ref(true)
const busy = ref(false)
const error = ref('')

const nodeModalOpen = ref(false)
const editingNode = ref<PublishedNode | null>(null)
const nodeName = ref('')
const nodeMode = ref<'direct' | 'relay'>('direct')
const nodeTargetProxyID = ref<number | null>(null)
const nodeSourceServerID = ref<number | null>(null)
const nodeEntryAddressMode = ref<EntryAddressChoice>('inherit')
const nodeExistingEntryHost = ref('')
const nodeEntryHost = ref('')
const nodeEntryPortMode = ref<EntryPortChoice>('inherit')
const nodeEntryPort = ref<number | null>(null)
const nodeTrafficMultiplier = ref<number | null>(1)
const nodeEnabled = ref(true)
const nodePlanIDs = ref<number[]>([])
const nodeFormError = ref('')

const planModalOpen = ref(false)
const editingPlan = ref<Plan | null>(null)
const planName = ref('')
const planSubscriptionTitle = ref('')
const planEnabled = ref(true)
const planTrafficGiB = ref('')
const planNodeIDs = ref<number[]>([])
const planRoutingBindings = ref<RoutingBindings>({})
const planRoutingPresetID = ref(0)
const planMihomoTemplateID = ref(0)
const planShadowrocketTemplateID = ref(0)
const planFormError = ref('')

const routingModalOpen = ref(false)
const editingRoutingPreset = ref<RoutingPreset | null>(null)
const routingName = ref('')
const routingEnabled = ref(true)
const routingGroups = ref<RoutingGroup[]>([])
const routingProviders = ref<RoutingRuleProvider[]>([])
const routingRulesText = ref('')
const routingFormError = ref('')
type RoutingINIDiagnostic = { line: number; directive: string; message: string; suggestion?: string }
type RoutingINIPreview = { result: { diagnostics: RoutingINIDiagnostic[]; warnings: RoutingINIDiagnostic[] }; revision?: string; rendering?: { mihomo: string; shadowrocket: string }; changes: { groups_added: string[]; groups_removed: string[]; groups_changed: string[]; providers_added: string[]; providers_removed: string[]; providers_changed: string[]; rules_added: string[]; rules_removed: string[]; retained_group_keys: Record<string, string>; removed_group_keys: Record<string, string>; rules_before: string[]; rules_after: string[]; invalid_binding_groups: string[] } }
const routingEditorMode = ref<'visual' | 'ini'>('visual')
const routingINI = ref('')
const routingINIOriginal = ref('')
const routingINIRevision = ref('')
const routingINIPersonalID = ref<number | null>(null)
const routingINISubscriberID = ref<number | null>(null)
const routingINILoaded = ref(false)
const routingINIPreview = ref<RoutingINIPreview | null>(null)
const routingINIPreviewSource = ref('')
const routingVisualOriginal = ref('')
const routingGroupsExpanded = ref(true)
const routingProvidersExpanded = ref(true)
const routingRulesExpanded = ref(true)
const templateModalOpen = ref(false)
const editingTemplate = ref<SubscriptionTemplate | null>(null)
const templateName = ref('')
const templateEnabled = ref(true)
const templateType = ref<TemplateType>('mihomo')
const templateContent = ref('dns:\n  enable: true')
const templateFormError = ref('')
const routingPreviewOpen = ref(false)
const routingPreviewTitle = ref('')
const routingPreviewGroups = ref<RoutingGroup[]>([])
const routingPreviewRules = ref<string[]>([])
const routingPreviewProviders = ref<RoutingRuleProvider[]>([])
const routingPreviewHelp = ref('')
const templatePreviewOpen = ref(false)
const templatePreviewTitle = ref('')
const templatePreviewContent = ref('')

const userModalOpen = ref(false)
const selectedUser = ref<Subscriber | null>(null)
const userPlanID = ref(0)
const userEnabled = ref(true)
const userExpiresAt = ref('')
const userResetMode = ref<'never' | 'monthly'>('never')
const userResetDay = ref(1)
const userResetTime = ref('00:00')
const userBillingMonths = ref(0)
const userFormError = ref('')
const historicalUserUsage = computed(() => Math.max(0, (selectedUser.value?.used_bytes ?? 0)
  - (selectedUser.value?.node_usage ?? []).reduce((sum, node) => sum + node.used_bytes, 0)))

const personalModalOpen = ref(false)
const editingPersonal = ref<PersonalSubscription | null>(null)
const personalName = ref('')
const personalTitle = ref('')
const personalEnabled = ref(true)
const personalClientName = ref('')
const personalRoutingPresetID = ref(0)
const personalMihomoTemplateID = ref(0)
const personalShadowrocketTemplateID = ref(0)
const personalAirportDNSSourceID = ref(0)
const personalAirportDNSSources = ref<Array<{ id: number; name: string; enabled: boolean; hosts_status: string }>>([])
const personalAirportDNSSourcesError = ref('')
const selectedAirportDNSSource = computed(() => personalAirportDNSSources.value.find(source => source.id === personalAirportDNSSourceID.value))
const personalNodes = ref<PersonalNode[]>([])
const personalRoutingBindings = ref<RoutingBindings>({})
const personalRoutingEditorExpanded = ref(false)
const personalShadowrocketChanges = ref<Record<string, ShadowrocketPolicyTarget | null>>({})
const personalShadowrocketOptions = ref<ShadowrocketPolicyOptions | null>(null)
const personalShadowrocketOptionsError = ref('')
const personalSources = ref<PersonalSource[]>([])
const personalSourcesLoading = ref(false)
const personalFormError = ref('')
const personalPreviewOpen = ref(false)
const personalPreviewTitle = ref('')
const personalPreviewContent = ref('')
const personalPreviewLoading = ref<'mihomo' | 'shadowrocket' | null>(null)
const personalPreviewError = ref('')
const personalPreviewWarning = ref('')
const subscriptionLinkModalOpen = ref(false)
const subscriptionLinkTarget = ref<SubscriptionLinks | null>(null)
const subscriptionLinkFormat = ref<SubscriptionLinkFormat>('auto')
const subscriptionLinkCopied = ref(false)
const subscriptionLinkError = ref('')
watch(() => props.currentTab, () => {
  for (const value of [error, nodeFormError, planFormError, routingFormError, templateFormError, userFormError, personalFormError, personalPreviewError, subscriptionLinkError]) value.value = ''
})
const subscriptionQR = ref<SubscriptionLinks | null>(null)
const subscriptionQROpen = ref(false)
const personalSourceTypes: PersonalSource['source_type'][] = ['proxy', 'relay', 'landing', 'remote_source', 'remote_node']
const personalSourceAdderExpanded = ref(false)
const expandedPersonalSourceTypes = ref(new Set<PersonalSource['source_type']>())
const personalSourceGroupID = useId()
const personalSourceSearch = ref('')
const personalBindingEditorKey = ref(0)
const planBindingEditorKey = ref(0)
const expandedPersonalNodeIDs = ref<Set<number>>(new Set())
const draggedPersonalSubscriptionID = ref<number | null>(null)
const personalSubscriptionDropTargetID = ref<number | null>(null)
const reorderingPersonalSubscriptionID = ref<number | null>(null)
const draggedPublishedNodeID = ref<number | null>(null)
const publishedNodeDropTargetID = ref<number | null>(null)
const reorderingPublishedNodeID = ref<number | null>(null)
const draggedPersonalNodeID = ref<number | null>(null)
const personalDropTargetID = ref<number | null>(null)
let nextPersonalNodeID = -1

const activeTab = computed<SubscriptionTab>(() => (
  props.currentTab === 'remote'
    ? 'personal'
    : (props.currentTab === 'users' || props.currentTab === 'nodes')
      ? 'plans'
      : props.currentTab
))
const tabs = computed<{ id: SubscriptionTab; label: string }[]>(() => props.role === 'vip'
  ? [{ id: 'personal', label: '订阅库' }]
  : [
      { id: 'personal', label: '订阅库' },
      { id: 'plans', label: '共享订阅' },
      { id: 'configuration', label: '分流模板' },
    ])
const enabledPlans = computed(() => plans.value.filter((plan) => plan.enabled || plan.id === selectedUser.value?.plan_id))
const defaultRoutingPreset = computed(() => routingPresets.value.find((value) => value.is_default))
const selectableRoutingPresets = computed(() => routingPresets.value.filter((value) =>
  value.enabled || value.id === editingPlan.value?.routing_preset_id,
))
const selectablePersonalRoutingPresets = computed(() => routingPresets.value.filter((value) =>
  value.enabled || value.id === editingPersonal.value?.routing_preset_id,
))
const selectablePersonalTemplates = computed(() => templates.value.filter((value) =>
  value.type === 'mihomo' && (value.enabled || value.id === editingPersonal.value?.mihomo_template_id),
))
const selectablePersonalShadowrocketTemplates = computed(() => templates.value.filter((value) =>
  value.type === 'shadowrocket' && (value.enabled || value.id === editingPersonal.value?.shadowrocket_template_id),
))
const selectablePlanMihomoTemplates = computed(() => templates.value.filter((value) =>
  value.type === 'mihomo' && (value.enabled || value.id === editingPlan.value?.mihomo_template_id),
))
const selectablePlanShadowrocketTemplates = computed(() => templates.value.filter((value) =>
  value.type === 'shadowrocket' && (value.enabled || value.id === editingPlan.value?.shadowrocket_template_id),
))
const selectedPlanRoutingGroups = computed(() => routingPresets.value.find((value) => value.id === planRoutingPresetID.value)?.groups ?? [])
const selectedPersonalRoutingGroups = computed(() => routingPresets.value.find((value) => value.id === personalRoutingPresetID.value)?.groups ?? [])
const personalEffectiveNames = computed(() => {
  // Match the server's name allocation while the editor contains unsaved changes.
  const used = new Set(['DIRECT', 'REJECT', 'PROXY', 'REJECT-DROP', 'PASS', 'PASS-RULE', 'COMPATIBLE', 'GLOBAL',
    ...selectedPersonalRoutingGroups.value.map(group => group.name)])
  const names = new Map<number, string>()
  const automatic: { id: number; name: string }[] = []
  for (const node of personalNodes.value) {
    const custom = node.custom_name.trim()
    const name = (custom || node.source_name).replace(/[\p{Cc}\u2028\u2029]/gu, '').trim() || '节点'
    if (node.source_type === 'remote_source') {
      names.set(node.id, custom || name)
    } else if (custom && custom === name && !used.has(name)) {
      names.set(node.id, name)
      used.add(name)
    } else {
      automatic.push({ id: node.id, name })
    }
  }
  const rank = (id: number) => id > 0 ? id : Number.MAX_SAFE_INTEGER
  const collisions = automatic.sort((a, b) => rank(a.id) - rank(b.id)).filter(({ id, name }) => {
    if (used.has(name)) return true
    names.set(id, name)
    used.add(name)
    return false
  })
  const lastSuffix = new Map<string, number>()
  for (const { id, name } of collisions) {
    let suffix = (lastSuffix.get(name) ?? 1) + 1
    while (used.has(`${name} [${suffix}]`)) suffix++
    lastSuffix.set(name, suffix)
    const unique = `${name} [${suffix}]`
    names.set(id, unique)
    used.add(unique)
  }
  return names
})
const savedPersonalShadowrocketDefaults = computed(() => editingPersonal.value?.routing_preset_id === personalRoutingPresetID.value
  ? editingPersonal.value.shadowrocket_defaults : undefined)
const personalShadowrocketDefaults = computed(() => {
  const values = { ...savedPersonalShadowrocketDefaults.value }
  for (const [key, target] of Object.entries(personalShadowrocketChanges.value)) {
    if (target) values[key] = target
    else delete values[key]
  }
  return values
})
const personalShadowrocketDirty = computed(() => Object.keys(personalShadowrocketChanges.value).length > 0)
const personalShadowrocketDraft = computed(() => {
  if (!personalModalOpen.value || !personalRoutingEditorExpanded.value || busy.value) return null
  const nodes = personalNodes.value.map(node => personalNodeRequest(node, node.id))
  return {
    subscription_id: editingPersonal.value?.id ?? 0,
    client_name: personalClientName.value.trim(),
    routing_preset_id: personalRoutingPresetID.value,
    nodes,
    routing_bindings: normalizeRoutingBindings(selectedPersonalRoutingGroups.value, personalRoutingBindings.value, personalNodes.value.map(node => node.id)),
    shadowrocket_defaults: personalShadowrocketDefaults.value,
  }
})
watch(personalShadowrocketDraft, (draft, _, onCleanup) => {
  personalShadowrocketOptions.value = null
  personalShadowrocketOptionsError.value = ''
  if (!draft) return
  if (!draft.client_name || !draft.routing_preset_id) {
    personalShadowrocketOptionsError.value = '请先填写同名 Client 并选择分流方案。'
    return
  }
  const controller = new AbortController()
  const timer = setTimeout(async () => {
    try {
      const result = await api<{ options: ShadowrocketPolicyOptions }>('/api/personal-subscriptions/shadowrocket-policy-options', {
        method: 'POST', body: JSON.stringify(draft), signal: controller.signal,
      })
      if (!controller.signal.aborted) personalShadowrocketOptions.value = result.options
    } catch (reason) {
      if (!controller.signal.aborted) {
        personalShadowrocketOptionsError.value = reason instanceof Error ? reason.message : '加载 Shadowrocket 可选策略失败'
      }
    }
  }, 180)
  onCleanup(() => {
    clearTimeout(timer)
    controller.abort()
  })
})
const personalSourceQuery = computed(() => personalSourceSearch.value.trim().toLocaleLowerCase())
const personalSourceGroups = computed(() => {
  const groups = personalSourceTypes.map((type) => ({ type, sources: [] as PersonalSource[] }))
  const groupsByType = new Map(groups.map((group) => [group.type, group.sources]))
  const query = personalSourceQuery.value
  for (const source of personalSources.value) {
    if (!query || `${source.name}\n${source.detail}`.toLocaleLowerCase().includes(query)) {
      groupsByType.get(source.source_type)?.push(source)
    }
  }
  return query ? groups.filter((group) => group.sources.length > 0) : groups
})
const routingRuleLines = computed({
  get: () => routingLines(routingRulesText.value),
  set: (value: string[]) => { routingRulesText.value = value.join('\n') },
})
const orderedPlanNodes = computed(() => {
  const byID = new Map(nodes.value.map((node) => [node.id, node]))
  const selected = planNodeIDs.value.flatMap((id) => {
    const node = byID.get(id)
    return node ? [node] : []
  })
  const selectedIDs = new Set(planNodeIDs.value)
  return [...selected, ...nodes.value.filter((node) => node.distributable && !selectedIDs.has(node.id))]
})
const selectedTargetProxy = computed(() => proxies.value.find((proxy) => proxy.id === nodeTargetProxyID.value))
function publishedProxySupported(proxy: ProxyRecord) {
  return proxy.protocol !== 'hysteria2' || (proxy.kernel === 'xray' && !(proxy.kernel_migration?.status === 'pending' && proxy.kernel_migration.target_kernel !== 'xray'))
}
const nodeEntryAddressServerID = computed(() => nodeMode.value === 'relay'
  ? nodeSourceServerID.value
  : selectedTargetProxy.value?.server_id ?? null)
const nodeExistingAddresses = computed<EntryAddressCandidate[]>(() => {
  const grouped = new Map<string, EntryAddressCandidate>()
  for (const proxy of proxies.value) {
    const host = proxy.entry_host.trim()
    if (proxy.server_id !== nodeEntryAddressServerID.value || proxy.entry_host_mode !== 'manual' || !host) continue
    const key = host.toLowerCase()
    const existing = grouped.get(key)
    if (existing) {
      if (!existing.sources.includes(proxy.name)) existing.sources.push(proxy.name)
    } else {
      grouped.set(key, { host, sources: [proxy.name] })
    }
  }
  return [...grouped.values()]
})
const nodeResolvedEntryHost = computed(() => {
  if (nodeEntryAddressMode.value === 'manual') return nodeEntryHost.value.trim()
  if (nodeEntryAddressMode.value === 'existing') return nodeExistingEntryHost.value
  if (nodeMode.value === 'direct') return selectedTargetProxy.value?.entry_address ?? ''
  return proxies.value.find((proxy) => proxy.server_id === nodeSourceServerID.value)?.server_public_ipv4 ?? ''
})
const nodeResolvedEntryPort = computed(() => {
  if (nodeMode.value === 'direct') return selectedTargetProxy.value?.listen_port ?? null
  if (nodeEntryPortMode.value === 'manual') return nodeEntryPort.value
  if (editingNode.value?.mode === 'relay' && editingNode.value.entry_port_mode === 'auto') return editingNode.value.entry_port
  return null
})
const nodeEntryPreview = computed(() => {
  const rawHost = nodeResolvedEntryHost.value || (nodeMode.value === 'relay' ? '服务器公网地址' : '入口地址未检测')
  const host = rawHost.includes(':') && !rawHost.startsWith('[') ? `[${rawHost}]` : rawHost
  const port = nodeResolvedEntryPort.value ?? '<自动分配端口>'
  return `${host}:${port}`
})

const statusLabels: Record<string, string> = {
  normal: '正常', unconfigured: '未开通共享订阅', disabled: '已停用', plan_disabled: '共享订阅已停用',
  expired: '已到期', exhausted: '流量已用完',
}

async function loadAll() {
  const [personalResult, routingResult, templateResult] = await Promise.all([
    api<{ personal_subscriptions: PersonalSubscription[] }>('/api/personal-subscriptions'),
    api<{ routing_presets: RoutingPreset[] }>('/api/admin/subscription/routing-presets'),
    api<{ templates: SubscriptionTemplate[] }>('/api/admin/subscription/templates'),
  ])
  personalSubscriptions.value = personalResult.personal_subscriptions
  routingPresets.value = routingResult.routing_presets
  templates.value = templateResult.templates
  if (props.role === 'admin') {
    const [userResult, planResult, nodeResult, proxyResult, relayServerResult, builtinResult, builtinShadowrocketResult] = await Promise.all([
      api<{ users: Subscriber[] }>('/api/admin/subscription/users'),
      api<{ plans: Plan[] }>('/api/admin/subscription/plans'),
      api<{ nodes: PublishedNode[] }>('/api/admin/subscription/nodes'),
      api<{ proxies: ProxyRecord[] }>('/api/admin/distributable-proxies'),
      api<{ servers: RelayServer[] }>('/api/admin/subscription/relay-servers'),
      api<MihomoConfiguration>('/api/admin/subscription/builtin-mihomo'),
      api<{ name: string; conf: string }>('/api/admin/subscription/builtin-shadowrocket'),
    ])
    users.value = userResult.users
    plans.value = planResult.plans
    nodes.value = nodeResult.nodes
    proxies.value = proxyResult.proxies
    relayServers.value = relayServerResult.servers
    builtinMihomo.value = builtinResult
    builtinShadowrocket.value = builtinShadowrocketResult
  }
}

async function loadPersonalSubscriptions() {
  const response = await api<{ personal_subscriptions: PersonalSubscription[] }>('/api/personal-subscriptions')
  personalSubscriptions.value = response.personal_subscriptions
}

async function loadPublishedNodes() {
  const response = await api<{ nodes: PublishedNode[] }>('/api/admin/subscription/nodes')
  nodes.value = response.nodes
}

async function run(action: () => Promise<void>) {
  busy.value = true
  error.value = ''
  try {
    await action()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '操作失败'
  } finally {
    busy.value = false
  }
}

function startPersonalSubscriptionDrag(event: DragEvent, id: number) {
  if (busy.value || reorderingPersonalSubscriptionID.value !== null || !event.dataTransfer) return
  const source = (event.currentTarget as HTMLElement | null)?.closest('.personal-subscription-card') as HTMLElement | null
  if (!source || !beginDragPreview(event, source, String(id))) return
  draggedPersonalSubscriptionID.value = id
}

function endPersonalSubscriptionDrag() {
  endDragPreview()
  draggedPersonalSubscriptionID.value = null
  personalSubscriptionDropTargetID.value = null
}

function dragOverPersonalSubscription(event: DragEvent, id: number) {
  if (draggedPersonalSubscriptionID.value === null || draggedPersonalSubscriptionID.value === id ||
    reorderingPersonalSubscriptionID.value !== null) return
  event.preventDefault()
  personalSubscriptionDropTargetID.value = id
}

async function dropPersonalSubscription(id: number) {
  const sourceID = draggedPersonalSubscriptionID.value
  endPersonalSubscriptionDrag()
  if (sourceID === null || reorderingPersonalSubscriptionID.value !== null) return
  const move = moveRow(personalSubscriptions.value, sourceID, id)
  if (!move) return
  reorderingPersonalSubscriptionID.value = sourceID
  error.value = ''
  try {
    await persistMove(move, (direction) => api(`/api/personal-subscriptions/${sourceID}/reorder`, {
      method: 'POST', body: JSON.stringify({ direction }),
    }), loadPersonalSubscriptions)
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '调整个人订阅顺序失败'
  } finally {
    reorderingPersonalSubscriptionID.value = null
  }
}

function startPublishedNodeDrag(event: DragEvent, id: number) {
  if (busy.value || reorderingPublishedNodeID.value !== null || !event.dataTransfer) return
  const source = (event.currentTarget as HTMLElement | null)?.closest('.published-node-card') as HTMLElement | null
  if (!source || !beginDragPreview(event, source, String(id))) return
  draggedPublishedNodeID.value = id
}

function endPublishedNodeDrag() {
  endDragPreview()
  draggedPublishedNodeID.value = null
  publishedNodeDropTargetID.value = null
}

function dragOverPublishedNode(event: DragEvent, id: number) {
  if (draggedPublishedNodeID.value === null || draggedPublishedNodeID.value === id ||
    reorderingPublishedNodeID.value !== null) return
  event.preventDefault()
  publishedNodeDropTargetID.value = id
}

async function dropPublishedNode(id: number) {
  const sourceID = draggedPublishedNodeID.value
  endPublishedNodeDrag()
  if (sourceID === null || reorderingPublishedNodeID.value !== null) return
  const move = moveRow(nodes.value, sourceID, id)
  if (!move) return
  reorderingPublishedNodeID.value = sourceID
  error.value = ''
  try {
    await persistMove(move, (direction) => api(`/api/admin/subscription/nodes/${sourceID}/reorder`, {
      method: 'POST', body: JSON.stringify({ direction }),
    }), loadPublishedNodes)
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '调整发布节点顺序失败'
  } finally {
    reorderingPublishedNodeID.value = null
  }
}

function clonePersonalNodes(values: PersonalNode[]) {
  return values.map((value) => ({ ...value, custom_name: value.custom_name ?? value.display_name, dialer_proxy: value.dialer_proxy ?? '', chain_enabled: !!value.dialer_proxy }))
}

function cloneRoutingBindings(value: RoutingBindings) {
  return Object.fromEntries(Object.entries(value ?? {}).map(([key, ids]) => [key, [...ids]]))
}

function normalizeRoutingBindings(groups: RoutingGroup[], bindings: RoutingBindings, allowedIDs: number[]) {
  const allowed = new Set(allowedIDs)
  return Object.fromEntries(groups.filter((group) => group.key).map((group) => [
    group.key,
    (bindings[group.key] ?? []).filter((id, index, ids) => allowed.has(id) && ids.indexOf(id) === index),
  ]))
}

function pruneRoutingBindingNode(bindings: RoutingBindings, nodeID: number) {
  return Object.fromEntries(Object.entries(bindings).map(([key, ids]) => [key, ids.filter((id) => id !== nodeID)]))
}

function resetPersonalEditorUI() {
  personalPreviewError.value = ''
  personalRoutingEditorExpanded.value = false
  personalShadowrocketChanges.value = {}
  personalSourceAdderExpanded.value = false
  personalSourceSearch.value = ''
  expandedPersonalSourceTypes.value.clear()
  expandedPersonalNodeIDs.value = new Set()
  personalBindingEditorKey.value++
}

function changePersonalShadowrocketDefault(key: string, target: ShadowrocketPolicyTarget | null) {
  if (busy.value) return
  const saved = savedPersonalShadowrocketDefaults.value?.[key] ?? null
  if (JSON.stringify(saved) === JSON.stringify(target)) delete personalShadowrocketChanges.value[key]
  else personalShadowrocketChanges.value[key] = target
}

function closePersonalEditor() {
  if (busy.value) return
  if (personalShadowrocketDirty.value && !window.confirm('放弃尚未保存的 Shadowrocket 默认策略？')) return
  personalModalOpen.value = false
}

function changePersonalRoutingPreset(event: Event) {
  const select = event.target as HTMLSelectElement
  if (personalShadowrocketDirty.value && !window.confirm('切换分流方案会放弃尚未保存的 Shadowrocket 默认策略，是否继续？')) {
    select.value = String(personalRoutingPresetID.value)
    return
  }
  personalRoutingPresetID.value = Number(select.value)
  personalShadowrocketChanges.value = {}
}

function personalNodeRequest(node: PersonalNode, id: number | null) {
  return {
    id, source_type: node.source_type, source_id: node.source_id,
    custom_name: node.custom_name.trim(), enabled: node.enabled,
    entry_host: node.entry_host?.trim() || null, entry_port: node.entry_port,
    dialer_proxy: node.chain_enabled ? node.dialer_proxy.trim() : '',
  }
}

function openCreatePersonal() {
  editingPersonal.value = null
  personalName.value = ''
  personalTitle.value = ''
  personalEnabled.value = true
  personalClientName.value = ''
  personalRoutingPresetID.value = defaultRoutingPreset.value?.id ?? routingPresets.value.find((value) => value.enabled)?.id ?? 0
  personalMihomoTemplateID.value = 0
  personalShadowrocketTemplateID.value = 0
  personalAirportDNSSourceID.value = 0
  void loadAirportDNSSources()
  personalNodes.value = []
  personalRoutingBindings.value = {}
  personalSources.value = []
  resetPersonalEditorUI()
  personalFormError.value = ''
  personalModalOpen.value = true
}

async function openEditPersonal(value: PersonalSubscription) {
  await run(async () => {
    const response = await api<{ personal_subscription: PersonalSubscription }>(`/api/personal-subscriptions/${value.id}`)
    const current = response.personal_subscription
    editingPersonal.value = current
    personalName.value = current.name
    personalTitle.value = current.subscription_title
    personalEnabled.value = current.enabled
    personalClientName.value = current.client_name
    personalRoutingPresetID.value = current.routing_preset_id
    personalMihomoTemplateID.value = current.mihomo_template_id ?? 0
    personalShadowrocketTemplateID.value = current.shadowrocket_template_id ?? 0
    personalAirportDNSSourceID.value = current.airport_dns_source_id ?? 0
    personalNodes.value = clonePersonalNodes(current.nodes)
    personalRoutingBindings.value = cloneRoutingBindings(current.routing_bindings)
    resetPersonalEditorUI()
    personalFormError.value = ''
    personalModalOpen.value = true
    await Promise.all([loadPersonalSources(), loadAirportDNSSources()])
  })
}

async function loadAirportDNSSources() {
  personalAirportDNSSourcesError.value = ''
  try {
    const response = await api<{ sources: Array<{ id: number; name: string; enabled: boolean; hosts_status: string }> }>('/api/remote-subscriptions')
    personalAirportDNSSources.value = response.sources ?? []
  } catch {
    personalAirportDNSSources.value = []
    personalAirportDNSSourcesError.value = '无法加载机场域名映射来源，请重新打开编辑窗口。'
  }
}

async function togglePersonalSourceAdder() {
  personalSourceAdderExpanded.value = !personalSourceAdderExpanded.value
  if (personalSourceAdderExpanded.value && personalSources.value.length === 0 && personalClientName.value.trim()) {
    await loadPersonalSources()
  }
}

function togglePersonalSourceGroup(type: PersonalSource['source_type']) {
  const expanded = expandedPersonalSourceTypes.value
  if (expanded.has(type)) expanded.delete(type)
  else expanded.add(type)
}

async function loadPersonalSources() {
  const clientName = personalClientName.value.trim()
  if (!clientName) {
    personalSources.value = []
    personalFormError.value = '请先填写同名 Client'
    return
  }
  personalSourcesLoading.value = true
  personalFormError.value = ''
  try {
    const response = await api<{ sources: PersonalSource[] }>(`/api/personal-subscriptions/sources?client_name=${encodeURIComponent(clientName)}`)
    personalSources.value = response.sources
    const bySource = new Map(response.sources.map((source) => [`${source.source_type}:${source.source_id}`, source]))
    personalNodes.value = personalNodes.value.map((node) => {
      const source = bySource.get(`${node.source_type}:${node.source_id}`)
      return source ? {
        ...node, source_name: source.name, source_detail: source.detail,
        status: source.status, status_detail: source.status_detail, requires_client: source.requires_client,
      } : node
    })
  } catch (reason) {
    personalFormError.value = reason instanceof Error ? reason.message : '加载节点来源失败'
  } finally {
    personalSourcesLoading.value = false
  }
}

function addPersonalSource(source: PersonalSource) {
  const id = nextPersonalNodeID--
  personalNodes.value.push({
    id, source_type: source.source_type, source_id: source.source_id,
    source_name: source.name, source_detail: source.detail, custom_name: '', display_name: source.name,
    enabled: true, position: personalNodes.value.length + 1,
    entry_host: null, entry_port: null, dialer_proxy: '', chain_enabled: false, requires_client: source.requires_client,
    status: source.status, status_detail: source.status_detail,
  })
}

async function addAllPersonalSources() {
  if (personalSources.value.length === 0) await loadPersonalSources()
  for (const source of personalSources.value) if (source.source_type !== 'remote_node') addPersonalSource(source)
}

function removePersonalNode(index: number) {
  const id = personalNodes.value[index]?.id
  personalNodes.value.splice(index, 1)
  personalNodes.value.forEach((node, position) => { node.position = position + 1 })
  if (id !== undefined) {
    personalRoutingBindings.value = pruneRoutingBindingNode(personalRoutingBindings.value, id)
    const expanded = new Set(expandedPersonalNodeIDs.value)
    expanded.delete(id)
    expandedPersonalNodeIDs.value = expanded
  }
}

function togglePersonalNodeDetails(id: number) {
  const expanded = new Set(expandedPersonalNodeIDs.value)
  if (expanded.has(id)) expanded.delete(id)
  else expanded.add(id)
  expandedPersonalNodeIDs.value = expanded
}

function setPersonalEntryHost(node: PersonalNode, value: string) {
  node.entry_host = value.trim() || null
}

function startPersonalNodeDrag(event: DragEvent, id: number) {
  const source = (event.currentTarget as HTMLElement | null)?.closest('.personal-node-item') as HTMLElement | null
  if (!source || !beginDragPreview(event, source, String(id))) return
  draggedPersonalNodeID.value = id
}

function endPersonalNodeDrag() {
  endDragPreview()
  draggedPersonalNodeID.value = null
  personalDropTargetID.value = null
}

function dragOverPersonalNode(event: DragEvent, id: number) {
  if (draggedPersonalNodeID.value === null || draggedPersonalNodeID.value === id) return
  event.preventDefault()
  personalDropTargetID.value = id
}

function dropPersonalNode(id: number) {
  const sourceID = draggedPersonalNodeID.value
  endPersonalNodeDrag()
  if (sourceID === null || sourceID === id) return
  const oldIndex = personalNodes.value.findIndex((node) => node.id === sourceID)
  const newIndex = personalNodes.value.findIndex((node) => node.id === id)
  if (oldIndex < 0 || newIndex < 0) return
  const values = [...personalNodes.value]
  const [node] = values.splice(oldIndex, 1)
  values.splice(newIndex, 0, node)
  values.forEach((value, position) => { value.position = position + 1 })
  personalNodes.value = values
}

async function savePersonal() {
  if (busy.value) return
  personalFormError.value = ''
  if (!personalName.value.trim() || !personalClientName.value.trim()) {
    personalFormError.value = '名称和同名 Client 不能为空'
    return
  }
  if (!personalRoutingPresetID.value) {
    personalFormError.value = '请选择分流方案'
    return
  }
  const names = personalNodes.value.map((node) => node.custom_name.trim()).filter(Boolean)
  if (new Set(names).size !== names.length) {
    personalFormError.value = '自定义显示名称不能重复'
    return
  }
  if (personalNodes.value.some(node => node.chain_enabled && (!node.dialer_proxy.trim() || names.includes(node.dialer_proxy.trim())))) {
    personalFormError.value = '链式代理的前置策略组不能为空，也不能与订阅节点同名。'
    return
  }
  busy.value = true
  let id = editingPersonal.value?.id
  const creating = id === undefined
  let groupSaved = false
  let nodesSaved = false
  let bindingsSaved = false
  try {
    const body = {
      name: personalName.value.trim(), subscription_title: personalTitle.value.trim(),
      enabled: personalEnabled.value, client_name: personalClientName.value.trim(),
      routing_preset_id: personalRoutingPresetID.value,
      mihomo_template_id: personalMihomoTemplateID.value || null,
      shadowrocket_template_id: personalShadowrocketTemplateID.value || null,
      airport_dns_source_id: personalAirportDNSSourceID.value || null,
    }
    if (id !== undefined) {
      const response = await api<{ personal_subscription: PersonalSubscription }>(`/api/personal-subscriptions/${id}`, { method: 'PATCH', body: JSON.stringify(body) })
      if (response.personal_subscription) editingPersonal.value = response.personal_subscription
    } else {
      const response = await api<{ personal_subscription: PersonalSubscription }>('/api/personal-subscriptions', {
        method: 'POST', body: JSON.stringify(body),
      })
      id = response.personal_subscription.id
      editingPersonal.value = response.personal_subscription
    }
    groupSaved = true
    const submittedNodes = [...personalNodes.value]
    const savedNodes = await api<{ personal_subscription: PersonalSubscription }>(`/api/personal-subscriptions/${id}/nodes`, {
      method: 'PUT',
      body: JSON.stringify({
        nodes: submittedNodes.map((node) => personalNodeRequest(node, node.id > 0 ? node.id : null)),
      }),
    })
    nodesSaved = true
    const saved = savedNodes.personal_subscription.nodes
    const savedIDs = saved.map(node => node.id)
    if (saved.length !== submittedNodes.length || new Set(savedIDs).size !== saved.length) {
      throw new Error('无法确认保存后的节点顺序，请重新打开编辑器。')
    }
    const idMap = new Map<number, number>()
    for (const [index, node] of submittedNodes.entries()) {
      const persisted = saved[index]
      if (persisted.position !== index + 1 || persisted.id <= 0 || persisted.source_type !== node.source_type ||
        persisted.source_id !== node.source_id || (node.id > 0 && node.id !== persisted.id)) {
        throw new Error('无法确认保存后的节点顺序，请重新打开编辑器。')
      }
      idMap.set(node.id, persisted.id)
    }
    const translatedBindings = Object.fromEntries(Object.entries(personalRoutingBindings.value).map(([key, ids]) => [
      key,
      ids.flatMap((nodeID) => {
        const savedID = idMap.get(nodeID)
        return savedID === undefined ? [] : [savedID]
      }),
    ]))
    personalNodes.value = clonePersonalNodes(saved)
    personalRoutingBindings.value = translatedBindings
    const selectedKeys = new Set(selectedPersonalRoutingGroups.value.map(group => group.key))
    const defaults = Object.fromEntries(Object.entries(personalShadowrocketChanges.value).map(([key, target]) => {
      if (target?.type !== 'node' || target.node_id > 0) return [key, target]
      const savedID = idMap.get(target.node_id)
      return [key, savedID ? { ...target, node_id: savedID } : target]
    }))
    personalShadowrocketChanges.value = defaults
    const changes = Object.fromEntries(Object.entries(defaults).filter(([key, target]) => selectedKeys.has(key) || target === null))
    if (Object.values(changes).some(target => target?.type === 'node' && target.node_id <= 0)) {
      throw new Error('无法确认默认策略对应的节点，请重新选择该策略后保存。')
    }
    const settings = await api<{ personal_subscription: PersonalSubscription }>(`/api/personal-subscriptions/${id}/routing-bindings`, {
      method: 'PUT',
      body: JSON.stringify({
        routing_bindings: normalizeRoutingBindings(selectedPersonalRoutingGroups.value, translatedBindings, savedIDs),
        ...(Object.keys(changes).length && { shadowrocket_defaults: changes }),
      }),
    })
    bindingsSaved = true
    if (settings.personal_subscription) editingPersonal.value = settings.personal_subscription
    personalShadowrocketChanges.value = {}
    await loadAll()
    personalModalOpen.value = false
  } catch (reason) {
    const message = reason instanceof Error ? reason.message : '保存个人订阅失败'
    if (groupSaved && !nodesSaved) {
      personalFormError.value = creating
        ? `个人订阅已创建，但节点列表保存失败：${message}`
        : `个人订阅基本信息已保存，但节点列表保存失败：${message}`
      try {
        await loadAll()
        editingPersonal.value = personalSubscriptions.value.find((value) => value.id === id) ?? editingPersonal.value
      } catch (refreshReason) {
        const refreshMessage = refreshReason instanceof Error ? refreshReason.message : '未知错误'
        personalFormError.value += `；刷新服务端状态失败：${refreshMessage}`
      }
    } else if (nodesSaved && !bindingsSaved) {
      personalFormError.value = `个人订阅和节点列表已保存，但分流绑定或默认策略保存失败：${message}`
    } else if (groupSaved) {
      personalFormError.value = `个人订阅已保存，但刷新列表失败：${message}`
    } else {
      personalFormError.value = message
    }
  } finally {
    busy.value = false
  }
}

async function deletePersonal(value: PersonalSubscription) {
  if (!window.confirm(`确定删除个人订阅“${value.name}”吗？`)) return
  await run(async () => {
    await api(`/api/personal-subscriptions/${value.id}`, { method: 'DELETE' })
    await loadAll()
  })
}

function subscriptionURL(value: SubscriptionLinks, format: SubscriptionLinkFormat) {
  switch (format) {
    case 'auto': return value.subscription_auto_url
    case 'mihomo': return value.subscription_mihomo_url
    case 'mihomo-provider': return value.subscription_mihomo_provider_url ?? ''
    case 'shadowrocket': return value.subscription_shadowrocket_url
    case 'base64': return value.subscription_base64_url
  }
}

function openSubscriptionLinkModal(value: SubscriptionLinks) {
  subscriptionLinkTarget.value = value
  subscriptionLinkFormat.value = 'auto'
  subscriptionLinkCopied.value = false
  subscriptionLinkError.value = ''
  subscriptionLinkModalOpen.value = true
}

async function copySubscriptionLink() {
  const value = subscriptionLinkTarget.value
  const format = subscriptionLinkFormat.value
  if (!value) return
  subscriptionLinkCopied.value = false
  subscriptionLinkError.value = ''
  try {
    await navigator.clipboard.writeText(subscriptionURL(value, format))
    if (subscriptionLinkTarget.value === value && subscriptionLinkFormat.value === format) subscriptionLinkCopied.value = true
  } catch {
    subscriptionLinkError.value = '复制失败，请检查浏览器剪贴板权限后重试'
  }
}

function showSubscriptionQR(value: SubscriptionLinks) {
  subscriptionQR.value = value
  subscriptionQROpen.value = true
}

function subscriberLinks(value: Subscriber): SubscriptionLinks {
  return {
    name: value.username,
    subscription_base64_url: value.subscription_base64_url ?? value.subscription_url ?? '',
    subscription_mihomo_url: value.subscription_mihomo_url ?? '',
    subscription_shadowrocket_url: value.subscription_shadowrocket_url ?? '',
    subscription_auto_url: value.subscription_auto_url ?? '',
  }
}

function personalSourceLabel(value: string, candidate = false) {
	if (value === 'remote_source') return '机场订阅（全部节点）'
	if (value === 'remote_node') return '机场订阅节点'
  if (candidate) return value === 'proxy' ? '受管 Proxy 节点' : value === 'relay' ? '本地中转' : '外部 Landing 节点'
  return value === 'proxy' ? '本地 Proxy' : value === 'relay' ? '中转 Relay' : '外部节点 Landing'
}

async function previewPersonal(format: 'mihomo' | 'shadowrocket') {
  const subscription = editingPersonal.value
  if (!subscription || personalPreviewLoading.value) return
  const title = format === 'mihomo' ? 'Mihomo 预览' : 'Shadowrocket 预览'
  personalPreviewError.value = ''
  personalPreviewLoading.value = format
  try {
    const result = await api<{ yaml?: string; conf?: string; chain_warning?: string; policy_warning?: string }>(`/api/personal-subscriptions/${subscription.id}/${format}-preview`)
    if (!personalModalOpen.value || editingPersonal.value !== subscription) return
    const content = format === 'mihomo' ? result?.yaml : result?.conf
    if (!content?.trim()) {
      personalPreviewError.value = `${title}失败，服务器未返回配置内容。`
      return
    }
    personalPreviewTitle.value = title
    personalPreviewContent.value = content
    personalPreviewWarning.value = [result.chain_warning, result.policy_warning].filter(Boolean).join(' ')
    personalPreviewOpen.value = true
  } catch (reason) {
    if (personalModalOpen.value && editingPersonal.value === subscription) {
      personalPreviewError.value = reason instanceof Error ? reason.message : `${title}失败，请重试。`
    }
  } finally {
    personalPreviewLoading.value = null
  }
}

function personalStatusType(value: string) {
  return value === 'ready' ? 'success' : 'warning'
}

function openCreateNode() {
  nodeFormError.value = ''
  editingNode.value = null
  nodeName.value = ''
  nodeMode.value = 'direct'
  nodeTargetProxyID.value = proxies.value.find(publishedProxySupported)?.id ?? null
  nodeSourceServerID.value = null
  resetNodeEndpointForMode()
  nodeTrafficMultiplier.value = 1
  nodeEnabled.value = true
  nodePlanIDs.value = []
  nodeModalOpen.value = true
}

function openEditNode(value: PublishedNode) {
  nodeFormError.value = ''
  editingNode.value = value
  nodeName.value = value.name
  nodeMode.value = value.mode
  nodeTargetProxyID.value = value.target_proxy_id
  nodeSourceServerID.value = value.source_server_id ?? null
  nodeEntryAddressMode.value = value.entry_host_mode
  nodeExistingEntryHost.value = ''
  nodeEntryHost.value = value.entry_host
  nodeEntryPortMode.value = value.entry_port_mode
  nodeEntryPort.value = value.mode === 'relay' ? value.entry_port : null
  nodeTrafficMultiplier.value = value.traffic_multiplier
  nodeEnabled.value = value.enabled
  nodePlanIDs.value = plans.value.filter((plan) => plan.nodes.some((node) => node.id === value.id)).map((plan) => plan.id)
  nodeModalOpen.value = true
}

function resetNodeEndpointForMode() {
  nodeEntryAddressMode.value = nodeMode.value === 'relay' ? 'auto' : 'inherit'
  nodeExistingEntryHost.value = ''
  nodeEntryHost.value = ''
  nodeEntryPortMode.value = nodeMode.value === 'relay' ? 'auto' : 'inherit'
  nodeEntryPort.value = null
}

function resetExistingEntryAddress() {
  nodeExistingEntryHost.value = nodeExistingAddresses.value[0]?.host ?? ''
}

function onNodeEntryAddressModeChange(value: EntryAddressChoice) {
  nodeEntryAddressMode.value = value
  if (value === 'existing') resetExistingEntryAddress()
}

function toggleNodePlan(id: number, checked: boolean) {
  if (checked && !nodePlanIDs.value.includes(id)) nodePlanIDs.value.push(id)
  if (!checked) nodePlanIDs.value = nodePlanIDs.value.filter((value) => value !== id)
}

async function saveNode() {
  nodeFormError.value = ''
  const multiplier = nodeTrafficMultiplier.value
  if (multiplier === null || !Number.isFinite(multiplier) || multiplier < 0.1 || multiplier > 5 ||
    Math.abs(multiplier * 100 - Math.round(multiplier * 100)) > 1e-8) {
    nodeFormError.value = '流量倍率必须为 0.10–5.00，且最多两位小数'
    return
  }
  const entryHost = nodeEntryAddressMode.value === 'existing'
    ? nodeExistingEntryHost.value
    : nodeEntryAddressMode.value === 'manual' ? nodeEntryHost.value.trim() : ''
  if ((nodeEntryAddressMode.value === 'existing' || nodeEntryAddressMode.value === 'manual') && !entryHost) {
    nodeFormError.value = '请选择或填写入口域名 / IP'
    return
  }
  if (nodeMode.value === 'relay' && nodeEntryPortMode.value === 'manual' &&
    (!Number.isInteger(nodeEntryPort.value) || (nodeEntryPort.value ?? 0) < 1 || (nodeEntryPort.value ?? 0) > 65535)) {
    nodeFormError.value = '入口端口必须在 1–65535 之间。'
    return
  }
  const entryHostMode = nodeMode.value === 'direct'
    ? (nodeEntryAddressMode.value === 'inherit' ? 'inherit' : 'manual')
    : (nodeEntryAddressMode.value === 'auto' ? 'auto' : 'manual')
  const entryPortMode = nodeMode.value === 'relay' ? nodeEntryPortMode.value : 'inherit'
  const endpoint = {
    entry_host_mode: entryHostMode,
    entry_host: entryHost,
    entry_port_mode: entryPortMode,
    entry_port: nodeMode.value === 'relay' && nodeEntryPortMode.value === 'manual' ? nodeEntryPort.value : null,
  }
  await run(async () => {
    if (editingNode.value) {
      await api(`/api/admin/subscription/nodes/${editingNode.value.id}`, {
        method: 'PATCH', body: JSON.stringify({
          name: nodeName.value, traffic_multiplier: multiplier, enabled: nodeEnabled.value,
          plan_ids: nodePlanIDs.value, ...endpoint,
        }),
      })
    } else {
      await api('/api/admin/subscription/nodes', {
        method: 'POST',
        body: JSON.stringify({
          name: nodeName.value, mode: nodeMode.value, target_proxy_id: nodeTargetProxyID.value,
          source_server_id: nodeMode.value === 'relay' ? nodeSourceServerID.value : null,
          traffic_multiplier: multiplier, enabled: nodeEnabled.value, plan_ids: nodePlanIDs.value, ...endpoint,
        }),
      })
    }
    nodeModalOpen.value = false
    await loadAll()
  })
}

async function deleteNode(value: PublishedNode) {
  if (!window.confirm(`确定删除发布节点“${value.name}”吗？`)) return
  await run(async () => {
    await api(`/api/admin/subscription/nodes/${value.id}`, { method: 'DELETE' })
    await loadAll()
  })
}

function openCreatePlan() {
  planFormError.value = ''
  editingPlan.value = null
  planName.value = ''
  planSubscriptionTitle.value = ''
  planEnabled.value = true
  planTrafficGiB.value = ''
  planNodeIDs.value = []
  planRoutingBindings.value = {}
  planRoutingPresetID.value = defaultRoutingPreset.value?.id ?? routingPresets.value.find((value) => value.enabled)?.id ?? 0
  planMihomoTemplateID.value = 0
  planShadowrocketTemplateID.value = 0
  planBindingEditorKey.value++
  planModalOpen.value = true
}

function populatePlanForm(value: Plan) {
  editingPlan.value = value
  planName.value = value.name
  planSubscriptionTitle.value = value.subscription_title
  planEnabled.value = value.enabled
  planTrafficGiB.value = value.traffic_limit_bytes === null ? '' : String(value.traffic_limit_bytes / 1024 ** 3)
  planNodeIDs.value = value.nodes.map((node) => node.id)
  planRoutingBindings.value = cloneRoutingBindings(value.routing_bindings)
  planRoutingPresetID.value = value.routing_preset_id
  planMihomoTemplateID.value = value.mihomo_template_id ?? 0
  planShadowrocketTemplateID.value = value.shadowrocket_template_id ?? 0
}

function openEditPlan(value: Plan) {
  planFormError.value = ''
  populatePlanForm(value)
  planBindingEditorKey.value++
  planModalOpen.value = true
}

function togglePlanNode(id: number, checked: boolean) {
  if (checked && !planNodeIDs.value.includes(id)) planNodeIDs.value.push(id)
  if (!checked) {
    planNodeIDs.value = planNodeIDs.value.filter((value) => value !== id)
    planRoutingBindings.value = pruneRoutingBindingNode(planRoutingBindings.value, id)
  }
}

function movePlanNode(index: number, direction: -1 | 1) {
  const target = index + direction
  if (target < 0 || target >= planNodeIDs.value.length) return
  const values = [...planNodeIDs.value]
  ;[values[index], values[target]] = [values[target], values[index]]
  planNodeIDs.value = values
}

function routingLines(value: string) {
  return value.split(/\r?\n/).map((line) => line.trim()).filter(Boolean)
}

function openRoutingPreview(title: string, groups: RoutingGroup[], rules: string[], providers: RoutingRuleProvider[], help: string) {
  routingPreviewTitle.value = title
  routingPreviewGroups.value = cloneRoutingGroups(groups)
  routingPreviewRules.value = [...rules]
  routingPreviewProviders.value = cloneRoutingProviders(providers)
  routingPreviewHelp.value = help
  routingPreviewOpen.value = true
}

function viewSelectedPlanRouting() {
  const value = routingPresets.value.find((preset) => preset.id === planRoutingPresetID.value)
  if (!value) {
    planFormError.value = '请选择分流方案'
    return
  }
  openRoutingPreview(
    value.name, value.groups, value.rules, value.rule_providers,
    '共享订阅会实时使用该分流方案的最新内容；请到“分流模板”页面统一编辑。',
  )
}

function viewBuiltinTemplate() {
  if (!builtinMihomo.value) return
  templatePreviewTitle.value = '内置默认 Mihomo 模板'
  templatePreviewContent.value = builtinMihomo.value.yaml
  templatePreviewOpen.value = true
}

function copyBuiltinTemplate() {
  if (!builtinMihomo.value) return
  editingTemplate.value = null
  templateName.value = '内置默认 Mihomo 模板 - 副本'
  templateType.value = 'mihomo'
  templateEnabled.value = true
  templateContent.value = builtinMihomo.value.yaml.trim()
  templateFormError.value = ''
  templateModalOpen.value = true
}

async function savePlan() {
  if (busy.value) return
  planFormError.value = ''

  const name = planName.value.trim()
  if (!name) {
    planFormError.value = '共享订阅名称不能为空'
    return
  }
  const trafficRaw = String(planTrafficGiB.value ?? '').trim()
  const trafficGiB = trafficRaw === '' ? null : Number(trafficRaw)
  if (trafficGiB !== null && (!Number.isFinite(trafficGiB) || trafficGiB < 0)) {
    planFormError.value = '流量额度必须是有限且不小于 0 的数字'
    return
  }
  const trafficLimit = trafficGiB === null ? null : Math.round(trafficGiB * 1024 ** 3)
  if (trafficLimit !== null && !Number.isFinite(trafficLimit)) {
    planFormError.value = '流量额度必须是有限且不小于 0 的数字'
    return
  }
  if (!planRoutingPresetID.value) {
    planFormError.value = '请选择分流方案'
    return
  }
  const body = {
    name, subscription_title: planSubscriptionTitle.value.trim(),
    enabled: planEnabled.value, traffic_limit_bytes: trafficLimit,
    routing_preset_id: planRoutingPresetID.value,
    mihomo_template_id: planMihomoTemplateID.value || null,
    shadowrocket_template_id: planShadowrocketTemplateID.value || null,
  }

  busy.value = true
  let id = editingPlan.value?.id
  const creating = id === undefined
  let planSaved = false
  let nodesSaved = false
  let bindingsSaved = false
  try {
    if (id !== undefined) {
      await api(`/api/admin/subscription/plans/${id}`, { method: 'PATCH', body: JSON.stringify(body) })
    } else {
      const created = await api<{ plan: Plan }>('/api/admin/subscription/plans', { method: 'POST', body: JSON.stringify(body) })
      id = created.plan.id
    }
    planSaved = true
    await api(`/api/admin/subscription/plans/${id}/nodes`, {
      method: 'PUT', body: JSON.stringify({ node_ids: planNodeIDs.value }),
    })
    nodesSaved = true
    await api(`/api/admin/subscription/plans/${id}/routing-bindings`, {
      method: 'PUT',
      body: JSON.stringify({
        routing_bindings: normalizeRoutingBindings(selectedPlanRoutingGroups.value, planRoutingBindings.value, planNodeIDs.value),
      }),
    })
    bindingsSaved = true
    await loadAll()
    planModalOpen.value = false
  } catch (reason) {
    const message = reason instanceof Error ? reason.message : '保存共享订阅失败'
    if (planSaved && !nodesSaved) {
      planFormError.value = creating
        ? `共享订阅已创建，但节点列表保存失败：${message}`
        : `共享订阅基本信息已保存，但节点列表保存失败：${message}`
      try {
        await loadAll()
        const current = plans.value.find((value) => value.id === id)
        if (current) populatePlanForm(current)
      } catch (refreshReason) {
        const refreshMessage = refreshReason instanceof Error ? refreshReason.message : '未知错误'
        planFormError.value += `；刷新服务端状态失败：${refreshMessage}`
      }
    } else if (nodesSaved && !bindingsSaved) {
      planFormError.value = `共享订阅和节点列表已保存，但策略组节点绑定保存失败：${message}`
    } else if (planSaved) {
      planFormError.value = `共享订阅已保存，但刷新列表失败：${message}`
    } else {
      planFormError.value = message
    }
  } finally {
    busy.value = false
  }
}

async function deletePlan(value: Plan) {
  if (!window.confirm(`确定删除共享订阅“${value.name}”吗？`)) return
  await run(async () => {
    await api(`/api/admin/subscription/plans/${value.id}`, { method: 'DELETE' })
    await loadAll()
  })
}

function openCreateRoutingPreset() {
  editingRoutingPreset.value = null
  routingName.value = ''
  routingEnabled.value = true
  routingGroups.value = []
  routingProviders.value = []
  routingRulesText.value = ''
  routingFormError.value = ''
  resetRoutingINI()
  routingGroupsExpanded.value = true
  routingProvidersExpanded.value = true
  routingRulesExpanded.value = true
  routingModalOpen.value = true
}

function openEditRoutingPreset(value: RoutingPreset) {
  editingRoutingPreset.value = value
  routingName.value = value.name
  routingEnabled.value = value.enabled
  routingGroups.value = cloneRoutingGroups(value.groups)
  routingProviders.value = cloneRoutingProviders(value.rule_providers)
  routingRulesText.value = value.rules.join('\n')
  routingFormError.value = ''
  resetRoutingINI()
  routingGroupsExpanded.value = true
  routingProvidersExpanded.value = true
  routingRulesExpanded.value = true
  routingModalOpen.value = true
}

function routingVisualSnapshot() {
  return JSON.stringify([routingName.value, routingEnabled.value, routingGroups.value, routingProviders.value, routingRulesText.value])
}
function resetRoutingINI() {
  routingEditorMode.value = 'visual'
  routingINI.value = '[custom]\n'
  routingINIOriginal.value = routingINI.value
  routingINIRevision.value = ''
  routingINIPersonalID.value = null
  routingINISubscriberID.value = null
  routingINILoaded.value = false
  routingINIPreview.value = null
  routingINIPreviewSource.value = ''
  routingVisualOriginal.value = routingVisualSnapshot()
}
function closeRoutingEditor() {
  if ((routingVisualSnapshot() !== routingVisualOriginal.value || routingINI.value !== routingINIOriginal.value) && !window.confirm('存在未保存的分流方案修改，确定关闭吗？')) return
  routingModalOpen.value = false
}
async function switchRoutingEditor(mode: 'visual' | 'ini') {
  if (mode === routingEditorMode.value) return
  const dirty = routingEditorMode.value === 'visual' ? routingVisualSnapshot() !== routingVisualOriginal.value : routingINI.value !== routingINIOriginal.value
  if (dirty && !window.confirm('当前编辑模式有未保存的修改。切换后草稿会保留，但保存只应用当前模式的内容。继续吗？')) return
  routingFormError.value = ''
  if (mode === 'ini' && !routingINILoaded.value) {
    try {
      if (editingRoutingPreset.value) {
        const value = await api<{ source: string; revision: string }>(`/api/admin/subscription/routing-presets/${editingRoutingPreset.value.id}/ini`)
        routingINI.value = value.source
        routingINIOriginal.value = value.source
        routingINIRevision.value = value.revision
      }
      routingINILoaded.value = true
    } catch (reason) { routingFormError.value = reason instanceof Error ? reason.message : '读取 INI 失败'; return }
  }
  routingEditorMode.value = mode
}
async function importRoutingINI(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  if (file.size > 10 * 1024) { routingFormError.value = 'INI 文件不能超过 10 KiB'; input.value = ''; return }
  try {
    routingINI.value = new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer())
    routingINIPreview.value = null
    routingFormError.value = ''
  } catch { routingFormError.value = '文件不是有效的 UTF-8 文本' }
  input.value = ''
}
function exportRoutingINI() {
  const url = URL.createObjectURL(new Blob([routingINI.value], { type: 'text/plain;charset=utf-8' }))
  const link = document.createElement('a'); link.href = url; link.download = 'routing.ini'; link.click(); URL.revokeObjectURL(url)
}
async function previewRoutingINI() {
  routingFormError.value = ''
  try {
    const result = await api<RoutingINIPreview>('/api/admin/subscription/routing-ini/preview', { method: 'POST', body: JSON.stringify({ source: routingINI.value, preset_id: editingRoutingPreset.value?.id, personal_subscription_id: routingINIPersonalID.value ?? undefined, subscriber_user_id: routingINISubscriberID.value ?? undefined }) })
    routingINIPreview.value = result
    routingINIPreviewSource.value = routingINI.value
  } catch (reason) { routingFormError.value = reason instanceof Error ? reason.message : '验证失败' }
}
async function saveRoutingINI() {
  if (!routingName.value.trim()) { routingFormError.value = '名称不能为空'; return }
  if (!routingINIPreview.value || routingINIPreviewSource.value !== routingINI.value || routingINIPreview.value.result.diagnostics.length || routingINIPreview.value.changes.invalid_binding_groups.length) { routingFormError.value = '请先验证并处理错误和绑定冲突'; return }
  if (editingRoutingPreset.value && routingINIPreview.value.revision !== routingINIRevision.value) { routingFormError.value = '方案已更改，请重新打开编辑器'; return }
  try {
    const id = editingRoutingPreset.value?.id
    await api(id ? `/api/admin/subscription/routing-presets/${id}/ini` : '/api/admin/subscription/routing-ini', { method: id ? 'PUT' : 'POST', body: JSON.stringify(id ? { source: routingINI.value, revision: routingINIRevision.value } : { source: routingINI.value, name: routingName.value.trim(), enabled: routingEnabled.value }) })
    routingModalOpen.value = false
    await loadAll()
  } catch (reason) { routingFormError.value = reason instanceof Error ? reason.message : '保存失败' }
}

async function saveRoutingPreset() {
  if (routingEditorMode.value === 'ini') { await saveRoutingINI(); return }
  routingFormError.value = ''
  const rules = routingLines(routingRulesText.value)
  if (!routingName.value.trim() || routingGroups.value.length === 0) {
    routingFormError.value = '名称和至少一个策略组不能为空'
    return
  }
  await run(async () => {
    const id = editingRoutingPreset.value?.id
    await api(id ? `/api/admin/subscription/routing-presets/${id}` : '/api/admin/subscription/routing-presets', {
      method: id ? 'PATCH' : 'POST',
      body: JSON.stringify({
        name: routingName.value.trim(), enabled: routingEnabled.value, groups: routingGroups.value,
        rule_providers: routingProviders.value, rules,
      }),
    })
    routingModalOpen.value = false
    await loadAll()
  })
}

async function copyRoutingPreset(value: RoutingPreset) {
  if (busy.value || value.is_default) return
  await run(async () => {
    await api('/api/admin/subscription/routing-presets', {
      method: 'POST',
      body: JSON.stringify(createRoutingPresetCopyPayload(
        value,
        routingPresets.value.map((preset) => preset.name),
      )),
    })
    await loadAll()
  })
}

function addRoutingProvider() {
  routingProviders.value.push({
    name: '', url: '', type: 'http', behavior: 'classical', format: 'text', interval: 86400,
  })
}

function ruleUsesProvider(rule: string, name: string) {
  const parts = rule.split(',').map((part) => part.trim())
  return parts[0] === 'RULE-SET' && parts[1] === name
}

function setRoutingProviderName(index: number, name: string) {
  const oldName = routingProviders.value[index]?.name
  if (oldName === undefined || oldName === name) return
  routingProviders.value[index].name = name
  routingRulesText.value = routingLines(routingRulesText.value).map((rule) => {
    const parts = rule.split(',').map((part) => part.trim())
    if (parts[0] === 'RULE-SET' && parts[1] === oldName) parts[1] = name
    return parts.join(',')
  }).join('\n')
  routingFormError.value = ''
}

function removeRoutingProvider(index: number) {
  const provider = routingProviders.value[index]
  const referencedAt = provider
    ? routingLines(routingRulesText.value).findIndex((rule) => ruleUsesProvider(rule, provider.name))
    : -1
  if (provider && referencedAt >= 0) {
    routingFormError.value = `规则源“${provider.name}”仍被第 ${referencedAt + 1} 条 Rule 使用，请先解除引用`
    return
  }
  routingProviders.value.splice(index, 1)
  routingFormError.value = ''
}

async function deleteRoutingPreset(value: RoutingPreset) {
  if (value.is_default || !window.confirm(`确定删除分流方案“${value.name}”吗？`)) return
  await run(async () => {
    await api(`/api/admin/subscription/routing-presets/${value.id}`, { method: 'DELETE' })
    await loadAll()
  })
}

function viewBuiltinShadowrocketTemplate() {
  if (!builtinShadowrocket.value) return
  templatePreviewTitle.value = builtinShadowrocket.value.name
  templatePreviewContent.value = builtinShadowrocket.value.conf
  templatePreviewOpen.value = true
}

function copyBuiltinShadowrocketTemplate() {
  if (!builtinShadowrocket.value) return
  openCreateTemplate()
  templateName.value = '内置默认 Shadowrocket 模板 - 副本'
  templateType.value = 'shadowrocket'
  templateContent.value = builtinShadowrocket.value.conf
}

function resetTemplateContent() {
  templateContent.value = templateType.value === 'shadowrocket'
    ? builtinShadowrocket.value?.conf ?? ''
    : 'dns:\n  enable: true'
}

function openCreateTemplate() {
  editingTemplate.value = null
  templateName.value = ''
  templateType.value = 'mihomo'
  templateEnabled.value = true
  templateContent.value = 'dns:\n  enable: true'
  templateFormError.value = ''
  templateModalOpen.value = true
}

function openEditTemplate(value: SubscriptionTemplate) {
  editingTemplate.value = value
  templateName.value = value.name
  templateEnabled.value = value.enabled
  templateType.value = value.type
  templateContent.value = value.content
  templateFormError.value = ''
  templateModalOpen.value = true
}

async function saveTemplate() {
  templateFormError.value = ''
  if (!templateName.value.trim() || !templateContent.value.trim()) {
    templateFormError.value = '名称和模板内容不能为空'
    return
  }
  await run(async () => {
    const id = editingTemplate.value?.id
    await api(id ? `/api/admin/subscription/templates/${id}` : '/api/admin/subscription/templates', {
      method: id ? 'PATCH' : 'POST',
      body: JSON.stringify({ name: templateName.value.trim(), enabled: templateEnabled.value, type: templateType.value, content: templateContent.value }),
    })
    templateModalOpen.value = false
    await loadAll()
  })
}

async function deleteTemplate(value: SubscriptionTemplate) {
  if (!window.confirm(`确定删除订阅模板“${value.name}”吗？`)) return
  await run(async () => {
    await api(`/api/admin/subscription/templates/${value.id}`, { method: 'DELETE' })
    await loadAll()
  })
}

async function openUser(value: Subscriber) {
  await run(async () => {
    const response = await api<{ user: Subscriber }>(`/api/admin/subscription/users/${value.user_id}`)
    selectedUser.value = response.user
    userPlanID.value = response.user.plan_id ?? 0
    userEnabled.value = response.user.enabled
    userExpiresAt.value = formatClientExpirationInput(response.user.expires_at)
    userResetMode.value = response.user.traffic_reset_mode
    userResetDay.value = response.user.traffic_reset_day
    userResetTime.value = response.user.traffic_reset_time
    userBillingMonths.value = response.user.billing_period_months ?? 0
    userFormError.value = ''
    userModalOpen.value = true
  })
}

async function saveUser() {
  const value = selectedUser.value
  if (!value) return
  userFormError.value = ''
  if (userResetMode.value === 'monthly' && (!Number.isInteger(userResetDay.value) || userResetDay.value < 1 || userResetDay.value > 31)) {
    userFormError.value = '每月重置日期必须是 1–31 的整数'
    return
  }
  if (userResetMode.value === 'monthly' && !/^(?:[01]\d|2[0-3]):[0-5]\d$/.test(userResetTime.value)) {
    userFormError.value = '每月重置时间必须是有效的 HH:mm'
    return
  }
  if (![0, 1, 3, 6, 12].includes(userBillingMonths.value)) {
    userFormError.value = '付款周期仅支持未设置、1、3、6 或 12 个月'
    return
  }
  await run(async () => {
    await api(`/api/admin/subscription/users/${value.user_id}`, {
      method: 'PATCH',
      body: JSON.stringify({
        plan_id: userPlanID.value || null,
        enabled: userEnabled.value,
        expires_at: userExpiresAt.value || null,
        traffic_reset_mode: userResetMode.value,
        traffic_reset_day: userResetDay.value,
        traffic_reset_time: userResetTime.value,
        billing_period_months: userBillingMonths.value || null,
      }),
    })
    userModalOpen.value = false
    await loadAll()
  })
}

async function resetUserTraffic() {
  const value = selectedUser.value
  if (!value || !window.confirm(`确定重置 ${value.username} 的本周期流量吗？`)) return
  await run(async () => {
    const response = await api<{ user: Subscriber }>(`/api/admin/subscription/users/${value.user_id}/traffic/reset`, { method: 'POST' })
    Object.assign(value, response.user)
    await loadAll()
  })
}

async function reviewUserPassword(action: 'approve' | 'reject') {
  const request = selectedUser.value?.password_request
  if (!request) return
  await run(async () => {
    await api(`/api/admin/password-change-requests/${request.id}/${action}`, { method: 'POST' })
    if (selectedUser.value) selectedUser.value.password_request = undefined
  })
}

function nodeDisplayName(value: PublishedNode) {
  return `${value.name} [${Number(value.traffic_multiplier.toFixed(2))}×]`
}

function nodePlanNames(nodeID: number) {
  return plans.value.filter((plan) => plan.nodes.some((node) => node.id === nodeID)).map((plan) => plan.name).join('、')
}

onMounted(async () => {
  try {
    await loadAll()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '无法加载订阅管理数据'
  } finally {
    loading.value = false
  }
})
onUnmounted(() => {
  if (draggedPersonalSubscriptionID.value !== null) endPersonalSubscriptionDrag()
  if (draggedPublishedNodeID.value !== null) endPublishedNodeDrag()
  if (draggedPersonalNodeID.value !== null) endPersonalNodeDrag()
})
</script>

<template>
  <ErrorDialog v-model:message="error" />
  <div class="subscription-tabs" role="tablist">
    <n-button v-for="tab in tabs" :key="tab.id" :type="activeTab === tab.id ? 'primary' : 'default'" @click="emit('selectTab', tab.id)">{{ tab.label }}</n-button>
  </div>
  <div v-if="loading" class="loading-row"><n-spin size="small" /><span>正在加载订阅管理…</span></div>

  <section v-else-if="activeTab === 'personal'" class="subscription-section subscription-merged-section">
    <div class="subscription-subsection">
      <div class="section-heading"><h3 class="system-info-title">个人订阅</h3><n-button type="primary" :disabled="reorderingPersonalSubscriptionID !== null" @click="openCreatePersonal">新增个人订阅</n-button></div>
      <n-empty v-if="personalSubscriptions.length === 0" description="暂无个人订阅" />
      <TransitionGroup v-else tag="div" class="personal-subscription-grid" name="subscription-card-order">
        <n-card
          v-for="value in personalSubscriptions"
          :key="value.id"
          class="personal-subscription-card subscription-sort-card"
          :class="{
            'subscription-card-dragging': draggedPersonalSubscriptionID === value.id,
            'subscription-card-drop-target': personalSubscriptionDropTargetID === value.id,
          }"
          @dragover="dragOverPersonalSubscription($event, value.id)"
          @dragleave="personalSubscriptionDropTargetID === value.id && (personalSubscriptionDropTargetID = null)"
          @drop.prevent="dropPersonalSubscription(value.id)"
        >
          <template #header>
            <div class="personal-subscription-header">
              <span
                class="drag-handle"
                :class="{ 'drag-handle--disabled': reorderingPersonalSubscriptionID !== null }"
                :draggable="reorderingPersonalSubscriptionID === null"
                title="拖动排序"
                aria-label="拖动个人订阅排序"
                @dragstart="startPersonalSubscriptionDrag($event, value.id)"
                @dragend="endPersonalSubscriptionDrag"
              ><span></span><span></span><span></span></span>
              <div><strong>{{ value.name }}</strong><span>Client：{{ value.client_name }}</span></div>
            </div>
          </template>
          <template #header-extra><n-tag :type="value.enabled ? 'success' : 'default'">{{ value.enabled ? '启用' : '停用' }}</n-tag></template>
          <div class="personal-subscription-summary">
            <div><span>节点 / 分流</span><strong>{{ value.nodes.length }} 个节点 · {{ value.routing_preset_name }}</strong></div>
            <div><span>Mihomo 模板</span><strong>{{ value.mihomo_template_name || '内置默认' }}</strong></div>
            <div><span>Shadowrocket 模板</span><strong>{{ value.shadowrocket_template_name || '内置默认' }}</strong></div>
          </div>
          <div class="personal-subscription-actions">
            <n-button size="small" secondary :disabled="reorderingPersonalSubscriptionID !== null" @click="openSubscriptionLinkModal(value)">复制链接</n-button>
            <n-button size="small" secondary :disabled="reorderingPersonalSubscriptionID !== null" @click="showSubscriptionQR(value)">二维码</n-button>
            <n-button size="small" secondary :disabled="reorderingPersonalSubscriptionID !== null" @click="openEditPersonal(value)">编辑</n-button>
            <n-button size="small" type="error" secondary :disabled="reorderingPersonalSubscriptionID !== null" @click="deletePersonal(value)">删除</n-button>
          </div>
        </n-card>
      </TransitionGroup>
    </div>
    <div class="subscription-subsection">
      <RemoteSubscriptionsView />
    </div>
  </section>

  <section v-else-if="activeTab === 'plans'" class="subscription-section subscription-merged-section">
    <div class="subscription-subsection">
      <div class="section-heading"><h3 class="system-info-title">共享订阅</h3><n-button type="primary" @click="openCreatePlan">新增共享订阅</n-button></div>
      <n-empty v-if="plans.length === 0" description="暂无共享订阅" />
      <div v-else class="subscription-plan-grid">
        <n-card v-for="value in plans" :key="value.id" class="subscription-plan-card subscription-overview-card" size="small" :title="value.name">
          <template #header-extra><n-tag :type="value.enabled ? 'success' : 'default'" size="small">{{ value.enabled ? '启用' : '停用' }}</n-tag></template>
          <div class="subscription-plan-summary"><span>流量额度：<strong>{{ value.traffic_limit_bytes !== null ? formatClientTrafficBytes(value.traffic_limit_bytes) : '不限流量' }}</strong></span><span>节点数量：<strong>{{ value.nodes.length }} 个</strong></span></div>
          <div class="subscription-card-actions"><n-button size="small" secondary @click="openEditPlan(value)">编辑</n-button><n-button size="small" type="error" secondary @click="deletePlan(value)">删除</n-button></div>
        </n-card>
      </div>
    </div>

    <div class="subscription-subsection subscription-users-subsection">
      <div class="section-heading"><h3 class="system-info-title">订阅用户</h3></div>
      <n-empty v-if="users.length === 0" description="暂无订阅用户" />
      <div v-else class="subscription-user-grid">
        <n-card v-for="value in users" :key="value.user_id" class="subscription-user-card subscription-overview-card" size="small" :title="value.username">
          <template #header-extra><n-tag :type="value.active ? 'success' : 'warning'" size="small">{{ statusLabels[value.status] ?? value.status }}</n-tag></template>
          <div class="personal-subscription-summary">
            <div><span>共享订阅</span><strong>{{ value.plan_name || '未开通' }}</strong></div>
            <div><span>已用 / 总量</span><strong>{{ formatClientTrafficBytes(value.used_bytes) }} / {{ value.traffic_limit_bytes !== null ? formatClientTrafficBytes(value.traffic_limit_bytes) : '不限' }}</strong></div>
            <div><span>到期时间</span><strong>{{ value.expires_at ? formatTime(value.expires_at) : '不限' }}</strong></div>
            <div><span>节点数量</span><strong>{{ value.enabled_node_count }} 个</strong></div>
          </div>
          <div class="subscription-card-actions"><n-button size="small" secondary @click="openUser(value)">查看 / 编辑</n-button></div>
        </n-card>
      </div>
    </div>

    <div class="subscription-subsection">
      <div class="section-heading"><h3 class="system-info-title">发布节点</h3><n-button type="primary" :disabled="proxies.length === 0 || reorderingPublishedNodeID !== null" @click="openCreateNode">新增发布节点</n-button></div>
      <n-empty v-if="nodes.length === 0" description="暂无发布节点" />
      <TransitionGroup v-else tag="div" class="published-node-list" name="subscription-card-order">
        <n-card
          v-for="value in nodes"
          :key="value.id"
          class="published-node-card subscription-sort-card"
          :class="{
            'subscription-card-dragging': draggedPublishedNodeID === value.id,
            'subscription-card-drop-target': publishedNodeDropTargetID === value.id,
          }"
          @dragover="dragOverPublishedNode($event, value.id)"
          @dragleave="publishedNodeDropTargetID === value.id && (publishedNodeDropTargetID = null)"
          @drop.prevent="dropPublishedNode(value.id)"
        >
          <div class="published-node-row">
            <span
              class="drag-handle"
              :class="{ 'drag-handle--disabled': reorderingPublishedNodeID !== null }"
              :draggable="reorderingPublishedNodeID === null"
              title="拖动排序"
              aria-label="拖动发布节点排序"
              @dragstart="startPublishedNodeDrag($event, value.id)"
              @dragend="endPublishedNodeDrag"
            ><span></span><span></span><span></span></span>
            <div class="published-node-identity">
              <div><strong>{{ nodeDisplayName(value) }}</strong><n-tag :type="value.enabled ? 'success' : 'default'" size="small">{{ value.enabled ? '启用' : '停用' }}</n-tag></div>
              <span>{{ value.mode === 'direct' ? '单一节点' : '中转 + 落地' }}</span>
            </div>
            <dl class="published-node-details">
              <div><dt>入口</dt><dd>{{ value.entry_address }}:{{ value.entry_port }}</dd></div>
              <div><dt>所属共享订阅</dt><dd>{{ nodePlanNames(value.id) || '未加入共享订阅' }}</dd></div>
              <div class="published-node-route"><dt>链路</dt><dd v-if="value.mode === 'relay'">{{ value.source_server_name }} · Realm → {{ value.target_server_name }} · {{ value.target_proxy_name }}</dd><dd v-else>{{ value.target_server_name }} · {{ value.target_proxy_name }}</dd></div>
            </dl>
            <div class="published-node-actions">
              <n-button size="small" secondary :disabled="reorderingPublishedNodeID !== null" @click="openEditNode(value)">编辑</n-button>
              <n-button size="small" type="error" secondary :disabled="reorderingPublishedNodeID !== null" @click="deleteNode(value)">删除</n-button>
            </div>
          </div>
        </n-card>
      </TransitionGroup>
    </div>
  </section>

  <section v-else class="subscription-section configuration-grid">
    <p class="form-help">通用分流方案负责策略组、规则源和 Rules；客户端模板只负责对应客户端的基础配置。个人订阅和共享订阅分别选择一套分流方案，以及独立的 Mihomo、Shadowrocket 模板。</p>
    <n-card title="通用分流方案" :bordered="true">
      <p class="form-help">修改分流方案后，所有引用它的个人订阅和共享订阅会在客户端下一次刷新时使用最新内容。</p>
      <n-button type="primary" @click="openCreateRoutingPreset">新增分流方案</n-button>
      <div class="configuration-list">
        <div v-for="value in routingPresets" :key="value.id" class="invitation-row">
          <div class="routing-preset-summary"><strong>{{ value.name }} <n-tag v-if="value.is_default" type="info" size="small">默认</n-tag> <n-tag :type="value.enabled ? 'success' : 'default'" size="small">{{ value.enabled ? '已启用' : '已停用' }}</n-tag></strong><span>{{ value.groups.length }} 个分组 · {{ value.rules.length }} 条规则</span></div>
          <div class="routing-preset-actions"><n-button secondary size="small" @click="openEditRoutingPreset(value)">编辑</n-button><n-button v-if="!value.is_default" secondary size="small" :disabled="busy" @click="copyRoutingPreset(value)">复制</n-button><n-button v-if="!value.is_default" type="error" secondary size="small" @click="deleteRoutingPreset(value)">删除</n-button></div>
        </div>
      </div>
    </n-card>
    <n-card title="客户端模板" :bordered="true">
      <h3>Mihomo / Shadowrocket</h3>
      <p class="form-help">Mihomo 模板负责 DNS、sniffer、TUN、profile 等客户端基础配置。proxies 由 Panel 动态生成，分流由所选分流方案提供。</p>
      <p class="form-help">Shadowrocket 使用完整 .conf 模板，动态区域由 Panel 注入；两种客户端模板不能混用。</p>
      <n-button type="primary" @click="openCreateTemplate">新增订阅模板</n-button>
      <div class="configuration-list">
        <div class="invitation-row builtin-configuration-row">
          <div><strong>内置默认 Mihomo 模板 <n-tag type="info" size="small">内置</n-tag></strong><span>完整客户端配置底稿</span></div>
          <div class="modal-actions"><n-button secondary size="small" @click="viewBuiltinTemplate">查看</n-button><n-button secondary size="small" @click="copyBuiltinTemplate">复制为自定义模板</n-button></div>
        </div>
        <div class="invitation-row builtin-configuration-row">
          <div><strong>内置默认 Shadowrocket 模板 <n-tag type="info" size="small">内置</n-tag></strong><span>完整 .conf 配置底稿</span></div>
          <div class="modal-actions"><n-button secondary size="small" @click="viewBuiltinShadowrocketTemplate">查看</n-button><n-button secondary size="small" @click="copyBuiltinShadowrocketTemplate">复制为自定义模板</n-button></div>
        </div>
        <div v-for="value in templates" :key="value.id" class="invitation-row">
          <div><strong>{{ value.name }} <n-tag size="small">{{ value.type === 'mihomo' ? 'Mihomo' : 'Shadowrocket' }}</n-tag> <n-tag :type="value.enabled ? 'success' : 'default'" size="small">{{ value.enabled ? '已启用' : '已停用' }}</n-tag></strong></div>
          <div class="modal-actions"><n-button secondary size="small" @click="openEditTemplate(value)">编辑</n-button><n-button type="error" secondary size="small" @click="deleteTemplate(value)">删除</n-button></div>
        </div>
      </div>
    </n-card>
  </section>

  <n-modal v-model:show="personalModalOpen" :mask-closable="!personalShadowrocketDirty && !busy" :close-on-esc="!personalShadowrocketDirty && !busy"><n-card class="client-form-card subscription-form-card personal-subscription-form-card" :title="editingPersonal ? '编辑个人订阅' : '新增个人订阅'" closable @close="closePersonalEditor"><form class="auth-form" novalidate @submit.prevent="savePersonal">
    <ErrorDialog v-model:message="personalFormError" />
    <h3>基本信息</h3>
    <label><span>名称</span><n-input v-model:value="personalName" maxlength="100" /></label>
    <label><span>订阅标题</span><n-input v-model:value="personalTitle" maxlength="100" /><small class="form-help">留空时使用个人订阅名称。</small></label>
    <label><span>同名 Client</span><n-input v-model:value="personalClientName" maxlength="100" placeholder="admin" /><small class="form-help">在每个本地 Proxy 上实时精确匹配同名、当前用户可用且非订阅托管的 Client。</small></label>
    <div class="switch-row"><span>启用个人订阅</span><n-switch v-model:value="personalEnabled" /></div>
    <label><span>分流方案</span><select :value="personalRoutingPresetID" class="settings-input" @change="changePersonalRoutingPreset"><option v-for="value in selectablePersonalRoutingPresets" :key="value.id" :value="value.id">{{ value.name }}{{ value.is_default ? '（默认）' : '' }}</option></select></label>
    <p v-if="editingPersonal && personalRoutingPresetID !== editingPersonal.routing_preset_id && Object.keys(editingPersonal.shadowrocket_defaults ?? {}).length" class="form-help">保存新分流方案时会清除原方案的 Shadowrocket 默认策略。</p>
    <h3>客户端模板</h3>
    <label><span>Mihomo 模板</span><select v-model.number="personalMihomoTemplateID" class="settings-input"><option :value="0">内置默认 Mihomo 模板</option><option v-for="value in selectablePersonalTemplates" :key="value.id" :value="value.id">{{ value.name }}</option></select></label>
    <label><span>机场节点域名映射（Mihomo）</span><select v-model.number="personalAirportDNSSourceID" class="settings-input" :disabled="!!personalAirportDNSSourcesError"><option :value="0">不使用</option><option v-for="source in personalAirportDNSSources" :key="source.id" :value="source.id" :disabled="!source.enabled">{{ source.name }}{{ source.hosts_status === 'available' ? '' : '（需刷新完整 Mihomo 来源）' }}</option></select><small class="form-help">所选机场来源须启用且其节点已加入本订阅。仅匹配机场节点的域名映射，保留现有 DNS 上游和自建节点设置。机场需提供包含 hosts 的完整 Mihomo YAML；请预览确认模板没有冲突。</small><small v-if="selectedAirportDNSSource && selectedAirportDNSSource.hosts_status !== 'available'" class="form-help">请先刷新机场来源；手动来源需要重新导入完整 YAML。</small><small v-if="personalAirportDNSSourcesError" class="form-help">{{ personalAirportDNSSourcesError }}</small></label>
    <label><span>Shadowrocket 模板</span><select v-model.number="personalShadowrocketTemplateID" class="settings-input"><option :value="0">内置默认 Shadowrocket 模板</option><option v-for="value in selectablePersonalShadowrocketTemplates" :key="value.id" :value="value.id">{{ value.name }}</option></select></label>
    <h3>节点</h3>
    <div class="modal-actions routing-add-actions">
      <n-button secondary attr-type="button" :aria-expanded="personalSourceAdderExpanded" @click="togglePersonalSourceAdder">{{ personalSourceAdderExpanded ? '收起添加' : '+ 添加节点' }}</n-button>
      <n-button secondary attr-type="button" :loading="personalSourcesLoading" :disabled="!personalClientName.trim()" @click="addAllPersonalSources">添加全部可用节点</n-button>
    </div>
    <section v-if="personalSourceAdderExpanded" class="subscription-node-picker personal-source-adder">
      <p class="form-help">可添加受管 Proxy、外部 Landing、本地中转和机场订阅；直连或落地用途均可选择。已有的不可用来源会保留，生成订阅时跳过。</p>
      <div class="collapsible-section-header"><strong>添加节点</strong><n-button size="tiny" secondary attr-type="button" @click="personalSourceAdderExpanded = false">收起</n-button></div>
      <div class="personal-source-toolbar">
        <n-input v-model:value="personalSourceSearch" clearable placeholder="搜索节点名称或详情" :input-props="{ 'aria-label': '搜索节点名称或详情' }" />
        <n-button secondary attr-type="button" :loading="personalSourcesLoading" @click="loadPersonalSources">刷新</n-button>
      </div>
      <p v-if="!personalSourcesLoading && !personalSourceGroups.length" class="form-help" role="status">没有匹配的节点来源</p>
      <div v-for="group in personalSourceGroups" :key="group.type" class="personal-source-group">
        <button
          type="button"
          class="personal-source-group-toggle"
          :aria-expanded="group.sources.length > 0 && (!!personalSourceQuery || expandedPersonalSourceTypes.has(group.type))"
          :aria-controls="`${personalSourceGroupID}-${group.type}`"
          :disabled="!!personalSourceQuery || !group.sources.length"
          @click="togglePersonalSourceGroup(group.type)"
        >
          <span class="personal-source-group-chevron" aria-hidden="true"></span>
          <strong>{{ personalSourceLabel(group.type, true) }}</strong>
          <span class="personal-source-group-count">{{ group.sources.length }} 个</span>
        </button>
        <div :id="`${personalSourceGroupID}-${group.type}`" class="personal-source-group-content">
          <template v-if="personalSourceQuery || expandedPersonalSourceTypes.has(group.type)">
            <div v-for="source in group.sources" :key="`${source.source_type}:${source.source_id}`" class="invitation-row">
              <div><strong>{{ source.name }}</strong><span>{{ source.detail }}</span><small>{{ source.status_detail }}</small></div>
              <n-button secondary size="small" attr-type="button" @click="addPersonalSource(source)">添加</n-button>
            </div>
          </template>
        </div>
      </div>
    </section>
    <fieldset class="subscription-node-picker"><legend>已选节点（拖动调整订阅顺序）</legend>
      <n-empty v-if="personalNodes.length === 0" description="尚未选择节点" />
      <TransitionGroup tag="div" class="personal-node-list" name="personal-node-order">
        <div
          v-for="(node, index) in personalNodes"
          :key="node.id"
          class="personal-node-item"
          :class="{ 'personal-node-dragging': draggedPersonalNodeID === node.id, 'personal-node-drop-target': personalDropTargetID === node.id }"
          @dragover="dragOverPersonalNode($event, node.id)"
          @dragleave="personalDropTargetID === node.id && (personalDropTargetID = null)"
          @drop.prevent="dropPersonalNode(node.id)"
        >
          <div class="personal-node-summary">
            <span class="drag-handle" draggable="true" aria-label="拖动个人订阅节点排序" title="拖动排序" @dragstart="startPersonalNodeDrag($event, node.id)" @dragend="endPersonalNodeDrag"><span></span><span></span><span></span></span>
            <div class="personal-node-heading"><strong>{{ personalEffectiveNames.get(node.id) }}</strong><small>{{ personalSourceLabel(node.source_type) }} · {{ node.source_name }}</small></div>
            <n-tag :type="node.enabled ? personalStatusType(node.status) : 'default'" size="small">{{ node.enabled ? node.status_detail : '已停用' }}</n-tag>
            <n-button class="personal-node-details-button" size="small" secondary attr-type="button" @click="togglePersonalNodeDetails(node.id)">{{ expandedPersonalNodeIDs.has(node.id) ? '收起详情' : '详情' }}</n-button>
            <n-button class="personal-node-delete-button" size="small" type="error" secondary attr-type="button" @click="removePersonalNode(index)">删除</n-button>
          </div>
          <div v-if="expandedPersonalNodeIDs.has(node.id)" class="personal-node-details">
            <dl><div><dt>来源类型</dt><dd>{{ personalSourceLabel(node.source_type) }}</dd></div><div><dt>实际来源</dt><dd>{{ node.source_name }}</dd></div></dl>
            <p class="form-help">{{ node.source_detail }}</p>
            <label><span>自定义显示名称（可选）</span><n-input v-model:value="node.custom_name" placeholder="留空使用原节点名称" maxlength="100" /><span class="form-help">当前生效名称：{{ personalEffectiveNames.get(node.id) }}</span></label>
            <p v-if="node.source_type === 'remote_source'" class="form-help">来源启用时自动包含最新缓存中的全部节点；此名称用于标识选择项。</p>
            <label v-if="node.source_type !== 'remote_source' && node.source_type !== 'remote_node'"><span>入口地址</span><n-input :value="node.entry_host ?? ''" placeholder="留空使用来源默认入口" @update:value="setPersonalEntryHost(node, $event)" /></label>
            <label v-if="node.source_type !== 'remote_source' && node.source_type !== 'remote_node'"><span>入口端口</span><n-input-number v-model:value="node.entry_port" :min="1" :max="65535" :precision="0" placeholder="留空使用来源默认端口" /></label>
            <template v-if="node.source_type !== 'remote_source' && node.source_type !== 'remote_node'">
              <div class="switch-row"><span>启用链式代理</span><n-switch v-model:value="node.chain_enabled" @update:value="value => { if (value && !node.dialer_proxy) node.dialer_proxy = '机场入口' }" /></div>
              <label v-if="node.chain_enabled"><span>前置代理策略组</span><n-input v-model:value="node.dialer_proxy" maxlength="100" placeholder="机场入口" /></label>
              <p v-if="node.chain_enabled" class="form-help">Mihomo dialer-proxy 使用此前置策略组，该组不能包含此落地节点。Shadowrocket 导出会将此节点作为独立节点，直接连接节点服务器。</p>
            </template>
            <div class="personal-node-client-status">
              <span>来源状态（{{ node.requires_client ? `Client：${personalClientName}` : '节点自带凭据' }}）</span>
              <n-tag :type="personalStatusType(node.status)" size="small">{{ node.status_detail }}</n-tag>
            </div>
            <div class="switch-row"><span>启用节点</span><n-switch v-model:value="node.enabled" /></div>
          </div>
        </div>
      </TransitionGroup>
    </fieldset>
    <RoutingBindingEditor
      v-model="personalRoutingBindings"
      :groups="selectedPersonalRoutingGroups"
      :nodes="personalNodes.map((node) => ({ id: node.id, name: personalEffectiveNames.get(node.id) ?? node.source_name }))"
      default-collapsed
      :reset-key="personalBindingEditorKey"
      :shadowrocket-defaults="personalShadowrocketDefaults"
      :shadowrocket-options="personalShadowrocketOptions"
      :shadowrocket-options-error="personalShadowrocketOptionsError"
      @expanded-change="personalRoutingEditorExpanded = $event"
      @shadowrocket-default-change="changePersonalShadowrocketDefault"
    />
    <p class="form-help">预览使用已保存的订阅配置；更改后请先保存。转换不兼容时会显示错误，Base64 也可能因节点格式无法转换而失败。预览内容包含节点凭据，请妥善保管。</p>
    <div class="modal-actions"><n-button attr-type="button" :disabled="!editingPersonal || !!personalPreviewLoading" :loading="personalPreviewLoading === 'mihomo'" @click="previewPersonal('mihomo')">预览 Mihomo</n-button><n-button attr-type="button" :disabled="!editingPersonal || !!personalPreviewLoading" :loading="personalPreviewLoading === 'shadowrocket'" @click="previewPersonal('shadowrocket')">预览 Shadowrocket</n-button></div>
    <ErrorDialog v-model:message="personalPreviewError" />
    <div class="modal-actions"><n-button @click="closePersonalEditor">取消</n-button><n-button type="primary" attr-type="submit" :loading="busy" :disabled="busy">保存</n-button></div>
  </form></n-card></n-modal>

  <n-modal v-model:show="personalPreviewOpen" @after-leave="personalPreviewContent = ''"><n-card class="client-form-card subscription-form-card" :title="personalPreviewTitle" closable @close="personalPreviewOpen = false">
    <n-alert v-if="personalPreviewWarning" type="warning">{{ personalPreviewWarning }}</n-alert>
    <n-alert type="warning">预览包含节点凭据，请勿分享给不可信的人。</n-alert>
    <n-input :value="personalPreviewContent" type="textarea" readonly :autosize="{ minRows: 18, maxRows: 28 }" />
    <div class="modal-actions"><n-button @click="personalPreviewOpen = false">关闭</n-button></div>
  </n-card></n-modal>

  <n-modal v-model:show="subscriptionLinkModalOpen"><n-card class="personal-link-modal-card" title="复制订阅链接" closable @close="subscriptionLinkModalOpen = false">
    <form class="auth-form" @submit.prevent="copySubscriptionLink">
      <ErrorDialog v-model:message="subscriptionLinkError" />
      <span id="personal-link-format-label">订阅格式</span>
      <n-radio-group v-model:value="subscriptionLinkFormat" class="personal-link-formats" aria-labelledby="personal-link-format-label" @update:value="subscriptionLinkCopied = false; subscriptionLinkError = ''">
        <n-radio value="auto">Auto</n-radio>
        <n-radio value="mihomo">Mihomo</n-radio>
        <n-radio v-if="subscriptionLinkTarget?.subscription_mihomo_provider_url" value="mihomo-provider">Mihomo Provider</n-radio>
        <n-radio value="shadowrocket">Shadowrocket</n-radio>
        <n-radio value="base64">Base64</n-radio>
      </n-radio-group>
      <n-alert v-if="subscriptionLinkTarget?.nodes?.some(node => node.enabled && node.dialer_proxy) && ['auto', 'base64', 'shadowrocket'].includes(subscriptionLinkFormat)" type="warning">Shadowrocket 导出的链式节点会直接连接各自的服务器。Base64 / URI 也无法携带前置代理。Auto 按客户端类型选择格式。需要保留链路时请选择 Mihomo 或 Mihomo Provider。</n-alert>
      <p v-if="subscriptionLinkFormat === 'mihomo-provider'" class="form-help">仅包含所选本地节点；前置策略组须在客户端最终配置中提供。</p>
      <div class="modal-actions"><n-button attr-type="button" @click="subscriptionLinkModalOpen = false">取消</n-button><n-button type="primary" attr-type="submit">{{ subscriptionLinkCopied ? '已复制' : '复制' }}</n-button></div>
    </form>
  </n-card></n-modal>

  <QRCodeModal
    v-if="subscriptionQR"
    v-model:show="subscriptionQROpen"
    :uri="subscriptionQR.subscription_auto_url"
    :title="subscriptionQR.name"
    modal-title="订阅二维码"
    instruction="使用支持订阅二维码的客户端扫描导入。"
    :links="[
      { label: 'Auto', value: subscriptionQR.subscription_auto_url },
      { label: 'Mihomo', value: subscriptionQR.subscription_mihomo_url },
      { label: 'Shadowrocket', value: subscriptionQR.subscription_shadowrocket_url },
      { label: 'Base64', value: subscriptionQR.subscription_base64_url },
    ]"
  />

  <n-modal v-model:show="routingPreviewOpen"><n-card class="client-form-card subscription-form-card" :title="routingPreviewTitle" closable @close="routingPreviewOpen = false">
    <p class="form-help">{{ routingPreviewHelp }}</p>
    <h3>策略组</h3>
    <RoutingGroupEditor :model-value="routingPreviewGroups" readonly />
    <h3>远程规则集（Rule Providers）</h3>
    <p class="form-help">Rule Provider 建议使用 http / classical / text 的 .list 规则源，可同时供 Mihomo 和 Shadowrocket 使用；URL 不要求 .list 后缀。Shadowrocket 不支持直接使用 Mihomo YAML Rule Provider。</p>
    <div v-for="provider in routingPreviewProviders" :key="provider.name" class="invitation-row"><div><strong>{{ provider.name }}</strong><span>{{ provider.type }} · {{ provider.behavior }} · {{ provider.format }} · {{ provider.interval }} 秒</span><small>{{ provider.url }}</small></div></div>
    <label><span>Rules</span><n-input :value="routingPreviewRules.join('\n')" type="textarea" readonly :autosize="{ minRows: 8, maxRows: 18 }" /></label>
    <p class="form-help">Rules 按从上到下顺序匹配。Mihomo 和 Shadowrocket 共用规则；内置默认分流中，Shadowrocket 的默认流量使用首页当前选择的主代理，专项策略组仍可单独选择节点，Mihomo 继续使用默认代理策略组。其他 MATCH 在 Shadowrocket 中转为 FINAL，GEOSITE 等不兼容规则会在预览时提示错误。</p>
    <div class="modal-actions"><n-button @click="routingPreviewOpen = false">关闭</n-button></div>
  </n-card></n-modal>

  <n-modal v-model:show="templatePreviewOpen"><n-card class="client-form-card subscription-form-card" :title="templatePreviewTitle" closable @close="templatePreviewOpen = false">
    <n-alert type="info">这里只包含客户端基础配置。真实 proxies 由 Panel 动态注入，策略组、规则源和 Rules 来自订阅选择的分流方案。</n-alert>
    <n-input :value="templatePreviewContent" type="textarea" readonly :autosize="{ minRows: 18, maxRows: 28 }" />
    <div class="modal-actions"><n-button @click="templatePreviewOpen = false">关闭</n-button></div>
  </n-card></n-modal>

  <n-modal v-model:show="routingModalOpen" :mask-closable="false" :close-on-esc="false"><n-card class="client-form-card subscription-form-card" :title="editingRoutingPreset ? '编辑分流方案' : '新增分流方案'" closable @close="closeRoutingEditor"><form class="auth-form" @submit.prevent="saveRoutingPreset">
    <ErrorDialog v-model:message="routingFormError" />
    <label><span>名称</span><n-input v-model:value="routingName" maxlength="100" :disabled="routingEditorMode === 'ini' && Boolean(editingRoutingPreset)" /></label>
    <div class="switch-row"><span>启用方案</span><n-switch v-model:value="routingEnabled" :disabled="Boolean(editingRoutingPreset?.is_default) || (routingEditorMode === 'ini' && Boolean(editingRoutingPreset))" /></div>
    <div class="modal-actions"><n-button attr-type="button" :type="routingEditorMode === 'visual' ? 'primary' : 'default'" @click="switchRoutingEditor('visual')">可视编辑</n-button><n-button attr-type="button" :type="routingEditorMode === 'ini' ? 'primary' : 'default'" @click="switchRoutingEditor('ini')">INI 编辑</n-button></div>
    <template v-if="routingEditorMode === 'ini'">
      <p class="form-help">支持的 INI 子集不等同于完整的订阅转换配置。远程规则源须明确声明格式；保存前请验证并预览。</p>
      <n-input v-model:value="routingINI" type="textarea" class="routing-ini-editor" :autosize="{ minRows: 12, maxRows: 24 }" @update:value="routingINIPreview = null" />
      <label><span>使用个人订阅验证实际渲染（可选）</span><select v-model="routingINIPersonalID" class="settings-input" @change="routingINISubscriberID = null; routingINIPreview = null"><option :value="null">不选择</option><option v-for="item in personalSubscriptions" :key="item.id" :value="item.id">{{ item.name }}</option></select></label>
      <label v-if="props.role === 'admin'"><span>或使用共享订阅用户验证当前配置</span><select v-model="routingINISubscriberID" class="settings-input" @change="routingINIPersonalID = null; routingINIPreview = null"><option :value="null">不选择</option><option v-for="item in users" :key="item.user_id" :value="item.user_id">{{ item.username }}</option></select></label>
      <div class="modal-actions"><label>导入 .ini <input type="file" accept=".ini,text/plain" @change="importRoutingINI" /></label><n-button attr-type="button" @click="exportRoutingINI">导出 .ini</n-button><n-button attr-type="button" @click="previewRoutingINI">验证并预览</n-button></div>
      <template v-if="routingINIPreview">
        <n-alert v-for="(item, index) in routingINIPreview.result.diagnostics" :key="`error-${index}`" type="error">第 {{ item.line }} 行 · {{ item.directive }}：{{ item.message }} {{ item.suggestion }}</n-alert>
        <n-alert v-for="(item, index) in routingINIPreview.result.warnings" :key="`warning-${index}`" type="warning">{{ item.message }} {{ item.suggestion }}</n-alert>
        <n-alert v-if="routingINIPreview.changes.invalid_binding_groups.length" type="error">这些策略组仍有节点绑定：{{ routingINIPreview.changes.invalid_binding_groups.join('、') }}</n-alert>
        <div v-if="routingINIPreview.rendering" class="form-help">实际渲染：Mihomo {{ routingINIPreview.rendering.mihomo }}；Shadowrocket {{ routingINIPreview.rendering.shadowrocket }}。渲染成功不代表网络连通。</div>
        <div class="form-help">新增组：{{ routingINIPreview.changes.groups_added.join('、') || '无' }}；删除组：{{ routingINIPreview.changes.groups_removed.join('、') || '无' }}；修改组：{{ routingINIPreview.changes.groups_changed.join('、') || '无' }}</div>
        <div class="form-help">新增规则源：{{ routingINIPreview.changes.providers_added.join('、') || '无' }}；删除规则源：{{ routingINIPreview.changes.providers_removed.join('、') || '无' }}；修改规则源：{{ routingINIPreview.changes.providers_changed.join('、') || '无' }}</div>
        <div class="form-help">新增规则：{{ routingINIPreview.changes.rules_added.join('；') || '无' }}<br />删除规则：{{ routingINIPreview.changes.rules_removed.join('；') || '无' }}</div>
        <div class="form-help">保留的策略组 Key：{{ Object.entries(routingINIPreview.changes.retained_group_keys).map(([name, key]) => `${name}: ${key}`).join('；') || '无' }}<br />移除的 Key：{{ Object.entries(routingINIPreview.changes.removed_group_keys).map(([name, key]) => `${name}: ${key}`).join('；') || '无' }}</div>
        <div class="form-help">原规则：{{ routingINIPreview.changes.rules_before.join('；') || '无' }}<br />新规则：{{ routingINIPreview.changes.rules_after.join('；') || '无' }}</div>
      </template>
    </template>
    <template v-else>
    <section class="routing-config-section">
      <div class="collapsible-section-header"><strong>策略组</strong><n-button size="tiny" secondary attr-type="button" :aria-expanded="routingGroupsExpanded" @click="routingGroupsExpanded = !routingGroupsExpanded">{{ routingGroupsExpanded ? '收起' : '展开' }}</n-button></div>
      <div v-if="routingGroupsExpanded" class="routing-config-scroll routing-config-scroll-groups">
        <p class="form-help">策略组顺序决定生成到客户端后的策略组排列顺序。</p>
        <RoutingGroupEditor v-model="routingGroups" v-model:rules="routingRuleLines" @validation-error="routingFormError = $event" />
      </div>
    </section>
    <section class="routing-config-section">
      <div class="collapsible-section-header"><strong>远程规则集（Rule Providers）</strong><n-button size="tiny" secondary attr-type="button" :aria-expanded="routingProvidersExpanded" @click="routingProvidersExpanded = !routingProvidersExpanded">{{ routingProvidersExpanded ? '收起' : '展开' }}</n-button></div>
      <div v-if="routingProvidersExpanded" class="routing-config-scroll routing-config-scroll-providers">
        <p class="form-help">Rule Provider 建议使用 http / classical / text 的 .list 规则源，可同时供 Mihomo 和 Shadowrocket 使用；URL 不要求 .list 后缀。Shadowrocket 不支持直接使用 Mihomo YAML Rule Provider。</p>
        <div v-for="(provider, index) in routingProviders" :key="index" class="personal-node-editor">
          <label><span>名称</span><n-input :value="provider.name" placeholder="Google" @update:value="setRoutingProviderName(index, $event)" /></label>
          <label><span>URL</span><n-input v-model:value="provider.url" placeholder="https://example.com/rules.list" /></label>
          <label><span>类型</span><select v-model="provider.type" class="settings-input"><option value="http">http</option></select></label>
          <label><span>Behavior</span><n-input v-model:value="provider.behavior" placeholder="classical" /></label>
          <label><span>Format</span><n-input v-model:value="provider.format" placeholder="text" /></label>
          <label><span>更新间隔（秒）</span><n-input-number v-model:value="provider.interval" :min="1" :precision="0" /></label>
          <n-button type="error" secondary attr-type="button" @click="removeRoutingProvider(index)">删除规则集</n-button>
        </div>
        <n-button secondary attr-type="button" @click="addRoutingProvider">添加远程规则集</n-button>
      </div>
    </section>
    <section class="routing-config-section">
      <div class="collapsible-section-header"><strong>规则（Rules）</strong><n-button size="tiny" secondary attr-type="button" :aria-expanded="routingRulesExpanded" @click="routingRulesExpanded = !routingRulesExpanded">{{ routingRulesExpanded ? '收起' : '展开' }}</n-button></div>
      <div v-if="routingRulesExpanded" class="routing-config-scroll routing-config-scroll-rules">
        <p class="form-help">Rules 按从上到下顺序匹配。Mihomo 和 Shadowrocket 共用规则；内置默认分流中，Shadowrocket 的默认流量使用首页当前选择的主代理，专项策略组仍可单独选择节点，Mihomo 继续使用默认代理策略组。其他 MATCH 在 Shadowrocket 中转为 FINAL，GEOSITE 等不兼容规则会在预览时提示错误。</p>
        <label><span>Rules（一行一条逻辑规则）</span><n-input v-model:value="routingRulesText" type="textarea" placeholder="RULE-SET,Lan,DIRECT&#10;RULE-SET,OpenAI,🤖 AI&#10;RULE-SET,ChinaDomain,DIRECT&#10;GEOIP,CN,DIRECT&#10;MATCH,🚀 默认代理" :autosize="{ minRows: 6, maxRows: 16 }" /></label>
      </div>
    </section>
    </template>
    <div class="modal-actions subscription-form-actions"><n-button attr-type="button" @click="closeRoutingEditor">取消</n-button><n-button type="primary" attr-type="submit" :loading="busy">保存</n-button></div>
  </form></n-card></n-modal>

  <n-modal v-model:show="templateModalOpen"><n-card class="client-form-card subscription-form-card" :title="editingTemplate ? '编辑客户端模板' : '新增客户端模板'" closable @close="templateModalOpen = false"><form class="auth-form" @submit.prevent="saveTemplate">
    <ErrorDialog v-model:message="templateFormError" />
    <label><span>模板类型</span><select v-model="templateType" class="settings-input" :disabled="Boolean(editingTemplate)" @change="resetTemplateContent"><option value="mihomo">Mihomo</option><option value="shadowrocket">Shadowrocket</option></select></label>
    <label><span>名称</span><n-input v-model:value="templateName" maxlength="100" /></label>
    <div class="switch-row"><span>启用模板</span><n-switch v-model:value="templateEnabled" /></div>
    <label><span>{{ templateType === 'mihomo' ? 'Mihomo 基础配置 YAML' : 'Shadowrocket 配置 .conf' }}</span><n-input v-model:value="templateContent" type="textarea" :autosize="{ minRows: 12, maxRows: 24 }" /><small v-if="templateType === 'mihomo'" class="form-help">不能包含 proxies、proxy-groups、rule-providers 或 rules。</small><small v-else class="form-help"><span v-pre>保留 [General]；[Proxy]、[Proxy Group]、[Rule] 分别只放 {{PROXIES}}、{{PROXY_GROUPS}}、{{RULES}}。可添加 [Host]、[URL Rewrite]。</span></small></label>
    <div class="modal-actions"><n-button @click="templateModalOpen = false">取消</n-button><n-button type="primary" attr-type="submit" :loading="busy">保存</n-button></div>
  </form></n-card></n-modal>

  <n-modal v-model:show="nodeModalOpen"><n-card class="client-form-card" :title="editingNode ? '编辑发布节点' : '新增发布节点'" closable @close="nodeModalOpen = false"><form class="auth-form" @submit.prevent="saveNode">
    <ErrorDialog v-model:message="nodeFormError" />
    <label><span>发布名称</span><n-input v-model:value="nodeName" maxlength="100" /></label>
    <template v-if="!editingNode">
      <label><span>模式</span><select v-model="nodeMode" class="settings-input" @change="resetNodeEndpointForMode"><option value="direct">单一节点</option><option value="relay">中转 + 落地</option></select></label>
      <label v-if="nodeMode === 'relay'"><span>中转服务器</span><select v-model.number="nodeSourceServerID" class="settings-input" @change="resetExistingEntryAddress"><option :value="null">请选择</option><option v-for="server in relayServers" :key="server.id" :value="server.id">{{ server.name }}</option></select></label>
      <label><span>落地 Proxy</span><select v-model.number="nodeTargetProxyID" class="settings-input" @change="resetExistingEntryAddress"><option :value="null">请选择</option><option v-for="proxy in proxies" :key="proxy.id" :value="proxy.id" :disabled="!publishedProxySupported(proxy)">{{ proxy.server_name }} · {{ proxy.name }} · {{ proxy.protocol === 'hysteria2' ? `Hysteria2 / ${proxy.kernel === 'xray' ? 'Xray' : 'Sing-box'}${publishedProxySupported(proxy) ? '' : '（不可用于共享订阅）'}` : proxy.protocol === 'vless' ? 'VLESS' : 'Shadowsocks' }}</option></select></label>
    </template>
    <n-alert v-else type="info">创建后不能修改模式、中转服务器或落地 Proxy；如需改变拓扑，请删除后重新创建。</n-alert>
    <fieldset class="relay-mode-field"><legend>入口地址</legend><n-radio-group :value="nodeEntryAddressMode" @update:value="onNodeEntryAddressModeChange"><div class="relay-mode-options">
      <n-radio v-if="nodeMode === 'direct'" value="inherit">继承落地节点</n-radio>
      <n-radio v-else value="auto">自动</n-radio>
      <n-radio value="existing" :disabled="nodeExistingAddresses.length === 0">已有地址</n-radio>
      <n-radio value="manual">自定义</n-radio>
    </div></n-radio-group></fieldset>
    <label v-if="nodeEntryAddressMode === 'existing'"><span>已有入口地址</span><select v-model="nodeExistingEntryHost" class="settings-input"><option v-for="candidate in nodeExistingAddresses" :key="candidate.host" :value="candidate.host">{{ candidate.host }} · 来自：{{ candidate.sources.join('、') }}</option></select><small class="form-help">保存时只复制地址文本，不建立对来源 Proxy 的依赖。</small></label>
    <label v-if="nodeEntryAddressMode === 'manual'"><span>入口域名 / IP</span><n-input v-model:value="nodeEntryHost" placeholder="example.com 或 1.2.3.4" /><small class="form-help">不能包含协议、路径或端口。</small></label>
    <small v-if="nodeMode === 'direct' && nodeEntryAddressMode === 'inherit'" class="form-help">当前入口：{{ selectedTargetProxy?.entry_address || '尚未检测' }}:{{ selectedTargetProxy?.listen_port }}</small>
    <fieldset v-if="nodeMode === 'relay'" class="relay-mode-field"><legend>入口端口</legend><n-radio-group v-model:value="nodeEntryPortMode"><div class="relay-mode-options"><n-radio value="auto">自动分配</n-radio><n-radio value="manual">自定义</n-radio></div></n-radio-group></fieldset>
    <label v-if="nodeMode === 'relay' && nodeEntryPortMode === 'manual'"><span>端口</span><n-input-number v-model:value="nodeEntryPort" :min="1" :max="65535" :precision="0" /></label>
    <label><span>最终入口</span><n-input :value="nodeEntryPreview" readonly /><small v-if="nodeMode === 'relay' && nodeEntryPortMode === 'auto' && !nodeResolvedEntryPort" class="form-help">保存后自动分配 Realm 端口，不会为了预览提前占用。</small></label>
    <label><span>流量倍率</span><n-input-number v-model:value="nodeTrafficMultiplier" :min="0.1" :max="5" :step="0.1" :precision="2"><template #suffix>×</template></n-input-number><small class="form-help">实际使用 1 GB 时，按该倍率计入共享订阅流量。允许 0.10×–5.00×。</small></label>
    <fieldset class="subscription-node-picker"><legend>{{ editingNode ? '所属共享订阅' : '加入共享订阅' }}</legend>
      <span v-if="plans.length === 0" class="form-help">暂无共享订阅，可先创建备用发布节点。</span>
      <label v-for="plan in plans" :key="plan.id" class="subscription-node-option"><input type="checkbox" :checked="nodePlanIDs.includes(plan.id)" @change="toggleNodePlan(plan.id, ($event.target as HTMLInputElement).checked)" /><span>{{ plan.name }}</span></label>
    </fieldset>
    <div class="switch-row"><span>启用发布节点</span><n-switch v-model:value="nodeEnabled" /></div>
    <div class="modal-actions"><n-button @click="nodeModalOpen = false">取消</n-button><n-button type="primary" attr-type="submit" :loading="busy" :disabled="!nodeTargetProxyID || (nodeMode === 'relay' && !nodeSourceServerID)">保存</n-button></div>
  </form></n-card></n-modal>

  <n-modal v-model:show="planModalOpen"><n-card class="client-form-card subscription-form-card" :title="editingPlan ? '编辑共享订阅' : '新增共享订阅'" closable @close="planModalOpen = false"><form class="auth-form" novalidate @submit.prevent="savePlan">
    <ErrorDialog v-model:message="planFormError" />
    <label><span>共享订阅名称</span><n-input v-model:value="planName" maxlength="100" /></label>
    <label><span>订阅显示名称</span><n-input v-model:value="planSubscriptionTitle" maxlength="100" /><small class="form-help">客户端导入订阅后显示的名称。留空则使用共享订阅名称。</small></label>
    <label><span>流量额度（GiB，留空不限）</span><input v-model="planTrafficGiB" class="settings-input" type="number" min="0" step="any" /></label>
    <label><span>Mihomo 模板</span><select v-model.number="planMihomoTemplateID" class="settings-input"><option :value="0">内置默认 Mihomo 模板</option><option v-for="value in selectablePlanMihomoTemplates" :key="value.id" :value="value.id">{{ value.name }}</option></select><small class="form-help">模板只负责 DNS、sniffer 等客户端基础配置。</small></label>
    <label><span>Shadowrocket 模板</span><select v-model.number="planShadowrocketTemplateID" class="settings-input"><option :value="0">内置默认 Shadowrocket 模板</option><option v-for="value in selectablePlanShadowrocketTemplates" :key="value.id" :value="value.id">{{ value.name }}</option></select><small class="form-help">模板配置 General、Host、URL Rewrite；节点和分流由 Panel 生成。</small></label>
    <label><span>分流方案</span><select v-model.number="planRoutingPresetID" class="settings-input"><option v-for="value in selectableRoutingPresets" :key="value.id" :value="value.id">{{ value.name }}{{ value.is_default ? '（默认）' : '' }}</option></select><small class="form-help">共享订阅直接引用分流方案，方案修改后无需重新保存共享订阅。</small></label>
    <div class="modal-actions"><n-button secondary attr-type="button" :disabled="!planRoutingPresetID" @click="viewSelectedPlanRouting">查看分流方案</n-button></div>
    <div class="switch-row"><span>启用共享订阅</span><n-switch v-model:value="planEnabled" /></div>
    <fieldset class="subscription-node-picker"><legend>包含节点（上下调整订阅顺序）</legend>
      <label v-for="node in orderedPlanNodes" :key="node.id" class="subscription-node-option"><input type="checkbox" :checked="planNodeIDs.includes(node.id)" @change="togglePlanNode(node.id, ($event.target as HTMLInputElement).checked)" /><span>{{ nodeDisplayName(node) }}</span><template v-if="planNodeIDs.includes(node.id)"><n-button size="tiny" secondary attr-type="button" @click.prevent="movePlanNode(planNodeIDs.indexOf(node.id), -1)">上移</n-button><n-button size="tiny" secondary attr-type="button" @click.prevent="movePlanNode(planNodeIDs.indexOf(node.id), 1)">下移</n-button></template></label>
    </fieldset>
    <RoutingBindingEditor
      v-model="planRoutingBindings"
      :groups="selectedPlanRoutingGroups"
      :nodes="nodes.filter((node) => planNodeIDs.includes(node.id)).map((node) => ({ id: node.id, name: nodeDisplayName(node) }))"
      :reset-key="planBindingEditorKey"
    />
    <div class="modal-actions subscription-form-actions"><n-button @click="planModalOpen = false">取消</n-button><n-button type="primary" attr-type="submit" :loading="busy" :disabled="busy">保存</n-button></div>
  </form></n-card></n-modal>

  <n-modal v-if="selectedUser" v-model:show="userModalOpen"><n-card class="subscription-form-card subscriber-detail-card" title="订阅用户" closable @close="userModalOpen = false"><form class="auth-form" @submit.prevent="saveUser">
    <ErrorDialog v-model:message="userFormError" />
    <strong>{{ selectedUser.username }}</strong>
    <div class="subscriber-summary">
      <div><span>状态</span><strong>{{ statusLabels[selectedUser.status] ?? selectedUser.status }}</strong></div>
      <div><span>已用 / 总量</span><strong>{{ formatClientTrafficBytes(selectedUser.used_bytes) }} / {{ selectedUser.traffic_limit_bytes !== null ? formatClientTrafficBytes(selectedUser.traffic_limit_bytes) : '不限' }}</strong></div>
      <div><span>周期开始</span><strong>{{ formatTime(selectedUser.cycle_started_at) }}</strong></div>
    </div>
    <div class="subscriber-settings">
      <label><span>共享订阅</span><select v-model.number="userPlanID" class="settings-input"><option :value="0">未开通</option><option v-for="plan in enabledPlans" :key="plan.id" :value="plan.id">{{ plan.name }}</option></select></label>
      <label><span>到期时间（留空不限）</span><input v-model="userExpiresAt" class="settings-input" type="datetime-local" /></label>
      <label><span>流量重置</span><select v-model="userResetMode" class="settings-input"><option value="monthly">每月</option><option value="never">不重置</option></select></label>
      <label><span>付款周期</span><select v-model.number="userBillingMonths" class="settings-input"><option :value="0">未设置</option><option :value="1">月付</option><option :value="3">季付</option><option :value="6">半年付</option><option :value="12">年付</option></select></label>
      <label v-if="userResetMode === 'monthly'"><span>重置日期</span><input v-model.number="userResetDay" class="settings-input" type="number" min="1" max="31" /></label>
      <label v-if="userResetMode === 'monthly'"><span>重置时间（上海时区）</span><input v-model="userResetTime" class="settings-input" type="time" /></label>
      <div class="switch-row"><span>启用账号</span><n-switch v-model:value="userEnabled" /></div>
      <div class="subscriber-traffic-action"><span>本周期流量</span><n-button secondary attr-type="button" :disabled="busy" @click="resetUserTraffic">重置本周期流量</n-button></div>
    </div>
    <n-alert v-if="selectedUser.password_request?.status === 'pending'" type="warning">
      密码重置申请等待审核
      <div class="modal-actions"><n-button secondary attr-type="button" :disabled="busy" @click="reviewUserPassword('reject')">拒绝</n-button><n-button type="primary" attr-type="button" :disabled="busy" @click="reviewUserPassword('approve')">批准</n-button></div>
    </n-alert>
    <details :key="selectedUser.user_id" class="subscriber-node-usage">
      <summary>节点流量明细</summary>
      <table class="subscriber-usage-table">
        <thead><tr><th>节点</th><th>倍率</th><th>本周期计费流量</th></tr></thead>
        <tbody>
          <tr v-for="node in selectedUser.node_usage" :key="node.published_node_id"><td>{{ node.name }}</td><td>{{ node.traffic_multiplier }}×</td><td>{{ formatClientTrafficBytes(node.used_bytes) }}</td></tr>
          <tr v-if="historicalUserUsage > 0"><td>历史 / 已移除节点</td><td>—</td><td>{{ formatClientTrafficBytes(historicalUserUsage) }}</td></tr>
          <tr v-if="!selectedUser.node_usage?.length && historicalUserUsage === 0"><td colspan="3">暂无节点流量</td></tr>
        </tbody>
        <tfoot><tr><th scope="row">合计</th><td></td><td>{{ formatClientTrafficBytes(selectedUser.used_bytes) }}</td></tr></tfoot>
      </table>
    </details>
    <section class="subscriber-links" aria-label="订阅链接">
      <strong>订阅链接</strong>
      <div class="subscriber-link-actions"><n-button secondary attr-type="button" :disabled="!selectedUser.subscription_auto_url" @click="openSubscriptionLinkModal(subscriberLinks(selectedUser))">复制链接</n-button><n-button secondary attr-type="button" :disabled="!selectedUser.subscription_auto_url" @click="showSubscriptionQR(subscriberLinks(selectedUser))">二维码</n-button></div>
    </section>
    <div class="modal-actions"><n-button @click="userModalOpen = false">取消</n-button><n-button type="primary" attr-type="submit" :loading="busy">保存</n-button></div>
  </form></n-card></n-modal>

</template>

<style scoped>
.subscription-user-grid,
.subscription-plan-grid {
  display: grid;
  gap: 16px;
  align-items: stretch;
}

.subscription-user-grid {
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 280px), 1fr));
}

.subscription-plan-grid {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.subscription-overview-card {
  min-width: 0;
}

.subscription-overview-card :deep(.n-card-header) {
  align-items: flex-start;
  gap: 8px;
}

.subscription-overview-card :deep(.n-card-header__main) {
  min-width: 0;
  overflow-wrap: anywhere;
}

.subscription-overview-card :deep(.n-card__content) {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.subscription-plan-summary,
.subscription-card-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 16px;
}

.subscription-plan-summary {
  color: var(--color-text-secondary);
}

.subscription-plan-summary strong {
  color: var(--color-text);
}

.subscription-card-actions {
  justify-content: flex-end;
  margin-top: auto;
}

.subscription-merged-section {
  display: grid;
  gap: 28px;
}

.subscription-subsection {
  display: grid;
  gap: 12px;
}

.subscription-subsection .system-info-title {
  margin: 0;
}

.personal-subscription-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  align-items: stretch;
  gap: 16px;
}

.subscription-sort-card {
  min-width: 0;
  height: 100%;
  transition:
    box-shadow var(--motion-fast) var(--ease-standard),
    opacity var(--motion-fast) var(--ease-standard),
    transform var(--motion-fast) var(--ease-standard);
}

.subscription-sort-card:not(.subscription-card-dragging):hover {
  box-shadow: 0 6px 18px rgba(34, 73, 105, 0.08);
}

.subscription-sort-card.subscription-card-dragging {
  opacity: 0.38;
}

.subscription-sort-card.subscription-card-drop-target {
  box-shadow: inset 4px 0 0 var(--color-primary), 0 0 0 1px var(--color-primary);
  transform: translateY(2px);
}

.subscription-card-order-move {
  transition: transform var(--motion-base) var(--ease-standard) !important;
}

.personal-subscription-card :deep(.n-card__content) {
  display: flex;
  flex: 1;
  flex-direction: column;
}

.personal-subscription-header {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 10px;
}

.personal-subscription-header > div {
  display: grid;
  min-width: 0;
  gap: 2px;
}

.personal-subscription-header strong,
.personal-subscription-header span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.personal-subscription-header > div > span {
  color: var(--color-text-secondary);
  font-size: 12px;
  font-weight: 400;
}

.personal-subscription-summary {
  display: grid;
  flex: 1;
  gap: 0;
}

.personal-subscription-summary > div {
  display: grid;
  grid-template-columns: 116px minmax(0, 1fr);
  align-items: baseline;
  gap: 12px;
  padding: 9px 0;
  border-bottom: 1px solid var(--color-border);
}

.personal-subscription-summary > div:last-child {
  border-bottom: 0;
}

.subscription-user-card .personal-subscription-summary > div {
  grid-template-columns: 80px minmax(0, 1fr);
  gap: 8px;
  padding: 6px 0;
}

.personal-subscription-summary span,
.published-node-details dt {
  color: var(--color-text-secondary);
  font-size: 12px;
}

.personal-subscription-summary strong,
.published-node-details dd {
  min-width: 0;
  overflow-wrap: anywhere;
  font-weight: 600;
}

.personal-subscription-actions,
.published-node-actions {
  display: flex;
  flex-wrap: nowrap;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 16px;
}

.published-node-list {
  display: grid;
  gap: 12px;
}

.published-node-card :deep(.n-card__content) {
  padding: 14px 16px;
}

.published-node-row {
  display: grid;
  grid-template-columns: auto minmax(150px, 0.7fr) minmax(0, 2fr) auto;
  align-items: center;
  gap: 16px;
  min-width: 0;
}

.published-node-identity {
  display: grid;
  min-width: 0;
  gap: 4px;
}

.published-node-identity > div {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.published-node-identity strong {
  min-width: 0;
  overflow-wrap: anywhere;
}

.published-node-identity > span {
  color: var(--color-text-secondary);
  font-size: 13px;
}

.published-node-details {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px 18px;
  min-width: 0;
  margin: 0;
}

.published-node-details > div {
  display: grid;
  min-width: 0;
  gap: 2px;
}

.published-node-details .published-node-route {
  grid-column: 1 / -1;
}

.published-node-details dd {
  margin: 0;
}

.published-node-actions {
  margin-top: 0;
}

.routing-preset-summary {
  min-width: 0;
}

.routing-ini-editor :deep(textarea) {
  font-family: ui-monospace, Consolas, monospace;
}

.routing-preset-actions {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: nowrap;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}

.personal-link-modal-card {
  width: min(380px, calc(100vw - 32px));
}

.personal-link-formats {
  display: grid;
  gap: 8px;
}

.personal-link-formats :deep(.n-radio) {
  display: inline-flex;
}

.subscriber-detail-card {
  width: min(900px, calc(100vw - 40px));
}

.subscriber-summary,
.subscriber-settings {
  display: grid;
  gap: 16px;
  min-width: 0;
}

.subscriber-summary {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.subscriber-summary > div {
  display: grid;
  align-content: start;
  gap: 6px;
  padding: 12px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius-control);
  background: var(--color-surface-muted);
  overflow-wrap: anywhere;
}

.subscriber-summary span {
  color: var(--color-text-secondary);
  font-size: 13px;
}

.subscriber-summary strong {
  font-size: 14px;
}

.subscriber-settings {
  grid-template-columns: repeat(2, minmax(0, 1fr));
  padding-bottom: 16px;
  border-bottom: 1px solid var(--color-border);
}

.subscriber-settings > *,
.subscriber-settings input,
.subscriber-settings select {
  min-width: 0;
}

.subscriber-settings label,
.subscriber-traffic-action,
.subscriber-links {
  display: grid;
  align-content: start;
  gap: 8px;
}

.subscriber-traffic-action :deep(.n-button) {
  justify-self: start;
}

.subscriber-node-usage summary {
  cursor: pointer;
  font-weight: 600;
}

.subscriber-usage-table {
  width: 100%;
  margin-top: 12px;
  border-collapse: collapse;
  table-layout: fixed;
  font-size: 13px;
}

.subscriber-usage-table th,
.subscriber-usage-table td {
  padding: 10px 8px;
  border-bottom: 1px solid var(--color-border);
  text-align: left;
  overflow-wrap: anywhere;
}

.subscriber-usage-table :is(th, td):first-child {
  width: 44%;
}

.subscriber-usage-table :is(th, td):nth-child(2) {
  width: 18%;
}

.subscriber-link-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

@media (max-width: 600px) {
  .subscriber-summary,
  .subscriber-settings {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 900px) {
  .subscription-plan-grid,
  .personal-subscription-grid {
    grid-template-columns: 1fr;
  }

  .published-node-row {
    grid-template-columns: auto minmax(0, 1fr);
    align-items: start;
    gap: 10px 12px;
  }

  .published-node-row > .drag-handle {
    grid-row: 1 / span 3;
    align-self: center;
  }

  .published-node-details,
  .published-node-actions {
    grid-column: 2;
  }

  .published-node-actions {
    justify-content: flex-start;
  }
}

@media (max-width: 560px) {
  .subscription-user-grid {
    grid-template-columns: 1fr;
  }

  .personal-subscription-summary > div {
    grid-template-columns: 1fr;
    gap: 3px;
  }

  .personal-subscription-actions,
  .published-node-actions {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .published-node-details {
    grid-template-columns: 1fr;
  }

  .published-node-details .published-node-route {
    grid-column: auto;
  }
}
</style>
