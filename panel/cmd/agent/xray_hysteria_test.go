package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestXrayHysteriaCandidate(t *testing.T) {
	p := testSingboxProxy(t, 1, 443)
	for i := range p.Clients {
		p.Clients[i].StatsID = "vp-client-" + string(rune('0'+p.Clients[i].ID))
	}
	inbound, err := renderXrayHysteriaInbound(p)
	if err != nil {
		t.Fatal(err)
	}
	if inbound.Protocol != "hysteria" || inbound.Settings.Version != 2 || len(inbound.Settings.Clients) != 2 || inbound.Settings.Clients[0].Auth == "" || inbound.Settings.Clients[0].Email == "" || inbound.StreamSettings.Network != "hysteria" || inbound.StreamSettings.TLSSettings.ALPN[0] != "h3" || inbound.StreamSettings.FinalMask.QuicParams.BrutalUp != "100 mbps" || inbound.StreamSettings.FinalMask.QuicParams.BrutalDown != "200 mbps" {
		t.Fatal("invalid Hysteria inbound")
	}
	encoded, err := renderManagedXrayConfig([]desiredProxy{p}, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if binary := os.Getenv("VPS_PANEL_TEST_XRAY"); binary != "" {
		name := filepath.Join(t.TempDir(), "xray.json")
		if err = os.WriteFile(name, encoded, 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(binary, "run", "-test", "-config", name).CombinedOutput(); err != nil {
			t.Fatalf("Xray config test failed: %v: %s", err, out)
		}
	}
	p.Hysteria2 = nil
	if _, err := renderXrayHysteriaInbound(p); !errors.Is(err, errUnsupportedManagedConfig) {
		t.Fatal("missing hysteria config accepted")
	}
}

// This opt-in integration test measures the actual HandlerService behavior;
// it does not change Agent capability declarations or production services.
func TestXrayHysteriaHandlerServiceIsolation(t *testing.T) {
	xray, singbox := os.Getenv("VPS_PANEL_TEST_XRAY"), os.Getenv("VPS_PANEL_TEST_SINGBOX")
	if xray == "" || singbox == "" {
		t.Skip("set both binary paths for real HandlerService test")
	}
	freePort := func(network string) int {
		t.Helper()
		if network == "udp" {
			s, e := net.ListenPacket("udp", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			return s.LocalAddr().(*net.UDPAddr).Port
		}
		s, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer s.Close()
		return s.Addr().(*net.TCPAddr).Port
	}
	a, b := testSingboxProxy(t, 1, freePort("udp")), testSingboxProxy(t, 2, freePort("udp"))
	for i := range b.Clients {
		b.Clients[i].ID += 2
	}
	for _, p := range []*desiredProxy{&a, &b} {
		for i := range p.Clients {
			p.Clients[i].StatsID = fmt.Sprintf("vp-client-%d", p.Clients[i].ID)
		}
	}
	data, err := renderManagedXrayConfig([]desiredProxy{a, b}, "auto")
	if err != nil {
		t.Fatal(err)
	}
	var config renderedXrayConfig
	if err = json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	apiAddr := fmt.Sprintf("127.0.0.1:%d", freePort("tcp"))
	config.API.Listen = apiAddr
	config.API.Services = append(config.API.Services, "HandlerService")
	for i := range config.Inbounds {
		config.Inbounds[i].Listen = "127.0.0.1"
	}
	data, err = json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	serverPath := filepath.Join(dir, "server.json")
	if err = os.WriteFile(serverPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	server := exec.Command(xray, "run", "-config", serverPath)
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _, _ = server.Process.Wait() })
	proxyPort := freePort("tcp")
	client := map[string]any{"inbounds": []any{map[string]any{"type": "http", "listen": "127.0.0.1", "listen_port": proxyPort}}, "outbounds": []any{map[string]any{"type": "hysteria2", "tag": "hy2", "server": "127.0.0.1", "server_port": b.Port, "password": b.Clients[0].Password, "obfs": map[string]any{"type": "salamander", "password": b.Hysteria2.ObfsPassword}, "tls": map[string]any{"enabled": true, "server_name": b.ServerName, "certificate": strings.Split(strings.TrimSpace(b.TLS.Certificate), "\n")}}}, "route": map[string]any{"final": "hy2"}}
	clientJSON, err := json.Marshal(client)
	if err != nil {
		t.Fatal(err)
	}
	clientPath := filepath.Join(dir, "client.json")
	if err = os.WriteFile(clientPath, clientJSON, 0600); err != nil {
		t.Fatal(err)
	}
	process := exec.Command(singbox, "run", "-c", clientPath)
	if err = process.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Process.Kill(); _, _ = process.Process.Wait() })
	continueStream := make(chan struct{})
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("start"))
		w.(http.Flusher).Flush()
		select {
		case <-continueStream:
			_, _ = w.Write([]byte("alive"))
			w.(http.Flusher).Flush()
		case <-r.Context().Done():
		}
	}))
	defer target.Close()
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", proxyPort))
	httpClient := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	var response *http.Response
	for i := 0; i < 30; i++ {
		response, err = httpClient.Get(target.URL)
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("start preserved connection: %v", err)
	}
	defer response.Body.Close()
	buf := make([]byte, 5)
	if _, err = io.ReadFull(response.Body, buf); err != nil || string(buf) != "start" {
		t.Fatalf("read before migration: %v", err)
	}
	api := func(args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		commandArgs := append([]string{"api"}, args...)
		if _, err := exec.CommandContext(ctx, xray, commandArgs...).CombinedOutput(); err != nil {
			t.Fatalf("Xray HandlerService failed: %v", err)
		}
	}
	api("rmi", "--server="+apiAddr, "proxy-1")
	freed, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", fmt.Sprint(a.Port)))
	if err != nil {
		t.Fatalf("removed inbound did not release UDP port: %v", err)
	}
	freed.Close()
	addConfig := config
	addConfig.Inbounds = config.Inbounds[:1]
	addData, err := json.Marshal(addConfig)
	if err != nil {
		t.Fatal(err)
	}
	addPath := filepath.Join(dir, "add.json")
	if err = os.WriteFile(addPath, addData, 0600); err != nil {
		t.Fatal(err)
	}
	api("adi", "--server="+apiAddr, addPath)
	if occupied, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", fmt.Sprint(a.Port))); err == nil {
		occupied.Close()
		t.Fatal("added inbound did not bind UDP port")
	}
	close(continueStream)
	if _, err = io.ReadFull(response.Body, buf); err != nil || string(buf) != "alive" {
		t.Fatalf("unrelated connection interrupted: %v", err)
	}
}

