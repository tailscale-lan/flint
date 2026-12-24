package policy

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParseNormalisesRules(t *testing.T) {
	p, err := Parse("mine", `
# work
domain-suffix, Example.COM , direct
IP-CIDR,10.1.2.3/8,DIRECT   # masked to the network
DOMAIN-KEYWORD,ads,REJECT
MATCH,PROXY
`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"DOMAIN-SUFFIX,example.com,DIRECT",
		"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
		"DOMAIN-KEYWORD,ads,REJECT",
		"MATCH,PROXY",
	}
	if !reflect.DeepEqual(p.Rules, want) {
		t.Fatalf("got %#v", p.Rules)
	}
}

func TestErrorsNameTheLine(t *testing.T) {
	for text, part := range map[string]string{
		"":                                     "empty",
		"DOMAIN,a.example,PROXY\n":             "line 1: the last rule must be MATCH",
		"MATCH,PROXY\nDOMAIN,a,DIRECT\n":       "line 2: a rule after MATCH",
		"\nDOMAIN,a.example,vpn\nMATCH,PROXY":  "line 2: unknown destination",
		"SCRIPT,x,DIRECT\nMATCH,PROXY":         "line 1: rule type \"SCRIPT\" is not supported",
		"GEOSITE,../etc,DIRECT\nMATCH,PROXY":   "line 1: GEOSITE takes the name of a list",
		"GEOIP,ru,DIRECT,extra\nMATCH,PROXY":   "line 1: GEOIP takes the name of a list",
		"IP-CIDR,fc00::/7,DIRECT\nMATCH,PROXY": "line 1: fc00::/7 does not fit IP-CIDR",
		"IP-CIDR,10.0.0.0,DIRECT\nMATCH,PROXY": "line 1: \"10.0.0.0\" is not a network",
	} {
		_, err := Parse("p", text)
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("%q: want an error mentioning %q, got %v", text, part, err)
		}
	}
}

func TestBuiltinsParse(t *testing.T) {
	for _, name := range BuiltinNames() {
		p, ok := Builtin(name)
		if !ok || p.Rules[len(p.Rules)-1] != "MATCH,PROXY" {
			t.Errorf("built-in %q: %v %v", name, ok, p.Rules)
		}
	}
}

func TestCheckAcceptsOnlyWhatParseProduces(t *testing.T) {
	for _, name := range BuiltinNames() {
		p, _ := Builtin(name)
		if err := Check(p.Rules); err != nil {
			t.Errorf("built-in %q does not pass its own check: %v", name, err)
		}
	}
	for _, rules := range [][]string{
		{"MATCH,DIRECT", "MATCH,PROXY"},
		{"DOMAIN,Example.com,DIRECT", "MATCH,PROXY"}, // not lower case: not canonical
		{"IP-CIDR,10.0.0.0/8,DIRECT", "MATCH,PROXY"}, // no-resolve missing
		{"SCRIPT,x,PROXY", "MATCH,PROXY"},
		{"MATCH,PROXY\nMATCH,DIRECT"},
		{},
	} {
		if err := Check(rules); err == nil {
			t.Errorf("%q must be refused", rules)
		}
	}
}

func TestListRules(t *testing.T) {
	p, err := Parse("mine", "GEOSITE,Category-RU,direct\nGEOIP,ru,DIRECT\nMATCH,PROXY\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"GEOSITE,category-ru,DIRECT", "GEOIP,ru,DIRECT", "MATCH,PROXY"}
	if !reflect.DeepEqual(p.Rules, want) {
		t.Fatalf("got %#v", p.Rules)
	}
	if err := Check(p.Rules); err != nil {
		t.Fatal(err)
	}
}

func TestCountries(t *testing.T) {
	want := []string{"all", "lan-direct", "ae-direct", "by-direct", "cn-direct", "cu-direct", "ir-direct", "ru-direct", "sa-direct", "tr-direct", "vn-direct"}
	if got := BuiltinNames(); !slices.Equal(got, want) {
		t.Fatalf("BuiltinNames() = %v", got)
	}
	for _, name := range want[2:] {
		p, _ := Builtin(name)
		code := strings.TrimSuffix(name, "-direct")
		for _, rule := range []string{"DOMAIN-SUFFIX," + code + ",DIRECT", "GEOIP," + code + ",DIRECT", "IP-CIDR,10.0.0.0/8,DIRECT,no-resolve"} {
			if !slices.Contains(p.Rules, rule) {
				t.Errorf("%s has no %s", name, rule)
			}
		}
		if last := p.Rules[len(p.Rules)-1]; last != "MATCH,PROXY" {
			t.Errorf("%s: the rest goes %s", name, last)
		}
		// The helper takes only rules in canonical form, and the editor
		// opens a copy of the policy as lists.
		if err := Check(p.Rules); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, ok := ListsOf(p.Rules); !ok {
			t.Errorf("%s does not read as lists", name)
		}
	}
	for name, site := range map[string]string{"cn-direct": "steamserver.net", "ir-direct": "arvancdn.com", "ru-direct": "yandexwebcache.org"} {
		if p, _ := Builtin(name); !slices.Contains(p.Rules, "DOMAIN-SUFFIX,"+site+",DIRECT") {
			t.Errorf("%s has no %s", name, site)
		}
	}
}
