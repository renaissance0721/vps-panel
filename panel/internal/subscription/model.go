package subscription

import (
	"errors"
	"fmt"
	"time"

	proxystore "github.com/renaissance0721/vps-panel/panel/internal/proxy"
)

const (
	TemplateTypeMihomo           = "mihomo"
	TemplateTypeShadowrocket     = "shadowrocket"
	NodeModeDirect               = "direct"
	NodeModeRelay                = "relay"
	EntryHostModeInherit         = "inherit"
	EntryHostModeAuto            = "auto"
	EntryHostModeManual          = "manual"
	EntryPortModeInherit         = "inherit"
	EntryPortModeAuto            = "auto"
	EntryPortModeManual          = "manual"
	ResetModeNever               = "never"
	ResetModeMonthly             = "monthly"
	maxNameRunes                 = 100
	SubscriberStatusNormal       = "normal"
	SubscriberStatusUnconfigured = "unconfigured"
	SubscriberStatusDisabled     = "disabled"
	SubscriberStatusPlanDisabled = "plan_disabled"
	SubscriberStatusExpired      = "expired"
	SubscriberStatusExhausted    = "exhausted"
)

var (
	ErrPublishedNodeNotFound           = errors.New("published node not found")
	ErrInvalidNodeName                 = errors.New("published node name must be 1-100 characters")
	ErrInvalidNodeMode                 = errors.New("published node mode must be direct or relay")
	ErrTargetProxyNotFound             = errors.New("target proxy not found")
	ErrHysteriaPlanUnsupported         = errors.New("Hysteria2 subscription plans require a confirmed Xray kernel")
	ErrSourceServerNotFound            = errors.New("source server not found")
	ErrSourceServerRequired            = errors.New("source server is required for relay mode")
	ErrInvalidNodeUpdate               = errors.New("published node update is empty")
	ErrInvalidNodeTopology             = errors.New("published node topology is invalid")
	ErrInvalidEntryHostMode            = errors.New("published node entry host mode is invalid")
	ErrInvalidEntryPortMode            = errors.New("published node entry port mode is invalid")
	ErrInvalidTrafficMultiplier        = errors.New("published node traffic multiplier is invalid")
	ErrPublishedNodeReferenced         = errors.New("published node is referenced by a plan")
	ErrPlanNotFound                    = errors.New("subscription plan not found")
	ErrInvalidPlanName                 = errors.New("subscription plan name must be 1-100 characters")
	ErrInvalidSubscriptionTitle        = errors.New("subscription title must not exceed 100 characters")
	ErrInvalidTrafficLimit             = errors.New("subscription plan traffic limit is invalid")
	ErrInvalidTrafficReset             = errors.New("subscriber traffic reset is invalid")
	ErrInvalidBillingPeriod            = errors.New("subscriber billing period is invalid")
	ErrInvalidPlanNodes                = errors.New("subscription plan nodes are invalid")
	ErrPlanReferenced                  = errors.New("subscription plan is referenced by a subscriber")
	ErrSubscriberNotFound              = errors.New("subscriber not found")
	ErrInvalidSubscriberPlan           = errors.New("subscriber plan is invalid")
	ErrInvalidSubscriberExpiry         = errors.New("subscriber expiration is invalid")
	ErrSubscriptionNotFound            = errors.New("subscription not found")
	ErrSubscriptionUnavailable         = errors.New("subscription unavailable")
	ErrServerNotDistributable          = errors.New("published nodes require administrator-created servers")
	ErrRoutingPresetNotFound           = errors.New("subscription routing preset not found")
	ErrRoutingPresetReferenced         = errors.New("subscription routing preset is referenced by a plan")
	ErrDefaultRoutingPreset            = errors.New("default subscription routing preset is protected")
	ErrTemplateNotFound                = errors.New("subscription template not found")
	ErrInvalidRoutingPreset            = errors.New("subscription routing preset is invalid")
	ErrInvalidPlanRouting              = errors.New("subscription plan routing is invalid")
	ErrRoutingGroupKeyInvalid          = fmt.Errorf("routing group key is invalid: %w", ErrInvalidRoutingPreset)
	ErrRoutingGroupNameDuplicate       = fmt.Errorf("routing group name is duplicated: %w", ErrInvalidRoutingPreset)
	ErrRoutingGroupReferenceMissing    = fmt.Errorf("routing group reference is missing: %w", ErrInvalidRoutingPreset)
	ErrRoutingGroupCycle               = fmt.Errorf("routing groups contain a cycle: %w", ErrInvalidRoutingPreset)
	ErrRoutingRuleGroupMissing         = fmt.Errorf("routing rule group is missing: %w", ErrInvalidRoutingPreset)
	ErrRoutingRuleProviderMissing      = fmt.Errorf("routing rule provider is missing: %w", ErrInvalidRoutingPreset)
	ErrRoutingProviderNameDuplicate    = fmt.Errorf("routing provider name is duplicated: %w", ErrInvalidRoutingPreset)
	ErrRoutingProviderURLInvalid       = fmt.Errorf("routing provider URL is invalid: %w", ErrInvalidRoutingPreset)
	ErrInvalidRoutingBindings          = errors.New("subscription routing bindings are invalid")
	ErrRoutingGroupEmpty               = errors.New("routing group has no usable members")
	ErrTemplateTypeMismatch            = errors.New("subscription template type does not match client")
	ErrTemplateDisabled                = errors.New("subscription template is disabled")
	ErrInvalidShadowrocketTemplate     = errors.New("Shadowrocket 模板格式无效")
	ErrUnsupportedShadowrocketProtocol = errors.New("节点协议不支持当前 Shadowrocket 导出")
	ErrUnsupportedShadowrocketParams   = errors.New("节点参数不支持当前 Shadowrocket 导出")
	ErrUnsupportedShadowrocketChain    = errors.New("当前 Shadowrocket 导出无法转换导入节点的代理链，请使用 Mihomo")
	ErrUnsupportedShadowrocketRule     = errors.New("当前规则或规则源无法转换为 Shadowrocket 格式")
	ErrInvalidTemplate                 = errors.New("subscription template is invalid")
	ErrTemplateReferenced              = errors.New("subscription template is referenced by a plan")
	ErrPersonalSubscriptionNotFound    = errors.New("personal subscription not found")
	ErrInvalidPersonalSubscription     = errors.New("personal subscription is invalid")
	ErrInvalidPersonalNodes            = errors.New("personal subscription nodes are invalid")
	ErrPersonalNodesChanged            = errors.New("个人订阅节点已被更新，请重新打开编辑器")
	ErrPersonalSubscriptionEmpty       = errors.New("personal subscription has no usable nodes")
	ErrPersonalSourceNotFound          = errors.New("personal subscription source not found")
)

