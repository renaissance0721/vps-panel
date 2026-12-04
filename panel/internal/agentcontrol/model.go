package agentcontrol

import (
	"errors"
	"time"

	proxystore "github.com/renaissance0721/vps-panel/panel/internal/proxy"
	relaystore "github.com/renaissance0721/vps-panel/panel/internal/relay"
)

const (
	PurposeInitial          = "initial"
	PurposeRebind           = "rebind"
	ConfigSyncPending       = "pending"
	ConfigSyncSuccess       = "success"
	ConfigSyncFailed        = "failed"
	AgentUpgradeUpgrading   = "upgrading"
	AgentUpgradeFailed      = "failed"
	EnrollmentLifetime      = 24 * time.Hour
	maxConfigSyncErrorBytes = 4096

	statusPending = "pending"
	statusOnline  = "online"
	statusOffline = "offline"
)

var (
	ErrInvalidEnrollment           = errors.New("invalid, used, or expired enrollment token")
	ErrInvalidAgentVersion         = errors.New("agent version must be 1-64 characters")
	ErrInvalidAgentMetadata        = errors.New("invalid Agent metadata")
	ErrUnsupportedAgentAPI         = errors.New("unsupported Agent API version")
	ErrAgentImplementationMismatch = errors.New("Agent implementation does not match registration")
	ErrInvalidAgentToken           = errors.New("invalid agent token")
	ErrArchived                    = errors.New("server is archived")
	ErrInvalidConfigResult         = errors.New("invalid Agent config result")
	ErrConfigVersionAhead          = errors.New("Agent config result version is newer than desired state")
	ErrAgentOffline                = errors.New("Agent is offline")
	ErrAgentNotRegistered          = errors.New("Agent is not registered")
	ErrDiagnosticsUnsupported      = errors.New("Agent does not support diagnostics")
	ErrDiagnosticsInProgress       = errors.New("a diagnostic request is already in progress")
	ErrInvalidUpgrade              = errors.New("invalid Agent upgrade")
	ErrAgentNewer                  = errors.New("Agent is newer than Panel; downgrade is not supported")
	ErrAgentAlreadyCurrent         = errors.New("Agent already runs the requested release")
	ErrUnknownAgentVersion         = errors.New("Agent version is not a formal release")
	ErrAgentUpgradeUnsupported     = errors.New("Agent does not support official self-upgrade")
	ErrDecommissionUpgradeBlocked  = errors.New("Agent upgrade is not available during this decommission state")
	ErrAgentUpgradeInProgress      = errors.New("Agent upgrade in progress")

	ErrServerNotFound = errors.New("server not found")
)

type RegisteredAgent struct {
	ID       int64
	ServerID int64
	Token    string
}

type Agent struct {
	ID             int64
	ServerID       int64
	Implementation string
}

type AgentUpgrade struct {
	AlreadyCurrent bool
}

type DesiredState struct {
	Version                    int64
	Decommission               bool
	BlockChinaInbound          bool
	ChinaInboundWhitelist      []string
	OutboundPreference         string
	XrayPurge                  bool
	RealmPurge                 bool
	Proxies                    []proxystore.DesiredProxy
	SingboxProxies             []proxystore.DesiredProxy
	SingboxPurge               bool
	SupportsSingbox            bool
	SupportsHopping            bool
	Hysteria2Migrations        []Hysteria2Migration
	InactiveHysteria2          []InactiveHysteria2
	Hysteria2InventoryComplete bool
	Relays                     []relaystore.DesiredRelay
}

type InactiveHysteria2 struct {
	ID     int64  `json:"id"`
	Kernel string `json:"kernel"`
}

type Hysteria2Migration struct {
	ProxyID          int64  `json:"proxy_id"`
	SourceKernel     string `json:"source_kernel"`
	TargetKernel     string `json:"target_kernel"`
	RequestedVersion int64  `json:"requested_version"`
	Enabled          bool   `json:"enabled"`
}

type Hysteria2MigrationResult struct {
	ProxyID          int64                   `json:"proxy_id"`
	RequestedVersion int64                   `json:"requested_version"`
	Status           string                  `json:"status"`
	FinalTraffic     []Hysteria2FinalTraffic `json:"final_traffic,omitempty"`
	SourceRestarted  bool                    `json:"source_restarted,omitempty"`
}

type Hysteria2FinalTraffic struct {
	ClientID      int64 `json:"client_id"`
	UplinkBytes   int64 `json:"uplink_bytes"`
	DownlinkBytes int64 `json:"downlink_bytes"`
}

type ConfigResult struct {
	Version             int64
	Status              string
	Message             string
	Components          map[string]string
	Hysteria2Migrations []Hysteria2MigrationResult
}

type ComponentResults struct {
	Version  int64             `json:"version"`
	Statuses map[string]string `json:"statuses"`
}
