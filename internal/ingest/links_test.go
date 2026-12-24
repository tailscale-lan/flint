package ingest

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/oviron/flint/internal/say"
)

func mustParse(t *testing.T, link string) Server {
	t.Helper()
	s, err := Parse(link)
	if err != nil {
		t.Fatalf("%s: %v", link, err)
	}
	if err := Check(s); err != nil {
		t.Fatalf("the helper would refuse what Parse made of %s: %v", link, err)
	}
	return s
}

func TestVlessLinks(t *testing.T) {
	s := mustParse(t, "vless://11111111-2222-3333-4444-555555555555@a.example:443?type=tcp&security=reality&sni=cover.example&fp=chrome&pbk=KEY&sid=ab12&flow=xtls-rprx-vision&spx=%2F&headerType=none&host=#My%20server")
	want := map[string]any{
		"type": "vless", "udp": true, "packet-encoding": "xudp", "network": "tcp",
		"server": "a.example", "port": 443, "uuid": "11111111-2222-3333-4444-555555555555",
		"flow": "xtls-rprx-vision", "tls": true, "servername": "cover.example", "client-fingerprint": "chrome155",
		"reality-opts": map[string]any{"public-key": "KEY", "short-id": "ab12", "support-x25519mlkem768": true},
	}
	if s.Name != "My server" || !reflect.DeepEqual(s.Proxy, want) {
		t.Fatalf("got %q %#v", s.Name, s.Proxy)
	}

	ws := mustParse(t, "vless://u@b.example:8443?type=ws&security=tls&sni=b.example&path=%2Fws%3Fed%3D2048&host=cdn.example&alpn=h2,http/1.1&allowInsecure=1")
	opts := ws.Proxy["ws-opts"].(map[string]any)
	if ws.Name != "b.example:8443" || opts["path"] != "/ws" || opts["max-early-data"] != 2048 ||
		opts["headers"].(map[string]any)["Host"] != "cdn.example" || ws.Proxy["skip-cert-verify"] != true ||
		!reflect.DeepEqual(ws.Proxy["alpn"], []string{"h2", "http/1.1"}) || ws.Proxy["client-fingerprint"] != nil {
		t.Fatalf("got %#v", ws.Proxy)
	}

	x := mustParse(t, `vless://u@c.example:443?type=xhttp&security=reality&pbk=K&sni=c.example&path=%2Fx&mode=packet-up&extra=%7B%22xmux%22%3A%7B%22maxConcurrency%22%3A%221%22%7D%7D#x`)
	xo := x.Proxy["xhttp-opts"].(map[string]any)
	if xo["path"] != "/x" || xo["mode"] != "packet-up" || !reflect.DeepEqual(xo["reuse-settings"], map[string]any{"max-concurrency": "1"}) {
		t.Fatalf("got %#v", xo)
	}
	for _, fp := range []string{"qq", "360", "randomized"} {
		q := mustParse(t, "vless://u@d.example:443?security=reality&pbk=K&sni=d.example&fp="+fp+"#"+fp)
		if q.Proxy["client-fingerprint"] != fp {
			t.Fatalf("fp=%s: got %#v", fp, q.Proxy["client-fingerprint"])
		}
	}
}

