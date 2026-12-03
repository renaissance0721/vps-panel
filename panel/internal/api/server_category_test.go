package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestServerCategoryPermissionsAndACL(t *testing.T) {
	db, handler, admin, adminID := setupAccountTest(t)
	defer db.Close()
	vip, _ := registerAccount(t, db, handler, admin, "vip", "category-vip")
	carpool, _ := registerAccount(t, db, handler, admin, "carpool", "category-carpool")
	subscriber, _ := registerAccount(t, db, handler, admin, "subscriber", "category-subscriber")
	for _, test := range []struct {
		cookie     *http.Cookie
		get, write int
	}{{admin, 200, 201}, {vip, 200, 403}, {carpool, 403, 403}, {subscriber, 403, 403}} {
		response := performRequest(t, handler, "GET", "/api/server-categories", nil, test.cookie)
		if response.Code != test.get {
			t.Fatalf("list: %d %s", response.Code, response.Body.String())
		}
		response = performRequest(t, handler, "POST", "/api/server-categories", map[string]any{"name": "region"}, test.cookie)
		if response.Code != test.write {
			t.Fatalf("create: %d %s", response.Code, response.Body.String())
		}
	}
	if response := performRequest(t, handler, "POST", "/api/server-categories", map[string]any{"name": "REGION"}, admin); response.Code != 409 {
		t.Fatalf("duplicate: %d", response.Code)
	}
	created := performRequest(t, handler, "POST", "/api/servers", map[string]any{"name": "private", "visibility": "private", "user_ids": []int64{adminID}, "category_ids": []int64{1}}, admin)
	if created.Code != 201 {
		t.Fatalf("server: %d %s", created.Code, created.Body.String())
	}
	var value createdServerResponse
	if err := json.Unmarshal(created.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/servers/%d", value.Server.ID)
	if response := performRequest(t, handler, "PATCH", path, map[string]any{"category_ids": []int64{}}, vip); response.Code != 403 && response.Code != 404 {
		t.Fatalf("private ACL: %d %s", response.Code, response.Body.String())
	}
	if response := performRequest(t, handler, "PATCH", path, map[string]any{"category_ids": []int64{}}, admin); response.Code != 200 {
		t.Fatalf("clear: %d %s", response.Code, response.Body.String())
	}
	if response := performRequest(t, handler, "DELETE", "/api/server-categories/1", nil, admin); response.Code != 204 {
		t.Fatalf("delete: %d", response.Code)
	}
	if response := performRequest(t, handler, "DELETE", "/api/server-categories/1", nil, admin); response.Code != 404 {
		t.Fatalf("missing: %d", response.Code)
	}
}