func TestXrayHysteriaRealConnection(t *testing.T) {
	xray, singbox := os.Getenv("VPS_PANEL_TEST_XRAY"), os.Getenv("VPS_PANEL_TEST_SINGBOX")
	if xray == "" || singbox == "" {
		t.Skip("set both binary paths to run real local Hy2 connection")
	}
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := udp.LocalAddr().(*net.UDPAddr).Port
	udp.Close()
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	httpPort := tcp.Addr().(*net.TCPAddr).Port
	tcp.Close()
	statsListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	statsAddress := statsListener.Addr().String()
	statsListener.Close()
	p := testSingboxProxy(t, 1, port)
	for i := range p.Clients {
		p.Clients[i].StatsID = fmt.Sprintf("vp-client-%d", p.Clients[i].ID)
	}
	data, err := renderManagedXrayConfig([]desiredProxy{p}, "auto")
	if err != nil {
		t.Fatal(err)
	}
	var isolated renderedXrayConfig
	if err = json.Unmarshal(data, &isolated); err != nil {
		t.Fatal(err)
	}
	isolated.API.Listen = statsAddress
	isolated.Inbounds[0].Listen = "127.0.0.1"
	data, err = json.Marshal(isolated)
	if err != nil {
		t.Fatal(err)
	}
	client := map[string]any{"inbounds": []any{map[string]any{"type": "http", "listen": "127.0.0.1", "listen_port": httpPort}}, "outbounds": []any{map[string]any{"type": "hysteria2", "tag": "hy2", "server": "127.0.0.1", "server_port": port, "password": p.Clients[0].Password, "obfs": map[string]any{"type": "salamander", "password": p.Hysteria2.ObfsPassword}, "tls": map[string]any{"enabled": true, "server_name": p.ServerName, "certificate": strings.Split(strings.TrimSpace(p.TLS.Certificate), "\n")}}}, "route": map[string]any{"final": "hy2"}}
	clientJSON, err := json.Marshal(client)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	start := func(name, binary string, config []byte, args ...string) {
		t.Helper()
		file := filepath.Join(dir, name+".json")
		if err := os.WriteFile(file, config, 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, file)
		command := exec.Command(binary, args...)
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = command.Process.Kill(); _, _ = command.Process.Wait() })
	}
	start("server", xray, data, "run", "-config")
	start("client", singbox, clientJSON, "run", "-c")
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("hy2-ok")) }))
	defer target.Close()
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", httpPort))
	httpClient := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	var response *http.Response
	for i := 0; i < 30; i++ {
		response, err = httpClient.Get(target.URL)
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("local connection failed: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "hy2-ok" {
		t.Fatalf("unexpected proxied response: %v", err)
	}
	stats, err := exec.Command(xray, "api", "statsquery", "--server="+statsAddress, "-pattern", xrayClientStatsPrefix).Output()
	if err != nil {
		t.Fatalf("query Xray stats: %v", err)
	}
	values, err := parseXrayClientStats(stats)
	if err != nil {
		t.Fatalf("parse Xray stats: %v", err)
	}
	var observed bool
	for _, value := range values {
		if value.ClientID == p.Clients[0].ID && value.UplinkBytes > 0 && value.DownlinkBytes > 0 {
			observed = true
		}
	}
	if !observed {
		t.Fatal("real Hysteria connection did not produce both client traffic counters")
	}
}

