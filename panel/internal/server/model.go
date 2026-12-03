package server

import (
	"errors"
	"time"

	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
)

const (
	StatusPending           = "pending"
	StatusOnline            = "online"
	StatusOffline           = "offline"
	DecommissionPending     = "pending"
	DecommissionFailed      = "failed"
	VisibilityPublic        = "public"
	VisibilityPrivate       = "private"
	OutboundAuto            = "auto"
	OutboundPreferIPv4      = "prefer_ipv4"
	OutboundPreferIPv6      = "prefer_ipv6"
	NetworkStackIPv4        = "ipv4"
	NetworkStackIPv6        = "ipv6"
	NetworkStackDual        = "dual"
	MaxBandwidthMbps        = 10_000_000
	TrafficSingle           = "single"
	TrafficBidirectional    = "bidirectional"
	maxNameLength           = 100
	maxVendorLength         = 60
	maxIPAddresses          = 16
	defaultTrafficResetDay  = 1
	defaultTrafficResetTime = "00:00"
)

var (
	ErrInvalidName               = errors.New("server name must be 1-100 characters")
	ErrInvalidVendor             = errors.New("server vendor must be at most 60 characters")
	ErrInvalidBandwidth          = errors.New("server bandwidth must be 1-10000000 Mbps")
	ErrInvalidCountryOverride    = errors.New("invalid server country override")
	ErrInvalidNetworkStack       = errors.New("invalid server network stack")
	ErrInvalidBoundDomain        = errors.New("invalid server bound domain")
	ErrIPv6Unavailable           = errors.New("server IPv6 listener unavailable")
	ErrNotFound                  = errors.New("server not found")
	ErrInvalidSystemInfo         = errors.New("invalid system information")
	ErrInvalidMetrics            = errors.New("invalid server metrics")
	ErrInvalidTrafficConfig      = errors.New("invalid server traffic configuration")
	ErrInvalidTrafficTarget      = errors.New("invalid server traffic target")
	ErrInvalidVisibility         = errors.New("invalid server visibility")
	ErrInvalidServerAccess       = errors.New("invalid server access list")
	ErrInvalidServerOwner        = errors.New("invalid server owner")
	ErrInvalidOutboundPreference = errors.New("invalid server outbound preference")
	ErrInvalidRenewalPeriod      = errors.New("invalid server renewal period")
	ErrAutoRenewRequirements     = errors.New("automatic renewal requires expiration and renewal period")
	ErrDecommissioning           = errors.New("server is decommissioning")
	ErrAgentNotRegistered        = errors.New("server Agent is not registered")
	ErrDecommissionUnsupported   = errors.New("server Agent does not support automatic decommission")
)

type Server struct {
	CategoryIDs                     []int64
	ID                              int64
	Name                            string
	Vendor                          string
	BandwidthMbps                   *int64
	CountryOverrideCode             *string
	NetworkStack                    *string
	BoundDomainIPv4                 string
	BoundDomainIPv6                 string
	OwnerUserID                     *int64
	OwnerUsername                   string
	CreatedByUserID                 *int64
	CreatedByUsername               string
	CreatedByRole                   string
	Status                          string
	Visibility                      string
	OutboundPreference              string
	BlockChinaInbound               bool
	ChinaInboundWhitelistConfigured bool
	DesiredStateVersion             int64
	DecommissioningAt               *time.Time
	DecommissionStatus              string
	DecommissionError               string
	AccessUserIDs                   []int64
	ArchivedAt                      *time.Time
	ExpiresAt                       *time.Time
	RenewalPeriodMonths             *int
	AutoRenew                       bool
	MonthlyTrafficLimitBytes        *int64
	TrafficCountMode                string
	TrafficResetDay                 int
	TrafficResetTime                string
	LastSeenAt                      *time.Time
	AgentImplementation             string
	AgentVersion                    string
	AgentAPIVersion                 int
	AgentCapabilities               []string
	AgentUpgradeTarget              string
	AgentUpgradeStatus              string
	AgentUpgradeError               string
	AgentAppliedConfigVersion       int64
	AgentConfigSyncStatus           string
	AgentConfigSyncError            string
	AgentConfigComponents           *agentcontrol.ComponentResults
	AgentConfigSyncedAt             *time.Time
	SystemInfo                      *SystemInfo
	Metrics                         *Metrics
	CreatedAt                       time.Time
	UpdatedAt                       time.Time
}

type CreatedServer struct {
	Server
	EnrollmentToken     string
	EnrollmentExpiresAt time.Time
}

type DependencyRelay struct {
	Name             string
	SourceServerName string
}

type DependencySummary struct {
	ProxyCount            int
	ClientCount           int
	OwnedRelayCount       int
	PublishedNodeCount    int
	PersonalNodeCount     int
	SubscriberClientCount int
	ReferencingRelays     []DependencyRelay
}

type ConfigMutation struct {
	ServerID int64
	Version  int64
}

type CreateServerInput struct {
	CategoryIDs              []int64
	Name                     string
	Vendor                   string
	BandwidthMbps            *int64
	NetworkStack             *string
	BoundDomainIPv4          string
	BoundDomainIPv6          string
	Visibility               string
	UserIDs                  []int64
	CreatorID                int64
	ExpiresAt                *time.Time
	RenewalPeriodMonths      *int
	AutoRenew                bool
	MonthlyTrafficLimitBytes *int64
	TrafficCountMode         string
	TrafficResetDay          int
	TrafficResetTime         string
}

type UpdateNetworkMetadataInput struct {
	BandwidthMbps    *int64
	NetworkStack     *string
	SetBandwidthMbps bool
	SetNetworkStack  bool
}
