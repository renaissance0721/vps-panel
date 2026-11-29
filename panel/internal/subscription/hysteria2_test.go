package subscription

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	proxystore "github.com/renaissance0721/vps-panel/panel/internal/proxy"
)

func TestHysteria2MihomoFields(t *testing.T) {
	share := proxystore.ClientShare{Client: proxystore.Client{Password: "client-password"}, Protocol: proxystore.ProtocolHysteria2, DisplayName: "HY2", Address: "node.example.com", Port: 443, ServerName: "tls.example.com", ObfsPassword: "obfs-password"}
	value, err := renderMihomoProxy(resolvedNodeFromClientShare(share))
	if err != nil || value.Type != "hysteria2" || value.Password != share.Password || value.SNI != share.ServerName || value.Obfs != "salamander" || value.ObfsPassword != share.ObfsPassword {
		t.Fatalf("invalid HY2 Mihomo fields: %v", err)
	}
	encoded, err := encodeYAMLValue(value)
	if err != nil {
		t.Fatal(err)
	}
	if node := mappingValue(encoded, "skip-cert-verify"); node != nil && strings.EqualFold(node.Value, "true") {
		t.Fatal("insecure TLS enabled")
	}
}

func TestHysteria2MihomoHoppingPorts(t *testing.T) {
	share := proxystore.ClientShare{Client: proxystore.Client{Password: "client-password"}, Protocol: proxystore.ProtocolHysteria2, DisplayName: "HY2", Address: "node.example.com", Port: 443, ServerName: "tls.example.com", ObfsPassword: "obfs", Hysteria2Ports: "20000-30000"}
	value, err := renderMihomoProxy(resolvedNodeFromClientShare(share))
	if err != nil || value.Ports != "20000-30000" || value.Port != 443 || value.Password != share.Password || value.SNI != share.ServerName || value.ObfsPassword != "obfs" {
		t.Fatalf("Hysteria2 hopping export = %+v, %v", value, err)
	}
}