func TestXrayHysteriaWithoutObfsAndBandwidth(t *testing.T) {
	p := testSingboxProxy(t, 1, 443)
	p.Hysteria2 = &desiredHysteria2{}
	for i := range p.Clients {
		p.Clients[i].StatsID = "vp-client-" + string(rune('0'+p.Clients[i].ID))
	}
	inbound, err := renderXrayHysteriaInbound(p)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(inbound)
	if strings.Contains(string(b), "finalmask") {
		t.Fatal("unexpected finalmask")
	}
}

func TestXrayHysteriaProtocolPortCoexistence(t *testing.T) {
	hy := testSingboxProxy(t, 1, 443)
	for i := range hy.Clients {
		hy.Clients[i].StatsID = fmt.Sprintf("vp-client-%d", hy.Clients[i].ID)
	}
	vless := testDesiredTLSProxy()
	vless.Port = 443
	vless.ID = 2
	config, err := renderManagedXrayConfig([]desiredProxy{vless, hy}, "auto")
	if err != nil {
		t.Fatalf("TCP and UDP sharing port: %v", err)
	}
	if binary := os.Getenv("VPS_PANEL_TEST_XRAY"); binary != "" {
		file := filepath.Join(t.TempDir(), "coexist.json")
		if err := os.WriteFile(file, config, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := exec.Command(binary, "run", "-test", "-config", file).CombinedOutput(); err != nil {
			t.Fatalf("Xray coexistence config test: %v", err)
		}
	}
	ss := desiredProxy{ID: 3, Listen: "0.0.0.0", Port: 443, Protocol: "shadowsocks", Shadowsocks: &desiredShadowsocks{Method: "2022-blake3-aes-128-gcm", Network: "tcp,udp", Password: "AAAAAAAAAAAAAAAAAAAAAA=="}, Clients: []desiredClient{{ID: 3, StatsID: "vp-client-3", Password: "AAAAAAAAAAAAAAAAAAAAAA=="}}}
	if _, err := renderManagedXrayConfig([]desiredProxy{ss, hy}, "auto"); !errors.Is(err, errUnsupportedManagedConfig) {
		t.Fatalf("UDP overlap accepted: %v", err)
	}
}

func TestXrayHysteriaACMEAndClientValidation(t *testing.T) {
	p := testSingboxProxy(t, 1, 443)
	for i := range p.Clients {
		p.Clients[i].StatsID = fmt.Sprintf("vp-client-%d", p.Clients[i].ID)
	}
	p.TLS = &desiredTLS{Mode: "acme"}
	inbound, err := renderXrayHysteriaInbound(p)
	if err != nil {
		t.Fatal(err)
	}
	cert := inbound.StreamSettings.TLSSettings.Certificates[0]
	if cert.CertificateFile != path.Join(managedACMECertDir, p.ServerName, "fullchain.pem") || cert.KeyFile != path.Join(managedACMECertDir, p.ServerName, "private.key") {
		t.Fatal("incorrect ACME paths")
	}
	p.Clients[0].StatsID = "wrong"
	if _, err := renderXrayHysteriaInbound(p); !errors.Is(err, errUnsupportedManagedConfig) {
		t.Fatal("invalid client stats ID accepted")
	}
}

func TestHoppingRulesCombineBothKernels(t *testing.T) {
	xray := desiredProxy{ID: 1, Listen: "0.0.0.0", Port: 443, Protocol: "hysteria2", Hysteria2: &desiredHysteria2{PortHoppingEnabled: true, PortHoppingStart: 20000, PortHoppingEnd: 20100}}
	sing := desiredProxy{ID: 2, Listen: "0.0.0.0", Port: 8443, Protocol: "hysteria2", Hysteria2: &desiredHysteria2{PortHoppingEnabled: true, PortHoppingStart: 22000, PortHoppingEnd: 22100}}
	state := desiredState{Xray: desiredXrayState{Proxies: []desiredProxy{xray, {ID: 3, Protocol: "vless", Port: 20001}}}, Singbox: &desiredSingboxState{Proxies: []desiredProxy{sing}}}
	rules, err := hysteriaHoppingRulesForState(state)
	if err != nil || len(rules) != 2 {
		t.Fatalf("combined rules: %d, %v", len(rules), err)
	}
	state.Singbox = nil
	rules, err = hysteriaHoppingRulesForState(state)
	if err != nil || len(rules) != 1 {
		t.Fatalf("Xray-only rules: %d, %v", len(rules), err)
	}
	state.Singbox = &desiredSingboxState{Proxies: []desiredProxy{xray}}
	if _, err = hysteriaHoppingRulesForState(state); err == nil {
		t.Fatal("duplicate proxy ID accepted")
	}
}

func TestXrayHysteriaUDPFirewallAndHealth(t *testing.T) {
	p := desiredProxy{Protocol: "hysteria2", Port: 443, Listen: "0.0.0.0"}
	rules := expectedProxyFirewallRules([]desiredProxy{p})
	if len(rules) != 1 || rules[0] != (firewallRule{port: 443, protocol: "udp"}) {
		t.Fatalf("firewall rules = %+v", rules)
	}
	listeners := expectedProxyListeners([]desiredProxy{p})
	if len(listeners) != 1 || listeners[0].Network != "udp" {
		t.Fatalf("listeners = %+v", listeners)
	}
	tcp, udp := managedChinaInboundPorts(desiredState{Xray: desiredXrayState{Enabled: true, Proxies: []desiredProxy{p}}})
	if len(tcp) != 0 || len(udp) != 1 || udp[0] != 443 {
		t.Fatalf("china firewall = %v %v", tcp, udp)
	}
}
