package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/renaissance0721/vps-panel/panel/internal/listorder"
	serverstore "github.com/renaissance0721/vps-panel/panel/internal/server"
)

type mcpCreateServer struct {
	CategoryIDs              []int64 `json:"category_ids,omitempty"`
	TrafficCountMode         *string `json:"traffic_count_mode,omitempty"`
	TrafficResetDay          *int    `json:"traffic_reset_day,omitempty"`
	TrafficResetTime         *string `json:"traffic_reset_time,omitempty"`
	Name                     string  `json:"name"`
	Vendor                   string  `json:"vendor,omitempty"`
	CountryOverrideCode      *string `json:"country_override_code,omitempty"`
	Visibility               string  `json:"visibility,omitempty"`
	UserIDs                  []int64 `json:"user_ids,omitempty"`
	BandwidthMbps            *int64  `json:"bandwidth_mbps,omitempty"`
	NetworkStack             *string `json:"network_stack,omitempty"`
	BoundDomainIPv4          string  `json:"bound_domain_ipv4,omitempty"`
	BoundDomainIPv6          string  `json:"bound_domain_ipv6,omitempty"`
	ExpiresAt                string  `json:"expires_at,omitempty"`
	RenewalPeriodMonths      *int    `json:"renewal_period_months,omitempty"`
	AutoRenew                bool    `json:"auto_renew,omitempty"`
	MonthlyTrafficLimitBytes *int64  `json:"monthly_traffic_limit_bytes,omitempty"`
}
type mcpUpdateServer struct {
	CategoryIDs              *[]int64 `json:"category_ids,omitempty"`
	OwnerUserID              *int64   `json:"owner_user_id,omitempty"`
	ServerID                 int64    `json:"server_id"`
	Name                     string   `json:"name,omitempty"`
	Vendor                   *string  `json:"vendor,omitempty"`
	BandwidthMbps            *int64   `json:"bandwidth_mbps,omitempty"`
	NetworkStack             *string  `json:"network_stack,omitempty"`
	CountryOverrideCode      *string  `json:"country_override_code,omitempty"`
	BoundDomainIPv4          *string  `json:"bound_domain_ipv4,omitempty"`
	BoundDomainIPv6          *string  `json:"bound_domain_ipv6,omitempty"`
	OutboundPreference       *string  `json:"outbound_preference,omitempty"`
	BlockChinaInbound        *bool    `json:"block_china_inbound,omitempty"`
	ExpiresAt                *string  `json:"expires_at,omitempty"`
	RenewalPeriodMonths      *int     `json:"renewal_period_months,omitempty"`
	AutoRenew                *bool    `json:"auto_renew,omitempty"`
	MonthlyTrafficLimitBytes *int64   `json:"monthly_traffic_limit_bytes,omitempty"`
	TrafficCountMode         *string  `json:"traffic_count_mode,omitempty"`
	TrafficResetDay          *int     `json:"traffic_reset_day,omitempty"`
	TrafficResetTime         *string  `json:"traffic_reset_time,omitempty"`
	DryRun                   bool     `json:"dry_run,omitempty"`
}

type mcpServerOrder struct {
	ServerIDs []int64 `json:"server_ids"`
	DryRun    bool    `json:"dry_run,omitempty"`
}

