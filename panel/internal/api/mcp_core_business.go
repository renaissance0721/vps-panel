package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/renaissance0721/vps-panel/panel/internal/auth"
	serverstore "github.com/renaissance0721/vps-panel/panel/internal/server"
	subscriptionstore "github.com/renaissance0721/vps-panel/panel/internal/subscription"
)

type mcpNamedID struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}
type mcpName struct {
	Name string `json:"name"`
}
type mcpCategoryOrder struct {
	CategoryIDs []int64 `json:"category_ids"`
	DryRun      bool    `json:"dry_run,omitempty"`
}
type mcpRemoteIDPage struct {
	ID     int64 `json:"id"`
	Limit  int   `json:"limit,omitempty"`
	Offset int   `json:"offset,omitempty"`
}
type mcpRemoteInput struct {
	ID              int64  `json:"id,omitempty"`
	Mode            string `json:"mode,omitempty"`
	Name            string `json:"name"`
	URL             string `json:"url,omitempty"`
	UserAgent       string `json:"user_agent,omitempty"`
	Enabled         bool   `json:"enabled"`
	IntervalSeconds int    `json:"interval_seconds"`
}
type mcpRemoteTest struct {
	ID        int64  `json:"id,omitempty"`
	URL       string `json:"url,omitempty"`
	UserAgent string `json:"user_agent,omitempty"`
}
type mcpRemoteUpdate struct {
	ID              int64   `json:"id"`
	Mode            *string `json:"mode,omitempty"`
	Name            *string `json:"name,omitempty"`
	URL             *string `json:"url,omitempty"`
	UserAgent       *string `json:"user_agent,omitempty"`
	Enabled         *bool   `json:"enabled,omitempty"`
	IntervalSeconds *int    `json:"interval_seconds,omitempty"`
}
type mcpRemoteImport struct {
	ID      int64  `json:"id"`
	Content string `json:"content"`
}
type mcpProbeInput struct {
	ID              int64    `json:"id,omitempty"`
	Name            *string  `json:"name,omitempty"`
	Type            *string  `json:"type,omitempty"`
	Target          *string  `json:"target,omitempty"`
	IntervalSeconds *int     `json:"interval_seconds,omitempty"`
	Enabled         *bool    `json:"enabled,omitempty"`
	DefaultOn       *bool    `json:"default_on,omitempty"`
	ServerIDs       *[]int64 `json:"server_ids,omitempty"`
}
type mcpProbeAssignments struct {
	ServerID int64   `json:"server_id"`
	TaskIDs  []int64 `json:"task_ids"`
}
type mcpWhitelist struct {
	ServerID int64                             `json:"server_id"`
	Entries  []serverstore.ChinaWhitelistEntry `json:"entries"`
}

func mcpPageRaw(raw any, page mcpPage) (map[string]any, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, errors.New("invalid list response")
	}
	a, b, err := mcpBounds(page.Limit, page.Offset, len(items))
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": items[a:b], "total": len(items)}, nil
}

func mcpBodyWithoutID(value any) map[string]any {
	data, _ := json.Marshal(value)
	var body map[string]any
	_ = json.Unmarshal(data, &body)
	delete(body, "id")
	return body
}

func mcpRemoteSource(raw any) map[string]any {
	value := mcpPublicEntity(raw, "id", "mode", "name", "enabled", "interval_seconds", "last_attempt_at", "last_success_at", "node_count", "refreshing", "hosts_status", "upload", "download", "total", "expire")
	if name, ok := value["name"].(string); ok && strings.Contains(name, "://") {
		value["name"] = "[redacted]"
	}
	return value
}

func mcpSanitizeRemoteResult(out any) any {
	value, ok := out.(map[string]any)
	if !ok {
		return out
	}
	if source, found := value["source"]; found {
		value["source"] = mcpRemoteSource(source)
	}
	return value
}

