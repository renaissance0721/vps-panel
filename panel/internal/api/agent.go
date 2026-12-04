package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
	"github.com/renaissance0721/vps-panel/panel/internal/auth"
)

func (s *server) registerAgent(w http.ResponseWriter, r *http.Request) {
	var request agentRegistrationRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	registered, err := s.agents.RegisterAgentWithMetadata(
		r.Context(), request.EnrollmentToken, agentcontrol.Metadata{
			Implementation: request.AgentImplementation,
			Version:        request.AgentVersion,
			APIVersion:     request.AgentAPIVersion,
			Capabilities:   request.AgentCapabilities,
		}, request.ExistingConfig,
	)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, agentRegistrationResponse{
		AgentID:    registered.ID,
		ServerID:   registered.ServerID,
		AgentToken: registered.Token,
	})
}

func (s *server) getAgentConfig(w http.ResponseWriter, r *http.Request) {
	agent, _, ok := s.authenticateAgentRequest(w, r)
	if !ok {
		return
	}
	state, err := s.agents.GetDesiredState(r.Context(), agent.ID, agent.ServerID)
	if err != nil {
		if errors.Is(err, agentcontrol.ErrAgentUpgradeInProgress) {
			writeServerError(w, err)
			return
		}
		message := desiredStateFailureMessage()
		if errors.Is(err, agentcontrol.ErrChinaWhitelistUnsupported) {
			message = "当前 Agent 不支持中国 IP 入站白名单，请升级 Agent"
		}
		if errors.Is(err, agentcontrol.ErrSingboxUnsupported) {
			message = "当前 Agent 不支持 Sing-box Hysteria2，请升级 Agent"
		}
		if errors.Is(err, agentcontrol.ErrHysteria2PortHoppingUnsupported) {
			message = "当前 Agent 不支持 Hysteria2 端口跳跃，请升级 Agent"
		}
		if errors.Is(err, agentcontrol.ErrHysteria2MigrationUnsupported) {
			message = "当前 Agent 不支持 Hysteria2 内核切换，请升级 Agent"
		}
		if recordErr := s.agents.RecordDesiredStateFailure(r.Context(), agent.ID, agent.ServerID, message); recordErr != nil {
			log.Printf("record desired state failure for server %d: %v", agent.ServerID, recordErr)
		}
		writeServerError(w, err)
		return
	}
	response := agentDesiredStateResponse{
		Version:                    state.Version,
		ComponentResults:           true,
		Hysteria2HoppingControl:    state.SupportsHopping,
		Decommission:               state.Decommission,
		BlockChinaInbound:          state.BlockChinaInbound,
		ChinaInboundWhitelist:      state.ChinaInboundWhitelist,
		Hysteria2Migrations:        state.Hysteria2Migrations,
		InactiveHysteria2:          state.InactiveHysteria2,
		Hysteria2InventoryComplete: state.Hysteria2InventoryComplete,
		Xray: agentDesiredXrayState{
			Enabled:            len(state.Proxies) > 0,
			Purge:              state.XrayPurge,
			OutboundPreference: state.OutboundPreference,
			Proxies:            state.Proxies,
		},
		Realm: agentDesiredRealmState{
			Enabled: len(state.Relays) > 0,
			Purge:   state.RealmPurge,
			Relays:  state.Relays,
		},
	}
	if state.SupportsSingbox {
		response.Singbox = &agentDesiredSingboxState{Enabled: len(state.SingboxProxies) > 0, Purge: state.SingboxPurge, Proxies: state.SingboxProxies}
	}
	writeJSON(w, http.StatusOK, response)
}

func desiredStateFailureMessage() string {
	return "Panel 无法生成 desired state"
}

func (s *server) recordAgentConfigResult(w http.ResponseWriter, r *http.Request) {
	agent, agentToken, ok := s.authenticateAgentRequest(w, r)
	if !ok {
		return
	}
	var request agentConfigResultRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if request.Message != "" && strings.Contains(request.Message, agentToken) {
		writeError(w, http.StatusBadRequest, "Agent 配置同步结果无效")
		return
	}
	if err := s.agents.RecordConfigResult(r.Context(), agent.ID, agent.ServerID, agentcontrol.ConfigResult{
		Version:             request.Version,
		Status:              request.Status,
		Message:             request.Message,
		Components:          request.Components,
		Hysteria2Migrations: request.Hysteria2Migrations,
	}); err != nil {
		writeServerError(w, err)
		return
	}
	finalized, mutations, err := s.servers.FinalizeDecommissionWithMutations(
		r.Context(), agent.ServerID, request.Version, request.Status, request.Message,
	)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if finalized {
		s.agents.CloseConnections(agent.ServerID)
		s.notifyServerMutations(mutations)
	}
	writeNoContent(w)
}

