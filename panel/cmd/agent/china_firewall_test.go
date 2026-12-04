package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testAPNICChinaData = `# delegated APNIC fixture
apnic|CN|ipv4|1.0.1.0|256|20260924|allocated
apnic|CN|ipv4|1.0.2.0|768|20260924|assigned
apnic|CN|ipv4|1.0.1.0|256|20260924|allocated
apnic|CN|ipv6|2400:3200::|32|20260924|assigned
apnic|HK|ipv4|2.0.0.0|256|20260924|allocated
apnic|MO|ipv6|2401:1000::|32|20260924|allocated
apnic|TW|ipv4|3.0.0.0|256|20260924|allocated
apnic|CN|ipv4|4.0.0.0|256|20260924|available
apnic|CN|ipv4|4.0.1.0|256|20260924|reserved
apnic|CN|ipv6|not-an-address|32|20260924|allocated
apnic|CN|ipv4|5.0.0.0|not-a-count|20260924|assigned
apnic|*|ipv4|*|1234|summary
`

func TestParseAPNICChinaPrefixesFiltersAndConvertsRanges(t *testing.T) {
	ipv4, ipv6, err := parseAPNICChinaPrefixes([]byte(testAPNICChinaData))
	if err != nil {
		t.Fatal(err)
	}
	wantIPv4 := []string{"1.0.1.0/24", "1.0.2.0/23", "1.0.4.0/24"}
	wantIPv6 := []string{"2400:3200::/32"}
	if !reflect.DeepEqual(ipv4, wantIPv4) || !reflect.DeepEqual(ipv6, wantIPv6) {
		t.Fatalf("parsed prefixes = (%v, %v), want (%v, %v)", ipv4, ipv6, wantIPv4, wantIPv6)
	}
}

func TestChinaPrefixesHTTPClientUsesIPv4ProxyAndHTTPSRedirects(t *testing.T) {
	dialErr := errors.New("dial stopped")
	var network, address string
	client := newChinaPrefixesHTTPClient(func(_ context.Context, value, destination string) (net.Conn, error) {
		network, address = value, destination
		return nil, dialErr
	})
	if client.Timeout != 30*time.Second {
		t.Fatalf("APNIC client timeout = %v, want 30s", client.Timeout)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("APNIC client transport = %T, want *http.Transport", client.Transport)
	}
	if reflect.ValueOf(transport.Proxy).Pointer() != reflect.ValueOf(http.ProxyFromEnvironment).Pointer() {
		t.Fatal("APNIC client does not preserve ProxyFromEnvironment")
	}
	if _, err := transport.DialContext(t.Context(), "tcp", "ftp.apnic.net:443"); !errors.Is(err, dialErr) {
		t.Fatalf("APNIC dial error = %v, want %v", err, dialErr)
	}
	if network != "tcp4" || address != "ftp.apnic.net:443" {
		t.Fatalf("APNIC dial = (%q, %q), want (tcp4, ftp.apnic.net:443)", network, address)
	}

	for _, test := range []struct {
		scheme  string
		wantErr bool
	}{
		{scheme: "https"},
		{scheme: "http", wantErr: true},
	} {
		request, err := http.NewRequest(http.MethodGet, test.scheme+"://ftp.apnic.net/delegated", nil)
		if err != nil {
			t.Fatal(err)
		}
		err = client.CheckRedirect(request, nil)
		if (err != nil) != test.wantErr {
			t.Fatalf("%s redirect error = %v, want error %t", test.scheme, err, test.wantErr)
		}
	}
}

// fakeChinaNFT models atomic nft -f transactions and retains state across Agent restarts.
type fakeChinaNFT struct {
	t           *testing.T
	exists      bool
	chain       string
	sets        map[string]string
	elements    map[string][]string
	batches     []string
	fail        string
	maxElements int
}

func newFakeChinaNFT(t *testing.T) *fakeChinaNFT {
	return &fakeChinaNFT{t: t, sets: map[string]string{}, elements: map[string][]string{}}
}

// Evaluate the generated drop rules against the fake nftables sets, including
// whitelist precedence and protocol/port scope, rather than matching names only.
func (n *fakeChinaNFT) drops(source, protocol string, port int) bool {
	address := netip.MustParseAddr(source)
	pattern := regexp.MustCompile(`(ip6|ip) saddr != @([a-z0-9_]+) (?:ip6|ip) saddr @([a-z0-9_]+) (tcp|udp) dport @([a-z0-9_]+) drop`)
	contains := func(name string) bool {
		for _, raw := range n.elements[name] {
			if p, err := netip.ParsePrefix(raw); err == nil && p.Contains(address) {
				return true
			}
		}
		return false
	}
	for _, match := range pattern.FindAllStringSubmatch(n.chain, -1) {
		if (match[1] == "ip") != address.Is4() || match[4] != protocol || contains(match[2]) || !contains(match[3]) {
			continue
		}
		for _, value := range n.elements[match[5]] {
			if value == strconv.Itoa(port) {
				return true
			}
		}
	}
	return false
}

