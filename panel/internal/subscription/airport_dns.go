package subscription

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	ErrAirportDNSUnavailable = errors.New("机场域名映射不可用，请刷新所选机场的完整 Mihomo 订阅")
	ErrAirportDNSConflict    = errors.New("机场域名映射与当前 Mihomo 模板或其他节点冲突，请检查 DNS 和 hosts")
	ErrAirportDNSUnsupported = errors.New("机场域名映射或当前 DNS 配置暂不支持，请检查 hosts、DNS 模式及监听设置")
	ErrAirportDNSReferenced  = errors.New("机场来源正在用于个人订阅的域名映射，请先取消选择")
)

func (s *Service) validateAirportDNSSource(ctx context.Context, actor PersonalSubscriptionActor, id *int64) error {
	if id == nil {
		return nil
	}
	var exists int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM remote_subscription_sources WHERE id=? AND owner_user_id=? AND enabled=1`, *id, actor.UserID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrPersonalSourceNotFound
	}
	return err
}

func (s *Service) loadAirportDNS(ctx context.Context, actor PersonalSubscriptionActor, id int64) (string, int64, error) {
	var cipher sql.NullString
	var status string
	var generation int64
	err := s.db.QueryRowContext(ctx, `SELECT hosts_ciphertext,hosts_status,cache_generation FROM remote_subscription_sources WHERE id=? AND owner_user_id=? AND enabled=1`, id, actor.UserID).Scan(&cipher, &status, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrAirportDNSUnavailable
	}
	if err != nil {
		return "", 0, err
	}
	if status != "available" || !cipher.Valid || s.remoteSecrets == nil {
		return "", generation, ErrAirportDNSUnavailable
	}
	value, err := s.remoteSecrets.Decrypt(cipher.String)
	if err != nil {
		return "", generation, ErrAirportDNSUnavailable
	}
	return value, generation, nil
}

func dnsName(value string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(value), "."))
}

func validDNSName(value string) bool {
	if len(value) == 0 || len(value) > 253 || net.ParseIP(value) != nil {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func sameYAMLValue(left, right *yaml.Node) bool {
	var a, b any
	return left != nil && right != nil && left.Decode(&a) == nil && right.Decode(&b) == nil && reflect.DeepEqual(a, b)
}

func policyMatchesHost(pattern, host string) bool {
	p := dnsName(pattern)
	if p == host {
		return true
	}
	if strings.HasPrefix(p, "+.") || strings.HasPrefix(p, "*.") {
		suffix := p[1:]
		return strings.HasSuffix(host, suffix) || strings.HasPrefix(p, "+.") && host == p[2:]
	}
	if strings.HasPrefix(p, ".") {
		return strings.HasSuffix(host, p)
	}
	return strings.Contains(p, "*") || strings.HasPrefix(p, "geosite:") || strings.HasPrefix(p, "rule-set:")
}

func hasDNSListenerReference(value *yaml.Node, port string) bool {
	if value == nil {
		return false
	}
	if value.Kind == yaml.SequenceNode || value.Kind == yaml.MappingNode {
		for i, child := range value.Content {
			if value.Kind == yaml.MappingNode && i%2 == 0 {
				continue
			}
			if hasDNSListenerReference(child, port) {
				return true
			}
		}
		return false
	}
	if value.Kind != yaml.ScalarNode || value.Tag != "!!str" {
		return false
	}
	raw := value.Value
	if !strings.Contains(raw, "://") {
		raw = "udp://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	p := u.Port()
	if p == "" {
		if u.Scheme == "https" || u.Scheme == "h3" {
			p = "443"
		} else if u.Scheme == "tls" {
			p = "853"
		} else {
			p = "53"
		}
	}
	return p == port && (host == "127.0.0.1" || host == "localhost" || host == "0.0.0.0" || host == "::1")
}

// applyAirportDNS adds only selected source host mappings; all existing DNS
// upstreams and settings remain owned by the active Mihomo template.
func applyAirportDNS(root, proxies *yaml.Node, data PersonalSubscriptionData) error {
	if data.AirportDNSSourceID == nil {
		return nil
	}
	if data.AirportDNSError != nil {
		return data.AirportDNSError
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(data.AirportDNSHosts), &doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return ErrAirportDNSUnavailable
	}
	remote := doc.Content[0]
	if len(remote.Content) > 20000 {
		return ErrAirportDNSUnsupported
	}
	sourceHosts := map[string]*yaml.Node{}
	wildcard := []string{}
	for i := 0; i < len(remote.Content); i += 2 {
		k := dnsName(remote.Content[i].Value)
		if strings.Contains(k, "*") || strings.HasPrefix(k, "+.") || strings.HasPrefix(k, ".") {
			wildcard = append(wildcard, k)
			continue
		}
		if _, found := sourceHosts[k]; found {
			return ErrAirportDNSConflict
		}
		sourceHosts[k] = remote.Content[i+1]
	}
	selected, other := map[string]bool{}, map[string]bool{}
	for i, proxy := range proxies.Content {
		if i >= len(data.Nodes) {
			return ErrAirportDNSUnsupported
		}
		server := mappingValue(proxy, "server")
		if server == nil {
			continue
		}
		name := dnsName(server.Value)
		if data.Nodes[i].RemoteSourceID == *data.AirportDNSSourceID {
			selected[name] = true
		} else {
			other[name] = true
		}
	}
	if len(selected) == 0 {
		return ErrAirportDNSUnavailable
	}
	needed := map[string]*yaml.Node{}
	var add func(string, map[string]bool) error
	add = func(name string, path map[string]bool) error {
		value, found := sourceHosts[name]
		if !found {
			return nil
		}
		if !validDNSName(name) || path[name] || len(path) >= 32 {
			return ErrAirportDNSUnsupported
		}
		path[name] = true
		defer delete(path, name)
		if value.Kind == yaml.ScalarNode && value.Tag == "!!str" {
			target := dnsName(value.Value)
			if net.ParseIP(target) == nil {
				if !validDNSName(target) {
					return ErrAirportDNSUnsupported
				}
				if err := add(target, path); err != nil {
					return err
				}
			}
		} else if value.Kind == yaml.SequenceNode && len(value.Content) > 0 && len(value.Content) <= 32 {
			for _, item := range value.Content {
				if item.Kind != yaml.ScalarNode || net.ParseIP(item.Value) == nil {
					return ErrAirportDNSUnsupported
				}
			}
		} else {
			return ErrAirportDNSUnsupported
		}
		needed[name] = value
		return nil
	}
	matched := map[string]bool{}
	for name := range selected {
		for _, p := range wildcard {
			if policyMatchesHost(p, name) {
				return ErrAirportDNSUnsupported
			}
		}
		if _, found := sourceHosts[name]; found {
			if other[name] {
				return ErrAirportDNSConflict
			}
			matched[name] = true
			if err := add(name, map[string]bool{}); err != nil {
				return err
			}
		}
	}
	if len(matched) == 0 {
		return ErrAirportDNSUnavailable
	}
	for name := range needed {
		if other[name] {
			return ErrAirportDNSConflict
		}
	}
	dns := mappingValue(root, "dns")
	if dns == nil || dns.Kind != yaml.MappingNode {
		return ErrAirportDNSUnsupported
	}
	var enabled bool
	if v := mappingValue(dns, "enable"); v == nil || v.Decode(&enabled) != nil || !enabled {
		return ErrAirportDNSUnsupported
	}
	if v := mappingValue(dns, "use-hosts"); v != nil {
		var enabled bool
		if v.Decode(&enabled) != nil || !enabled {
			return ErrAirportDNSConflict
		}
	}
	if v := mappingValue(dns, "enhanced-mode"); v != nil && v.Value != "redir-host" {
		return ErrAirportDNSUnsupported
	}
	if v := mappingValue(dns, "proxy-server-nameserver"); v == nil || v.Kind != yaml.SequenceNode || len(v.Content) == 0 {
		return ErrAirportDNSUnsupported
	}
	if v := mappingValue(dns, "nameserver"); v == nil || v.Kind != yaml.SequenceNode || len(v.Content) == 0 {
		return ErrAirportDNSUnsupported
	}
	listen := "127.0.0.1:7874"
	if v := mappingValue(dns, "listen"); v != nil {
		listen = v.Value
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil || (host != "127.0.0.1" && host != "0.0.0.0" && host != "localhost") {
		return ErrAirportDNSUnsupported
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return ErrAirportDNSUnsupported
	}
	for _, key := range []string{"nameserver", "fallback", "default-nameserver", "nameserver-policy"} {
		if hasDNSListenerReference(mappingValue(dns, key), port) {
			return ErrAirportDNSConflict
		}
	}
	local := "udp://127.0.0.1:" + port
	hosts := mappingValue(root, "hosts")
	if hosts == nil {
		hosts = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		setMappingValue(root, "hosts", hosts)
	}
	if hosts.Kind != yaml.MappingNode {
		return ErrAirportDNSUnsupported
	}
	hostNames := make([]string, 0, len(needed))
	for name := range needed {
		hostNames = append(hostNames, name)
	}
	sort.Strings(hostNames)
	for _, name := range hostNames {
		value := needed[name]
		exists := false
		for i := 0; i < len(hosts.Content); i += 2 {
			if dnsName(hosts.Content[i].Value) == name {
				if !sameYAMLValue(hosts.Content[i+1], value) {
					return ErrAirportDNSConflict
				}
				exists = true
			}
		}
		if !exists {
			setMappingValue(hosts, name, value)
		}
	}
	policy := mappingValue(dns, "proxy-server-nameserver-policy")
	if policy == nil {
		policy = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		setMappingValue(dns, "proxy-server-nameserver-policy", policy)
	}
	if policy.Kind != yaml.MappingNode {
		return ErrAirportDNSUnsupported
	}
	localValue, err := encodeYAMLValue([]string{local})
	if err != nil {
		return err
	}
	matchedNames := make([]string, 0, len(matched))
	for name := range matched {
		matchedNames = append(matchedNames, name)
	}
	sort.Strings(matchedNames)
	for _, name := range matchedNames {
		exists := false
		for i := 0; i < len(policy.Content); i += 2 {
			value := policy.Content[i+1]
			equal := sameYAMLValue(value, localValue) || value.Kind == yaml.ScalarNode && value.Tag == "!!str" && value.Value == local
			if policyMatchesHost(policy.Content[i].Value, name) && (dnsName(policy.Content[i].Value) != name || !equal) {
				return ErrAirportDNSConflict
			}
			if dnsName(policy.Content[i].Value) == name {
				exists = true
			}
		}
		if !exists {
			setMappingValue(policy, name, localValue)
		}
	}
	listenValue, _ := encodeYAMLValue(listen)
	useHosts, _ := encodeYAMLValue(true)
	setMappingValue(dns, "listen", listenValue)
	setMappingValue(dns, "use-hosts", useHosts)
	return nil
}