func TestXHTTPAliases(t *testing.T) {
	const base = "vless://u@c.example:443?type=xhttp&security=reality&pbk=K&sni=c.example&path=%2Fx"
	x := mustParse(t, base+"&x_padding_bytes=100-1000&no_grpc_header=1&sc_max_each_post_bytes=1000000&sc_min_posts_interval_ms=30"+
		"&max_concurrency=16-32&max_connections=0&max_reuse_times=0&max_request_times=600-900&max_reusable_secs=1800-3000&keep_alive_period=15#x")
	want := map[string]any{
		"path": "/x", "x-padding-bytes": "100-1000", "no-grpc-header": true,
		"sc-max-each-post-bytes": "1000000", "sc-min-posts-interval-ms": "30",
		"reuse-settings": map[string]any{
			"max-concurrency": "16-32", "max-connections": "0", "c-max-reuse-times": "0",
			"h-max-request-times": "600-900", "h-max-reusable-secs": "1800-3000", "h-keep-alive-period": 15,
		},
	}
	if got := x.Proxy["xhttp-opts"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
	if err := Check(x); err != nil {
		t.Fatal(err)
	}

	// Only padding: the xmux defaults stay.
	p := mustParse(t, base+"&x_padding_bytes=100-1000#p")
	po := p.Proxy["xhttp-opts"].(map[string]any)
	if po["x-padding-bytes"] != "100-1000" || po["reuse-settings"].(map[string]any)["max-concurrency"] != "16-32" {
		t.Fatalf("got %#v", po)
	}

	// An alias that says what extra says is fine; it joins an xmux extra has.
	extra := url.QueryEscape(`{"xPaddingBytes":"100-1000","xmux":{"maxConcurrency":"1"}}`)
	b := mustParse(t, base+"&extra="+extra+"&x_padding_bytes=100-1000&max_connections=4#b")
	bo := b.Proxy["xhttp-opts"].(map[string]any)
	if bo["x-padding-bytes"] != "100-1000" ||
		!reflect.DeepEqual(bo["reuse-settings"], map[string]any{"max-concurrency": "1", "max-connections": "4"}) {
		t.Fatalf("got %#v", bo)
	}

	// JSON writes a number as 1e+06; the same number in the alias agrees.
	n := mustParse(t, base+"&extra="+url.QueryEscape(`{"scMaxEachPostBytes":1000000,"noGRPCHeader":true}`)+"&sc_max_each_post_bytes=1000000&no_grpc_header=true#n")
	if no := n.Proxy["xhttp-opts"].(map[string]any); no["sc-max-each-post-bytes"] != "1000000" || no["no-grpc-header"] != true {
		t.Fatalf("got %#v", no)
	}

	// Zero is Xray's default: no padding of nothing, no post size the core
	// refuses, and xmux with nothing but zeros keeps the defaults.
	z := mustParse(t, base+"&x_padding_bytes=0&sc_max_each_post_bytes=0&sc_min_posts_interval_ms=0-0&keep_alive_period=0&max_connections=0#z")
	zo := z.Proxy["xhttp-opts"].(map[string]any)
	if _, ok := zo["x-padding-bytes"]; ok || zo["sc-max-each-post-bytes"] != nil || zo["sc-min-posts-interval-ms"] != nil ||
		zo["reuse-settings"].(map[string]any)["max-concurrency"] != "16-32" {
		t.Fatalf("got %#v", zo)
	}
	if zz := mustParse(t, base+"&extra="+url.QueryEscape(`{"xPaddingBytes":0}`)+"&x_padding_bytes=0-0&x_padding_bytes=#zz"); zz.Proxy["xhttp-opts"].(map[string]any)["x-padding-bytes"] != nil {
		t.Fatalf("got %#v", zz.Proxy)
	}
	if e := mustParse(t, base+"&extra=null#e"); e.Proxy["xhttp-opts"].(map[string]any)["reuse-settings"].(map[string]any)["max-concurrency"] != "16-32" {
		t.Fatalf("got %#v", e.Proxy)
	}

	// A flag that does not read is said once, not again as a contradiction.
	if _, err := Parse(base + "&extra=" + url.QueryEscape(`{"noGRPCHeader":true}`) + "&no_grpc_header=yes"); err == nil ||
		!strings.Contains(err.Error(), "expected 0 or 1") || strings.Contains(err.Error(), "contradicts") {
		t.Fatalf("got %v", err)
	}

	for link, reason := range map[string]string{
		base + "&extra=" + extra + "&x_padding_bytes=1-2":                  "contradicts extra.xPaddingBytes",
		base + "&extra=" + extra + "&max_concurrency=8":                    "contradicts extra.xmux.maxConcurrency",
		base + "&keep_alive_period=soon":                                   "whole number",
		base + "&no_grpc_header=yes":                                       "expected 0 or 1",
		base + "&extra=%5B%5D&x_padding_bytes=1-2":                         "not a JSON object",
		base + "&x_padding_bytes=1-2&x_padding_bytes=3-4":                  "\"3-4\" contradicts \"1-2\"",
		base + "&x_padding_bytes=&x_padding_bytes=1-2&x_padding_bytes=3-4": "\"3-4\" contradicts \"1-2\"",
		base + "&x_padding_bytes=0-0-0":                                    "xPaddingBytes: expected a number or a range",
		base + "&max_concurrency=8-x":                                      "maxConcurrency: expected a number or a range",
		"trojan://pw@a.example:443?type=xhttp&x_padding_bytes=1-2":         "VLESS only",
	} {
		_, err := Parse(link)
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: got %v, want a refusal that says %q", link, err, reason)
		}
	}
}

