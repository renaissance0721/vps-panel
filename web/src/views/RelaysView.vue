<script setup lang="ts">
import ErrorDialog from '../components/ErrorDialog.vue'
import {
  onUnmounted,
  computed,
  onMounted,
  ref,
  watch,
} from 'vue'

import {
  NAlert,
  NButton,
  NCard,
  NEmpty,
  NInput,
  NModal,
  NSpin,
  NSwitch,
  NTag,
} from 'naive-ui'

import {
  relayNetworkLabel,
  relayEndpointLabel,
  relayTargetLabel,
  type RelayNetwork,
  type RelayTargetType,
} from '../relay'
import { useResizableColumns, type ColumnSpec } from '../composables/useResizableColumns'

type RelayColumnKey = 'name' | 'server' | 'entry' | 'target' | 'status'
const RELAY_COLUMN_SPECS: Record<RelayColumnKey, ColumnSpec> = {
  name: { defaultWidth: 204, minWidth: 130, maxWidth: 420 },
  server: { defaultWidth: 144, minWidth: 100, maxWidth: 300 },
  entry: { defaultWidth: 210, minWidth: 140, maxWidth: 400 },
  target: { defaultWidth: 236, minWidth: 150, maxWidth: 440 },
  status: { defaultWidth: 164, minWidth: 110, maxWidth: 300 },
}
const {
  widths: columnWidths,
  resizingKey,
  startResize,
  resetWidth,
} = useResizableColumns('vps-panel:relay-table-widths:v1', RELAY_COLUMN_SPECS)

import {
  clientStatusLabel,
  clientStatusTagType,
	manualEntryHostMatchesFamily,
  type ClientStatus,
} from '../proxy'
import { moveRow, persistMove } from '../reorder'
import { beginDragPreview, endDragPreview } from '../drag'
import QRCodeModal from '../components/share/QRCodeModal.vue'
import {
  landingProtocolLabel,
  type LandingRecord,
} from '../landing'
import {
  agentCapabilities,
  agentSupportsCapability,
  serverHasAutoPublicIPv6,
  serverIPv6State,
  serverIPv6StatusMessage,
  serverSupportsIPv6Listener,
  serverResourceAvailability,
  proxyResourceAvailability,
} from '../server'
import type { ServerRecord } from '../types/server'

type ServerOption = Pick<ServerRecord,
	'id' | 'name' | 'status' | 'bound_domain_ipv4' | 'bound_domain_ipv6' | 'system_info' | 'agent_implementation' | 'agent_api_version' | 'agent_capabilities'
>

type ProxyOption = {
  id: number
  server_id: number
  server_name: string
  name: string
  protocol: 'vless' | 'shadowsocks' | 'hysteria2'
  listen_port: number
  entry_address: string
  entry_host_mode: 'auto' | 'manual'
  listen_family: 'ipv4' | 'ipv6'
  enabled: boolean
}

type RelayRecord = {
  id: number
  server_id: number
  owner_username?: string
  source_client_id?: number
  source_proxy_name?: string
  server_name: string
  server_public_ipv4: string
	server_public_ipv6: string
  name: string
  listen_address: string
  listen_port: number
  entry_host_mode: 'auto' | 'manual'
  entry_host: string
  entry_address: string
  target_type: RelayTargetType
  target_proxy_id: number | null
  target_client_id: number | null
  target_landing_id: number | null
  target_proxy_name: string
  target_server_name?: string
  target_client_name: string
  target_landing_name: string
  target_landing_protocol: 'vless' | 'shadowsocks' | 'hysteria2' | ''
  target_landing_visibility: 'private' | 'public' | ''
  target_host?: string
  target_port?: number
  target_address_ready: boolean
  target_unavailable_reason?: string
  network: RelayNetwork
  enabled: boolean
  subscription_published: boolean
  created_at: string
  updated_at: string
}

type RelayClientShare = {
  client: {
    id: number
    name: string
    effective_enabled: boolean
    status: ClientStatus
  }
  protocol: 'vless' | 'shadowsocks' | 'hysteria2'
  uri: string
  network_compatible: boolean
  network_notice?: string
}

type RelayLandingShare = {
  landing: Pick<LandingRecord, 'id' | 'name' | 'protocol'>
  uri: string
  network_compatible: boolean
  network_notice?: string
}

type TargetClientOption = {
  id: number
  name: string
  status: ClientStatus
}

type RelayListenFamily = 'ipv4' | 'ipv6'

const props = defineProps<{ servers: ServerOption[] }>()

const relays = ref<RelayRecord[]>([])
const proxies = ref<ProxyOption[]>([])
const landings = ref<LandingRecord[]>([])
const loading = ref(true)
const submitting = ref(false)
const reorderingID = ref<number | null>(null)
const draggedID = ref<number | null>(null)
const dropTargetID = ref<number | null>(null)
const error = ref('')
const search = ref('')
const category = ref<'local' | 'published'>('local')
const formOpen = ref(false)
const formMode = ref<'create' | 'edit'>('create')
const editingID = ref<number | null>(null)
const detailOpen = ref(false)
const selectedRelay = ref<RelayRecord | null>(null)
const relayClients = ref<RelayClientShare[]>([])
const relayLandingShare = ref<RelayLandingShare | null>(null)
const relayClientsLoading = ref(false)
const relayShareError = ref('')
const copiedRelayClientID = ref<number | null>(null)
const qrOpen = ref(false)
const detailEditing = ref(false)
const qrURI = ref('')
const qrTitle = ref('')
const qrSubtitle = ref('')
const name = ref('')
const serverID = ref<number | null>(null)
const listenFamily = ref<RelayListenFamily>('ipv4')
const originalListenAddress = ref('0.0.0.0')
const listenPort = ref(9502)
const entryHostMode = ref<'bound' | 'auto' | 'manual'>('auto')
const entryHost = ref('')
const network = ref<RelayNetwork>('tcp')
const targetType = ref<RelayTargetType>('proxy')
const targetProxyID = ref<number | null>(null)
const targetClientID = ref<number | null>(null)
const targetLandingID = ref<number | null>(null)
const targetClients = ref<TargetClientOption[]>([])
const targetClientsLoading = ref(false)
const targetClientsError = ref('')
const targetClientsLoaded = ref(false)
let targetClientsRequest = 0
const targetHost = ref('')
const targetPort = ref(443)
const enabled = ref(true)