func TestChinaInboundWhitelistPrecedenceAndRollback(t *testing.T) {
	manager, now := newTestChinaInboundFirewall(t)
	nft := newFakeChinaNFT(t)
	manager.runCommand = nft.run
	if err := manager.writeCache(chinaPrefixes{FetchedAt: now, IPv4: []string{"1.0.1.0/24"}, IPv6: []string{"2400:3200::/32"}}); err != nil {
		t.Fatal(err)
	}
	state := desiredState{BlockChinaInbound: true, ChinaInboundWhitelist: []string{"1.0.1.8/32", "2400:3200:10::/48"}, Xray: desiredXrayState{Enabled: true, Proxies: []desiredProxy{{Port: 8388, Protocol: "shadowsocks"}}}}
	if err := manager.apply(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ip, proto string
		port      int
		drop      bool
	}{
		{"1.0.1.8", "tcp", 8388, false}, {"1.0.1.9", "tcp", 8388, true},
		{"1.0.1.9", "udp", 8388, true}, {"1.0.1.9", "tcp", 22, false},
		{"8.8.8.8", "tcp", 8388, false}, {"2400:3200:10::1", "udp", 8388, false},
		{"2400:3200:11::1", "udp", 8388, true},
	} {
		if got := nft.drops(tc.ip, tc.proto, tc.port); got != tc.drop {
			t.Fatalf("%s %s/%d drop = %v", tc.ip, tc.proto, tc.port, got)
		}
	}
	old := nft.chain
	state.ChinaInboundWhitelist = []string{"1.0.1.9/32"}
	nft.fail = "add element inet " + chinaFirewallTable + " a4_"
	if err := manager.apply(t.Context(), state); err == nil || nft.chain != old || nft.drops("1.0.1.8", "tcp", 8388) {
		t.Fatal("failed candidate changed active whitelist")
	}
	if err := manager.apply(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	if !nft.drops("1.0.1.8", "tcp", 8388) || nft.drops("1.0.1.9", "tcp", 8388) {
		t.Fatal("whitelist edit/removal was not applied")
	}
	if strings.Contains(nft.chain, " accept") {
		t.Fatal("whitelist must not create global accept rules")
	}
}
func (n *fakeChinaNFT) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	switch {
	case reflect.DeepEqual(args, []string{"list", "tables"}):
		if n.exists {
			return []byte("table inet vps_panel_cn_block\n"), nil
		}
		return nil, nil
	case reflect.DeepEqual(args, []string{"list", "chain", "inet", chinaFirewallTable, "input"}):
		if !n.exists {
			return nil, errors.New("table does not exist")
		}
		return []byte(n.chain), nil
	case reflect.DeepEqual(args, []string{"-t", "list", "table", "inet", chinaFirewallTable}):
		if !n.exists {
			return nil, errors.New("table does not exist")
		}
		var out strings.Builder
		fmt.Fprintf(&out, "table inet %s {\n", chinaFirewallTable)
		for name := range n.sets {
			fmt.Fprintf(&out, "\tset %s {\n\t\ttype ipv4_addr\n\t}\n", name)
		}
		fmt.Fprintf(&out, "\tchain input {\n\t\t%s\n\t}\n}\n", n.chain)
		return []byte(out.String()), nil
	case len(args) == 6 && reflect.DeepEqual(args[:5], []string{"-t", "list", "set", "inet", chinaFirewallTable}):
		set, exists := n.sets[args[5]]
		if !n.exists || !exists {
			return nil, errors.New("set does not exist")
		}
		return []byte(set), nil
	case len(args) == 2 && args[0] == "-f":
		data, err := os.ReadFile(args[1])
		if err != nil {
			n.t.Fatal(err)
		}
		batch := string(data)
		n.batches = append(n.batches, batch)
		if n.fail != "" && strings.Contains(batch, n.fail) {
			n.fail = ""
			return []byte("synthetic failure"), errors.New("exit status")
		}
		if strings.HasPrefix(batch, "create table inet "+chinaFirewallTable+"\n") {
			n.exists = true
			n.chain = `counter comment "` + chinaFirewallOwnerMarker + `"`
			return nil, nil
		}
		if batch == "delete table inet "+chinaFirewallTable+"\n" {
			n.exists = false
			n.chain = ""
			n.sets = map[string]string{}
			return nil, nil
		}
		if strings.HasPrefix(batch, "create set inet "+chinaFirewallTable+" ") {
			fields := strings.Fields(batch)
			name := fields[4]
			if _, ok := n.sets[name]; ok {
				return nil, errors.New("set exists")
			}
			n.sets[name] = batch
			return nil, nil
		}
		if strings.HasPrefix(batch, "add element inet "+chinaFirewallTable+" ") {
			fields := strings.Fields(batch)
			name := fields[4]
			vals := strings.Split(strings.TrimSpace(strings.Split(strings.Split(batch, "{")[1], "}")[0]), ", ")
			if n.maxElements > 0 && len(vals) > n.maxElements {
				return []byte("netlink: Message too large"), errors.New("exit status")
			}
			n.elements[name] = append(n.elements[name], vals...)
			return nil, nil
		}
		if strings.HasPrefix(batch, "flush chain inet "+chinaFirewallTable+" input\n") {
			n.chain = batch
			return nil, nil
		}
		if strings.HasPrefix(batch, "delete set inet "+chinaFirewallTable+" ") {
			fields := strings.Fields(batch)
			name := fields[4]
			if strings.Contains(n.chain, "@"+name) {
				n.t.Fatal("attempted to delete active set")
			}
			delete(n.sets, name)
			delete(n.elements, name)
			return nil, nil
		}
		n.t.Fatalf("unexpected nft batch %q", batch)
	}
	n.t.Fatalf("unexpected nft arguments %v", args)
	return nil, nil
}