func TestOtherLinks(t *testing.T) {
	h := mustParse(t, "hy2://secret@h.example:8443?sni=h.example&insecure=1&obfs=salamander&obfs-password=pw#hy")
	if !reflect.DeepEqual(h.Proxy, map[string]any{
		"type": "hysteria2", "server": "h.example", "port": 8443, "password": "secret",
		"sni": "h.example", "skip-cert-verify": true, "obfs": "salamander", "obfs-password": "pw",
	}) {
		t.Fatalf("got %#v", h.Proxy)
	}
	tu := mustParse(t, "tuic://uuid-1:pass@t.example:443?congestion_control=bbr&udp_relay_mode=native&alpn=h3&sni=t.example#tuic")
	if tu.Proxy["uuid"] != "uuid-1" || tu.Proxy["password"] != "pass" || tu.Proxy["congestion-controller"] != "bbr" || tu.Proxy["udp-relay-mode"] != "native" {
		t.Fatalf("got %#v", tu.Proxy)
	}
	tr := mustParse(t, "trojan://pw@tr.example:443?security=tls&type=grpc&serviceName=svc&sni=tr.example#tr")
	if tr.Proxy["type"] != "trojan" || tr.Proxy["password"] != "pw" || tr.Proxy["sni"] != "tr.example" ||
		tr.Proxy["grpc-opts"].(map[string]any)["grpc-service-name"] != "svc" {
		t.Fatalf("got %#v", tr.Proxy)
	}

	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, link := range []string{
		"ss://" + enc("aes-256-gcm:pw:with:colons") + "@s.example:8388#ss",
		"ss://" + enc("aes-256-gcm:pw:with:colons@s.example:8388") + "#ss",
	} {
		ss := mustParse(t, link)
		if !reflect.DeepEqual(ss.Proxy, map[string]any{"type": "ss", "server": "s.example", "port": 8388, "cipher": "aes-256-gcm", "password": "pw:with:colons", "udp": true}) || ss.Name != "ss" {
			t.Fatalf("%s: got %q %#v", link, ss.Name, ss.Proxy)
		}
	}

	vm := mustParse(t, "vmess://"+base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"vm","add":"v.example","port":"443","id":"uuid-2","aid":0,"scy":"","net":"ws","type":"none","host":"v.example","path":"/p","tls":"tls","sni":""}`)))
	if vm.Name != "vm" || vm.Proxy["port"] != 443 || vm.Proxy["alterId"] != 0 || vm.Proxy["cipher"] != "auto" ||
		vm.Proxy["servername"] != "v.example" || vm.Proxy["ws-opts"].(map[string]any)["path"] != "/p" {
		t.Fatalf("got %#v", vm.Proxy)
	}
}

func TestLinksThatAreRefused(t *testing.T) {
	for link, reason := range map[string]string{
		"vless://u@a.example:443?security=reality&pbk=K&fragment=1,2,3":                                       "fragment",
		"vless://u@a.example:443?security=reality&pbk=K&fp=opera":                                             "fingerprint",
		"vless://u@a.example:443?security=reality":                                                            "public key",
		"vless://u@a.example:443?type=kcp":                                                                    "transport",
		"vless://u@a.example":                                                                                 "host and port",
		"trojan://pw@a.example:443?type=xhttp":                                                                "VLESS only",
		"hysteria2://pw@a.example:443?pinSHA256=abc":                                                          "pinSHA256",
		"ss://YWVzLTI1Ni1nY206cHc@a.example:1?plugin=obfs-local":                                              "plugin",
		"wireguard://key@a.example:51820":                                                                     "not supported",
		"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"add":"a","port":"1","id":"u","net":"kcp"}`)): "transport",
	} {
		_, err := Parse(link)
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: got %v, want a refusal that says %q", link, err, reason)
		}
	}
}

func TestSubscriptionBody(t *testing.T) {
	lines := "vless://u@a.example:443?security=reality&pbk=K#a\nhy2://p@b.example:443#b\n"
	body := base64.StdEncoding.EncodeToString([]byte(lines))
	got, ok := IsSubscriptionBody(body[:20] + "\n" + body[20:])
	if !ok || got != lines {
		t.Fatalf("got %q, %v", got, ok)
	}
	for _, text := range []string{lines, `{"type":"tuic"}`, "throne://add/abc", "just words"} {
		if _, ok := IsSubscriptionBody(text); ok {
			t.Errorf("%q is not a subscription body", text)
		}
	}
}