type PublishedNode struct {
	ID                  int64
	Name                string
	Mode                string
	TargetProxyID       int64
	TargetProxyName     string
	TargetServerID      int64
	TargetServerName    string
	SourceServerID      *int64
	SourceServerName    string
	RelayID             *int64
	EntryHostMode       string
	EntryHost           string
	EntryPortMode       string
	TrafficMultiplierBP int
	EntryAddress        string
	EntryPort           int
	Enabled             bool
	Distributable       bool
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type CreatePublishedNodeInput struct {
	Name                string
	Mode                string
	TargetProxyID       int64
	SourceServerID      *int64
	EntryHostMode       string
	EntryHost           string
	EntryPortMode       string
	EntryPort           *int
	PlanIDs             []int64
	TrafficMultiplierBP int
	Enabled             bool
}

type UpdatePublishedNodeInput struct {
	Name                *string
	EntryHostMode       *string
	EntryHost           *string
	EntryPortMode       *string
	EntryPort           *int
	TrafficMultiplierBP *int
	Enabled             *bool
	PlanIDsSet          bool
	PlanIDs             []int64
}

type Plan struct {
	ID                     int64
	Name                   string
	SubscriptionTitle      string
	Enabled                bool
	TrafficLimitBytes      *int64
	RoutingPresetID        *int64
	RoutingBindings        RoutingBindings
	MihomoTemplateID       *int64
	ShadowrocketTemplateID *int64
	Nodes                  []PlanNode
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

type PlanNode struct {
	PublishedNode
	Position int
}

type CreatePlanInput struct {
	Name                   string
	SubscriptionTitle      string
	Enabled                bool
	TrafficLimitBytes      *int64
	RoutingPresetID        *int64
	MihomoTemplateID       *int64
	ShadowrocketTemplateID *int64
}

type UpdatePlanInput struct {
	Name                      *string
	SubscriptionTitle         *string
	Enabled                   *bool
	TrafficLimitBytesSet      bool
	TrafficLimitBytes         *int64
	RoutingPresetIDSet        bool
	RoutingPresetID           *int64
	MihomoTemplateIDSet       bool
	ShadowrocketTemplateIDSet bool
	MihomoTemplateID          *int64
	ShadowrocketTemplateID    *int64
}

type Subscriber struct {
	UserID              int64
	Username            string
	PlanID              *int64
	PlanName            string
	SubscriptionTitle   string
	PlanEnabled         bool
	ProfileEnabled      bool
	ExpiresAt           *time.Time
	TrafficResetMode    string
	TrafficResetDay     int
	TrafficResetTime    string
	SubscriptionToken   string
	ClientCount         int
	EnabledNodeCount    int
	TrafficLimitBytes   *int64
	UsedBytes           int64
	NodeUsage           []SubscriberNodeUsage
	CycleStartedAt      time.Time
	NextResetAt         *time.Time
	BillingPeriodMonths *int
	Active              bool
	Status              string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type SubscriberNodeUsage struct {
	PublishedNodeID      int64
	Name                 string
	Mode                 string
	TrafficMultiplierBP  int
	ChargedUplinkBytes   int64
	ChargedDownlinkBytes int64
	UsedBytes            int64
}

type UpdateSubscriberInput struct {
	PlanIDSet              bool
	PlanID                 *int64
	Enabled                *bool
	ExpiresAtSet           bool
	ExpiresAt              *time.Time
	TrafficResetMode       *string
	TrafficResetDay        *int
	TrafficResetTime       *string
	BillingPeriodMonthsSet bool
	BillingPeriodMonths    *int
}

type GeneratedSubscription struct {
	Title    string
	Body     string
	Upload   int64
	Download int64
	Total    int64
	Expire   int64
}

type SubscriptionData struct {
	Title                string
	Nodes                []proxystore.ClientShare
	Upload               int64
	Download             int64
	Total                int64
	Expire               int64
	NodeNames            map[int64]string
	RoutingBindings      RoutingBindings
	RoutingPreset        *RoutingPreset
	MihomoTemplate       *SubscriptionTemplate
	ShadowrocketTemplate *SubscriptionTemplate
}

type RoutingPreset struct {
	ID            int64
	Name          string
	Enabled       bool
	IsDefault     bool
	Groups        []RoutingGroup
	RuleProviders []RoutingRuleProvider
	Rules         []string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type RoutingGroup struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Proxies      []string `json:"proxies"`
	IncludeAll   bool     `json:"include_all,omitempty"`
	NodePatterns []string `json:"node_patterns,omitempty"`
}

type RoutingBindings map[string][]int64

type RoutingRuleProvider struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Type     string `json:"type"`
	Behavior string `json:"behavior"`
	Format   string `json:"format"`
	Interval int    `json:"interval"`
}

type CreateRoutingPresetInput struct {
	Name          string
	Enabled       bool
	Groups        []RoutingGroup
	RuleProviders []RoutingRuleProvider
	Rules         []string
}

type UpdateRoutingPresetInput struct {
	Name          *string
	Enabled       *bool
	Groups        *[]RoutingGroup
	RuleProviders *[]RoutingRuleProvider
	Rules         *[]string
}

type SubscriptionTemplate struct {
	ID        int64
	Name      string
	Type      string
	Enabled   bool
	Content   string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type CreateSubscriptionTemplateInput struct {
	Type    string
	Name    string
	Enabled bool
	Content string
}

type UpdateSubscriptionTemplateInput struct {
	Type    *string
	Name    *string
	Enabled *bool
	Content *string
}

type SubscriberNode struct {
	ID                  int64
	Name                string
	Mode                string
	TrafficMultiplierBP int
	Enabled             bool
}

const (
	PersonalSourceProxy        = "proxy"
	PersonalSourceRelay        = "relay"
	PersonalSourceLanding      = "landing"
	PersonalSourceRemoteSource = "remote_source"
	PersonalSourceRemoteNode   = "remote_node"

	PersonalNodeReady               = "ready"
	PersonalNodeMissing             = "missing"
	PersonalNodeAmbiguous           = "ambiguous"
	PersonalNodeClientDisabled      = "client_disabled"
	PersonalNodeClientExpired       = "client_expired"
	PersonalNodeClientExhausted     = "client_exhausted"
	PersonalNodeProxyDisabled       = "proxy_disabled"
	PersonalNodeSourceDisabled      = "source_disabled"
	PersonalNodeEndpointUnavailable = "endpoint_unavailable"
	PersonalNodeUnavailable         = "unavailable"
)

type PersonalSubscriptionActor struct {
	UserID int64
	Role   string
}

type PersonalSubscription struct {
	AirportDNSSourceID       *int64
	ID                       int64
	OwnerUserID              int64
	Name                     string
	SubscriptionTitle        string
	Token                    string
	Enabled                  bool
	ClientName               string
	RoutingPresetID          int64
	RoutingPresetName        string
	RoutingBindings          RoutingBindings
	ShadowrocketDefaults     ShadowrocketDefaults
	MihomoTemplateID         *int64
	ShadowrocketTemplateID   *int64
	MihomoTemplateName       string
	ShadowrocketTemplateName string
	Nodes                    []PersonalSubscriptionNode
	routingGroups            []RoutingGroup
	CreatedAt                time.Time
	UpdatedAt                time.Time
}

type PersonalSubscriptionNode struct {
	ID             int64
	GroupID        int64
	SourceType     string
	SourceID       int64
	SourceName     string
	SourceDetail   string
	CustomName     string
	DisplayName    string
	Enabled        bool
	Position       int
	EntryHost      *string
	EntryPort      *int
	DialerProxy    string
	RequiresClient bool
	Status         string
	StatusDetail   string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type PersonalSubscriptionSource struct {
	SourceType     string
	SourceID       int64
	Name           string
	Detail         string
	DefaultName    string
	Status         string
	StatusDetail   string
	RequiresClient bool
}

type CreatePersonalSubscriptionInput struct {
	AirportDNSSourceID     *int64
	Name                   string
	SubscriptionTitle      string
	Enabled                bool
	ClientName             string
	RoutingPresetID        *int64
	MihomoTemplateID       *int64
	ShadowrocketTemplateID *int64
}

type UpdatePersonalSubscriptionInput struct {
	AirportDNSSourceIDSet     bool
	AirportDNSSourceID        *int64
	Name                      *string
	SubscriptionTitle         *string
	Enabled                   *bool
	ClientName                *string
	RoutingPresetID           *int64
	MihomoTemplateIDSet       bool
	ShadowrocketTemplateIDSet bool
	MihomoTemplateID          *int64
	ShadowrocketTemplateID    *int64
}

type SetPersonalSubscriptionNodeInput struct {
	ID          *int64
	SourceType  string
	SourceID    int64
	DisplayName string // Saved custom name. An empty value follows the source name.
	Enabled     bool
	EntryHost   *string
	EntryPort   *int
	DialerProxy *string
	sourceName  string
}

type ResolvedSubscriptionNode struct {
	RemoteSourceID      int64 `json:"-"`
	Name                string
	Protocol            string
	Address             string
	Port                int
	UUID                string
	Security            string
	TLS                 bool
	ServerName          string
	Flow                string
	Fingerprint         string
	RealityPublicKey    string
	RealityShortID      string
	Method              string
	Network             string
	ShadowsocksPassword string
	Hysteria2Password   string `json:"-"`
	Hysteria2Obfs       string `json:"-"`
	Hysteria2Ports      string `json:"-"`
	SOCKSUsername       string `json:"-"`
	SOCKSPassword       string `json:"-"`
	URI                 string
	RemoteFormat        string
	RemotePayload       string `json:"-"`
	RemoteUDP           *bool  `json:"-"`
	DialerProxy         string `json:"-"`
}

type PersonalSubscriptionData struct {
	AirportDNSSourceID   *int64
	AirportDNSHosts      string
	AirportDNSError      error
	Title                string
	Nodes                []ResolvedSubscriptionNode
	NodeNames            map[int64]string
	NodeGroupNames       map[int64][]string
	RoutingBindings      RoutingBindings
	ShadowrocketDefaults ShadowrocketDefaults
	RoutingPreset        *RoutingPreset
	MihomoTemplate       *SubscriptionTemplate
	ShadowrocketTemplate *SubscriptionTemplate
}