func TestChinaInboundFirewallAtomicUpdatesAndRecovery(t *testing.T) {
	manager, now := newTestChinaInboundFirewall(t)
	nft := newFakeChinaNFT(t)
	manager.runCommand = nft.run
	if err := manager.writeCache(chinaPrefixes{FetchedAt: now, IPv4: []string{"1.0.1.0/24"}, IPv6: []string{"2400:3200::/32"}}); err != nil {
		t.Fatal(err)
	}
	state := desiredState{BlockChinaInbound: true, Xray: desiredXrayState{Enabled: true, Proxies: []desiredProxy{{Port: 443, Protocol: "vless"}, {Port: 8388, Protocol: "shadowsocks"}}}, Realm: desiredRealmState{Enabled: true, Relays: []desiredRelay{{ListenPort: 9000, Network: "tcp"}, {ListenPort: 9001, Network: "udp"}, {ListenPort: 9002, Network: "tcp,udp"}}}}
	if err := manager.apply(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(nft.chain, "tcp dport") || !strings.Contains(nft.chain, "ip6 saddr") || strings.Count(nft.chain, " drop") != 4 {
		t.Fatalf("activation: %s", nft.chain)
	}
	var ports [][]string
	for name, values := range nft.elements {
		if strings.HasPrefix(name, "tp_") || strings.HasPrefix(name, "up_") {
			ports = append(ports, values)
		}
	}
	sort.Slice(ports, func(i, j int) bool { return len(ports[i]) > len(ports[j]) })
	if !reflect.DeepEqual(ports, [][]string{{"443", "8388", "9000", "9002"}, {"8388", "9001", "9002"}}) {
		t.Fatalf("ports: %v", ports)
	}
	old := nft.chain
	for _, fail := range []string{"add element", "flush chain"} {
		nft.fail = fail
		if err := manager.apply(t.Context(), state); err == nil {
			t.Fatalf("%s succeeded", fail)
		}
		if nft.chain != old {
			t.Fatalf("%s changed active chain", fail)
		}
	}
	// Simulate a crash after creating and partially filling an inactive set.
	nft.sets["c4_0123456789abcdef"] = "type ipv4_addr; flags interval"
	nft.elements["c4_0123456789abcdef"] = []string{"9.0.0.0/8"}
	// A new manager sees abandoned sets and removes them without touching the old generation.
	manager2, _ := newTestChinaInboundFirewall(t)
	manager2.cachePath = manager.cachePath
	manager2.runCommand = nft.run
	if err := manager2.apply(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	if nft.chain == old || len(nft.sets) != 6 {
		t.Fatalf("recovery did not replace and clean sets: %d", len(nft.sets))
	}
	if err := manager2.apply(t.Context(), state); err != nil || len(nft.sets) != 6 {
		t.Fatalf("repeat apply: %v, sets %d", err, len(nft.sets))
	}
	if err := manager2.writeCache(chinaPrefixes{FetchedAt: now, IPv4: []string{"2.0.0.0/8"}, IPv6: []string{"2401::/32"}}); err != nil {
		t.Fatal(err)
	}
	state.Xray.Proxies = []desiredProxy{{Port: 12345, Protocol: "vless"}}
	state.Realm.Enabled = false
	if err := manager2.apply(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	for name, values := range nft.elements {
		if strings.HasPrefix(name, "c4_") && !reflect.DeepEqual(values, []string{"2.0.0.0/8"}) {
			t.Fatalf("IPv4 update: %v", values)
		}
		if strings.HasPrefix(name, "c6_") && !reflect.DeepEqual(values, []string{"2401::/32"}) {
			t.Fatalf("IPv6 update: %v", values)
		}
		if strings.HasPrefix(name, "tp_") && !reflect.DeepEqual(values, []string{"12345"}) {
			t.Fatalf("port update: %v", values)
		}
	}
	if err := manager2.purge(t.Context()); err != nil || nft.exists {
		t.Fatalf("purge: %v", err)
	}
}

func TestChinaInboundFirewallLegacyMigration(t *testing.T) {
	manager, now := newTestChinaInboundFirewall(t)
	nft := newFakeChinaNFT(t)
	manager.runCommand = nft.run
	if err := manager.writeCache(chinaPrefixes{FetchedAt: now, IPv4: []string{"1.0.1.0/24"}, IPv6: []string{"2400:3200::/32"}}); err != nil {
		t.Fatal(err)
	}
	nft.exists = true
	nft.chain = `counter comment "` + chinaFirewallOwnerMarker + `"` + "\n @cn_ipv4 @cn_ipv6 @tcp_ports @udp_ports"
	for _, name := range []string{"cn_ipv4", "cn_ipv6", "tcp_ports", "udp_ports"} {
		nft.sets[name] = "legacy"
	}
	nft.fail = "flush chain"
	old := nft.chain
	if err := manager.apply(t.Context(), desiredState{BlockChinaInbound: true}); err == nil || nft.chain != old {
		t.Fatalf("legacy activation failure: %v", err)
	}
	if err := manager.apply(t.Context(), desiredState{BlockChinaInbound: true}); err != nil {
		t.Fatal(err)
	}
	if len(nft.sets) != 6 {
		t.Fatalf("legacy sets not cleaned: %v", nft.sets)
	}
}

func TestChinaFirewallCleanupParsesTableOutput(t *testing.T) {
	manager, _ := newTestChinaInboundFirewall(t)
	const active = "c4_0123456789abcdef"
	const stale = "c6_0123456789abcdef"
	chain := `chain input {
		type filter hook input priority -20; policy accept;
		counter comment "vps-panel-cn-block-owner"
		ip saddr @c4_0123456789abcdef drop
	}`
	table := `table inet vps_panel_cn_block {
	set c4_0123456789abcdef {
		type ipv4_addr
		flags interval
	}

	set c6_0123456789abcdef {
		type ipv6_addr
		flags interval
	}

	set cn_ipv4 {
		type ipv4_addr
		flags interval
	}

	set unrelated_set {
		type inet_service
	}

	chain input {
		type filter hook input priority -20; policy accept;
		counter comment "vps-panel-cn-block-owner"
		ip saddr @c4_0123456789abcdef drop
	}
}`
	var deleted []string
	manager.runCommand = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch {
		case reflect.DeepEqual(args, []string{"list", "chain", "inet", chinaFirewallTable, "input"}):
			return []byte(chain), nil
		case reflect.DeepEqual(args, []string{"-t", "list", "table", "inet", chinaFirewallTable}):
			return []byte(table), nil
		case len(args) == 2 && args[0] == "-f":
			data, err := os.ReadFile(args[1])
			if err != nil {
				t.Fatal(err)
			}
			deleted = append(deleted, string(data))
			return nil, nil
		default:
			t.Fatalf("unexpected nft command: %v", args)
			return nil, nil
		}
	}
	if err := manager.cleanupInactiveSets(t.Context(), "nft"); err != nil {
		t.Fatal(err)
	}
	want := []string{"delete set inet " + chinaFirewallTable + " " + stale + "\n", "delete set inet " + chinaFirewallTable + " cn_ipv4\n"}
	if !reflect.DeepEqual(deleted, want) {
		t.Fatalf("deleted %v, want %v; active set %s must remain", deleted, want, active)
	}
}

func TestOptimizeChinaPrefixes(t *testing.T) {
	for _, tc := range []struct {
		values []string
		ipv4   bool
		want   []string
	}{
		{[]string{"10.0.0.1/24", "10.0.0.0/24", "10.0.1.0/24", "10.0.0.0/25", "10.0.3.0/24"}, true, []string{"10.0.0.0/23", "10.0.3.0/24"}},
		{[]string{"2001:db8::/33", "2001:db8:8000::/33", "2001:db8::1/128"}, false, []string{"2001:db8::/32"}},
	} {
		got, err := optimizeChinaPrefixes(tc.values, tc.ipv4)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("optimize %v: %v %v", tc.values, got, err)
		}
	}
	for _, value := range []string{"bad", "::ffff:1.2.3.4/120", "2001:db8::/32"} {
		if _, err := optimizeChinaPrefixes([]string{value}, true); err == nil {
			t.Fatalf("accepted %q", value)
		}
	}
}

func TestChinaNFTLargeBatchesAndTooLargeRetry(t *testing.T) {
	manager, _ := newTestChinaInboundFirewall(t)
	nft := newFakeChinaNFT(t)
	nft.maxElements = 16
	manager.runCommand = nft.run
	values := make([]string, 4096)
	for i := range values {
		values[i] = fmt.Sprintf("10.%d.%d.0/24", i/128, (i%128)*2)
	}
	optimized, err := optimizeChinaPrefixes(values, true)
	if err != nil || len(optimized) != len(values) {
		t.Fatalf("large optimization: %d %v", len(optimized), err)
	}
	if err := manager.loadNFTElements(t.Context(), "nft", "c4_0123456789abcdef", optimized); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(nft.elements["c4_0123456789abcdef"], values) {
		t.Fatal("batch loading changed prefixes")
	}
	for _, batch := range nft.batches {
		if len(batch) > chinaNFTBatchBytes || strings.Count(batch, ",")+1 > chinaNFTBatchElements {
			t.Fatalf("oversized batch: %d", len(batch))
		}
	}
	nft.maxElements = 0
	nft.fail = "add element"
	if err := manager.loadNFTElements(t.Context(), "nft", "test", []string{"1.1.1.0/24"}); err == nil {
		t.Fatal("non-size error retried")
	}
	if !errors.Is(chinaNFTCommandError("apply nftables batch", []byte("Netlink: Message too large"), errors.New("failed")), errChinaNFTTooLarge) {
		t.Fatal("message too large not classified")
	}
}

func TestChinaSyntheticAPNICLargeIPv4AndIPv6(t *testing.T) {
	var input strings.Builder
	for i := 0; i < 2048; i++ {
		fmt.Fprintf(&input, "apnic|CN|ipv4|10.%d.%d.0|256|20260924|allocated\n", i/128, (i%128)*2)
		fmt.Fprintf(&input, "apnic|CN|ipv6|2001:db8:%x::|48|20260924|assigned\n", i*2)
	}
	ipv4, ipv6, err := parseAPNICChinaPrefixes([]byte(input.String()))
	if err != nil || len(ipv4) != 2048 || len(ipv6) != 2048 {
		t.Fatalf("parse: %d %d %v", len(ipv4), len(ipv6), err)
	}
	manager, _ := newTestChinaInboundFirewall(t)
	nft := newFakeChinaNFT(t)
	manager.runCommand = nft.run
	for _, test := range []struct {
		name   string
		values []string
		ipv4   bool
	}{{"v4", ipv4, true}, {"v6", ipv6, false}} {
		optimized, err := optimizeChinaPrefixes(test.values, test.ipv4)
		if err != nil || len(optimized) != 2048 {
			t.Fatalf("%s optimize %d: %v", test.name, len(optimized), err)
		}
		if err := manager.loadNFTElements(t.Context(), "nft", test.name, optimized); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(optimized, nft.elements[test.name]) {
			t.Fatalf("%s batches changed data", test.name)
		}
	}
}

func TestChinaInboundInitialFailureAndCleanupFailure(t *testing.T) {
	manager, now := newTestChinaInboundFirewall(t)
	nft := newFakeChinaNFT(t)
	manager.runCommand = nft.run
	if err := manager.writeCache(chinaPrefixes{FetchedAt: now, IPv4: []string{"1.0.1.0/24"}, IPv6: []string{"2400:3200::/32"}}); err != nil {
		t.Fatal(err)
	}
	state := desiredState{BlockChinaInbound: true}
	nft.fail = "add element"
	if err := manager.apply(t.Context(), state); err == nil || strings.Contains(nft.chain, " drop") || len(nft.sets) != 0 {
		t.Fatalf("initial failure: %v, chain %s, sets %v", err, nft.chain, nft.sets)
	}
	if err := manager.apply(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	nft.fail = "delete set"
	err := manager.apply(t.Context(), state)
	if !errors.Is(err, errChinaNFTCleanup) || !strings.Contains(nft.chain, " drop") {
		t.Fatalf("cleanup failure: %v; chain %s", err, nft.chain)
	}
	if err := manager.apply(t.Context(), state); err != nil || len(nft.sets) != 6 {
		t.Fatalf("cleanup recovery: %v, %d sets", err, len(nft.sets))
	}
}

func TestOptimizeChinaPrefixesPreservesCoverage(t *testing.T) {
	inputs := []string{"192.0.2.0/27", "192.0.2.0/28", "192.0.2.32/27", "192.0.2.96/27", "192.0.2.128/26", "192.0.2.192/27", "192.0.2.224/28"}
	optimized, err := optimizeChinaPrefixes(inputs, true)
	if err != nil {
		t.Fatal(err)
	}
	contains := func(list []string, address netip.Addr) bool {
		for _, raw := range list {
			if netip.MustParsePrefix(raw).Contains(address) {
				return true
			}
		}
		return false
	}
	for i := 0; i < 256; i++ {
		addr := netip.AddrFrom4([4]byte{192, 0, 2, byte(i)})
		if contains(inputs, addr) != contains(optimized, addr) {
			t.Fatalf("coverage changed at %s", addr)
		}
	}
}

func TestChinaInboundFirewallOwnershipDisableAndMissingNFT(t *testing.T) {
	manager, now := newTestChinaInboundFirewall(t)
	if err := manager.writeCache(chinaPrefixes{
		FetchedAt: now, IPv4: []string{"1.0.1.0/24"}, IPv6: []string{"2400:3200::/32"},
	}); err != nil {
		t.Fatal(err)
	}
	manager.runCommand = func(_ context.Context, _ string, arguments ...string) ([]byte, error) {
		if reflect.DeepEqual(arguments, []string{"list", "tables"}) {
			return []byte("table inet vps_panel_cn_block\n"), nil
		}
		return []byte("chain input {}"), nil
	}
	if err := manager.apply(t.Context(), desiredState{BlockChinaInbound: true}); !errors.Is(err, errManagedChinaInboundFirewall) {
		t.Fatalf("unmanaged table apply error = %v", err)
	}
	if err := manager.disable(t.Context()); err != nil || !manager.legacyUnverified {
		t.Fatalf("unmanaged table disable = %v, unverified = %v", err, manager.legacyUnverified)
	}

	manager.lookPath = func(string) (string, error) { return "", errors.New("not found") }
	if err := manager.apply(t.Context(), desiredState{BlockChinaInbound: true}); !errors.Is(err, errManagedChinaInboundRequiresNFT) || !strings.Contains(err.Error(), "apk add --no-cache nftables") {
		t.Fatalf("enabled missing nft error = %v", err)
	}
	if err := manager.disable(t.Context()); err != nil {
		t.Fatalf("disabled missing nft error = %v", err)
	}

	manager.lookPath = func(string) (string, error) { return "nft", nil }
	manager.runCommand = func(_ context.Context, _ string, arguments ...string) ([]byte, error) {
		if reflect.DeepEqual(arguments, []string{"list", "tables"}) {
			return nil, nil
		}
		t.Fatalf("absent table triggered command: %v", arguments)
		return nil, nil
	}
	if err := manager.disable(t.Context()); err != nil {
		t.Fatalf("disabled absent table error = %v", err)
	}

	deleted := false
	manager.runCommand = func(_ context.Context, _ string, arguments ...string) ([]byte, error) {
		if reflect.DeepEqual(arguments, []string{"list", "tables"}) {
			if deleted {
				return nil, nil
			}
			return []byte("table inet vps_panel_cn_block\n"), nil
		}
		if reflect.DeepEqual(arguments, []string{"list", "chain", "inet", chinaFirewallTable, "input"}) {
			return []byte(`counter comment "vps-panel-cn-block-owner"`), nil
		}
		if len(arguments) == 2 && arguments[0] == "-f" {
			data, err := os.ReadFile(arguments[1])
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != "delete table inet vps_panel_cn_block\n" {
				t.Fatalf("disable batch = %q", data)
			}
			deleted = true
			return nil, nil
		}
		return nil, errors.New("unexpected command")
	}
	if err := manager.disable(t.Context()); err != nil {
		t.Fatalf("disable managed table: %v", err)
	}
}

func TestRestrictedChinaFirewallPreservesUnknownAndManagedState(t *testing.T) {
	manager, _ := newTestChinaInboundFirewall(t)
	manager.hasNetAdmin = func() (bool, error) { return false, nil }
	manager.runCommand = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("unexpected nft access for unverified legacy state")
		return nil, nil
	}
	if err := manager.apply(t.Context(), desiredState{}); err != nil {
		t.Fatal(err)
	}
	if err := manager.purge(t.Context()); err == nil {
		t.Fatal("unverified state allowed decommission")
	}
	if err := manager.writeJournal("active"); err != nil {
		t.Fatal(err)
	}
	manager.runCommand = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("netlink: Operation not permitted"), errors.New("exit status 1")
	}
	if err := manager.disable(t.Context()); !errors.Is(err, errChinaNFTPrivileges) {
		t.Fatalf("cleanup = %v", err)
	}
	if _, err := os.Stat(manager.journalPath()); err != nil {
		t.Fatalf("ownership journal was removed: %v", err)
	}
}