func TestClashConfig(t *testing.T) {
	servers, refused, n := ParseAll(`mixed-port: 7890
proxies:
  - name: "one"
    type: vless
    server: a.example
    port: 443
    uuid: 11111111-2222-3333-4444-555555555555
    tls: true
    servername: a.example
    network: ws
    ws-opts:
      path: /ws
      headers:
        Host: a.example
  - {name: two, type: ss, server: b.example, port: 8388, cipher: aes-256-gcm, password: pw, udp: true}
  - {name: three, type: ssh, server: c.example, port: 22}
  - {name: four, type: trojan, server: d.example, port: 443, password: pw, dialer-proxy: one}
proxy-groups: []
`)
	if n != 4 || len(servers) != 2 || len(refused) != 2 {
		t.Fatalf("got %d entries, %d servers, %+v", n, len(servers), refused)
	}
	if servers[0].Name != "one" || servers[0].Proxy["port"] != 443 || servers[0].Proxy["name"] != nil ||
		servers[0].Proxy["ws-opts"].(map[string]any)["headers"].(map[string]any)["Host"] != "a.example" {
		t.Fatalf("got %#v", servers[0])
	}
	if refused[0].Entry != 3 || !strings.Contains(refused[0].Reason, "ssh") || refused[1].Entry != 4 || !strings.Contains(refused[1].Reason, "dialer-proxy") {
		t.Fatalf("got %+v", refused)
	}
	// Links stay links.
	if _, _, n := ParseAll("hy2://p@b.example:443#b\n\nvless://u@a.example:443?security=reality&pbk=K#a\n"); n != 2 {
		t.Fatalf("got %d", n)
	}
}

func TestClashConfigEdgeCases(t *testing.T) {
	t.Run("proxies-only YAML", func(t *testing.T) {
		servers, refused, n := ParseAll(`proxies:
  - name: Node A
    type: vless
    server: example.com
    port: 443
    uuid: 11111111-2222-3333-4444-555555555555
`)
		if n != 1 || len(servers) != 1 || len(refused) != 0 {
			t.Fatalf("got %d entries, %d servers, %+v", n, len(servers), refused)
		}
		if servers[0].Name != "Node A" {
			t.Fatalf("got name %q", servers[0].Name)
		}
	})

	t.Run("full Clash YAML with proxy-groups and rules", func(t *testing.T) {
		servers, refused, n := ParseAll(`proxies:
  - name: Node B
    type: ss
    server: example.com
    port: 8388
    cipher: aes-256-gcm
    password: pw
proxy-groups:
  - name: PROXY
    type: select
    proxies: [Node B]
rules:
  - MATCH,PROXY
`)
		if n != 1 || len(servers) != 1 || len(refused) != 0 {
			t.Fatalf("got %d entries, %d servers, %+v", n, len(servers), refused)
		}
	})

	t.Run("empty proxies list", func(t *testing.T) {
		servers, refused, n := ParseAll("proxies: []\n")
		if n != 0 || len(servers) != 0 || len(refused) != 0 {
			t.Fatalf("got %d entries, %d servers, %+v", n, len(servers), refused)
		}
	})

	t.Run("invalid YAML under proxies", func(t *testing.T) {
		servers, refused, n := ParseAll("proxies:\n  - [broken\n")
		if n == 0 || len(servers) != 0 || len(refused) == 0 {
			t.Fatalf("expected refusals for invalid YAML, got n=%d servers=%d refused=%+v", n, len(servers), refused)
		}
	})
}

func TestCipherWarning(t *testing.T) {
	weak := []map[string]any{
		{"type": "ss", "cipher": "aes-128-gcm"},
		{"type": "ss", "cipher": "aes-128-cfb"},
		{"type": "ss", "cipher": "2022-blake3-aes-128-gcm"},
		{"type": "ss", "cipher": "rc4-md5"},
		{"type": "ss", "cipher": "chacha20-ietf"},
		{"type": "vmess", "cipher": "auto"},
		{"type": "vmess", "cipher": "aes-128-gcm"},
		{"type": "vmess", "cipher": "none"},
		{"type": "vmess", "cipher": "zero"},
		{"type": "vmess", "cipher": ""},
	}
	for _, p := range weak {
		if w := CipherWarning(p); w == "" {
			t.Errorf("expected warning for %v", p)
		}
	}
	strong := []map[string]any{
		{"type": "ss", "cipher": "aes-256-gcm"},
		{"type": "ss", "cipher": "aes-256-gcm-siv"},
		{"type": "ss", "cipher": "2022-blake3-aes-256-gcm"},
		{"type": "ss", "cipher": "chacha20-ietf-poly1305"},
		{"type": "vmess", "cipher": "chacha20-poly1305"},
		{"type": "vless"},
	}
	for _, p := range strong {
		if w := CipherWarning(p); w != "" {
			t.Errorf("unexpected warning for %v: %s", p, w)
		}
	}
}

