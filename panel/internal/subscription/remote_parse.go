package subscription

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const remoteMaxNodes = 10000

var errRemoteContent = errors.New("远程订阅格式无效")

// Go's generic URL parser rejects Hysteria's multi-port authority. Parse with
// a temporary numeric port, while retaining the original port list separately.
func parseRemoteNodeURI(raw string) (*url.URL, string, error) {
	if parsed, err := url.Parse(raw); err == nil {
		return parsed, "", nil
	}
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || remoteProtocol(scheme) != "hysteria2" {
		return nil, "", errRemoteContent
	}
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	authority, suffix := rest[:end], rest[end:]
	userinfo := ""
	hostport := authority
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		userinfo, hostport = authority[:at+1], authority[at+1:]
	}
	host, ports, err := net.SplitHostPort(hostport)
	if err != nil {
		return nil, "", errRemoteContent
	}
	first, ok := validateRemoteHysteriaPorts(ports)
	if !ok {
		return nil, "", errRemoteContent
	}
	parsed, err := url.Parse(scheme + "://" + userinfo + net.JoinHostPort(host, strconv.Itoa(first)) + suffix)
	if err != nil {
		return nil, "", errRemoteContent
	}
	return parsed, ports, nil
}

func validateRemoteHysteriaPorts(value string) (int, bool) {
	if value == "" || len(value) > 256 {
		return 0, false
	}
	first := 0
	for _, part := range strings.Split(value, ",") {
		bounds := strings.Split(part, "-")
		if len(bounds) < 1 || len(bounds) > 2 {
			return 0, false
		}
		for _, bound := range bounds {
			if bound == "" || strings.Trim(bound, "0123456789") != "" {
				return 0, false
			}
		}
		start, err := strconv.Atoi(bounds[0])
		if err != nil || start < 1 || start > 65535 {
			return 0, false
		}
		if len(bounds) == 2 {
			end, err := strconv.Atoi(bounds[1])
			if err != nil || end < start || end > 65535 {
				return 0, false
			}
		}
		if first == 0 {
			first = start
		}
	}
	return first, first != 0
}

// Payload contains credentials and must be encrypted before persistence; it
// must never be included in ordinary API responses, logs, or warnings.
type remoteParsedNode struct {
	name, originalName, protocol, format, payload, identity, connectionIdentity string
}

type remoteParseResult struct {
	nodes       []remoteParsedNode
	warnings    []string
	invalid     bool
	hostsYAML   string
	hostsStatus string
}

func remoteProtocol(value string) string {
	switch strings.ToLower(value) {
	case "vless", "ss", "trojan", "tuic":
		return strings.ToLower(value)
	case "hysteria2", "hy2":
		return "hysteria2"
	default:
		return ""
	}
}

func remoteDisplayName(value string) bool {
	if value == "" || utf8.RuneCountInString(value) > maxNameRunes || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func remoteDigest(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

// Hash an unambiguous pair without exposing the original name or credentials.
func remoteNodeIdentity(name, connectionIdentity string) string {
	encoded, _ := json.Marshal([2]string{name, connectionIdentity})
	return remoteDigest(encoded)
}

func parseRemoteSubscription(body []byte) (remoteParseResult, error) {
	if len(body) == 0 || len(body) > remoteSubscriptionMaxBytes || !utf8.Valid(body) || bytes.ContainsRune(body, 0) {
		return remoteParseResult{}, errRemoteContent
	}
	text := strings.TrimSpace(string(body))
	text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if text == "" {
		return remoteParseResult{}, errRemoteContent
	}
	if !remoteStartsWithURI(text) {
		if decoded, ok := decodeRemoteBase64(text); ok && remoteStartsWithURI(string(decoded)) {
			text = string(decoded)
		} else {
			return parseRemoteYAML([]byte(text))
		}
	}
	result := remoteParseResult{hostsStatus: "unsupported"}
	for index, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(result.nodes)+len(result.warnings) >= remoteMaxNodes || len(line) > 32<<10 {
			return remoteParseResult{}, errRemoteContent
		}
		parsed, ports, err := parseRemoteNodeURI(line)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			result.invalid = true
			result.warnings = append(result.warnings, fmt.Sprintf("第 %d 行节点格式无效", index+1))
			continue
		}
		protocol := remoteProtocol(parsed.Scheme)
		if protocol == "" {
			result.warnings = append(result.warnings, fmt.Sprintf("第 %d 行节点协议不支持", index+1))
			continue
		}
		if !remoteURIHasRequiredFields(parsed, protocol) {
			result.invalid = true
			result.warnings = append(result.warnings, fmt.Sprintf("第 %d 行节点缺少必要连接字段", index+1))
			continue
		}
		if ports != "" {
			parsed.Host = net.JoinHostPort(parsed.Hostname(), ports)
		}
		name := strings.TrimSpace(parsed.Fragment)
		if !remoteDisplayName(name) {
			result.invalid = true
			result.warnings = append(result.warnings, fmt.Sprintf("第 %d 行节点名称无效", index+1))
			continue
		}
		parsed.Fragment, parsed.RawFragment = "", ""
		connectionIdentity := remoteDigest([]byte(parsed.String()))
		result.nodes = append(result.nodes, remoteParsedNode{
			name: name, originalName: name, protocol: protocol, format: "uri", payload: line,
			identity: remoteNodeIdentity(name, connectionIdentity), connectionIdentity: connectionIdentity,
		})
	}
	return finishRemoteParse(result)
}