func TestChinaFirewallJournalNamespaceAndReboot(t *testing.T) {
	manager, _ := newTestChinaInboundFirewall(t)
	manager.bootID = func() (string, error) { return "boot-1", nil }
	if err := manager.writeJournal("active"); err != nil {
		t.Fatal(err)
	}
	journal, err := manager.readJournal()
	if err != nil || journal.BootID != "boot-1" {
		t.Fatalf("read journal: %+v, %v", journal, err)
	}
	manager.networkNamespace = func() (string, error) { return "net:[other]", nil }
	if err := manager.verifyJournalNamespace(journal); err == nil {
		t.Fatal("different namespace in the same boot must remain unverified")
	}
	manager.bootID = func() (string, error) { return "boot-2", nil }
	if err := manager.verifyJournalNamespace(journal); err != nil {
		t.Fatalf("reboot must allow ownership inspection in new namespace: %v", err)
	}
	journal.BootID = ""
	if err := manager.verifyJournalNamespace(journal); err == nil {
		t.Fatal("missing boot identity must not assume a reboot")
	}
}

func TestChinaFirewallNoNFTCannotConfirmLegacyCleanup(t *testing.T) {
	manager, _ := newTestChinaInboundFirewall(t)
	manager.lookPath = func(string) (string, error) { return "", errors.New("missing") }
	manager.inspectNativeNFT = func(context.Context, string, string, string, bool) (bool, error) {
		return false, errors.New("unavailable")
	}
	if err := manager.disable(t.Context()); err != nil || !manager.legacyUnverified {
		t.Fatalf("disable = %v, unverified = %v", err, manager.legacyUnverified)
	}
	if err := manager.purge(t.Context()); err == nil {
		t.Fatal("decommission must not treat missing nft as verified cleanup")
	}
}