func (s *server) mcpImportRemote(ctx context.Context, identity mcpIdentity, in mcpRemoteImport) (map[string]any, error) {
	if err := s.requireMCPWrite(ctx, identity); err != nil {
		return nil, err
	}
	if len(in.Content) > subscriptionstore.MaxRemoteImportBytes {
		return nil, errors.New("subscription file exceeds size limit")
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", "subscription.yaml")
	if err != nil {
		return nil, errors.New("invalid import")
	}
	if _, err = part.Write([]byte(in.Content)); err != nil {
		return nil, errors.New("invalid import")
	}
	if err = w.Close(); err != nil {
		return nil, errors.New("invalid import")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://localhost/internal", &body)
	if err != nil {
		return nil, errors.New("invalid import")
	}
	req.SetPathValue("id", strconv.FormatInt(in.ID, 10))
	req.Header.Set("Content-Type", w.FormDataContentType())
	response := &mcpResponseWriter{header: make(http.Header)}
	s.importRemoteSubscription(response, req, identity.user)
	if response.status >= 400 {
		return nil, errors.New("airport import failed; verify the source and file")
	}
	var out map[string]any
	if json.Unmarshal(response.body.Bytes(), &out) != nil {
		return nil, errors.New("import outcome uncertain; check source")
	}
	return mcpSanitizeRemoteResult(out).(map[string]any), nil
}

func (s *server) registerMCPCoreBusiness(ms *mcp.Server, identity mcpIdentity) {
	user := identity.user
	write := func(ctx context.Context, method string, id int64, body any, handler mcpBusinessHandler) (any, error) {
		if err := s.requireMCPWrite(ctx, identity); err != nil {
			return nil, err
		}
		return s.mcpInvoke(ctx, user, method, id, body, handler)
	}
	mcp.AddTool(ms, mcpDef("list_server_categories", "List server categories in display order."), func(ctx context.Context, _ *mcp.CallToolRequest, _ mcpEmpty) (*mcp.CallToolResult, any, error) {
		out, err := s.mcpInvoke(ctx, user, "GET", 0, nil, s.listServerCategories)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpWriteDef("create_server_category", "Create a server category.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpName) (*mcp.CallToolResult, any, error) {
		out, err := write(ctx, "POST", 0, in, s.createServerCategory)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpWriteDef("rename_server_category", "Rename a server category.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpNamedID) (*mcp.CallToolResult, any, error) {
		out, err := write(ctx, "PATCH", in.ID, map[string]any{"name": in.Name}, s.renameServerCategory)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpWriteDef("delete_server_category", "Delete a category after checking expected_name; servers remain.", true), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpDelete) (*mcp.CallToolResult, any, error) {
		if err := s.requireMCPWrite(ctx, identity); err != nil {
			return nil, nil, err
		}
		values, err := s.servers.ListCategories(ctx)
		if err != nil {
			return nil, nil, errors.New("category query failed")
		}
		found := false
		for _, v := range values {
			if v.ID == in.ID && in.ExpectedName != "" && v.Name == in.ExpectedName {
				found = true
			}
		}
		if !found {
			return nil, nil, errors.New("category not found or expected_name mismatch")
		}
		out, err := s.mcpInvoke(ctx, user, "DELETE", in.ID, nil, s.deleteServerCategory)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpWriteDef("set_server_category_order", "Set all category IDs in order; dry_run validates only.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpCategoryOrder) (*mcp.CallToolResult, any, error) {
		if err := s.requireMCPWrite(ctx, identity); err != nil {
			return nil, nil, err
		}
		values, err := s.servers.ListCategories(ctx)
		if err != nil {
			return nil, nil, errors.New("category query failed")
		}
		seen := map[int64]bool{}
		for _, v := range values {
			seen[v.ID] = false
		}
		if len(in.CategoryIDs) != len(values) {
			return nil, nil, errors.New("category_ids must contain every category once")
		}
		for _, id := range in.CategoryIDs {
			used, ok := seen[id]
			if !ok || used {
				return nil, nil, errors.New("category_ids must contain every category once")
			}
			seen[id] = true
		}
		if !in.DryRun {
			if _, err := s.mcpInvoke(ctx, user, "PUT", 0, map[string]any{"category_ids": in.CategoryIDs}, s.reorderServerCategories); err != nil {
				return nil, nil, err
			}
		}
		return nil, map[string]any{"category_ids": in.CategoryIDs, "dry_run": in.DryRun, "saved": !in.DryRun}, nil
	})
	mcp.AddTool(ms, mcpDef("list_remote_subscriptions", "List your airport sources without URLs or credentials."), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpPage) (*mcp.CallToolResult, any, error) {
		out, err := s.mcpInvoke(ctx, user, "GET", 0, nil, s.listRemoteSubscriptions)
		if err != nil {
			return nil, nil, err
		}
		sources, _ := out["sources"].([]any)
		for i, source := range sources {
			sources[i] = mcpRemoteSource(source)
		}
		page, err := mcpPageRaw(sources, in)
		return nil, page, err
	})
	mcp.AddTool(ms, mcpDef("get_remote_subscription", "Get an owned airport source without its URL or credentials."), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpResourceID) (*mcp.CallToolResult, any, error) {
		out, err := s.mcpInvoke(ctx, user, "GET", in.ID, nil, s.getRemoteSubscription)
		return nil, mcpSanitizeRemoteResult(out), err
	})
	mcp.AddTool(ms, mcpDef("list_remote_subscription_nodes", "List non-sensitive airport node summaries."), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpRemoteIDPage) (*mcp.CallToolResult, any, error) {
		out, err := s.mcpInvoke(ctx, user, "GET", in.ID, nil, s.remoteSubscriptionNodes)
		if err != nil {
			return nil, nil, err
		}
		page, err := mcpPageRaw(out["nodes"], mcpPage{Limit: in.Limit, Offset: in.Offset})
		return nil, page, err
	})
	mcp.AddTool(ms, mcpWriteDef("create_remote_subscription", "Create an owned airport source; never return the URL.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpRemoteInput) (*mcp.CallToolResult, any, error) {
		out, err := write(ctx, "POST", 0, in, s.createRemoteSubscription)
		return nil, mcpSanitizeRemoteResult(out), err
	})
	mcp.AddTool(ms, mcpWriteDef("update_remote_subscription", "Update an owned airport source; omit fields to preserve them.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpRemoteUpdate) (*mcp.CallToolResult, any, error) {
		if err := s.requireMCPWrite(ctx, identity); err != nil {
			return nil, nil, err
		}
		current, err := s.remoteSubscriptions.Get(ctx, personalActor(user), in.ID)
		if err != nil {
			return nil, nil, errors.New("source not found")
		}
		body := subscriptionstore.RemoteInput{Mode: current.Mode, Name: current.Name, UserAgent: current.UserAgent, Enabled: current.Enabled, IntervalSeconds: current.IntervalSeconds}
		if in.Mode != nil {
			body.Mode = *in.Mode
		}
		if in.Name != nil {
			body.Name = *in.Name
		}
		if in.URL != nil {
			body.URL = *in.URL
		}
		if in.UserAgent != nil {
			body.UserAgent = *in.UserAgent
		}
		if in.Enabled != nil {
			body.Enabled = *in.Enabled
		}
		if in.IntervalSeconds != nil {
			body.IntervalSeconds = *in.IntervalSeconds
		}
		out, err := s.mcpInvoke(ctx, user, "PUT", in.ID, body, s.updateRemoteSubscription)
		return nil, mcpSanitizeRemoteResult(out), err
	})
	mcp.AddTool(ms, mcpWriteDef("delete_remote_subscription", "Delete an owned airport source after checking expected_name.", true), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpDelete) (*mcp.CallToolResult, any, error) {
		if err := s.requireMCPWrite(ctx, identity); err != nil {
			return nil, nil, err
		}
		v, err := s.remoteSubscriptions.Get(ctx, personalActor(user), in.ID)
		if err != nil || in.ExpectedName == "" || v.Name != in.ExpectedName {
			return nil, nil, errors.New("source not found or expected_name mismatch")
		}
		out, err := s.mcpInvoke(ctx, user, "DELETE", in.ID, nil, s.deleteRemoteSubscription)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpWriteDef("refresh_remote_subscription", "Refresh the cached airport source.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpResourceID) (*mcp.CallToolResult, any, error) {
		out, err := write(ctx, "POST", in.ID, nil, s.refreshRemoteSubscription)
		return nil, mcpSanitizeRemoteResult(out), err
	})
	mcp.AddTool(ms, mcpWriteDef("test_remote_subscription", "Test a saved source by ID or new URL without saving or returning the URL.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpRemoteTest) (*mcp.CallToolResult, any, error) {
		handler := s.testRemoteSubscription
		body := map[string]any{"url": in.URL, "user_agent": in.UserAgent}
		if in.ID != 0 {
			if in.URL != "" {
				return nil, nil, errors.New("provide source ID or URL, not both")
			}
			handler = s.testSavedRemoteSubscription
			delete(body, "url")
		}
		out, err := write(ctx, "POST", in.ID, body, handler)
		if err != nil {
			return nil, nil, errors.New("airport test failed; check the source")
		}
		return nil, out, nil
	})
	mcp.AddTool(ms, mcpWriteDef("import_remote_subscription", "Import subscription content into an owned airport source; content may contain credentials.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpRemoteImport) (*mcp.CallToolResult, any, error) {
		out, err := s.mcpImportRemote(ctx, identity, in)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpDef("get_server_china_whitelist", "Get an accessible server's China inbound whitelist."), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpServerID) (*mcp.CallToolResult, any, error) {
		out, err := s.mcpInvoke(ctx, user, "GET", in.ServerID, nil, s.getChinaInboundWhitelist)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpWriteDef("set_server_china_whitelist", "Replace an accessible server's China inbound whitelist.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpWhitelist) (*mcp.CallToolResult, any, error) {
		out, err := write(ctx, "PUT", in.ServerID, map[string]any{"entries": in.Entries}, s.setChinaInboundWhitelist)
		if err != nil {
			return nil, nil, err
		}
		result := out.(map[string]any)
		delete(result, "server")
		result["saved"] = true
		result["agent_sync"] = s.mcpSync(ctx, user, in.ServerID)
		return nil, result, nil
	})
	mcp.AddTool(ms, mcpDef("list_monitor_probes", "List monitor probes and accessible server assignments."), func(ctx context.Context, _ *mcp.CallToolRequest, _ mcpEmpty) (*mcp.CallToolResult, any, error) {
		if user.Role != auth.RoleAdmin {
			return nil, nil, errors.New("access denied")
		}
		out, err := s.mcpInvoke(ctx, user, "GET", 0, nil, s.listProbes)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpWriteDef("create_monitor_probe", "Create a monitor probe.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpProbeInput) (*mcp.CallToolResult, any, error) {
		out, err := write(ctx, "POST", 0, in, s.saveProbe)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpWriteDef("update_monitor_probe", "Update a monitor probe, preserving omitted settings.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpProbeInput) (*mcp.CallToolResult, any, error) {
		out, err := write(ctx, "PATCH", in.ID, mcpBodyWithoutID(in), s.saveProbe)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpWriteDef("delete_monitor_probe", "Delete a monitor probe after checking expected_name.", true), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpDelete) (*mcp.CallToolResult, any, error) {
		if err := s.requireMCPWrite(ctx, identity); err != nil {
			return nil, nil, err
		}
		values, err := s.monitor.List(ctx)
		if err != nil {
			return nil, nil, errors.New("probe query failed")
		}
		found := false
		for _, v := range values {
			if v.ID == in.ID && in.ExpectedName != "" && v.Name == in.ExpectedName {
				found = true
			}
		}
		if !found {
			return nil, nil, errors.New("probe not found or expected_name mismatch")
		}
		out, err := s.mcpInvoke(ctx, user, "DELETE", in.ID, nil, s.deleteProbe)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpDef("get_server_probe_assignments", "Get probe assignments for an accessible server."), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpServerID) (*mcp.CallToolResult, any, error) {
		if user.Role != auth.RoleAdmin {
			return nil, nil, errors.New("access denied")
		}
		out, err := s.mcpInvoke(ctx, user, "GET", in.ServerID, nil, s.getServerProbeAssignments)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpWriteDef("set_server_probe_assignments", "Replace probe assignments for an accessible server.", false), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpProbeAssignments) (*mcp.CallToolResult, any, error) {
		out, err := write(ctx, "PUT", in.ServerID, map[string]any{"task_ids": in.TaskIDs}, s.setServerProbeAssignments)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpDef("get_proxy", "Get non-sensitive configuration of an accessible proxy."), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpResourceID) (*mcp.CallToolResult, any, error) {
		out, err := s.mcpInvoke(ctx, user, "GET", in.ID, nil, s.getProxy)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpDef("get_relay", "Get non-sensitive details of an accessible relay."), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpResourceID) (*mcp.CallToolResult, any, error) {
		out, err := s.mcpInvoke(ctx, user, "GET", in.ID, nil, s.getRelay)
		return nil, out, err
	})
	mcp.AddTool(ms, mcpDef("list_relay_clients", "List relay client summaries without share credentials."), func(ctx context.Context, _ *mcp.CallToolRequest, in mcpResourceID) (*mcp.CallToolResult, any, error) {
		out, err := s.mcpInvoke(ctx, user, "GET", in.ID, nil, s.getRelayClients)
		if err != nil {
			return nil, nil, err
		}
		items, _ := out["clients"].([]any)
		clean := make([]any, 0, len(items))
		for _, raw := range items {
			item, _ := raw.(map[string]any)
			client := mcpPublicEntity(item["client"], "id", "proxy_id", "name", "enabled", "expires_at", "traffic_limit", "created_at", "updated_at")
			clean = append(clean, map[string]any{"client": client, "protocol": item["protocol"], "network_compatible": item["network_compatible"], "network_notice": item["network_notice"]})
		}
		return nil, map[string]any{"clients": clean}, nil
	})
}