const selectedServerPublicIPv4 = computed(() =>
  props.servers.find((server) => server.id === serverID.value)?.system_info?.public_ipv4 ?? '',
)
const selectedServer = computed(() => props.servers.find((server) => server.id === serverID.value) ?? null)
const selectedServerPublicIPv6 = computed(() => selectedServer.value?.system_info?.public_ipv6 ?? '')
const selectedServerPublicAddress = computed(() => listenFamily.value === 'ipv6' ? selectedServerPublicIPv6.value : selectedServerPublicIPv4.value)
const selectedServerSupportsIPv6Listener = computed(() => serverSupportsIPv6Listener(selectedServer.value))
const selectedServerHasAutoPublicIPv6 = computed(() => serverHasAutoPublicIPv6(selectedServer.value))
const selectedServerIPv6State = computed(() => serverIPv6State(selectedServer.value))
const selectedServerIPv6Status = computed(() => serverIPv6StatusMessage(selectedServer.value))
const selectedServerBoundDomain = computed(() => listenFamily.value === 'ipv6'
  ? selectedServer.value?.bound_domain_ipv6 ?? ''
  : selectedServer.value?.bound_domain_ipv4 ?? '')
function serverSupportsRealm(id: number | null) {
  const server = props.servers.find((value) => value.id === id)
  return server !== undefined && agentSupportsCapability(server, agentCapabilities.relayRealm)
}
const hasRelayServer = computed(() => props.servers.some((server) => serverSupportsRealm(server.id)))
const selectedServerSupportsRealm = computed(() => serverSupportsRealm(serverID.value))
const relayCapabilityWarning = computed(() => selectedServerSupportsRealm.value ? '' : '当前 Agent 不支持 Realm 中转')

const filteredRelays = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  const rows = relays.value.filter(value => value.subscription_published === (category.value === 'published'))
  if (!keyword) return rows
  return rows.filter((value) =>
    [value.name, value.server_name, value.entry_address, relayTargetLabel(value), value.target_client_name]
      .some((field) => field.toLowerCase().includes(keyword)),
  )
})

async function run(action: () => Promise<void>) {
  submitting.value = true
  error.value = ''
  try {
    await action()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '操作失败'
    if (reason instanceof APIError && reason.status === 404) {
      setQRCodeOpen(false)
      detailOpen.value = false
      formOpen.value = false
      selectedRelay.value = null
      relayClients.value = []
      await Promise.all([loadRelays(), loadProxies(), loadLandings()]).catch(() => undefined)
    }
  } finally {
    submitting.value = false
  }
}

async function loadRelays() {
  const response = await api<{ relays: RelayRecord[] }>('/api/relays')
  relays.value = response.relays
}

async function reorderRelay(value: RelayRecord, targetID: number) {
  if (reorderingID.value !== null || search.value.trim() || value.subscription_published ||
      category.value !== 'local' || !filteredRelays.value.some(row => row.id === targetID)) return
  const move = moveRow(relays.value, value.id, targetID)
  if (!move) return
  reorderingID.value = value.id
  error.value = ''
  try {
    await persistMove(move, (direction) =>
      api(`/api/relays/${value.id}/reorder`, {
        method: 'POST',
        body: JSON.stringify({ direction }),
      }),
      loadRelays,
    )
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '调整中转顺序失败'
  } finally {
    reorderingID.value = null
  }
}