func TestChinaFirewallCleanupWithoutNFTUsesVerifiedNativeState(t *testing.T) {
	for _, exists := range []bool{false, true} {
		t.Run(strconv.FormatBool(exists), func(t *testing.T) {
			manager, _ := newTestChinaInboundFirewall(t)
			manager.lookPath = func(string) (string, error) { return "", errors.New("missing") }
			if err := manager.writeJournal("active"); err != nil {
				t.Fatal(err)
			}
			var calls []bool
			manager.inspectNativeNFT = func(_ context.Context, table, chain, marker string, remove bool) (bool, error) {
				if table != chinaFirewallTable || chain != "input" || marker != chinaFirewallOwnerMarker {
					t.Fatalf("unexpected ownership check: %s %s %s", table, chain, marker)
				}
				calls = append(calls, remove)
				return exists, nil
			}
			if err := manager.cleanupChecked(t.Context(), true, true); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(manager.journalPath()); err != nil {
				t.Fatalf("preflight removed journal: %v", err)
			}
			if err := manager.purge(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(manager.journalPath()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("journal remains: %v", err)
			}
			if !reflect.DeepEqual(calls, []bool{false, true}) {
				t.Fatalf("native inspection calls = %v", calls)
			}
		})
	}
}

func TestChinaFirewallCapabilityProbe(t *testing.T) {
	manager, _ := newTestChinaInboundFirewall(t)
	manager.hasNetAdmin = func() (bool, error) { return false, nil }
	manager.runCommand = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("probe ran nft without CAP_NET_ADMIN")
		return nil, nil
	}
	if got := probeChinaFirewall(t.Context(), manager); got != "unsupported" {
		t.Fatalf("no capability: %s", got)
	}
	manager.hasNetAdmin = func() (bool, error) { return false, errors.New("unavailable") }
	if got := probeChinaFirewall(t.Context(), manager); got != "unknown" {
		t.Fatalf("unknown capability: %s", got)
	}
	manager.hasNetAdmin = func() (bool, error) { return true, nil }
	manager.runCommand = func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("temporary netlink failure")
	}
	if got := probeChinaFirewall(t.Context(), manager); got != "temporarily_unavailable" {
		t.Fatalf("transient failure: %s", got)
	}
	manager.runCommand = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if reflect.DeepEqual(args, []string{"list", "tables"}) {
			return nil, nil
		}
		if len(args) != 2 || args[0] != "-f" {
			t.Fatalf("unexpected nft command: %v", args)
		}
		batch, err := os.ReadFile(args[1])
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(batch)), "\n")
		if len(lines) != 2 || !strings.HasPrefix(lines[0], "create table inet vps_panel_probe_") || lines[1] != strings.Replace(lines[0], "create table", "delete table", 1) {
			t.Fatalf("probe must atomically create and delete its own table: %q", batch)
		}
		return nil, nil
	}
	if got := probeChinaFirewall(t.Context(), manager); got != "supported" {
		t.Fatalf("supported: %s", got)
	}
}

