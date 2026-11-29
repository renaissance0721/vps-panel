import type { NodeRole } from '../node'

import type {
  ProxyProtocol,
  ShadowsocksMethod,
  ClientMetrics,
  ClientTrafficResetMode,
  ClientStatus,
} from '../proxy'
import type { ServerRecord } from './server'

export type ServerOption = Pick<ServerRecord,
  'id' | 'name' | 'status' | 'bound_domain_ipv4' | 'bound_domain_ipv6' | 'system_info' | 'agent_implementation' | 'agent_api_version' | 'agent_capabilities' | 'agent_config_components' | 'agent_config_sync_error' | 'desired_state_version'
>

export type ProxyConfig = {
  transport?: 'tcp'
  security?: 'tls' | 'reality'
  tls_mode?: 'acme' | 'manual'
  server_flow?: 'xtls-rprx-vision'
  server_name?: string
  fingerprint?: 'chrome'
  tls_certificate_configured: boolean
  reality_target?: string
  method?: ShadowsocksMethod
  network?: 'tcp,udp'
  up_mbps?: number
  down_mbps?: number
  obfs_enabled?: boolean
  port_hopping_enabled?: boolean
  port_hopping_start?: number
  port_hopping_end?: number
}

export type ClientSummary = {
  id: number
  proxy_id: number
  name: string
  assigned_user_id: number | null
  assigned_username: string
  billing_period_months: 1 | 3 | 6 | 12 | null
  user_relay_port_start: number | null
  user_relay_port_end: number | null
  user_relay_port_count: number
  client_udp443: boolean
  enabled: boolean
  expires_at: string | null
  expired: boolean
  quota_exhausted: boolean
  effective_enabled: boolean
  subscription_managed: boolean
  status: ClientStatus
  traffic_limit_bytes: number | null
  traffic_reset_mode: ClientTrafficResetMode
  traffic_reset_weekday: number
  traffic_reset_day: number
  traffic_reset_time: string
  next_reset_at: string | null
  metrics: ClientMetrics | null
  created_at: string
  updated_at: string
}

export type ClientRecord = {
  id: number
  proxy_id: number
  name: string
  assigned_user_id: number | null
  assigned_username: string
  billing_period_months: 1 | 3 | 6 | 12 | null
  user_relay_port_start: number | null
  user_relay_port_end: number | null
  user_relay_port_count: number
  client_udp443: boolean
  enabled: boolean
  expires_at: string | null
  expired: boolean
  quota_exhausted: boolean
  effective_enabled: boolean
  subscription_managed: boolean
  status: ClientStatus
  traffic_limit_bytes: number | null
  traffic_reset_mode: ClientTrafficResetMode
  traffic_reset_weekday: number
  traffic_reset_day: number
  traffic_reset_time: string
  next_reset_at: string | null
  metrics: ClientMetrics | null
  created_at: string
  updated_at: string
}

export type ProxyRecord = {
  node_role: NodeRole
  id: number
  server_id: number
  server_name: string
  server_ipv4: string[]
  server_ipv6: string[]
  server_public_ipv4: string
  server_public_ipv6: string
  name: string
  protocol: ProxyProtocol
  kernel: 'xray' | 'sing-box'
  kernel_migration?: { target_kernel: 'xray' | 'sing-box'; status: 'pending' | 'succeeded' | 'failed'; requested_version: number }
  listen_family: 'ipv4' | 'ipv6'
  listen_port: number
  entry_host_mode: 'auto' | 'manual'
  entry_host: string
  entry_address: string
  enabled: boolean
  config: ProxyConfig
  clients?: ClientSummary[]
  created_at: string
  updated_at: string
}

export type ClientShare = {
  client: ClientRecord
  proxy_name: string
  hysteria2_ports?: string
  address: string
  port: number
  protocol: ProxyProtocol
  method?: ShadowsocksMethod
  network?: 'tcp,udp'
  security?: 'tls' | 'reality'
  server_name?: string
  fingerprint?: string
  flow?: string
  uri: string
}
