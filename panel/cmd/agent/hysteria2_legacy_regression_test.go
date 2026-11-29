package main

import "testing"

func TestLegacyDockerRulesRespectUDPPortRanges(t *testing.T) {
	rules := []hy2HoppingRule{{start: 20000, end: 20100}}
	for _, tc := range []struct {
		rule     string
		conflict bool
	}{
		{`-A DOCKER ! -i docker0 -p udp -m udp --dport 53 -j DNAT`, false},
		{`-A DOCKER -m addrtype --dst-type LOCAL -p udp --dport 53 -j DNAT`, false},
		{`-A DOCKER ! -i docker0 -p udp --dport 20050 -j DNAT`, true},
		{`-A DOCKER -p udp ! --dport 53 -j DNAT`, true},
		{`-A DOCKER -p udp -m set --match-set dynamic dst --dport 53 -j DNAT`, true},
	} {
		if got := checkLegacyNATRules([]byte(tc.rule), rules); (got != nil) != tc.conflict {
			t.Errorf("rule %q: got %v, conflict=%t", tc.rule, got, tc.conflict)
		}
	}
}
