package api

import (
	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
	proxystore "github.com/renaissance0721/vps-panel/panel/internal/proxy"
	relaystore "github.com/renaissance0721/vps-panel/panel/internal/relay"
)

type agentRegistrationRequest struct {
	EnrollmentToken     string   `json:"enrollment_token"`
	AgentVersion        string   `json:"agent_version"`
	ExistingConfig      bool     `json:"existing_config"`
	AgentImplementation string   `json:"agent_implementation"`
	AgentAPIVersion     int      `json:"agent_api_version"`
	AgentCapabilities   []string `json:"agent_capabilities"`
}

type agentRegistrationResponse struct {
	AgentID    int64  `json:"agent_id"`
	ServerID   int64  `json:"server_id"`
	AgentToken string `json:"agent_token"`
}

type agentDesiredStateResponse struct {
	Version                    int64                             `json:"version"`
	ComponentResults           bool                              `json:"component_results"`
	Hysteria2HoppingControl    bool                              `json:"hysteria2_hopping_control,omitempty"`
	Decommission               bool                              `json:"decommission"`
	BlockChinaInbound          bool                              `json:"block_china_inbound"`
	ChinaInboundWhitelist      []string                          `json:"china_inbound_whitelist"`
	Xray                       agentDesiredXrayState             `json:"xray"`
	Singbox                    *agentDesiredSingboxState         `json:"singbox,omitempty"`
	Realm                      agentDesiredRealmState            `json:"realm"`
	Hysteria2Migrations        []agentcontrol.Hysteria2Migration `json:"hysteria2_migrations,omitempty"`
	InactiveHysteria2          []agentcontrol.InactiveHysteria2  `json:"inactive_hysteria2,omitempty"`
	Hysteria2InventoryComplete bool                              `json:"hysteria2_inventory_complete,omitempty"`
}

type agentDesiredSingboxState struct {
	Enabled bool                      `json:"enabled"`
	Purge   bool                      `json:"purge"`
	Proxies []proxystore.DesiredProxy `json:"proxies"`
}

type agentDesiredXrayState struct {
	Enabled            bool                      `json:"enabled"`
	Purge              bool                      `json:"purge"`
	OutboundPreference string                    `json:"outbound_preference"`
	Proxies            []proxystore.DesiredProxy `json:"proxies"`
}

type agentDesiredRealmState struct {
	Enabled bool                      `json:"enabled"`
	Purge   bool                      `json:"purge"`
	Relays  []relaystore.DesiredRelay `json:"relays"`
}

type agentConfigResultRequest struct {
	Version             int64                                   `json:"version"`
	Status              string                                  `json:"status"`
	Message             string                                  `json:"message"`
	Components          map[string]string                       `json:"components,omitempty"`
	Hysteria2Migrations []agentcontrol.Hysteria2MigrationResult `json:"hysteria2_migrations,omitempty"`
}

type agentUpgradeResultRequest struct {
	Version string `json:"version"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

type agentSystemInfoMessage struct {
	Type       string   `json:"type"`
	Hostname   string   `json:"hostname"`
	OSName     string   `json:"os_name"`
	OSVersion  string   `json:"os_version"`
	Kernel     string   `json:"kernel"`
	Arch       string   `json:"arch"`
	IPv4       []string `json:"ipv4"`
	IPv6       []string `json:"ipv6"`
	PublicIPv4 string   `json:"public_ipv4"`
	PublicIPv6 string   `json:"public_ipv6"`
}

type agentMetricsMessage struct {
	Type             string  `json:"type"`
	CPUPercent       float64 `json:"cpu_percent"`
	MemoryUsedBytes  int64   `json:"memory_used_bytes"`
	MemoryTotalBytes int64   `json:"memory_total_bytes"`
	DiskUsedBytes    int64   `json:"disk_used_bytes"`
	DiskTotalBytes   int64   `json:"disk_total_bytes"`
	UptimeSeconds    int64   `json:"uptime_seconds"`
	NICRXBytes       *int64  `json:"nic_rx_bytes"`
	NICTXBytes       *int64  `json:"nic_tx_bytes"`
}