func (s *server) registerMCPServerWrites(ms *mcp.Server, identity mcpIdentity) {
	mcp.AddTool(ms, mcpWriteDef("set_server_order", "Set the complete top-to-bottom order of all visible active servers for the current user. dry_run validates without saving.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpServerOrder) (*mcp.CallToolResult, any, error) {
		if err := s.requireMCPWrite(ctx, identity); err != nil {
			return nil, nil, err
		}
		ids, err := s.orders.SetServerOrder(ctx, identity.user.ID, in.ServerIDs, in.DryRun)
		if errors.Is(err, listorder.ErrInvalidOrder) {
			return nil, nil, errors.New("server_ids must contain every visible active server exactly once")
		}
		if err != nil {
			return nil, nil, errors.New("server order could not be saved")
		}
		if !in.DryRun {
			req, _ := http.NewRequestWithContext(ctx, "POST", "http://localhost/internal", nil)
			s.recordAudit(req, identity.user, "server.reorder", "server", 0, "通过 MCP 更新服务器排序")
		}
		return nil, map[string]any{"server_ids": ids, "dry_run": in.DryRun, "saved": !in.DryRun}, nil
	})
	mcp.AddTool(ms, mcpWriteDef("create_server", "Create a server record. Enrollment credentials are not returned; use the Panel to enroll its Agent.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpCreateServer) (*mcp.CallToolResult, any, error) {
		if err := s.requireMCPWrite(ctx, identity); err != nil {
			return nil, nil, err
		}
		var expires *time.Time
		if in.ExpiresAt != "" {
			raw, _ := json.Marshal(in.ExpiresAt)
			var err error
			expires, err = parseServerExpiration(raw)
			if err != nil {
				return nil, nil, errors.New("invalid expiration date; use YYYY-MM-DD")
			}
		}
		traffic := serverstore.DefaultTrafficConfig()
		if in.TrafficCountMode != nil {
			if *in.TrafficCountMode == "" {
				return nil, nil, errors.New("invalid traffic settings")
			}
			traffic.CountMode = *in.TrafficCountMode
		}
		if in.TrafficResetDay != nil {
			if *in.TrafficResetDay < 1 || *in.TrafficResetDay > 31 {
				return nil, nil, errors.New("invalid traffic settings")
			}
			traffic.ResetDay = *in.TrafficResetDay
		}
		if in.TrafficResetTime != nil {
			if *in.TrafficResetTime == "" {
				return nil, nil, errors.New("invalid traffic settings")
			}
			traffic.ResetTime = *in.TrafficResetTime
		}
		s.probeMu.Lock()
		created, err := s.servers.CreateWithSettings(ctx, serverstore.CreateServerInput{Name: in.Name, Vendor: in.Vendor, Visibility: in.Visibility, UserIDs: in.UserIDs, CreatorID: identity.user.ID, BandwidthMbps: in.BandwidthMbps, NetworkStack: in.NetworkStack, BoundDomainIPv4: in.BoundDomainIPv4, BoundDomainIPv6: in.BoundDomainIPv6, ExpiresAt: expires, RenewalPeriodMonths: in.RenewalPeriodMonths, AutoRenew: in.AutoRenew, MonthlyTrafficLimitBytes: in.MonthlyTrafficLimitBytes, CategoryIDs: in.CategoryIDs, TrafficCountMode: traffic.CountMode, TrafficResetDay: traffic.ResetDay, TrafficResetTime: traffic.ResetTime})
		s.probeMu.Unlock()
		if err != nil {
			return nil, nil, errors.New("server creation rejected: check name, vendor, and access settings")
		}
		if in.CountryOverrideCode != nil {
			if updated, countryErr := s.servers.UpdateCountryOverride(ctx, created.ID, in.CountryOverrideCode); countryErr == nil {
				created.Server = updated
			}
		}
		req, _ := http.NewRequestWithContext(ctx, "POST", "http://localhost/internal", nil)
		s.recordAudit(req, identity.user, "server.create", "server", created.ID, "通过 MCP 创建服务器")
		return nil, map[string]any{"saved": true, "server": mcpServerSummary(created.Server), "agent_enrollment": "not enrolled; generate an installation command in the Panel"}, nil
	})
	mcp.AddTool(ms, mcpWriteDef("update_server", "Update server settings including categories and owner. dry_run previews renaming only.", true), func(ctx context.Context, request *mcp.CallToolRequest, in mcpUpdateServer) (*mcp.CallToolResult, any, error) {
		if err := s.requireMCPWrite(ctx, identity); err != nil {
			return nil, nil, err
		}
		v, err := s.mcpVisibleServer(ctx, identity.user, in.ServerID)
		if err != nil {
			return nil, nil, err
		}
		if err = s.servers.EnsureMutable(ctx, in.ServerID); err != nil {
			return nil, nil, errors.New("server unavailable")
		}
		groups := []map[string]any{}
		if in.CategoryIDs != nil {
			groups = append(groups, map[string]any{"category_ids": *in.CategoryIDs})
		}
		var rawFields map[string]json.RawMessage
		if err := json.Unmarshal(request.Params.Arguments, &rawFields); err != nil {
			return nil, nil, errors.New("invalid request")
		}
		if owner, present := rawFields["owner_user_id"]; present {
			groups = append(groups, map[string]any{"owner_user_id": owner})
		}
		if in.Name != "" {
			groups = append(groups, map[string]any{"name": in.Name})
		}
		if in.Vendor != nil {
			groups = append(groups, map[string]any{"vendor": *in.Vendor})
		}
		if in.CountryOverrideCode != nil {
			groups = append(groups, map[string]any{"country_override_code": *in.CountryOverrideCode})
		}
		network := map[string]any{}
		if in.BandwidthMbps != nil {
			network["bandwidth_mbps"] = *in.BandwidthMbps
		}
		if in.NetworkStack != nil {
			network["network_stack"] = *in.NetworkStack
		}
		if len(network) > 0 {
			groups = append(groups, network)
		}
		domains := map[string]any{}
		if in.BoundDomainIPv4 != nil {
			domains["bound_domain_ipv4"] = *in.BoundDomainIPv4
		}
		if in.BoundDomainIPv6 != nil {
			domains["bound_domain_ipv6"] = *in.BoundDomainIPv6
		}
		if len(domains) > 0 {
			groups = append(groups, domains)
		}
		renewal := map[string]any{}
		if in.ExpiresAt != nil {
			renewal["expires_at"] = *in.ExpiresAt
		}
		if in.RenewalPeriodMonths != nil {
			renewal["renewal_period_months"] = *in.RenewalPeriodMonths
		}
		if in.AutoRenew != nil {
			renewal["auto_renew"] = *in.AutoRenew
		}
		if len(renewal) > 0 {
			groups = append(groups, renewal)
		}
		traffic := map[string]any{}
		if in.MonthlyTrafficLimitBytes != nil {
			traffic["monthly_traffic_limit_bytes"] = *in.MonthlyTrafficLimitBytes
		}
		if in.TrafficCountMode != nil {
			traffic["traffic_count_mode"] = *in.TrafficCountMode
		}
		if in.TrafficResetDay != nil {
			traffic["traffic_reset_day"] = *in.TrafficResetDay
		}
		if in.TrafficResetTime != nil {
			traffic["traffic_reset_time"] = *in.TrafficResetTime
		}
		if len(traffic) > 0 {
			groups = append(groups, traffic)
		}
		if in.OutboundPreference != nil {
			groups = append(groups, map[string]any{"outbound_preference": *in.OutboundPreference})
		}
		if in.BlockChinaInbound != nil {
			groups = append(groups, map[string]any{"block_china_inbound": *in.BlockChinaInbound})
		}
		if len(groups) == 0 {
			return nil, nil, errors.New("no server setting provided")
		}
		if in.DryRun {
			if len(groups) != 1 || in.Name == "" {
				return nil, nil, errors.New("dry_run is supported for renaming only")
			}
			name, err := serverstore.NormalizeName(in.Name)
			if err != nil {
				return nil, nil, errors.New("invalid server name")
			}
			return nil, map[string]any{"dry_run": true, "server_id": v.ID, "before": v.Name, "after": name, "agent_sync_required": false}, nil
		}
		var result map[string]any
		for _, changes := range groups {
			result, err = s.mcpInvoke(ctx, identity.user, "PATCH", v.ID, changes, s.updateServerExpiration)
			if err != nil {
				return nil, nil, err
			}
		}
		out := map[string]any{"saved": true, "server": mcpPublicEntity(result["server"], "id", "name", "category_ids", "owner_user_id", "vendor", "status", "bandwidth_mbps", "network_stack", "country_override_code"), "agent_sync_required": in.OutboundPreference != nil || in.BlockChinaInbound != nil}
		if in.OutboundPreference != nil || in.BlockChinaInbound != nil {
			out["agent_sync"] = s.mcpSync(ctx, identity.user, v.ID)
		}
		return nil, out, nil
	})
}
