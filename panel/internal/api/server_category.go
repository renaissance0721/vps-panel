package api

import (
	"github.com/renaissance0721/vps-panel/panel/internal/auth"
	"net/http"
)

func (s *server) listServerCategories(w http.ResponseWriter, r *http.Request, user auth.User) {
	values, err := s.servers.ListCategories(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"categories": values})
}
func (s *server) createServerCategory(w http.ResponseWriter, r *http.Request, user auth.User) {
	var request struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	value, err := s.servers.SaveCategory(r.Context(), 0, request.Name)
	if err != nil {
		writeServerError(w, err)
		return
	}
	s.recordAudit(r, user, "server_category.create", "server_category", value.ID, "创建服务器分类")
	writeJSON(w, http.StatusCreated, map[string]any{"category": value})
}
func (s *server) renameServerCategory(w http.ResponseWriter, r *http.Request, user auth.User) {
	id, ok := readPositiveID(w, r.PathValue("id"), "分类 ID 无效")
	if !ok {
		return
	}
	var request struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	value, err := s.servers.SaveCategory(r.Context(), id, request.Name)
	if err != nil {
		writeServerError(w, err)
		return
	}
	s.recordAudit(r, user, "server_category.update", "server_category", id, "重命名服务器分类")
	writeJSON(w, http.StatusOK, map[string]any{"category": value})
}
func (s *server) deleteServerCategory(w http.ResponseWriter, r *http.Request, user auth.User) {
	id, ok := readPositiveID(w, r.PathValue("id"), "分类 ID 无效")
	if !ok {
		return
	}
	if err := s.servers.DeleteCategory(r.Context(), id); err != nil {
		writeServerError(w, err)
		return
	}
	s.recordAudit(r, user, "server_category.delete", "server_category", id, "删除服务器分类")
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) reorderServerCategories(w http.ResponseWriter, r *http.Request, user auth.User) {
	var request struct {
		CategoryIDs []int64 `json:"category_ids"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	values, err := s.servers.ReorderCategories(r.Context(), request.CategoryIDs)
	if err != nil {
		writeServerError(w, err)
		return
	}
	s.recordAudit(r, user, "server_category.reorder", "server_category", 0, "调整服务器分类顺序")
	writeJSON(w, http.StatusOK, map[string]any{"categories": values})
}
