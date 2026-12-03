package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPersonalAirportDNSSourceAuthorization(t *testing.T) {
	db, _, admin, _ := setupAccountTest(t)
	defer db.Close()
	handler := NewHandlerWithBackup(db, t.TempDir(), "dev", BackupConfig{DataDir: t.TempDir()})
	vip, _ := registerAccount(t, db, handler, admin, "vip", "dns-vip")
	carpool, _ := registerAccount(t, db, handler, admin, "carpool", "dns-carpool")
	subscriber, _ := registerAccount(t, db, handler, admin, "subscriber", "dns-subscriber")
	created := performRequest(t, handler, http.MethodPost, "/api/remote-subscriptions", map[string]any{"name": "airport", "mode": "manual", "enabled": true, "interval_seconds": 300}, admin)
	if created.Code != http.StatusCreated {
		t.Fatalf("create source: %d %s", created.Code, created.Body.String())
	}
	var source struct {
		Source struct {
			ID int64 `json:"id"`
		} `json:"source"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &source); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		cookie *http.Cookie
		want   int
	}{{vip, 400}, {carpool, 403}, {subscriber, 403}} {
		response := performRequest(t, handler, http.MethodPost, "/api/personal-subscriptions", map[string]any{"name": "personal", "client_name": "owner", "airport_dns_source_id": source.Source.ID}, tc.cookie)
		if response.Code != tc.want {
			t.Fatalf("role source access: got %d want %d", response.Code, tc.want)
		}
	}
	response := performRequest(t, handler, http.MethodPost, "/api/personal-subscriptions", map[string]any{"name": "personal", "client_name": "owner", "airport_dns_source_id": source.Source.ID}, admin)
	if response.Code != http.StatusCreated {
		t.Fatalf("create personal: %d %s", response.Code, response.Body.String())
	}
	var personal struct {
		Value personalSubscriptionResponse `json:"personal_subscription"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &personal); err != nil {
		t.Fatal(err)
	}
	if personal.Value.AirportDNSSourceID == nil || *personal.Value.AirportDNSSourceID != source.Source.ID {
		t.Fatal("source missing")
	}
	path := fmt.Sprintf("/api/personal-subscriptions/%d", personal.Value.ID)
	response = performRequest(t, handler, http.MethodPatch, path, map[string]any{"name": "renamed"}, admin)
	if response.Code != 200 {
		t.Fatalf("patch: %d", response.Code)
	}
	if err := json.Unmarshal(response.Body.Bytes(), &personal); err != nil || personal.Value.AirportDNSSourceID == nil {
		t.Fatalf("omitted field did not preserve: %v", err)
	}
	response = performRequest(t, handler, http.MethodDelete, fmt.Sprintf("/api/remote-subscriptions/%d", source.Source.ID), nil, admin)
	if response.Code != 409 {
		t.Fatalf("referenced delete: %d", response.Code)
	}
	response = performRequest(t, handler, http.MethodPatch, path, map[string]any{"airport_dns_source_id": nil}, admin)
	if response.Code != 200 {
		t.Fatalf("clear: %d", response.Code)
	}
	if err := json.Unmarshal(response.Body.Bytes(), &personal); err != nil || personal.Value.AirportDNSSourceID != nil {
		t.Fatalf("clear failed: %v", err)
	}
}

func TestPersonalAirportDNSPreviewAndPublicOutput(t *testing.T) {
	db, _, admin, _ := setupAccountTest(t)
	defer db.Close()
	handler := NewHandlerWithBackup(db, t.TempDir(), "dev", BackupConfig{DataDir: t.TempDir()})
	created := performRequest(t, handler, http.MethodPost, "/api/remote-subscriptions", map[string]any{"name": "airport", "mode": "manual", "enabled": true, "interval_seconds": 300}, admin)
	var source struct {
		Source struct {
			ID int64 `json:"id"`
		} `json:"source"`
	}
	if created.Code != 201 || json.Unmarshal(created.Body.Bytes(), &source) != nil {
		t.Fatalf("create source: %d", created.Code)
	}
	importFile := func(content string) {
		t.Helper()
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		f, err := w.CreateFormFile("file", "source.yaml")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/remote-subscriptions/%d/import", source.Source.ID), &b)
		req.Header.Set("Content-Type", w.FormDataContentType())
		req.Header.Set("Origin", requestBaseURL(req))
		req.AddCookie(admin)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != 200 {
			t.Fatalf("import: %d", out.Code)
		}
	}
	proxy := "proxies:\n  - {name: Airport, type: ss, server: airport.example, port: 443, cipher: aes-128-gcm, password: synthetic-secret}\n"
	importFile("hosts:\n  airport.example: fast.example\n" + proxy)
	created = performRequest(t, handler, http.MethodPost, "/api/personal-subscriptions", map[string]any{"name": "personal", "client_name": "owner", "airport_dns_source_id": source.Source.ID}, admin)
	var personal struct {
		Value personalSubscriptionResponse `json:"personal_subscription"`
	}
	if created.Code != 201 || json.Unmarshal(created.Body.Bytes(), &personal) != nil {
		t.Fatalf("create personal: %d", created.Code)
	}
	path := fmt.Sprintf("/api/personal-subscriptions/%d", personal.Value.ID)
	saved := performRequest(t, handler, http.MethodPut, path+"/nodes", map[string]any{"nodes": []map[string]any{{"source_type": "remote_source", "source_id": source.Source.ID, "enabled": true}}}, admin)
	if saved.Code != 200 {
		t.Fatalf("save nodes: %d", saved.Code)
	}
	preview := performRequest(t, handler, http.MethodGet, path+"/mihomo-preview", nil, admin)
	if preview.Code != 200 || !strings.Contains(preview.Body.String(), "proxy-server-nameserver-policy") || !strings.Contains(preview.Body.String(), "fast.example") {
		t.Fatalf("preview: %d", preview.Code)
	}
	u, err := url.Parse(personal.Value.SubscriptionMihomoURL)
	if err != nil {
		t.Fatal(err)
	}
	public := performRequest(t, handler, http.MethodGet, u.Path, nil, nil)
	if public.Code != 200 || !strings.Contains(public.Body.String(), "proxy-server-nameserver-policy") {
		t.Fatalf("public: %d", public.Code)
	}
	importFile(proxy)
	preview = performRequest(t, handler, http.MethodGet, path+"/mihomo-preview", nil, admin)
	if preview.Code != 422 || strings.Contains(preview.Body.String(), "synthetic-secret") {
		t.Fatalf("missing metadata preview: %d", preview.Code)
	}
	public = performRequest(t, handler, http.MethodGet, u.Path, nil, nil)
	if public.Code != 503 || strings.Contains(public.Body.String(), "synthetic-secret") {
		t.Fatalf("missing metadata public: %d", public.Code)
	}
	base, err := url.Parse(personal.Value.SubscriptionBase64URL)
	if err != nil {
		t.Fatal(err)
	}
	public = performRequest(t, handler, http.MethodGet, base.Path, nil, nil)
	if public.Code != 200 {
		t.Fatalf("base64 affected: %d", public.Code)
	}
}