func TestPersonalHysteria2HoppingEndpointExports(t *testing.T) {
	db, service := newSubscriptionTestService(t)
	insertPersonalTestUser(t, db, 100, "admin", "admin")
	insertSubscriptionTestServer(t, db, 1, "Target", "1.1.1.1")
	proxies := proxystore.NewService(db)
	proxy, _, err := proxies.Create(t.Context(), proxystore.CreateInput{ServerID: 1, Name: "Hy2", Protocol: proxystore.ProtocolHysteria2, ListenPort: 443, EntryHostMode: proxystore.EntryHostManual, EntryHost: "node.example.com", ServerName: "tls.example.com", TLSMode: proxystore.TLSModeACME, FirstClientName: "admin", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE proxies SET config_json=json_set(config_json,'$.hysteria2.port_hopping_enabled',json('true'),'$.hysteria2.port_hopping_start',20000,'$.hysteria2.port_hopping_end',20100) WHERE id=?`, proxy.ID); err != nil {
		t.Fatal(err)
	}
	actor := PersonalSubscriptionActor{UserID: 100, Role: "admin"}
	group, err := service.CreatePersonalSubscription(t.Context(), actor, CreatePersonalSubscriptionInput{Name: "personal", ClientName: "admin", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	host, port := "override.example.com", 8443
	group, err = service.SetPersonalSubscriptionNodes(t.Context(), actor, group.ID, []SetPersonalSubscriptionNodeInput{{SourceType: PersonalSourceProxy, SourceID: proxy.ID, Enabled: true, EntryHost: &host, EntryPort: &port}})
	if err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false} {
		if !enabled {
			if _, err := db.Exec(`UPDATE proxies SET config_json=json_set(config_json,'$.hysteria2.port_hopping_enabled',json('false')) WHERE id=?`, proxy.ID); err != nil {
				t.Fatal(err)
			}
		}
		data, err := service.GeneratePersonalSubscriptionData(t.Context(), group.Token)
		if err != nil || len(data.Nodes) != 1 {
			t.Fatalf("personal data: %v", err)
		}
		want := ""
		if enabled {
			want = "20000-20100"
		}
		if data.Nodes[0].Address != host || data.Nodes[0].Port != port || data.Nodes[0].Hysteria2Ports != want {
			t.Fatalf("endpoint or ports lost: %+v", data.Nodes[0])
		}
		yamlData, err := RenderPersonalMihomoSubscription(data)
		if err != nil || strings.Contains(string(yamlData), "ports: 20000-20100") != enabled {
			t.Fatalf("Mihomo ports: %v", err)
		}
		base64Data, err := RenderPersonalBase64Subscription(data)
		if err != nil {
			t.Fatal(err)
		}
		uri, err := base64.StdEncoding.DecodeString(base64Data)
		if err != nil || strings.Contains(string(uri), "@override.example.com:20000-20100/") != enabled {
			t.Fatalf("Base64 URI: %v", err)
		}
		if strings.Contains(data.Nodes[0].URI, "@override.example.com:20000-20100/") != enabled {
			t.Fatal("direct URI lost hopping")
		}
	}
}

func TestRemoteHysteria2HoppingURIAndMihomo(t *testing.T) {
	raw := "hysteria2://synthetic%40password@[2001:db8::1]:20000-30000/?sni=tls.example.com&obfs=salamander&obfs-password=synthetic#Original"
	parsed, err := parseRemoteSubscription([]byte(raw))
	if err != nil || len(parsed.nodes) != 1 {
		t.Fatalf("parse hopping URI: %v", err)
	}
	node := ResolvedSubscriptionNode{Name: "Renamed", Protocol: "hysteria2", RemoteFormat: "uri", RemotePayload: raw}
	value, err := renderRemoteMihomo(node)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := value.Decode(&fields); err != nil || fields["ports"] != "20000-30000" || fields["password"] != "synthetic@password" || fields["sni"] != "tls.example.com" {
		t.Fatalf("Mihomo hopping fields invalid: %v", err)
	}
	uri, err := remoteURI(node)
	if err != nil || !strings.Contains(uri, "]:20000-30000/") || !strings.HasSuffix(uri, "#Renamed") {
		t.Fatalf("hopping URI did not retain range: %v", err)
	}
	for _, ports := range []string{"0-10", "20-10", "1-65536", "1-5;delete", "1,,2"} {
		if _, ok := validateRemoteHysteriaPorts(ports); ok {
			t.Fatalf("accepted invalid port range %q", ports)
		}
	}
	mihomo := ResolvedSubscriptionNode{Name: "Renamed", Protocol: "hysteria2", RemoteFormat: "mihomo", RemotePayload: "name: Old\ntype: hysteria2\nserver: node.example.com\nport: 443\nports: 20000-30000\npassword: synthetic\nsni: tls.example.com\n"}
	uri, err = remoteURI(mihomo)
	if err != nil || !strings.Contains(uri, "@node.example.com:20000-30000") {
		t.Fatalf("Mihomo-to-URI hopping conversion failed: %v", err)
	}
}

func TestRemoteHysteria2ExtendedParameters(t *testing.T) {
	node := ResolvedSubscriptionNode{Name: "test", Protocol: "hysteria2", RemoteFormat: "uri", RemotePayload: "hysteria2://user:pass@node.example.com:443/?mport=20000-20100&skip-cert-verify=true&udp=true&up=100&down=200"}
	value, err := renderRemoteMihomo(node)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := value.Decode(&fields); err != nil {
		t.Fatal(err)
	}
	if fields["password"] != "user:pass" || fields["ports"] != "20000-20100" || fields["skip-cert-verify"] != true || fields["udp"] != true || fields["up"] != "100" || fields["down"] != "200" {
		t.Fatalf("incorrect conversion: %#v", fields)
	}
	node.RemoteFormat = "mihomo"
	node.RemotePayload = "name: test\ntype: hysteria2\nserver: node.example.com\nport: 443\nports: 20050\npassword: test\nskip-cert-verify: true\nudp: true\nup: 100\ndown: 200\n"
	uri, err := remoteURI(node)
	if err != nil || !strings.Contains(uri, "node.example.com:20050") || !strings.Contains(uri, "skip-cert-verify=true") || !strings.Contains(uri, "udp=true") {
		t.Fatalf("conversion failed: %s %v", uri, err)
	}
}

func TestHysteria2URIAndUnsupportedShadowrocketConfig(t *testing.T) {
	share := proxystore.ClientShare{Client: proxystore.Client{Password: "secret"}, Protocol: proxystore.ProtocolHysteria2, DisplayName: "HY2", Address: "node.example.com", Port: 443, ServerName: "tls.example.com", URI: "hysteria2://secret@node.example.com:443/?sni=tls.example.com#HY2"}
	encoded := RenderBase64Subscription(SubscriptionData{Nodes: []proxystore.ClientShare{share}})
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || string(decoded) != share.URI {
		t.Fatal("Hysteria2 URI subscription changed")
	}
	if _, err := renderShadowrocketProxy(resolvedNodeFromClientShare(share)); !errors.Is(err, ErrUnsupportedShadowrocketProtocol) {
		t.Fatalf("unsupported Shadowrocket format: %v", err)
	}
}

func TestHysteria2CannotBeAddedToTrafficAccountedPlans(t *testing.T) {
	db, service := newSubscriptionTestService(t)
	insertSubscriptionTestServer(t, db, 1, "Target", "203.0.113.10")
	if _, err := db.Exec(`INSERT INTO proxies(id,server_id,name,protocol,kernel,listen_port,config_json,created_at,updated_at) VALUES (77,1,'hy2','hysteria2','sing-box',443,'{}',1,1)`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CreatePublishedNode(t.Context(), CreatePublishedNodeInput{Name: "HY2", Mode: NodeModeDirect, TargetProxyID: 77, Enabled: true}); !errors.Is(err, ErrHysteriaPlanUnsupported) {
		t.Fatalf("published node unexpectedly accepted: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO hysteria2_kernel_migrations(proxy_id, source_kernel, target_kernel, requested_version, status) VALUES (77, 'sing-box', 'xray', 1, 'pending')`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CreatePublishedNode(t.Context(), CreatePublishedNodeInput{Name: "HY2", Mode: NodeModeDirect, TargetProxyID: 77, Enabled: true}); !errors.Is(err, ErrHysteriaPlanUnsupported) {
		t.Fatalf("unconfirmed Xray migration unexpectedly accepted: %v", err)
	}
}

func TestXrayHysteria2PublishedSubscriptionAndMigrationGuard(t *testing.T) {
	for _, mode := range []string{NodeModeDirect, NodeModeRelay} {
		t.Run(mode, func(t *testing.T) {
			db, service := newSubscriptionTestService(t)
			insertSubscriptionTestServer(t, db, 1, "Source", "198.51.100.10")
			insertSubscriptionTestServer(t, db, 2, "Target", "203.0.113.20")
			if _, err := db.Exec(`INSERT INTO agents (server_id, token_hash, version, implementation, api_version, capabilities_json, registered_at, last_seen_at, created_at, updated_at)
				VALUES (2, 'agent-token', 'test', 'vps-panel-agent', 1, '["proxy.hysteria2.singbox","proxy.hysteria2.xray","proxy.hysteria2.isolated"]', 1, 1, 1, 1)`); err != nil {
				t.Fatal(err)
			}
			proxies := proxystore.NewService(db)
			proxy, _, err := proxies.Create(t.Context(), proxystore.CreateInput{ServerID: 2, Name: "HY2", Protocol: proxystore.ProtocolHysteria2, Kernel: proxystore.KernelXray, ListenPort: 443, EntryHostMode: proxystore.EntryHostAuto, ServerName: "tls.example.com", TLSMode: proxystore.TLSModeACME, FirstClientName: "default", Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			insertSubscriptionTestSubscriber(t, db, 100, "alice")
			input := CreatePublishedNodeInput{Name: "HY2 Published", Mode: mode, TargetProxyID: proxy.ID, Enabled: true}
			if mode == NodeModeRelay {
				source := int64(1)
				input.SourceServerID = &source
			}
			if _, err := db.Exec(`INSERT INTO hysteria2_kernel_migrations (proxy_id, source_kernel, target_kernel, requested_version, status) VALUES (?, 'xray', 'sing-box', 1, 'pending')`, proxy.ID); err != nil {
				t.Fatal(err)
			}
			if _, _, err := service.CreatePublishedNode(t.Context(), input); !errors.Is(err, ErrHysteriaPlanUnsupported) {
				t.Fatalf("pending migration accepted: %v", err)
			}
			if _, err := db.Exec(`DELETE FROM hysteria2_kernel_migrations WHERE proxy_id = ?`, proxy.ID); err != nil {
				t.Fatal(err)
			}
			node, _, err := service.CreatePublishedNode(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if mode == NodeModeRelay {
				if node.RelayID == nil {
					t.Fatal("relay missing")
				}
				var network string
				if err := db.QueryRow(`SELECT network FROM relays WHERE id = ?`, *node.RelayID).Scan(&network); err != nil || network != "udp" {
					t.Fatalf("relay network = %q: %v", network, err)
				}
				name := "Updated HY2"
				if _, _, err := service.UpdatePublishedNode(t.Context(), node.ID, UpdatePublishedNodeInput{Name: &name}); err != nil {
					t.Fatal(err)
				}
				if err := db.QueryRow(`SELECT network FROM relays WHERE id = ?`, *node.RelayID).Scan(&network); err != nil || network != "udp" {
					t.Fatal("relay update changed UDP network")
				}
			}
			plan, err := service.CreatePlan(t.Context(), CreatePlanInput{Name: "Plan", Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := service.SetPlanNodes(t.Context(), plan.ID, []int64{node.ID}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := service.UpdateSubscriber(t.Context(), 100, UpdateSubscriberInput{PlanIDSet: true, PlanID: &plan.ID}); err != nil {
				t.Fatal(err)
			}
			var clientID int64
			if err := db.QueryRow(`SELECT client_id FROM subscriber_clients WHERE user_id = 100 AND proxy_id = ?`, proxy.ID).Scan(&clientID); err != nil {
				t.Fatal(err)
			}
			assertSubscriberClientShape(t, db, clientID, 100, true)
			for _, report := range []proxystore.ClientTrafficReport{{ClientID: clientID, UplinkBytes: 1000, DownlinkBytes: 2000}, {ClientID: clientID, UplinkBytes: 1100, DownlinkBytes: 2040}} {
				if _, err := service.RecordClientTraffic(t.Context(), 2, []proxystore.ClientTrafficReport{report}); err != nil {
					t.Fatal(err)
				}
			}
			assertSubscriberCharge(t, db, clientID, 100, 40, 0, 0)
			generated, _, err := service.GenerateSubscription(t.Context(), "test-token")
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := base64.StdEncoding.DecodeString(generated.Body)
			if err != nil || !strings.HasPrefix(string(decoded), "hysteria2://") || generated.Upload != 100 || generated.Download != 40 {
				t.Fatalf("subscription export or traffic incorrect: %v", err)
			}
			data, _, err := service.GenerateSubscriptionData(t.Context(), "test-token")
			if err != nil {
				t.Fatal(err)
			}
			mihomo, err := RenderMihomoSubscription(data)
			if err != nil || !strings.Contains(string(mihomo), "type: hysteria2") {
				t.Fatalf("Mihomo subscription export failed: %v", err)
			}
			target := proxystore.KernelSingbox
			if _, _, err := proxies.Update(t.Context(), proxy.ID, proxystore.UpdateInput{Kernel: &target}); !errors.Is(err, proxystore.ErrHysteriaSubscriptionMigration) {
				t.Fatalf("referenced migration allowed: %v", err)
			}
			if _, _, err := service.SetPlanNodes(t.Context(), plan.ID, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := service.DeletePublishedNode(t.Context(), node.ID); err != nil {
				t.Fatal(err)
			}
			if _, _, err := proxies.Update(t.Context(), proxy.ID, proxystore.UpdateInput{Kernel: &target}); err != nil {
				t.Fatalf("unreferenced migration rejected: %v", err)
			}
		})
	}
}