// A refusal reads in the language of the app, field by field.
func TestRefusalInRussian(t *testing.T) {
	say.SetLanguage("ru")
	defer say.SetLanguage("")
	_, refused, _ := ParseAll("vless://11111111-2222-3333-4444-555555555555@example.com:443?type=quic&foo=1#x")
	if len(refused) != 1 {
		t.Fatalf("refused: %v", refused)
	}
	reason := refused[0].Reason
	if !strings.Contains(reason, "транспорт «quic» не поддерживается") || !strings.Contains(reason, "неподдерживаемые параметры: foo") {
		t.Fatalf("reason: %s", reason)
	}
}

// splitLink is a link whose download goes through a server of its own, with
// the fields panels write.
func splitLink(security, download string) string {
	return "vless://u@up.example:443?type=xhttp&path=%2Fup&host=up-host.example&mode=auto&" + security + "&extra=" +
		url.QueryEscape(`{"noGRPCHeader":false,"xPaddingBytes":"100-1000","scMaxEachPostBytes":1000000,"scMinPostsIntervalMs":30,"scStreamUpServerSecs":"20-80","downloadSettings":`+download+`}`) + "#split"
}

func TestXHTTPDownloadSettings(t *testing.T) {
	pool := map[string]any{
		"max-concurrency": "16-32", "max-connections": "0", "c-max-reuse-times": "0",
		"h-max-request-times": "600-900", "h-max-reusable-secs": "1800-3000", "h-keep-alive-period": 0,
	}
	leg := func(link string) map[string]any {
		t.Helper()
		s := mustParse(t, link)
		// The helper takes it as it comes over its socket.
		raw, _ := json.Marshal(s)
		var back Server
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Fatal(err)
		}
		if err := Check(back); err != nil {
			t.Fatal(err)
		}
		return s.Proxy["xhttp-opts"].(map[string]any)["download-settings"].(map[string]any)
	}
	const upTLS = "security=tls&sni=up-sni.example&fp=firefox&alpn=h2"
	got := leg(splitLink(upTLS, `{"address":"down.example","port":8443,"network":"xhttp","security":"tls","tlsSettings":{"alpn":["h2"],"show":false,"serverName":"down-sni.example","fingerprint":"chrome","allowInsecure":false},"xhttpSettings":{"path":"/down"}}`))
	want := map[string]any{
		"server": "down.example", "port": 8443, "tls": true, "servername": "down-sni.example",
		"client-fingerprint": "chrome155", "alpn": []string{"h2"}, "skip-cert-verify": false, "name-cert-verify": "",
		"reality-opts": map[string]any{"public-key": ""},
		// No host said: the name of its own certificate, not the upload's host.
		"path": "/down", "host": "down-sni.example", "reuse-settings": pool,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	// Nothing of a REALITY upload is left to a leg with no security.
	got = leg(splitLink("security=reality&pbk=K&sni=up-sni.example&fp=chrome", `{"address":"down.example","port":80,"network":"xhttp","security":"none","xhttpSettings":{"path":"/d","host":"h.example","extra":{"xPaddingBytes":"5-9"}}}`))
	if got["tls"] != false || got["client-fingerprint"] != "" || got["reality-opts"].(map[string]any)["public-key"] != "" || got["servername"] != "down.example" || got["host"] != "h.example" || got["x-padding-bytes"] != "5-9" {
		t.Errorf("no security: %v", got)
	}
	for download, wantErr := range map[string]string{
		`{"port":443,"network":"xhttp"}`:                                                                         "address",
		`{"address":"a.example","network":"xhttp"}`:                                                              "port",
		`{"address":"a.example","port":443,"network":"ws"}`:                                                      "transport",
		`{"address":"a.example","port":443,"network":"xhttp","sockopt":{"mark":1}}`:                              "sockopt",
		`{"address":"a.example","port":443,"network":"xhttp","xhttpSettings":{"extra":{"downloadSettings":{}}}}`: "downloadSettings",
	} {
		if _, err := Parse(splitLink(upTLS, download)); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("%s: %v, want an error with %q", download, err, wantErr)
		}
	}
	one := strings.Replace(splitLink(upTLS, `{"address":"a.example","port":443,"network":"xhttp"}`), "mode=auto", "mode=stream-one", 1)
	if _, err := Parse(one); err == nil || !strings.Contains(err.Error(), "stream-one") {
		t.Errorf("stream-one: %v", err)
	}
}