func remoteURIHasRequiredFields(value *url.URL, protocol string) bool {
	if value.Hostname() == "" {
		return false
	}
	if value.Port() == "" {
		if protocol != "hysteria2" && !(protocol == "ss" && value.User == nil) {
			return false
		}
	} else {
		port, err := strconv.Atoi(value.Port())
		if err != nil || port < 1 || port > 65535 {
			return false
		}
	}
	if protocol == "hysteria2" {
		return true
	}
	if protocol == "ss" && value.User == nil {
		decoded, ok := decodeRemoteBase64(value.Host)
		if !ok {
			return false
		}
		userinfo, host, ok := strings.Cut(string(decoded), "@")
		method, password, hasPassword := strings.Cut(userinfo, ":")
		_, port, err := net.SplitHostPort(host)
		portNumber, portErr := strconv.Atoi(port)
		return ok && hasPassword && method != "" && password != "" && err == nil && portErr == nil && portNumber >= 1 && portNumber <= 65535
	}
	return value.User != nil && value.User.Username() != ""
}

func remoteStartsWithURI(value string) bool {
	for _, line := range strings.Split(value, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		scheme, _, found := strings.Cut(line, "://")
		if !found || scheme == "" {
			return false
		}
		for _, r := range scheme {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '+' || r == '-' || r == '.') {
				return false
			}
		}
		return true
	}
	return false
}

func decodeRemoteBase64(value string) ([]byte, bool) {
	value = strings.Join(strings.Fields(value), "")
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		decoded, err := encoding.DecodeString(value)
		if err == nil && len(decoded) <= remoteSubscriptionMaxBytes && utf8.Valid(decoded) && !bytes.ContainsRune(decoded, 0) {
			return decoded, true
		}
	}
	return nil, false
}

func parseRemoteYAML(body []byte) (remoteParseResult, error) {
	var document yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&document); err != nil || len(document.Content) != 1 ||
		document.Content[0].Kind != yaml.MappingNode || !remoteSafeYAML(document.Content[0]) {
		return remoteParseResult{}, errRemoteContent
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return remoteParseResult{}, errRemoteContent
	}
	proxies := mappingValue(document.Content[0], "proxies")
	if proxies == nil || proxies.Kind != yaml.SequenceNode || len(proxies.Content) > remoteMaxNodes {
		return remoteParseResult{}, errRemoteContent
	}
	result := remoteParseResult{hostsStatus: "absent"}
	if hosts := mappingValue(document.Content[0], "hosts"); hosts != nil {
		if hosts.Kind != yaml.MappingNode {
			result.hostsStatus = "unsupported"
		} else if len(hosts.Content) > 0 {
			encoded, err := yaml.Marshal(hosts)
			if err != nil {
				return remoteParseResult{}, errRemoteContent
			}
			result.hostsYAML, result.hostsStatus = string(encoded), "available"
		}
	}
	for index, node := range proxies.Content {
		if node.Kind != yaml.MappingNode {
			result.invalid = true
			result.warnings = append(result.warnings, fmt.Sprintf("第 %d 个节点格式无效", index+1))
			continue
		}
		nameNode, typeNode := mappingValue(node, "name"), mappingValue(node, "type")
		if nameNode == nil || typeNode == nil || nameNode.Kind != yaml.ScalarNode || typeNode.Kind != yaml.ScalarNode || !remoteDisplayName(strings.TrimSpace(nameNode.Value)) {
			result.invalid = true
			result.warnings = append(result.warnings, fmt.Sprintf("第 %d 个节点名称或协议无效", index+1))
			continue
		}
		protocol := remoteProtocol(typeNode.Value)
		if protocol == "" {
			result.warnings = append(result.warnings, fmt.Sprintf("第 %d 个节点协议不支持", index+1))
			continue
		}
		if !remoteYAMLHasRequiredFields(node, protocol) {
			result.invalid = true
			result.warnings = append(result.warnings, fmt.Sprintf("第 %d 个节点缺少必要连接字段", index+1))
			continue
		}
		payload, err := yaml.Marshal(node)
		if err != nil {
			return remoteParseResult{}, errRemoteContent
		}
		connectionIdentity, err := remoteYAMLConnectionIdentity(node)
		if err != nil {
			return remoteParseResult{}, errRemoteContent
		}
		name := strings.TrimSpace(nameNode.Value)
		result.nodes = append(result.nodes, remoteParsedNode{
			name: name, originalName: name, protocol: protocol, format: "mihomo", payload: string(payload),
			identity: remoteNodeIdentity(name, connectionIdentity), connectionIdentity: connectionIdentity,
		})
	}
	return finishRemoteParse(result)
}

