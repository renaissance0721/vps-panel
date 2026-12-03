package subscription

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	landingstore "github.com/renaissance0721/vps-panel/panel/internal/landing"
	"gopkg.in/yaml.v3"
)

func TestAirportDNSRemoteRefreshKeepsAndReplacesHosts(t *testing.T) {
	db, _ := newSubscriptionTestService(t)
	insertPersonalTestUser(t, db, 100, "owner", "vip")
	actor := PersonalSubscriptionActor{UserID: 100, Role: "vip"}
	var mu sync.Mutex
	body := "hosts:\n  airport.example: first.example\nproxies:\n  - {name: Airport, type: ss, server: airport.example, port: 443, cipher: aes-128-gcm, password: synthetic}\n"
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	remote := NewRemoteService(db, filepath.Join(t.TempDir(), "mail.key"))
	remote.fetcher = remoteTestFetcher(server)
	now := time.Unix(1700000000, 0)
	remote.now = func() time.Time { return now }
	source, err := remote.Create(t.Context(), actor, RemoteInput{Name: "Airport", URL: "http://public.example/sub", Enabled: true, IntervalSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	readHosts := func() (string, sql.NullString) {
		t.Helper()
		var current string
		var cipher sql.NullString
		if err := db.QueryRow(`SELECT hosts_status, hosts_ciphertext FROM remote_subscription_sources WHERE id=?`, source.ID).Scan(&current, &cipher); err != nil {
			t.Fatal(err)
		}
		return current, cipher
	}
	if initial, cipher := readHosts(); initial != "unknown" || cipher.Valid {
		t.Fatal("unexpected initial hosts state")
	}
	if _, err := remote.Refresh(t.Context(), actor, source.ID); err != nil {
		t.Fatal(err)
	}
	current, original := readHosts()
	if current != "available" || !original.Valid {
		t.Fatal("hosts missing after refresh")
	}
	mu.Lock()
	status = http.StatusInternalServerError
	mu.Unlock()
	now = now.Add(time.Minute)
	if _, err := remote.Refresh(t.Context(), actor, source.ID); err == nil {
		t.Fatal("failed refresh succeeded")
	}
	if current, cipher := readHosts(); current != "available" || cipher != original {
		t.Fatal("failed refresh changed hosts")
	}
	mu.Lock()
	status = http.StatusOK
	body = strings.Replace(body, "first.example", "second.example", 1)
	mu.Unlock()
	now = now.Add(time.Minute)
	if _, err := remote.Refresh(t.Context(), actor, source.ID); err != nil {
		t.Fatal(err)
	}
	current, updated := readHosts()
	if current != "available" || !updated.Valid || updated == original {
		t.Fatal("successful refresh did not replace hosts")
	}
	if plaintext, err := remote.secrets.Decrypt(updated.String); err != nil || !strings.Contains(plaintext, "second.example") {
		t.Fatal("updated hosts did not decrypt")
	}
	mu.Lock()
	body = "proxies:\n  - {name: Airport, type: ss, server: airport.example, port: 443, cipher: aes-128-gcm, password: synthetic}\n"
	mu.Unlock()
	now = now.Add(time.Minute)
	if _, err := remote.Refresh(t.Context(), actor, source.ID); err != nil {
		t.Fatal(err)
	}
	if current, cipher := readHosts(); current != "absent" || cipher.Valid {
		t.Fatal("missing hosts retained stale mapping")
	}
}

func TestAirportDNSImportRefreshAndRender(t *testing.T) {
	db, service := newSubscriptionTestService(t)
	insertPersonalTestUser(t, db, 100, "owner", "vip")
	insertPersonalTestUser(t, db, 101, "other", "vip")
	actor := PersonalSubscriptionActor{UserID: 100, Role: "vip"}
	other := PersonalSubscriptionActor{UserID: 101, Role: "vip"}
	remote := NewRemoteService(db, filepath.Join(t.TempDir(), "mail.key"))
	service.remoteSecrets = remote.secrets
	source, err := remote.Create(t.Context(), actor, RemoteInput{Name: "Airport", Mode: "manual", Enabled: true, IntervalSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	body := func(target string) []byte {
		return []byte("hosts:\n  airport.example: " + target + "\n  unrelated.example: unused.example\nproxies:\n  - {name: Airport, type: ss, server: airport.example, port: 443, cipher: aes-128-gcm, password: synthetic-secret}\n")
	}
	if _, err = remote.Import(t.Context(), actor, source.ID, body("fast.example")); err != nil {
		t.Fatal(err)
	}
	var cipher, status string
	if err = db.QueryRow(`SELECT hosts_ciphertext, hosts_status FROM remote_subscription_sources WHERE id=?`, source.ID).Scan(&cipher, &status); err != nil {
		t.Fatal(err)
	}
	if status != "available" || strings.Contains(cipher, "fast.example") {
		t.Fatal("hosts metadata was not encrypted")
	}
	if _, err := service.CreatePersonalSubscription(t.Context(), other, CreatePersonalSubscriptionInput{Name: "Other", ClientName: "other", AirportDNSSourceID: &source.ID}); !errors.Is(err, ErrPersonalSourceNotFound) {
		t.Fatalf("cross-owner source: %v", err)
	}
	group, err := service.CreatePersonalSubscription(t.Context(), actor, CreatePersonalSubscriptionInput{Name: "Personal", ClientName: "owner", Enabled: true, AirportDNSSourceID: &source.ID})
	if err != nil {
		t.Fatal(err)
	}
	local, err := service.landings.Create(t.Context(), actor.UserID, landingstore.CreateInput{Name: "Local", URI: "ss://aes-128-gcm:fixture@self.example:443#Local"})
	if err != nil {
		t.Fatal(err)
	}
	group, err = service.SetPersonalSubscriptionNodes(t.Context(), actor, group.ID, []SetPersonalSubscriptionNodeInput{{SourceType: PersonalSourceRemoteSource, SourceID: source.ID, Enabled: true}, {SourceType: PersonalSourceLanding, SourceID: local.ID, Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	check := func(target string) {
		t.Helper()
		data, err := service.GeneratePersonalSubscriptionData(t.Context(), group.Token)
		if err != nil {
			t.Fatal(err)
		}
		body, err := RenderPersonalMihomoSubscription(data)
		if err != nil {
			t.Fatal(err)
		}
		var config map[string]any
		if err := yaml.Unmarshal(body, &config); err != nil {
			t.Fatal(err)
		}
		hosts := config["hosts"].(map[string]any)
		if len(hosts) != 1 || hosts["airport.example"] != target {
			t.Fatalf("filtered hosts: %#v", hosts)
		}
		dns := config["dns"].(map[string]any)
		policy := dns["proxy-server-nameserver-policy"].(map[string]any)
		if len(policy) != 1 || policy["airport.example"].([]any)[0] != "udp://127.0.0.1:7874" {
			t.Fatal("airport-specific policy missing")
		}
		if _, ok := policy["self.example"]; ok {
			t.Fatal("local node DNS altered")
		}
		if _, ok := dns["enhanced-mode"]; ok {
			t.Fatal("DNS mode unexpectedly changed")
		}
		if _, err := RenderPersonalBase64Subscription(data); err != nil {
			t.Fatalf("base64 affected: %v", err)
		}
	}
	check("fast.example")
	if err := remote.Delete(t.Context(), actor, source.ID); !errors.Is(err, ErrAirportDNSReferenced) {
		t.Fatalf("delete referenced source: %v", err)
	}
	if _, err := remote.Import(t.Context(), actor, source.ID, []byte("hosts: []\nproxies: []\n")); err == nil {
		t.Fatal("invalid import accepted")
	}
	check("fast.example")
	if _, err := remote.Import(t.Context(), actor, source.ID, body("updated.example")); err != nil {
		t.Fatal(err)
	}
	check("updated.example")
	if _, err := remote.Import(t.Context(), actor, source.ID, []byte("ss://YWVzLTEyOC1nY206dGVzdA==@airport.example:443#Airport\n")); err != nil {
		t.Fatal(err)
	}
	data, err := service.GeneratePersonalSubscriptionData(t.Context(), group.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RenderPersonalMihomoSubscription(data); !errors.Is(err, ErrAirportDNSUnavailable) {
		t.Fatalf("missing hosts: %v", err)
	}
	if _, err := RenderPersonalBase64Subscription(data); err != nil {
		t.Fatalf("base64 should not require DNS metadata: %v", err)
	}
	group, err = service.UpdatePersonalSubscription(t.Context(), actor, group.ID, UpdatePersonalSubscriptionInput{AirportDNSSourceIDSet: true})
	if err != nil || group.AirportDNSSourceID != nil {
		t.Fatalf("clear: %v", err)
	}
	if err := remote.Delete(t.Context(), actor, source.ID); err != nil {
		t.Fatal(err)
	}
}

func TestAirportDNSWithMihomoCore(t *testing.T) {
	core := os.Getenv("VPS_PANEL_TEST_MIHOMO")
	if core == "" {
		t.Skip("set VPS_PANEL_TEST_MIHOMO to test the rendered configuration with a Mihomo binary")
	}
	id := int64(1)
	data := PersonalSubscriptionData{AirportDNSSourceID: &id, AirportDNSHosts: "airport.example: target.example\n", Nodes: []ResolvedSubscriptionNode{{Name: "airport", Protocol: "ss", RemoteSourceID: id, RemoteFormat: "mihomo", RemotePayload: "name: airport\ntype: ss\nserver: airport.example\nport: 443\ncipher: aes-128-gcm\npassword: synthetic\n"}}, RoutingPreset: &RoutingPreset{Name: "test", Enabled: true, Groups: []RoutingGroup{{Key: "grp_airport", Name: "airport-group", Type: "select", IncludeAll: true}}, Rules: []string{"MATCH,airport-group"}}}
	output, err := RenderPersonalMihomoSubscription(data)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "synthetic.yaml")
	if err = os.WriteFile(file, output, 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(core, "-t", "-d", dir, "-f", file).CombinedOutput(); err != nil {
		t.Fatalf("Mihomo rejected generated synthetic configuration: %v %s", err, output)
	}
}

func TestAirportDNSConflictsAndUnsupportedMappings(t *testing.T) {
	id := int64(4)
	makeData := func(hosts string, template string, other bool) PersonalSubscriptionData {
		data := PersonalSubscriptionData{AirportDNSSourceID: &id, AirportDNSHosts: hosts, Nodes: []ResolvedSubscriptionNode{{Name: "airport", Protocol: "ss", RemoteSourceID: id, RemoteFormat: "mihomo", RemotePayload: "name: airport\ntype: ss\nserver: airport.example\nport: 443\ncipher: aes-128-gcm\npassword: synthetic\n"}}}
		if other {
			data.Nodes = append(data.Nodes, ResolvedSubscriptionNode{Name: "local", Address: "airport.example"})
		}
		_ = template
		return data
	}
	for _, test := range []struct {
		name, hosts, template string
		other                 bool
		want                  error
	}{
		{"host conflict", "airport.example: target.example\n", "dns:\n  enable: true\n  nameserver: [1.1.1.1]\n  proxy-server-nameserver: [1.1.1.1]\nhosts:\n  airport.example: different.example\n", false, ErrAirportDNSConflict},
		{"self collision", "airport.example: target.example\n", "", true, ErrAirportDNSConflict},
		{"cycle", "airport.example: second.example\nsecond.example: airport.example\n", "", false, ErrAirportDNSUnsupported},
		{"wildcard", "'*.example': target.example\n", "", false, ErrAirportDNSUnsupported},
		{"fake-ip", "airport.example: target.example\n", "dns:\n  enable: true\n  nameserver: [1.1.1.1]\n  proxy-server-nameserver: [1.1.1.1]\n  enhanced-mode: fake-ip\n", false, ErrAirportDNSUnsupported},
		{"policy collision", "airport.example: target.example\n", "dns:\n  enable: true\n  nameserver: [1.1.1.1]\n  proxy-server-nameserver: [1.1.1.1]\n  proxy-server-nameserver-policy:\n    '+.example': [1.1.1.1]\n", false, ErrAirportDNSConflict},
		{"recursive dns", "airport.example: target.example\n", "dns:\n  enable: true\n  nameserver: [udp://127.0.0.1:7874]\n  proxy-server-nameserver: [1.1.1.1]\n", false, ErrAirportDNSConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := makeData(test.hosts, test.template, test.other)
			var document, root, err = decodeMihomoTemplateDocument(nil)
			_ = document
			if err != nil {
				t.Fatal(err)
			}
			if test.template != "" {
				_, root, err = decodeMihomoDocument(test.template, "test")
				if err != nil {
					t.Fatal(err)
				}
			}
			proxies := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			for _, node := range data.Nodes {
				var p *yaml.Node
				if node.RemoteFormat != "" {
					p, err = renderRemoteMihomo(node)
				} else {
					p, err = encodeYAMLValue(mihomoProxy{Name: "local", Server: node.Address})
				}
				if err != nil {
					t.Fatal(err)
				}
				proxies.Content = append(proxies.Content, p)
			}
			if err = applyAirportDNS(root, proxies, data); !errors.Is(err, test.want) {
				t.Fatalf("got %v, want %v", err, test.want)
			}
		})
	}
}