function startDrag(event: DragEvent, id: number) {
  if (category.value !== 'local' || reorderingID.value !== null || search.value.trim() || !event.dataTransfer) return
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

async function dropRelay(id: number) {
  const source = relays.value.find((row) => row.id === draggedID.value)
  endDrag()
  if (source && !search.value.trim()) await reorderRelay(source, id)
}

async function loadProxies() {
  const response = await api<{ proxies: ProxyOption[] }>('/api/proxies')
  proxies.value = response.proxies
}

async function loadLandings() {
  const response = await api<{ landings: LandingRecord[] }>('/api/landings')
  landings.value = response.landings.filter(value => value.protocol !== 'socks5')
}

async function loadTargetClients(proxyID: number | null, selectedID: number | null = null) {
  const request = ++targetClientsRequest
  targetClients.value = []
  targetClientID.value = null
  targetClientsError.value = ''
  targetClientsLoaded.value = false
  if (proxyID === null) {
    targetClientsLoading.value = false
    return
  }
  targetClientsLoading.value = true
  try {
    const response = await api<{ clients: TargetClientOption[] }>(`/api/proxies/${proxyID}/clients`)
    if (request !== targetClientsRequest || targetType.value !== 'proxy') return
    targetClients.value = response.clients
    targetClientsLoaded.value = true
    if (selectedID !== null && response.clients.some((client) => client.id === selectedID)) {
      targetClientID.value = selectedID
    }
  } catch (reason) {
    if (request === targetClientsRequest) {
      targetClientsError.value = reason instanceof Error ? reason.message : '无法加载目标客户端'
    }
  } finally {
    if (request === targetClientsRequest) targetClientsLoading.value = false
  }
}

function onTargetProxyChange() {
  const selected = proxies.value.find(value => value.id === targetProxyID.value)
  if (selected) network.value = selected.protocol === 'hysteria2' ? 'udp' : selected.protocol === 'vless' ? 'tcp' : 'tcp,udp'
  syncCreateListenPortToTarget()
  void loadTargetClients(targetProxyID.value)
}

function onTargetTypeChange() {
  if (targetType.value === 'proxy' && targetProxyID.value === null) {
    targetProxyID.value = proxies.value[0]?.id ?? null
  }
  if (targetType.value === 'landing' && targetLandingID.value === null) {
    targetLandingID.value = landings.value[0]?.id ?? null
  }
  if (targetType.value === 'landing') onTargetLandingChange()
  else if (targetType.value === 'proxy') { onTargetProxyChange(); return }
  else syncCreateListenPortToTarget()
  void loadTargetClients(null)
}

function onTargetLandingChange() {
  const selected = landings.value.find((value) => value.id === targetLandingID.value)
  if (selected) network.value = selected.protocol === 'vless' ? 'tcp' : 'tcp,udp'
  syncCreateListenPortToTarget()
}

function syncCreateListenPortToTarget() {
  if (formMode.value !== 'create') return
  const port = targetType.value === 'proxy'
    ? proxies.value.find((value) => value.id === targetProxyID.value)?.listen_port
    : targetType.value === 'landing'
      ? landings.value.find((value) => value.id === targetLandingID.value)?.port
      : targetPort.value
  if (port !== undefined && Number.isInteger(port) && port >= 1 && port <= 65535) listenPort.value = port
}

function syncCreateEntryHostToServer() {
  if (formMode.value !== 'create') return
  entryHostMode.value = selectedServerBoundDomain.value
    ? 'bound'
    : listenFamily.value === 'ipv6' && !selectedServerHasAutoPublicIPv6.value
      ? 'manual'
      : 'auto'
  entryHost.value = ''
}

function onSourceServerChange() {
	if (listenFamily.value === 'ipv6' && !selectedServerSupportsIPv6Listener.value) {
	  listenFamily.value = 'ipv4'
	  error.value = '当前服务器未检测到 IPv6 地址，已切换为 IPv4'
	}
  syncCreateEntryHostToServer()
}

function onListenFamilyChange() {
	if (listenFamily.value === 'ipv6' && !selectedServerSupportsIPv6Listener.value) {
	  listenFamily.value = 'ipv4'
	  error.value = '当前服务器未检测到 IPv6 地址，已切换为 IPv4'
	}
	if (formMode.value === 'create') {
	  syncCreateEntryHostToServer()
	  return
	}
	if (entryHostMode.value === 'bound' && !selectedServerBoundDomain.value) {
	  entryHostMode.value = listenFamily.value === 'ipv6' && !selectedServerHasAutoPublicIPv6.value ? 'manual' : 'auto'
	} else if (entryHostMode.value === 'auto' && listenFamily.value === 'ipv6' && !selectedServerHasAutoPublicIPv6.value) {
	  entryHostMode.value = 'manual'
	}
}

function relayListenFamily(address: string): RelayListenFamily {
  return address.includes(':') ? 'ipv6' : 'ipv4'
}

function selectedListenAddress() {
  if (formMode.value === 'edit' && listenFamily.value === relayListenFamily(originalListenAddress.value)) {
    return originalListenAddress.value
  }
  return listenFamily.value === 'ipv6' ? '::' : '0.0.0.0'
}

function resetForm() {
  editingID.value = null
  name.value = ''
  serverID.value = props.servers.find((server) => serverSupportsRealm(server.id))?.id ?? null
  listenFamily.value = 'ipv4'
  originalListenAddress.value = '0.0.0.0'
  listenPort.value = 9502
  entryHostMode.value = 'auto'
  entryHost.value = ''
  network.value = 'tcp'
  targetType.value = proxies.value.length > 0 ? 'proxy' : (landings.value.length > 0 ? 'landing' : 'manual')
  targetProxyID.value = proxies.value[0]?.id ?? null
  targetClientID.value = null
  targetLandingID.value = landings.value[0]?.id ?? null
  targetHost.value = ''
  targetPort.value = 443
  enabled.value = true
  syncCreateEntryHostToServer()
  syncCreateListenPortToTarget()
}

function openCreate() {
  formMode.value = 'create'
  resetForm()
  if (targetType.value === 'landing') onTargetLandingChange()
  else if (targetType.value === 'proxy') onTargetProxyChange()
  if (targetType.value !== 'proxy') void loadTargetClients(null)
  error.value = ''
  formOpen.value = true
}

function populateEditForm(value: RelayRecord) {
  error.value = ''
  formMode.value = 'edit'
  editingID.value = value.id
  name.value = value.name
  serverID.value = value.server_id
  listenFamily.value = relayListenFamily(value.listen_address)
  originalListenAddress.value = value.listen_address
  listenPort.value = value.listen_port
  entryHostMode.value = value.entry_host_mode === 'manual' && selectedServerBoundDomain.value && value.entry_host === selectedServerBoundDomain.value
    ? 'bound'
    : value.entry_host_mode
  entryHost.value = value.entry_host
  network.value = value.network
  targetType.value = value.target_type
  targetProxyID.value = value.target_proxy_id
  targetLandingID.value = value.target_landing_id
  void loadTargetClients(value.target_type === 'proxy' ? value.target_proxy_id : null, value.target_client_id)
  targetHost.value = value.target_type === 'manual' ? (value.target_host ?? '') : ''
  targetPort.value = value.target_type === 'manual' ? (value.target_port ?? 443) : 443
  enabled.value = value.enabled
}

function openEdit(value: RelayRecord) {
  populateEditForm(value)
  formOpen.value = true
}

function startDetailEdit(value: RelayRecord) {
  populateEditForm(value)
  detailEditing.value = true
}

function cancelDetailEdit() {
  if (submitting.value) return
  detailEditing.value = false
}

async function saveRelay() {
  if (enabled.value && !selectedServerSupportsRealm.value) {
    error.value = '当前 Agent 不支持 Realm 中转'
    return
  }
  if (entryHostMode.value === 'bound' && !selectedServerBoundDomain.value) {
    error.value = '当前源服务器未设置绑定域名'
    return
  }
	if (listenFamily.value === 'ipv6' && !selectedServerSupportsIPv6Listener.value) {
	  error.value = '当前服务器未检测到 IPv6 地址'
	  return
	}
	if (listenFamily.value === 'ipv6' && entryHostMode.value === 'auto' && !selectedServerHasAutoPublicIPv6.value) {
	  error.value = '无法自动检测公网 IPv6，请使用绑定域名或手动填写'
	  return
	}
	if (entryHostMode.value === 'manual' && !manualEntryHostMatchesFamily(entryHost.value, listenFamily.value)) {
	  error.value = `手动入口 IP 必须与 ${listenFamily.value === 'ipv6' ? 'IPv6' : 'IPv4'} 监听类型一致`
	  return
	}
  await run(async () => {
    const savedEntryHostMode = entryHostMode.value === 'auto' ? 'auto' : 'manual'
    const savedEntryHost = entryHostMode.value === 'bound'
      ? selectedServerBoundDomain.value
      : entryHostMode.value === 'manual'
        ? entryHost.value
        : ''
    const payload = {
      ...(formMode.value === 'create' ? { server_id: serverID.value } : {}),
      name: name.value,
      listen_address: selectedListenAddress(),
      listen_port: listenPort.value,
      entry_host_mode: savedEntryHostMode,
      entry_host: savedEntryHost,
      network: network.value,
      target_type: targetType.value,
      ...(targetType.value === 'proxy'
        ? { target_proxy_id: targetProxyID.value, target_client_id: targetClientID.value }
        : targetType.value === 'landing'
          ? { target_landing_id: targetLandingID.value }
          : { target_host: targetHost.value, target_port: targetPort.value }),
      enabled: enabled.value,
    }
    const path = formMode.value === 'create' ? '/api/relays' : `/api/relays/${editingID.value}`
    const response = await api<{ relay: RelayRecord }>(path, {
      method: formMode.value === 'create' ? 'POST' : 'PATCH',
      body: JSON.stringify(payload),
    })
    formOpen.value = false
    detailEditing.value = false
    await loadRelays()
    if (selectedRelay.value?.id === response.relay.id) {
      selectedRelay.value = response.relay
      await loadRelayClientShares(response.relay)
    }
  })
}

async function loadRelayClientShares(value: RelayRecord) {
  relayClients.value = []
  relayLandingShare.value = null
  relayClientsLoading.value = false
  relayShareError.value = ''
  copiedRelayClientID.value = null
  if (value.subscription_published) return
  if (!value.entry_address || !value.target_address_ready) return
  if (value.target_type === 'landing') {
    relayClientsLoading.value = true
    try {
      relayLandingShare.value = await api<RelayLandingShare>(`/api/relays/${value.id}/landing-share`)
    } catch (reason) {
      relayShareError.value = reason instanceof Error ? reason.message : '无法加载外部节点中转链接'
    } finally {
      relayClientsLoading.value = false
    }
    return
  }
  if (value.target_type !== 'proxy' || value.target_client_id === null) return
  relayClientsLoading.value = true
  try {
    const response = await api<{ clients: RelayClientShare[] }>(`/api/relays/${value.id}/clients`)
    relayClients.value = response.clients
  } catch (reason) {
    relayShareError.value = reason instanceof Error ? reason.message : '无法加载客户端节点链接'
  } finally {
    relayClientsLoading.value = false
  }
}

function setQRCodeOpen(show: boolean) {
  qrOpen.value = show
  if (!show) {
    qrURI.value = ''
    qrTitle.value = ''
    qrSubtitle.value = ''
  }
}

function showRelayQRCode(client: RelayClientShare) {
  if (!selectedRelay.value || selectedRelay.value.target_type !== 'proxy' || !client.network_compatible) return
  qrURI.value = client.uri
  qrTitle.value = `${selectedRelay.value.name} - ${client.client.name}`
  qrSubtitle.value = client.protocol === 'vless' ? 'VLESS · 中转' : client.protocol === 'hysteria2' ? 'Hysteria2 · 中转' : 'Shadowsocks 2022 · 中转'
  qrOpen.value = true
}

function showLandingQRCode() {
  if (!selectedRelay.value || !relayLandingShare.value?.network_compatible) return
  qrURI.value = relayLandingShare.value.uri
  qrTitle.value = selectedRelay.value.name
  qrSubtitle.value = `${landingProtocolLabel(relayLandingShare.value.landing.protocol)} · 外部节点中转`
  qrOpen.value = true
}

async function showRelay(id: number) {
  await run(async () => {
    const response = await api<{ relay: RelayRecord }>(`/api/relays/${id}`)
    selectedRelay.value = response.relay
    detailEditing.value = false
    detailOpen.value = true
    await loadRelayClientShares(response.relay)
  })
}

async function copyRelayClientURI(value: RelayClientShare) {
  try {
    await navigator.clipboard.writeText(value.uri)
    copiedRelayClientID.value = value.client.id
  } catch {
    relayShareError.value = '复制链接失败，请手动复制'
  }
}

async function copyLandingURI() {
  if (!relayLandingShare.value) return
  try {
    await navigator.clipboard.writeText(relayLandingShare.value.uri)
    copiedRelayClientID.value = 0
  } catch {
    relayShareError.value = '复制链接失败，请手动复制'
  }
}

function relayClientStatusLabel(value: RelayClientShare) {
  return value.network_compatible ? clientStatusLabel(value.client.status) : 'Network 不兼容'
}

function relayClientStatusTagType(value: RelayClientShare) {
  return value.network_compatible ? clientStatusTagType(value.client.status) : 'error'
}

async function toggleRelay(value: RelayRecord) {
  if (!value.enabled && !serverSupportsRealm(value.server_id)) return
  await run(async () => {
    await api(`/api/relays/${value.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ enabled: !value.enabled }),
    })
    await loadRelays()
  })
}

async function removeRelay(value: RelayRecord) {
  if (!window.confirm(`确定删除中转“${value.name}”吗？`)) return
  await run(async () => {
    await api(`/api/relays/${value.id}`, { method: 'DELETE' })
    if (selectedRelay.value?.id === value.id) {
      setQRCodeOpen(false)
      selectedRelay.value = null
      detailOpen.value = false
    }
    await loadRelays()
  })
}

function relayAvailability(value: RelayRecord) {
  const source = props.servers.find(server => server.id === value.server_id)
  const address = value.entry_host_mode === 'auto' && source?.system_info
    ? (value.listen_address.includes(':') ? source.system_info.public_ipv6 : source.system_info.public_ipv4)
    : value.entry_address
  const availability = serverResourceAvailability(source, !!address)
  if (!availability.ready) return availability.label
  const target = proxies.value.find(proxy => proxy.id === value.target_proxy_id)
  if (value.target_type === 'proxy' && target) {
    if (!target.enabled) return '目标 Proxy 已禁用'
    const targetAvailability = proxyResourceAvailability(target, props.servers.find(server => server.id === target.server_id))
    if (!targetAvailability.ready) return `目标：${targetAvailability.label}`
  } else if (!value.target_address_ready) {
    return value.target_unavailable_reason || '中转目标不可用'
  }
  return availability.label
}

watch(
  () => props.servers.map((server) => server.id).join(','),
  async () => {
    try {
      await Promise.all([loadRelays(), loadProxies(), loadLandings()])
      if (selectedRelay.value && !relays.value.some((value) => value.id === selectedRelay.value?.id)) {
        setQRCodeOpen(false)
        selectedRelay.value = null
        detailOpen.value = false
        relayClients.value = []
        error.value = '中转规则不存在或当前账号无权访问'
      }
    } catch (reason) {
      error.value = reason instanceof Error ? reason.message : '无法加载中转规则'
    }
  },
)

onMounted(async () => {
  try {
    await Promise.all([loadRelays(), loadProxies(), loadLandings()])
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '无法加载中转规则'
  } finally {
    loading.value = false
  }
})
import {
  api,
  APIError,
} from '../api/client'
import {
  formatTime,
} from '../format'
watch(category, endDrag)
onUnmounted(() => { if (draggedID.value !== null) endDrag() })
</script>

<template>
<ErrorDialog v-model:message="error" />

  <n-card title="中转" :bordered="true">
    <div class="subscription-tabs" role="tablist" aria-label="中转分类">
      <n-button role="tab" :aria-selected="category === 'local'" :type="category === 'local' ? 'primary' : 'default'" :disabled="reorderingID !== null" @click="category = 'local'">本地中转 {{ relays.filter(value => !value.subscription_published).length }}</n-button>
      <n-button role="tab" :aria-selected="category === 'published'" :type="category === 'published' ? 'primary' : 'default'" :disabled="reorderingID !== null" @click="category = 'published'">订阅发布 {{ relays.filter(value => value.subscription_published).length }}</n-button>
    </div>
    <n-alert v-if="category === 'published'" class="page-alert" type="info">此类中转由订阅管理中的发布节点自动创建和维护，请前往「订阅管理 → 发布节点」修改。</n-alert>
    <div class="relay-toolbar">
      <n-input v-model:value="search" clearable placeholder="搜索名称、服务器、入口地址或目标" />
      <div v-if="category === 'local'" class="relay-toolbar-actions">
        <n-button type="primary" :disabled="!hasRelayServer" :title="hasRelayServer ? undefined : '当前没有支持 Realm 中转的服务器'" @click="openCreate">新增中转</n-button>
      </div>
    </div>
    <div v-if="loading" class="loading-row"><n-spin size="small" /><span>正在加载中转规则…</span></div>
    <n-empty v-else-if="filteredRelays.length === 0" description="当前没有中转规则" />
    <div v-else class="server-table-wrap">
      <table class="server-table relay-table resizable-table">
        <colgroup>
          <col v-if="category === 'local'" style="width: 42px" />
          <col :style="{ width: `${columnWidths.name}px` }" />
          <col :style="{ width: `${columnWidths.server}px` }" />
          <col :style="{ width: `${columnWidths.entry}px` }" />
          <col :style="{ width: `${columnWidths.target}px` }" />
          <col :style="{ width: `${columnWidths.status}px` }" />
          <col :style="{ width: category === 'local' ? '184px' : '88px' }" />
        </colgroup>
        <thead>
          <tr>
            <th v-if="category === 'local'" class="reorder-cell" aria-label="排序"></th>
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
              <span>目标</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'target' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'target')" @dblclick="resetWidth('target')"></span>
            </th>
            <th class="resizable-th">
              <span>状态</span>
              <span class="col-resizer" :class="{ 'col-resizer--active': resizingKey === 'status' }" title="拖动调整列宽，双击恢复默认" @pointerdown="startResize($event, 'status')" @dblclick="resetWidth('status')"></span>
            </th>
            <th>操作</th>
          </tr>
        </thead>
        <TransitionGroup :key="category" tag="tbody" name="table-row-order">
          <tr v-for="value in filteredRelays" :key="value.id" :class="{ 'row-dragging': draggedID === value.id, 'row-drop-target': dropTargetID === value.id }" @dragover="dragOver($event, value.id)" @dragleave="dropTargetID === value.id && (dropTargetID = null)" @drop.prevent="dropRelay(value.id)">
            <td v-if="category === 'local'" class="reorder-cell">
              <span class="drag-handle" :class="{ 'drag-handle--disabled': reorderingID !== null || !!search.trim() }" :title="search.trim() ? '清除搜索后可调整顺序' : '拖动排序'" :draggable="reorderingID === null && !search.trim()" aria-label="拖动中转排序" @dragstart="startDrag($event, value.id)" @dragend="endDrag"><span></span><span></span><span></span></span>
            </td>
            <td class="resizable-cell col-name">
              <div class="relay-name-cell">
                <span class="relay-name-text" :title="value.name">{{ value.name }}</span>
                <n-tag v-if="value.subscription_published" class="relay-subscription-tag" type="warning" size="small" :bordered="false">订阅发布</n-tag>
              </div>
              <div v-if="!value.subscription_published && value.owner_username"><n-tag type="info" size="small">用户中转</n-tag> <small class="secondary-text">{{ value.owner_username }}</small></div>
            </td>
            <td class="resizable-cell" :title="value.server_name">{{ value.server_name }}</td>
            <td class="resizable-cell">
              <span>{{ relayEndpointLabel(value.entry_address, value.listen_port) }}</span>
              <small class="secondary-text">{{ value.entry_host_mode === 'auto' ? '自动检测' : '手动' }}</small>
            </td>
            <td class="resizable-cell" :title="value.owner_username && value.target_type === 'manual' ? '自定义落地' : relayTargetLabel(value)">{{ value.owner_username && value.target_type === 'manual' ? '自定义落地' : relayTargetLabel(value) }}</td>
            <td class="resizable-cell">
              <n-tag :type="value.enabled ? 'success' : 'default'" size="small">{{ value.enabled ? '启用' : '禁用' }}</n-tag>
              <small class="secondary-text" title="当前连接与地址信息，不代表连通性探测结果">{{ relayAvailability(value) }}</small>
            </td>
            <td class="server-actions">
              <div class="server-action-buttons">
              <n-button size="small" secondary @click="showRelay(value.id)">查看</n-button>
              <n-button v-if="!value.owner_username && !value.subscription_published" size="small" secondary :disabled="!value.enabled && !serverSupportsRealm(value.server_id)" :title="!value.enabled && !serverSupportsRealm(value.server_id) ? '当前 Agent 不支持 Realm 中转' : undefined" @click="toggleRelay(value)">{{ value.enabled ? '禁用' : '启用' }}</n-button>
              <n-button v-if="!value.owner_username && !value.subscription_published" size="small" type="error" secondary @click="removeRelay(value)">删除</n-button>
              </div>
            </td>
          </tr>
        </TransitionGroup>
      </table>
    </div>
  </n-card>

  <n-modal v-model:show="formOpen" :mask-closable="!submitting">
    <n-card class="relay-form-card" :title="formMode === 'create' ? '新增中转' : '编辑中转'" :bordered="false" closable @close="formOpen = false">
      <form class="relay-form" @submit.prevent="saveRelay">

        <label><span>名称</span><n-input v-model:value="name" maxlength="100" /></label>
        <label>
          <span>源服务器</span>
          <select v-model.number="serverID" class="settings-input" :disabled="formMode === 'edit'" @change="onSourceServerChange">
            <option v-for="server in props.servers" :key="server.id" :value="server.id" :disabled="!serverSupportsRealm(server.id)">{{ server.name }}</option>
          </select>
        </label>
        <label>
          <span>监听地址族</span>
		  <select v-model="listenFamily" class="settings-input" @change="onListenFamilyChange">
			<option value="ipv4">IPv4</option><option value="ipv6" :disabled="!selectedServerSupportsIPv6Listener">IPv6</option>
          </select>
        </label>
		<n-alert v-if="listenFamily === 'ipv6'" :type="selectedServerIPv6State === 'none' ? 'warning' : 'info'">{{ selectedServerIPv6Status }}</n-alert>
        <p>实际监听地址：{{ selectedListenAddress() }}</p>
        <label><span>监听端口</span><input v-model.number="listenPort" class="settings-input" type="number" min="1" max="65535" /></label>
        <label>
          <span>客户端入口</span>
          <select v-model="entryHostMode" class="settings-input">
            <option v-if="selectedServerBoundDomain" value="bound">已绑定域名：{{ selectedServerBoundDomain }}</option>
			<option value="auto" :disabled="listenFamily === 'ipv6' && !selectedServerHasAutoPublicIPv6">自动检测公网 {{ listenFamily === 'ipv6' ? 'IPv6' : 'IPv4' }}</option><option value="manual">手动填写</option>
          </select>
        </label>
		<n-alert v-if="listenFamily === 'ipv6' && !selectedServerHasAutoPublicIPv6" type="warning">无法自动检测公网 IPv6，请使用绑定域名或手动填写。</n-alert>
        <label v-if="entryHostMode === 'manual'"><span>入口 IP / 域名</span><n-input v-model:value="entryHost" placeholder="例如：1.2.3.4、2001:db8::1 或 relay.example.com" /></label>
        <p v-else-if="entryHostMode === 'bound'">使用源服务器绑定域名：{{ selectedServerBoundDomain }}</p>
		<p v-else>自动使用源服务器公网 {{ listenFamily === 'ipv6' ? 'IPv6' : 'IPv4' }}。当前地址：{{ selectedServerPublicAddress || '未检测到' }}</p>
        <label>
          <span>Network</span>
          <select v-model="network" class="settings-input"><option value="tcp">TCP</option><option value="udp">UDP</option><option value="tcp,udp">TCP + UDP</option></select>
        </label>
        <label>
          <span>目标类型</span>
          <select v-model="targetType" class="settings-input" @change="onTargetTypeChange"><option value="proxy">Panel Proxy</option><option value="landing">外部节点</option><option value="manual">手动地址</option></select>
        </label>
        <label v-if="targetType === 'proxy'">
          <span>目标 Proxy</span>
          <select v-model.number="targetProxyID" class="settings-input" @change="onTargetProxyChange">
            <option v-for="proxy in proxies" :key="proxy.id" :value="proxy.id">
              {{ proxy.name }} · {{ proxy.server_name }} · {{ proxy.entry_address || '入口未检测' }}:{{ proxy.listen_port }} · {{ proxy.protocol === 'vless' ? 'VLESS' : proxy.protocol === 'hysteria2' ? 'Hysteria2' : 'Shadowsocks' }}
            </option>
          </select>
        </label>
        <template v-if="targetType === 'proxy'">
          <label>
            <span>目标客户端</span>
            <select v-model.number="targetClientID" class="settings-input" :disabled="targetClientsLoading || targetClients.length === 0">
              <option :value="null">请选择目标客户端</option>
              <option v-for="client in targetClients" :key="client.id" :value="client.id">{{ client.name }} · {{ clientStatusLabel(client.status) }}</option>
            </select>
          </label>
          <ErrorDialog v-model:message="targetClientsError" />
          <p v-if="targetClientsLoading">正在加载目标客户端…</p>
          <n-alert v-else-if="targetClientsLoaded && targetProxyID !== null && targetClients.length === 0" type="warning">该 Proxy 暂无客户端，请先在代理节点中创建客户端</n-alert>
          <p v-else-if="targetClientsLoaded">中转分享链接使用所选客户端的现有凭据；Relay 转发仍允许目标 Proxy 的其他有效凭据连接。</p>
        </template>
        <template v-else-if="targetType === 'landing'">
          <label>
            <span>目标外部节点</span>
            <select v-model.number="targetLandingID" class="settings-input" @change="onTargetLandingChange">
              <option v-for="landing in landings" :key="landing.id" :value="landing.id">
                {{ landing.name }} · {{ landingProtocolLabel(landing.protocol) }} · {{ relayEndpointLabel(landing.host, landing.port) }} · {{ landing.visibility === 'public' ? '公开' : '私有' }}
              </option>
            </select>
          </label>
          <n-alert v-if="landings.length === 0" type="warning">暂无可用外部节点，请先前往“代理节点 → 外部节点”导入。</n-alert>
          <p v-else>{{ landings.find((value) => value.id === targetLandingID)?.protocol === 'vless' ? 'VLESS 建议使用 TCP' : 'Shadowsocks 建议使用 TCP + UDP' }}</p>
        </template>
        <template v-else>
          <label><span>目标 Host / IP</span><n-input v-model:value="targetHost" placeholder="例如：node.example.com 或 2001:db8::1" /></label>
          <label><span>目标端口</span><input v-model.number="targetPort" class="settings-input" type="number" min="1" max="65535" @input="syncCreateListenPortToTarget" /></label>
        </template>
        <n-alert v-if="relayCapabilityWarning" type="warning">{{ relayCapabilityWarning }}</n-alert>
        <div class="switch-row"><span>启用中转</span><n-switch v-model:value="enabled" /></div>
        <div class="modal-actions"><n-button @click="formOpen = false">取消</n-button><n-button type="primary" attr-type="submit" :loading="submitting" :disabled="(enabled && !selectedServerSupportsRealm) || (targetType === 'proxy' && (targetClientID === null || targetClientsLoading || !!targetClientsError)) || (targetType === 'landing' && targetLandingID === null)">保存</n-button></div>
      </form>
    </n-card>
  </n-modal>

  <n-modal v-if="selectedRelay" v-model:show="detailOpen" :mask-closable="!detailEditing || !submitting" @after-leave="detailEditing = false">
    <n-card class="relay-detail-card" :title="detailEditing ? '编辑中转' : '中转详情'" :bordered="false" closable @close="detailOpen = false">
      <template #header-extra>
        <template v-if="!detailEditing">
          <n-button v-if="!selectedRelay.owner_username && !selectedRelay.subscription_published" size="small" secondary @click="startDetailEdit(selectedRelay)">编辑</n-button>
        </template>
      </template>
      <form v-if="detailEditing" class="relay-form" @submit.prevent="saveRelay">
        <label><span>名称</span><n-input v-model:value="name" maxlength="100" /></label>
        <label>
          <span>源服务器</span>
          <select v-model.number="serverID" class="settings-input" disabled @change="onSourceServerChange">
            <option v-for="server in props.servers" :key="server.id" :value="server.id" :disabled="!serverSupportsRealm(server.id)">{{ server.name }}</option>
          </select>
        </label>
        <label>
          <span>监听地址族</span>
          <select v-model="listenFamily" class="settings-input" @change="onListenFamilyChange">
            <option value="ipv4">IPv4</option><option value="ipv6" :disabled="!selectedServerSupportsIPv6Listener">IPv6</option>
          </select>
        </label>
        <n-alert v-if="listenFamily === 'ipv6'" :type="selectedServerIPv6State === 'none' ? 'warning' : 'info'">{{ selectedServerIPv6Status }}</n-alert>
        <p>实际监听地址：{{ selectedListenAddress() }}</p>
        <label><span>监听端口</span><input v-model.number="listenPort" class="settings-input" type="number" min="1" max="65535" /></label>
        <label>
          <span>客户端入口</span>
          <select v-model="entryHostMode" class="settings-input">
            <option v-if="selectedServerBoundDomain" value="bound">已绑定域名：{{ selectedServerBoundDomain }}</option>
            <option value="auto" :disabled="listenFamily === 'ipv6' && !selectedServerHasAutoPublicIPv6">自动检测公网 {{ listenFamily === 'ipv6' ? 'IPv6' : 'IPv4' }}</option><option value="manual">手动填写</option>
          </select>
        </label>
        <n-alert v-if="listenFamily === 'ipv6' && !selectedServerHasAutoPublicIPv6" type="warning">无法自动检测公网 IPv6，请使用绑定域名或手动填写。</n-alert>
        <label v-if="entryHostMode === 'manual'"><span>入口 IP / 域名</span><n-input v-model:value="entryHost" placeholder="例如：1.2.3.4、2001:db8::1 或 relay.example.com" /></label>
        <p v-else-if="entryHostMode === 'bound'">使用源服务器绑定域名：{{ selectedServerBoundDomain }}</p>
        <p v-else>自动使用源服务器公网 {{ listenFamily === 'ipv6' ? 'IPv6' : 'IPv4' }}。当前地址：{{ selectedServerPublicAddress || '未检测到' }}</p>
        <label>
          <span>Network</span>
          <select v-model="network" class="settings-input"><option value="tcp">TCP</option><option value="udp">UDP</option><option value="tcp,udp">TCP + UDP</option></select>
        </label>
        <label>
          <span>目标类型</span>
          <select v-model="targetType" class="settings-input" @change="onTargetTypeChange"><option value="proxy">Panel Proxy</option><option value="landing">外部节点</option><option value="manual">手动地址</option></select>
        </label>
        <label v-if="targetType === 'proxy'">
          <span>目标 Proxy</span>
          <select v-model.number="targetProxyID" class="settings-input" @change="onTargetProxyChange">
            <option v-for="proxy in proxies" :key="proxy.id" :value="proxy.id">
              {{ proxy.name }} · {{ proxy.server_name }} · {{ proxy.entry_address || '入口未检测' }}:{{ proxy.listen_port }} · {{ proxy.protocol === 'vless' ? 'VLESS' : proxy.protocol === 'hysteria2' ? 'Hysteria2' : 'Shadowsocks' }}
            </option>
          </select>
        </label>
        <template v-if="targetType === 'proxy'">
          <label>
            <span>目标客户端</span>
            <select v-model.number="targetClientID" class="settings-input" :disabled="targetClientsLoading || targetClients.length === 0">
              <option :value="null">请选择目标客户端</option>
              <option v-for="client in targetClients" :key="client.id" :value="client.id">{{ client.name }} · {{ clientStatusLabel(client.status) }}</option>
            </select>
          </label>
          <ErrorDialog v-model:message="targetClientsError" />
          <p v-if="targetClientsLoading">正在加载目标客户端…</p>
          <n-alert v-else-if="targetClientsLoaded && targetProxyID !== null && targetClients.length === 0" type="warning">该 Proxy 暂无客户端，请先在代理节点中创建客户端</n-alert>
          <p v-else-if="targetClientsLoaded">中转分享链接使用所选客户端的现有凭据；Relay 转发仍允许目标 Proxy 的其他有效凭据连接。</p>
        </template>
        <template v-else-if="targetType === 'landing'">
          <label>
            <span>目标外部节点</span>
            <select v-model.number="targetLandingID" class="settings-input" @change="onTargetLandingChange">
              <option v-for="landing in landings" :key="landing.id" :value="landing.id">
                {{ landing.name }} · {{ landingProtocolLabel(landing.protocol) }} · {{ relayEndpointLabel(landing.host, landing.port) }} · {{ landing.visibility === 'public' ? '公开' : '私有' }}
              </option>
            </select>
          </label>
          <n-alert v-if="landings.length === 0" type="warning">暂无可用外部节点，请先前往“代理节点 → 外部节点”导入。</n-alert>
          <p v-else>{{ landings.find((value) => value.id === targetLandingID)?.protocol === 'vless' ? 'VLESS 建议使用 TCP' : 'Shadowsocks 建议使用 TCP + UDP' }}</p>
        </template>
        <template v-else>
          <label><span>目标 Host / IP</span><n-input v-model:value="targetHost" placeholder="例如：node.example.com 或 2001:db8::1" /></label>
          <label><span>目标端口</span><input v-model.number="targetPort" class="settings-input" type="number" min="1" max="65535" /></label>
        </template>
        <n-alert v-if="relayCapabilityWarning" type="warning">{{ relayCapabilityWarning }}</n-alert>
        <div class="switch-row"><span>启用中转</span><n-switch v-model:value="enabled" /></div>
        <div class="modal-actions">
          <n-button size="small" secondary :disabled="submitting" @click="cancelDetailEdit">取消</n-button>
          <n-button size="small" type="primary" attr-type="submit" :loading="submitting" :disabled="(enabled && !selectedServerSupportsRealm) || (targetType === 'proxy' && (targetClientID === null || targetClientsLoading || !!targetClientsError)) || (targetType === 'landing' && targetLandingID === null)">保存</n-button>
        </div>
      </form>
      <template v-else>
        <section class="server-detail-section server-detail-section--wide">
          <dl class="server-details server-details--two-col">
            <div><dt>名称</dt><dd>{{ selectedRelay.name }}</dd></div><div><dt>服务器</dt><dd>{{ selectedRelay.server_name }}</dd></div>
            <div v-if="selectedRelay.subscription_published"><dt>归属</dt><dd><n-tag type="warning" size="small">订阅发布</n-tag> 请从订阅管理中操作</dd></div><div v-else-if="selectedRelay.owner_username"><dt>归属</dt><dd><n-tag type="info" size="small">用户中转</n-tag> {{ selectedRelay.owner_username }} · 请通过拼车中转入口修改或在拼车面板中删除</dd></div><div v-if="selectedRelay.source_proxy_name"><dt>来源节点</dt><dd>{{ selectedRelay.server_name }} · {{ selectedRelay.source_proxy_name }}</dd></div>
            <div><dt>入口模式</dt><dd>{{ selectedRelay.entry_host_mode === 'auto' ? '自动检测' : '手动输入' }}</dd></div><div><dt>客户端入口</dt><dd>{{ relayEndpointLabel(selectedRelay.entry_address, selectedRelay.listen_port) }}</dd></div>
            <div><dt>监听地址</dt><dd>{{ relayEndpointLabel(selectedRelay.listen_address, selectedRelay.listen_port) }}</dd></div><div><dt>目标类型</dt><dd>{{ selectedRelay.target_type === 'proxy' ? 'Panel Proxy' : selectedRelay.target_type === 'landing' ? '外部节点' : '手动地址' }}</dd></div>
            <div><dt>目标</dt><dd>{{ selectedRelay.owner_username && selectedRelay.target_type === 'manual' ? '自定义落地' : relayTargetLabel(selectedRelay) }}</dd></div><div><dt>Network</dt><dd>{{ relayNetworkLabel(selectedRelay.network) }}</dd></div>
            <div v-if="selectedRelay.target_type === 'landing'"><dt>外部节点</dt><dd>{{ selectedRelay.target_landing_name }}</dd></div><div v-if="selectedRelay.target_type === 'landing'"><dt>协议</dt><dd>{{ selectedRelay.target_landing_protocol === 'vless' ? 'VLESS' : selectedRelay.target_landing_protocol === 'hysteria2' ? 'Hysteria2' : 'Shadowsocks' }}</dd></div>
            <div v-if="selectedRelay.target_type === 'landing'"><dt>可见性</dt><dd>{{ selectedRelay.target_landing_visibility === 'public' ? '公开' : '私有' }}</dd></div>
            <div><dt>配置状态</dt><dd>{{ selectedRelay.enabled ? '启用' : '禁用' }}</dd></div>
            <div><dt>当前可用情况</dt><dd title="当前连接与地址信息，不代表连通性探测结果">{{ relayAvailability(selectedRelay) }}</dd></div><div><dt>创建时间</dt><dd>{{ formatTime(selectedRelay.created_at) }}</dd></div>
            <div><dt>更新时间</dt><dd>{{ formatTime(selectedRelay.updated_at) }}</dd></div>
          </dl>
        </section>
        <template v-if="!selectedRelay.subscription_published">
        <section class="server-detail-section server-detail-section--wide">
          <div class="section-heading server-section-header">
            <h3 class="system-info-title">{{ selectedRelay.target_type === 'landing' ? '外部节点中转链接' : '目标客户端' }}</h3>
          </div>
          <ErrorDialog v-model:message="relayShareError" />
          <n-alert v-if="selectedRelay.target_type === 'manual'" type="info">手动目标不支持自动生成客户端节点链接</n-alert>
          <n-alert v-else-if="selectedRelay.target_type === 'proxy' && selectedRelay.target_client_id === null" type="info">尚未选择目标客户端，请编辑中转后选择</n-alert>
          <n-alert v-else-if="!selectedRelay.entry_address" type="warning">入口地址不可用，请填写手动入口地址或等待源服务器上报对应公网地址</n-alert>
          <n-alert v-else-if="!selectedRelay.target_address_ready" type="warning">{{ selectedRelay.target_unavailable_reason || '中转目标不可用' }}。配置开关保持不变，目标恢复后会重新生成中转配置。</n-alert>
          <div v-else-if="relayClientsLoading" class="loading-row"><n-spin size="small" /><span>正在加载客户端节点…</span></div>
          <div v-else-if="selectedRelay.target_type === 'landing' && relayLandingShare" class="relay-client-list">
            <div class="relay-client-share">
              <div class="relay-client-heading">
                <strong>{{ relayLandingShare.landing.name }}</strong>
                <span>{{ landingProtocolLabel(relayLandingShare.landing.protocol) }}</span>
                <n-tag :type="relayLandingShare.network_compatible ? 'success' : 'error'" size="small">{{ relayLandingShare.network_compatible ? '可用' : 'Network 不兼容' }}</n-tag>
              </div>
              <n-alert v-if="relayLandingShare.network_notice" :type="relayLandingShare.network_compatible ? 'warning' : 'error'">{{ relayLandingShare.network_notice }}</n-alert>
              <strong>中转 URI</strong>
              <n-input :value="relayLandingShare.uri" type="textarea" readonly :autosize="{ minRows: 3 }" />
              <div class="modal-actions"><n-button size="small" secondary :disabled="!relayLandingShare.network_compatible" @click="showLandingQRCode">二维码</n-button><n-button size="small" type="primary" :disabled="!relayLandingShare.network_compatible" @click="copyLandingURI">{{ copiedRelayClientID === 0 ? '链接已复制' : '复制链接' }}</n-button></div>
            </div>
          </div>
          <n-empty v-else-if="relayClients.length === 0" description="目标客户端不可用" />
          <div v-else class="relay-client-list">
            <div v-for="client in relayClients" :key="client.client.id" class="relay-client-share">
              <div class="relay-client-heading">
                <strong>{{ client.client.name }}</strong>
                <span>{{ client.protocol === 'vless' ? 'VLESS' : client.protocol === 'hysteria2' ? 'Hysteria2' : 'Shadowsocks 2022' }}</span>
                <n-tag :type="relayClientStatusTagType(client)" size="small">{{ relayClientStatusLabel(client) }}</n-tag>
              </div>
              <n-alert v-if="client.network_notice" :type="client.network_compatible ? 'warning' : 'error'">{{ client.network_notice }}</n-alert>
              <strong>中转 URI</strong>
              <n-input :value="client.uri" type="textarea" readonly :autosize="{ minRows: 3 }" />
              <div class="modal-actions"><n-button size="small" secondary :disabled="!client.network_compatible" @click="showRelayQRCode(client)">二维码</n-button><n-button size="small" type="primary" :disabled="!client.network_compatible" @click="copyRelayClientURI(client)">{{ copiedRelayClientID === client.client.id ? '链接已复制' : '复制链接' }}</n-button></div>
            </div>
          </div>
        </section>
        </template>
        <div class="modal-actions"><n-button size="small" secondary @click="detailOpen = false">关闭</n-button></div>
      </template>
    </n-card>
  </n-modal>
  <QRCodeModal :show="qrOpen" :uri="qrURI" :title="qrTitle" :subtitle="qrSubtitle" @update:show="setQRCodeOpen" />
</template>