func remoteYAMLConnectionIdentity(node *yaml.Node) (string, error) {
	var canonical map[string]any
	if err := node.Decode(&canonical); err != nil {
		return "", errRemoteContent
	}
	delete(canonical, "name")
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return "", errRemoteContent
	}
	return remoteDigest(encoded), nil
}

func remoteYAMLHasRequiredFields(node *yaml.Node, protocol string) bool {
	field := func(key string) string {
		value := mappingValue(node, key)
		if value == nil || value.Kind != yaml.ScalarNode || value.Tag == "!!null" {
			return ""
		}
		return strings.TrimSpace(value.Value)
	}
	port, err := strconv.Atoi(field("port"))
	if field("server") == "" || err != nil || port < 1 || port > 65535 {
		return false
	}
	switch protocol {
	case "vless":
		return field("uuid") != ""
	case "ss":
		return field("cipher") != "" && field("password") != ""
	case "trojan", "hysteria2":
		return field("password") != ""
	case "tuic":
		return field("token") != "" || (field("uuid") != "" && field("password") != "")
	default:
		return false
	}
}

func remoteSafeYAML(root *yaml.Node) bool {
	type entry struct {
		node  *yaml.Node
		depth int
	}
	stack := []entry{{node: root}}
	visited := 0
	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		visited++
		node := item.node
		if visited > 200000 || item.depth > 64 || node.Kind == yaml.AliasNode || node.Anchor != "" {
			return false
		}
		switch node.Tag {
		case "", "!!map", "!!seq", "!!str", "!!bool", "!!int", "!!float", "!!null":
		default:
			return false
		}
		if node.Kind == yaml.MappingNode {
			if len(node.Content)%2 != 0 {
				return false
			}
			seen := make(map[string]bool, len(node.Content)/2)
			for i := 0; i < len(node.Content); i += 2 {
				key := node.Content[i]
				if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || seen[key.Value] {
					return false
				}
				seen[key.Value] = true
			}
		}
		for _, child := range node.Content {
			stack = append(stack, entry{node: child, depth: item.depth + 1})
		}
	}
	return true
}

func finishRemoteParse(result remoteParseResult) (remoteParseResult, error) {
	if len(result.nodes) == 0 {
		return result, errRemoteContent
	}
	identities := make(map[string]bool, len(result.nodes))
	unique := make([]remoteParsedNode, 0, len(result.nodes))
	duplicates := 0
	for _, node := range result.nodes {
		if identities[node.identity] {
			duplicates++
			continue
		}
		identities[node.identity] = true
		unique = append(unique, node)
	}
	if duplicates > 0 {
		result.warnings = append(result.warnings, fmt.Sprintf("发现 %d 个完全重复的节点，已保留第一项", duplicates))
	}
	counts := make(map[string]int, len(unique))
	for _, node := range unique {
		counts[node.name]++
	}
	// Reserve non-duplicate names first, so generated names cannot take one.
	used := make(map[string]bool, len(unique))
	for _, node := range unique {
		if counts[node.name] == 1 {
			used[node.name] = true
		}
	}
	indices := make([]int, 0, len(unique))
	for index, node := range unique {
		if counts[node.name] > 1 {
			indices = append(indices, index)
		}
	}
	sort.Slice(indices, func(i, j int) bool {
		left, right := unique[indices[i]], unique[indices[j]]
		if left.name != right.name {
			return left.name < right.name
		}
		return left.identity < right.identity
	})
	for _, index := range indices {
		node := &unique[index]
		for ordinal := 1; ; ordinal++ {
			suffix := " (" + strconv.Itoa(ordinal) + ")"
			base := []rune(node.name)
			if len(base)+len(suffix) > maxNameRunes {
				base = base[:maxNameRunes-len(suffix)]
			}
			candidate := string(base) + suffix
			if !used[candidate] {
				node.name = candidate
				used[candidate] = true
				break
			}
		}
		result.warnings = append(result.warnings, "发现重名节点，已添加序号")
	}
	result.nodes = unique
	return result, nil
}