func (s *server) recordAgentUpgradeResult(w http.ResponseWriter, r *http.Request) {
	agent, agentToken, ok := s.authenticateAgentRequest(w, r)
	if !ok {
		return
	}
	var request agentUpgradeResultRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if request.Status != "failed" || strings.Contains(request.Message, agentToken) {
		writeError(w, http.StatusBadRequest, "Agent 升级结果无效")
		return
	}
	if err := s.agents.RecordAgentUpgradeFailure(
		r.Context(), agent.ID, agent.ServerID, request.Version, request.Message,
	); err != nil {
		writeServerError(w, err)
		return
	}
	writeNoContent(w)
}

func (s *server) authenticateAgentRequest(w http.ResponseWriter, r *http.Request) (agentcontrol.Agent, string, bool) {
	authorization := strings.Fields(r.Header.Get("Authorization"))
	if len(authorization) != 2 || !strings.EqualFold(authorization[0], "Bearer") {
		writeError(w, http.StatusUnauthorized, "Agent Token 无效")
		return agentcontrol.Agent{}, "", false
	}
	agent, err := s.agents.AuthenticateAgent(r.Context(), authorization[1])
	if errors.Is(err, agentcontrol.ErrInvalidAgentToken) {
		writeError(w, http.StatusUnauthorized, "Agent Token 无效")
		return agentcontrol.Agent{}, "", false
	}
	if err != nil {
		writeInternalError(w, err)
		return agentcontrol.Agent{}, "", false
	}
	return agent, authorization[1], true
}

func (s *server) createEnrollment(w http.ResponseWriter, r *http.Request, user auth.User) {
	id, ok := readPositiveID(w, r.PathValue("id"), "服务器 ID 无效")
	if !ok {
		return
	}
	if !s.requireServerAccess(w, r, user, id) {
		return
	}
	baseURL, ok := s.panelBaseURL(r)
	if !ok {
		writeInternalError(w, errPanelBaseURL)
		return
	}
	created, err := s.servers.CreateEnrollment(r.Context(), id)
	if err != nil {
		writeServerError(w, err)
		return
	}
	s.agents.CloseConnections(id)
	writeJSON(w, http.StatusCreated, s.toCreatedServerResponse(created, baseURL))
}

func (s *server) upgradeAgent(w http.ResponseWriter, r *http.Request, user auth.User) {
	id, ok := readPositiveID(w, r.PathValue("id"), "服务器 ID 无效")
	if !ok {
		return
	}
	if !s.requireServerAccess(w, r, user, id) {
		return
	}
	targetVersion := formalReleaseVersion(s.panelVersion)
	if targetVersion == "" {
		writeError(w, http.StatusConflict, "开发版本 Panel 不支持一键升级 Agent")
		return
	}
	upgrade, err := s.agents.PrepareAgentUpgrade(r.Context(), id, targetVersion)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if upgrade.AlreadyCurrent {
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "already_current", "version": targetVersion,
		})
		return
	}
	if err := s.agents.NotifyAgentUpgrade(id, targetVersion); err != nil {
		if errors.Is(err, agentcontrol.ErrAgentAlreadyCurrent) {
			writeJSON(w, http.StatusOK, map[string]any{
				"status": "already_current", "version": targetVersion,
			})
			return
		}
		failureContext, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.agents.MarkAgentUpgradeFailed(failureContext, id, targetVersion, "无法向在线 Agent 发送升级指令")
		cancel()
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status": "upgrading", "version": targetVersion,
	})
}

func releaseVersion(value string) string {
	value = strings.TrimSpace(value)
	if len(value) < 2 || value[0] != 'v' || value[1] < '0' || value[1] > '9' {
		return ""
	}
	for _, character := range value[2:] {
		if (character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '.' || character == '-' || character == '_' {
			continue
		}
		return ""
	}
	return value
}

func formalReleaseVersion(value string) string {
	if agentcontrol.IsFormalReleaseVersion(value) {
		return value
	}
	return ""
}