func TestParseEffectiveNetAdmin(t *testing.T) {
	for _, tc := range []struct {
		status  string
		capable bool
		invalid bool
	}{
		{"Name:\tagent\nCapEff:\t0000000000001000\n", true, false},
		{"CapEff:\t0000000000000000\n", false, false},
		{"Name:\tagent\n", false, true},
		{"CapEff:\tinvalid\n", false, true},
	} {
		capable, err := parseEffectiveNetAdmin(tc.status)
		if capable != tc.capable || (err != nil) != tc.invalid {
			t.Fatalf("%q: capable=%v, error=%v", tc.status, capable, err)
		}
	}
}

func TestChinaFirewallReportsNFTFailuresWithoutLeakingOutput(t *testing.T) {
	for _, tc := range []struct{ name, output, expected string }{
		{"permission", "Operation not permitted synthetic-secret", "insufficient firewall privileges"},
		{"kernel", "Protocol not supported synthetic-secret", "kernel or container support"},
		{"other", "syntax error synthetic-secret", "nftables inspection failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, _ := newTestChinaInboundFirewall(t)
			manager.runCommand = func(context.Context, string, ...string) ([]byte, error) {
				return []byte(tc.output), errors.New("exit status 1")
			}
			err := manager.apply(t.Context(), desiredState{BlockChinaInbound: true})
			if !errors.Is(err, errManagedChinaInboundFirewall) || !strings.Contains(err.Error(), tc.expected) || strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatalf("diagnostic: %v", err)
			}
		})
	}
	manager, now := newTestChinaInboundFirewall(t)
	if err := manager.writeCache(chinaPrefixes{FetchedAt: now, IPv4: []string{"1.0.1.0/24"}, IPv6: []string{"2400:3200::/32"}}); err != nil {
		t.Fatal(err)
	}
	manager.runCommand = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "list" {
			return nil, nil
		}
		return []byte("syntax error synthetic-secret"), errors.New("exit status 1")
	}
	err := manager.apply(t.Context(), desiredState{BlockChinaInbound: true})
	if !errors.Is(err, errManagedChinaInboundFirewall) || !strings.Contains(err.Error(), "apply nftables batch") || strings.Contains(err.Error(), "synthetic-secret") {
		t.Fatalf("apply diagnostic: %v", err)
	}
}

