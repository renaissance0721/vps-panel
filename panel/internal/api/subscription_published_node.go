package api

import (
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
	"github.com/renaissance0721/vps-panel/panel/internal/auth"
	"github.com/renaissance0721/vps-panel/panel/internal/listorder"
	proxystore "github.com/renaissance0721/vps-panel/panel/internal/proxy"
	relaystore "github.com/renaissance0721/vps-panel/panel/internal/relay"
	subscriptionstore "github.com/renaissance0721/vps-panel/panel/internal/subscription"
)

type createSubscriptionPublishedNodeRequest struct {
	Name              string          `json:"name"`
	Mode              string          `json:"mode"`
	TargetProxyID     int64           `json:"target_proxy_id"`
	SourceServerID    *int64          `json:"source_server_id"`
	EntryHostMode     string          `json:"entry_host_mode"`
	EntryHost         string          `json:"entry_host"`
	EntryPortMode     string          `json:"entry_port_mode"`
	EntryPort         *int            `json:"entry_port"`
	PlanIDs           []int64         `json:"plan_ids"`
	TrafficMultiplier json.RawMessage `json:"traffic_multiplier"`
	Enabled           *bool           `json:"enabled"`
}

type updateSubscriptionPublishedNodeRequest struct {
	Name              *string         `json:"name"`
	EntryHostMode     *string         `json:"entry_host_mode"`
	EntryHost         *string         `json:"entry_host"`
	EntryPortMode     *string         `json:"entry_port_mode"`
	EntryPort         *int            `json:"entry_port"`
	TrafficMultiplier json.RawMessage `json:"traffic_multiplier"`
	Enabled           *bool           `json:"enabled"`
	PlanIDs           *[]int64        `json:"plan_ids"`
}