func TestChinaPrefixCacheFreshStaleFallbackAndInvalid(t *testing.T) {
	manager, now := newTestChinaInboundFirewall(t)
	old := chinaPrefixes{
		FetchedAt: now.Add(-time.Hour), IPv4: []string{"1.0.1.0/24"}, IPv6: []string{"2400:3200::/32"},
	}
	if err := manager.writeCache(old); err != nil {
		t.Fatal(err)
	}
	downloads := 0
	manager.download = func(context.Context) ([]byte, error) {
		downloads++
		return []byte(testAPNICChinaData), nil
	}
	loaded, refreshed, err := manager.loadPrefixes(t.Context())
	if err != nil || refreshed || downloads != 0 || !reflect.DeepEqual(loaded, old) {
		t.Fatalf("fresh cache = (%+v, %t, downloads %d, %v)", loaded, refreshed, downloads, err)
	}

	old.FetchedAt = now.Add(-25 * time.Hour)
	if err := manager.writeCache(old); err != nil {
		t.Fatal(err)
	}
	loaded, refreshed, err = manager.loadPrefixes(t.Context())
	if err != nil || !refreshed || downloads != 1 || !loaded.FetchedAt.Equal(now) || len(loaded.IPv4) != 3 {
		t.Fatalf("stale cache refresh = (%+v, %t, downloads %d, %v)", loaded, refreshed, downloads, err)
	}
	info, err := os.Stat(manager.cachePath)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("cache mode = %v, error = %v", info.Mode().Perm(), err)
	}
	temporary, err := filepath.Glob(filepath.Join(filepath.Dir(manager.cachePath), ".cn-prefixes-*.json"))
	if err != nil || len(temporary) != 0 {
		t.Fatalf("cache temporary files = %v, error = %v", temporary, err)
	}

	stale := loaded
	stale.FetchedAt = now.Add(-25 * time.Hour)
	if err := manager.writeCache(stale); err != nil {
		t.Fatal(err)
	}
	manager.download = func(context.Context) ([]byte, error) { return nil, errors.New("network unavailable") }
	loaded, refreshed, err = manager.loadPrefixes(t.Context())
	if err != nil || refreshed || !loaded.FetchedAt.Equal(stale.FetchedAt) {
		t.Fatalf("stale fallback = (%+v, %t, %v)", loaded, refreshed, err)
	}
	manager.runCommand = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("failed refresh changed nftables rules")
		return nil, nil
	}
	if err := manager.refresh(t.Context(), desiredState{BlockChinaInbound: true}); err != nil {
		t.Fatalf("stale refresh fallback = %v", err)
	}

	if err := os.Remove(manager.cachePath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.loadPrefixes(t.Context()); err == nil {
		t.Fatal("missing cache and failed download succeeded")
	}
	if err := os.WriteFile(manager.cachePath, []byte(`{"fetched_at":"bad","ipv4":[],"ipv6":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.loadPrefixes(t.Context()); err == nil {
		t.Fatal("invalid cache and failed download succeeded")
	}
}

func newTestChinaInboundFirewall(t *testing.T) (*chinaInboundFirewall, time.Time) {
	t.Helper()
	now := time.Date(2026, 9, 24, 1, 2, 3, 0, time.UTC)
	manager := newChinaInboundFirewall()
	manager.cachePath = filepath.Join(t.TempDir(), "firewall", "cn-prefixes.json")
	manager.networkNamespace = func() (string, error) { return "net:[test]", nil }
	manager.hasNetAdmin = func() (bool, error) { return true, nil }
	manager.now = func() time.Time { return now }
	manager.lookPath = func(name string) (string, error) {
		if name != "nft" {
			t.Fatalf("unexpected binary lookup: %s", name)
		}
		return "nft", nil
	}
	return manager, now
}