type subscriptionPublishedNodeResponse struct {
	ID                int64     `json:"id"`
	Name              string    `json:"name"`
	Mode              string    `json:"mode"`
	TargetProxyID     int64     `json:"target_proxy_id"`
	TargetProxyName   string    `json:"target_proxy_name"`
	TargetServerID    int64     `json:"target_server_id"`
	TargetServerName  string    `json:"target_server_name"`
	SourceServerID    *int64    `json:"source_server_id,omitempty"`
	SourceServerName  string    `json:"source_server_name,omitempty"`
	RelayID           *int64    `json:"relay_id,omitempty"`
	EntryHostMode     string    `json:"entry_host_mode"`
	EntryHost         string    `json:"entry_host"`
	EntryPortMode     string    `json:"entry_port_mode"`
	EntryAddress      string    `json:"entry_address,omitempty"`
	EntryPort         int       `json:"entry_port,omitempty"`
	TrafficMultiplier float64   `json:"traffic_multiplier"`
	Enabled           bool      `json:"enabled"`
	Distributable     bool      `json:"distributable"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
	Position          int       `json:"position,omitempty"`
}

type subscriptionRelayServerResponse struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (s *server) listSubscriptionRelayServers(w http.ResponseWriter, r *http.Request, _ auth.User) {
	values, err := s.servers.List(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	response := make([]subscriptionRelayServerResponse, 0)
	for _, value := range values {
		if value.CreatedByRole != "admin" || value.DecommissionStatus != "" || !agentcontrol.SupportsCapability(agentcontrol.Metadata{
			Implementation: value.AgentImplementation,
			Version:        value.AgentVersion,
			APIVersion:     value.AgentAPIVersion,
			Capabilities:   value.AgentCapabilities,
		}, agentcontrol.CapabilityRelayRealm) {
			continue
		}
		response = append(response, subscriptionRelayServerResponse{ID: value.ID, Name: value.Name})
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": response})
}

func (s *server) listSubscriptionPublishedNodes(w http.ResponseWriter, r *http.Request, user auth.User) {
	values, err := s.subscriptions.ListPublishedNodes(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	ids := make([]int64, 0, len(values))
	for _, value := range values {
		ids = append(ids, value.ID)
	}
	ranks, err := s.orderRanks(r.Context(), user.ID, listorder.PublishedNodes, ids)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	sort.SliceStable(values, func(i, j int) bool { return ranks[values[i].ID] < ranks[values[j].ID] })
	response := make([]subscriptionPublishedNodeResponse, 0, len(values))
	for _, value := range values {
		response = append(response, toSubscriptionPublishedNodeResponse(value))
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": response})
}

func (s *server) createSubscriptionPublishedNode(w http.ResponseWriter, r *http.Request, user auth.User) {
	var request createSubscriptionPublishedNodeRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	enabled := true
	if request.Enabled != nil {
		enabled = *request.Enabled
	}
	mode := strings.ToLower(strings.TrimSpace(request.Mode))
	multiplierBP, multiplierSet, err := decodeTrafficMultiplier(request.TrafficMultiplier)
	if err != nil {
		writeSubscriptionPublishedNodeError(w, subscriptionstore.ErrInvalidTrafficMultiplier)
		return
	}
	if !multiplierSet {
		multiplierBP = 100
	}
	if mode == subscriptionstore.NodeModeRelay && request.SourceServerID != nil {
		source, err := s.servers.Get(r.Context(), *request.SourceServerID)
		if err != nil {
			writeSubscriptionPublishedNodeError(w, subscriptionstore.ErrSourceServerNotFound)
			return
		}
		if source.CreatedByRole != "admin" {
			writeSubscriptionPublishedNodeError(w, subscriptionstore.ErrServerNotDistributable)
			return
		}
		if !agentcontrol.SupportsCapability(agentcontrol.Metadata{
			Implementation: source.AgentImplementation,
			Version:        source.AgentVersion,
			APIVersion:     source.AgentAPIVersion,
			Capabilities:   source.AgentCapabilities,
		}, agentcontrol.CapabilityRelayRealm) {
			writeError(w, http.StatusConflict, "中转节点所在 Agent 不支持 Realm 中转")
			return
		}
	}
	value, relayMutation, proxyMutations, err := s.subscriptions.CreatePublishedNodeWithPlans(r.Context(), subscriptionstore.CreatePublishedNodeInput{
		Name: request.Name, Mode: mode, TargetProxyID: request.TargetProxyID,
		SourceServerID: request.SourceServerID, PlanIDs: request.PlanIDs,
		EntryHostMode: request.EntryHostMode, EntryHost: request.EntryHost,
		EntryPortMode: request.EntryPortMode, EntryPort: request.EntryPort,
		TrafficMultiplierBP: multiplierBP, Enabled: enabled,
	})
	if err != nil {
		writeSubscriptionPublishedNodeError(w, err)
		return
	}
	s.notifySubscriptionRelayMutation(relayMutation)
	s.notifyProxyMutations(proxyMutations)
	s.recordAudit(r, user, "published_node.create", "published_node", value.ID, "创建发布节点 "+value.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"node": toSubscriptionPublishedNodeResponse(value)})
}

func (s *server) updateSubscriptionPublishedNode(w http.ResponseWriter, r *http.Request, user auth.User) {
	id, ok := readPositiveID(w, r.PathValue("id"), "发布节点 ID 无效")
	if !ok {
		return
	}
	var request updateSubscriptionPublishedNodeRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	multiplierBP, multiplierSet, err := decodeTrafficMultiplier(request.TrafficMultiplier)
	if err != nil {
		writeSubscriptionPublishedNodeError(w, subscriptionstore.ErrInvalidTrafficMultiplier)
		return
	}
	var multiplier *int
	if multiplierSet {
		multiplier = &multiplierBP
	}
	var planIDs []int64
	if request.PlanIDs != nil {
		planIDs = *request.PlanIDs
	}
	value, mutations, err := s.subscriptions.UpdatePublishedNode(r.Context(), id, subscriptionstore.UpdatePublishedNodeInput{
		Name: request.Name, EntryHostMode: request.EntryHostMode, EntryHost: request.EntryHost,
		EntryPortMode: request.EntryPortMode, EntryPort: request.EntryPort,
		TrafficMultiplierBP: multiplier, Enabled: request.Enabled,
		PlanIDsSet: request.PlanIDs != nil, PlanIDs: planIDs,
	})
	if err != nil {
		writeSubscriptionPublishedNodeError(w, err)
		return
	}
	s.notifyProxyMutations(mutations)
	s.recordAudit(r, user, "published_node.update", "published_node", value.ID, "更新发布节点 "+value.Name)
	writeJSON(w, http.StatusOK, map[string]any{"node": toSubscriptionPublishedNodeResponse(value)})
}

func (s *server) deleteSubscriptionPublishedNode(w http.ResponseWriter, r *http.Request, user auth.User) {
	id, ok := readPositiveID(w, r.PathValue("id"), "发布节点 ID 无效")
	if !ok {
		return
	}
	mutation, err := s.subscriptions.DeletePublishedNode(r.Context(), id)
	if err != nil {
		writeSubscriptionPublishedNodeError(w, err)
		return
	}
	s.notifySubscriptionRelayMutation(mutation)
	s.recordAudit(r, user, "published_node.delete", "published_node", id, "删除发布节点")
	writeNoContent(w)
}

func (s *server) notifySubscriptionRelayMutation(mutation *relaystore.Mutation) {
	if mutation != nil {
		s.notifyRelayMutations([]relaystore.Mutation{*mutation})
	}
}

func toSubscriptionPublishedNodeResponse(value subscriptionstore.PublishedNode) subscriptionPublishedNodeResponse {
	return subscriptionPublishedNodeResponse{
		ID: value.ID, Name: value.Name, Mode: value.Mode,
		TargetProxyID: value.TargetProxyID, TargetProxyName: value.TargetProxyName,
		TargetServerID: value.TargetServerID, TargetServerName: value.TargetServerName,
		SourceServerID: value.SourceServerID, SourceServerName: value.SourceServerName,
		RelayID: value.RelayID, EntryHostMode: value.EntryHostMode, EntryHost: value.EntryHost,
		EntryPortMode: value.EntryPortMode, EntryAddress: value.EntryAddress, EntryPort: value.EntryPort,
		TrafficMultiplier: float64(value.TrafficMultiplierBP) / 100,
		Enabled:           value.Enabled, Distributable: value.Distributable,
		CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt,
	}
}

func writeSubscriptionPublishedNodeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, subscriptionstore.ErrPublishedNodeNotFound):
		writeError(w, http.StatusNotFound, "发布节点不存在")
	case errors.Is(err, subscriptionstore.ErrPlanNotFound):
		writeError(w, http.StatusNotFound, "选择的共享订阅不存在")
	case errors.Is(err, subscriptionstore.ErrInvalidNodeName):
		writeError(w, http.StatusBadRequest, "发布名称不能为空且不能超过 100 个字符")
	case errors.Is(err, subscriptionstore.ErrInvalidTrafficMultiplier):
		writeError(w, http.StatusBadRequest, "流量倍率必须为 0.10–5.00，且最多两位小数")
	case errors.Is(err, subscriptionstore.ErrInvalidNodeMode):
		writeError(w, http.StatusBadRequest, "发布模式仅支持单一节点或中转 + 落地")
	case errors.Is(err, subscriptionstore.ErrInvalidEntryHostMode), errors.Is(err, relaystore.ErrInvalidEntryHostMode):
		writeError(w, http.StatusBadRequest, "入口地址模式与发布模式不匹配")
	case errors.Is(err, relaystore.ErrInvalidEntryHost):
		writeError(w, http.StatusBadRequest, "入口地址必须是有效 IPv4、IPv6 或域名，不能包含协议、路径或端口")
	case errors.Is(err, subscriptionstore.ErrInvalidEntryPortMode):
		writeError(w, http.StatusBadRequest, "入口端口模式与发布模式不匹配")
	case errors.Is(err, relaystore.ErrInvalidPort):
		writeError(w, http.StatusBadRequest, "入口端口必须在 1–65535 之间。")
	case errors.Is(err, subscriptionstore.ErrInvalidPlanNodes):
		writeError(w, http.StatusBadRequest, "所属共享订阅无效；同一共享订阅不能包含多个指向同一 Proxy 的发布节点")
	case errors.Is(err, subscriptionstore.ErrTargetProxyNotFound):
		writeError(w, http.StatusNotFound, "落地节点不存在或已移除")
	case errors.Is(err, subscriptionstore.ErrHysteriaPlanUnsupported):
		writeError(w, http.StatusBadRequest, "仅 Xray 内核的 Hysteria2 支持客户端流量统计并用于订阅套餐发布节点")
	case errors.Is(err, subscriptionstore.ErrSourceServerNotFound):
		writeError(w, http.StatusNotFound, "中转服务器不存在或已移除")
	case errors.Is(err, subscriptionstore.ErrPublishedNodeReferenced):
		writeError(w, http.StatusConflict, "请先从共享订阅中移除此发布节点")
	case errors.Is(err, subscriptionstore.ErrServerNotDistributable), errors.Is(err, proxystore.ErrNotDistributable):
		writeError(w, http.StatusBadRequest, "订阅发布节点只能使用管理员创建的服务器")
	case errors.Is(err, subscriptionstore.ErrSourceServerRequired),
		errors.Is(err, subscriptionstore.ErrInvalidNodeTopology),
		errors.Is(err, subscriptionstore.ErrInvalidNodeUpdate):
		writeError(w, http.StatusBadRequest, "发布节点配置无效")
	case errors.Is(err, relaystore.ErrPortConflict):
		writeError(w, http.StatusConflict, "该服务器上的入口端口已被代理节点、中转规则或保留端口占用，请更换端口。")
	case errors.Is(err, relaystore.ErrServerDecommissioning):
		writeError(w, http.StatusConflict, "中转节点所在服务器正在退役")
	case errors.Is(err, relaystore.ErrServerNotFound), errors.Is(err, relaystore.ErrProxyNotFound):
		writeError(w, http.StatusNotFound, "发布节点引用的服务器或 Proxy 不存在")
	default:
		writeInternalError(w, err)
	}
}

func decodeTrafficMultiplier(raw json.RawMessage) (int, bool, error) {
	if len(raw) == 0 {
		return 0, false, nil
	}
	number := strings.TrimSpace(string(raw))
	if !json.Valid(raw) || number == "" || number[0] == '"' || number == "null" {
		return 0, true, subscriptionstore.ErrInvalidTrafficMultiplier
	}
	value, ok := new(big.Rat).SetString(number)
	if !ok {
		return 0, true, subscriptionstore.ErrInvalidTrafficMultiplier
	}
	value.Mul(value, big.NewRat(100, 1))
	if !value.IsInt() || !value.Num().IsInt64() {
		return 0, true, subscriptionstore.ErrInvalidTrafficMultiplier
	}
	bp := int(value.Num().Int64())
	if bp < 10 || bp > 500 {
		return 0, true, subscriptionstore.ErrInvalidTrafficMultiplier
	}
	return bp, true, nil
}
