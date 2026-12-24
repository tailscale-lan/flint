// Package ingest turns what the user pastes into servers in mihomo's proxy shape.
package ingest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/oviron/flint/internal/say"
	"sort"
	"strconv"
	"strings"
)

// Server is one outbound: Proxy is an entry of mihomo's `proxies` without `name`.
type Server struct {
	Name  string         `json:"name"`
	Proxy map[string]any `json:"proxy"`
}

const throneLinkPrefix = "throne://add/"

// FromThrone reads what Throne's "copy as link" or its database gives for one
// profile: a throne://add/ link or the outbound JSON itself.
//
// A field this importer does not map is an error, never a silent drop: a
// profile that connects with a setting missing is worse than one that refuses
// to import.
func FromThrone(text string) (Server, error) {
	text = strings.TrimSpace(text)
	raw := []byte(text)
	if len(text) >= len(throneLinkPrefix) && strings.EqualFold(text[:len(throneLinkPrefix)], throneLinkPrefix) {
		payload := strings.TrimRight(text[len(throneLinkPrefix):], "=")
		decoded, err := base64.RawURLEncoding.DecodeString(payload)
		if err != nil {
			// Throne also accepts the standard alphabet here.
			if decoded, err = base64.RawStdEncoding.DecodeString(payload); err != nil {
				return Server{}, say.New("the link payload is not base64")
			}
		}
		raw = decoded
	}
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		return Server{}, say.Errorf("not a Throne profile: %w", err)
	}
	o := newObject("", top)
	name := o.str("tag")
	var proxy map[string]any
	switch {
	case o.has("protocol"):
		if p := o.str("protocol"); p != "vless" {
			return Server{}, say.Errorf("xray protocol %q is not supported", p)
		}
		proxy = xrayVless(o)
	case o.has("type"):
		switch t := o.str("type"); t {
		case "tuic":
			proxy = singTuic(o)
		case "hysteria2":
			proxy = singHysteria2(o)
		default:
			return Server{}, say.Errorf("profile type %q is not supported", t)
		}
	default:
		return Server{}, say.New("not a Throne profile: neither `protocol` nor `type`")
	}
	if err := o.finish(); err != nil {
		return Server{}, err
	}
	if name == "" {
		return Server{}, say.New("the profile has no name (`tag`)")
	}
	return Server{Name: name, Proxy: proxy}, nil
}

// fingerprints maps the uTLS names of the Xray core in the Throne fork to the
// names of the mihomo fork. They differ: Xray's `chrome` is Chrome 155 there,
// mihomo's `chrome` is Chrome 133.
var fingerprints = map[string]string{
	"firefox":          "firefox",
	"hellofirefox_120": "firefox120",
	"chrome":           "chrome155",
}

// carriesMLKEM lists the fingerprints whose ClientHello has the
// X25519MLKEM768 key share, which REALITY keeps only when asked to.
var carriesMLKEM = map[string]bool{"firefox": true, "chrome155": true}

func xrayVless(o *object) map[string]any {
	p := map[string]any{"type": "vless", "udp": true, "packet-encoding": "xudp"}

	s := o.obj("settings")
	if s.has("vnext") {
		if v := s.one("vnext"); v != nil {
			p["server"] = v.str("address")
			p["port"] = v.num("port")
			if u := v.one("users"); u != nil {
				p["uuid"] = u.str("id")
				if flow := u.str("flow"); flow != "" {
					p["flow"] = flow
				}
				if enc := u.str("encryption"); enc != "" && enc != "none" {
					p["encryption"] = enc
				}
				if u.has("level") {
					u.num("level")
				}
				if u.has("email") {
					u.str("email")
				}
			}
		}
	} else {
		p["server"] = s.str("address")
		p["port"] = s.num("port")
		p["uuid"] = s.str("id")
		if flow := s.str("flow"); flow != "" {
			p["flow"] = flow
		}
		if enc := s.str("encryption"); enc != "" && enc != "none" {
			p["encryption"] = enc
		}
	}

	st := o.obj("streamSettings")
	xraySecurity(st, p)

	switch network := st.str("network"); network {
	case "xhttp":
		p["network"] = "xhttp"
		p["xhttp-opts"] = xhttpOpts(st.obj("xhttpSettings"))
	case "grpc":
		p["network"] = "grpc"
		g := st.obj("grpcSettings")
		p["grpc-opts"] = map[string]any{"grpc-service-name": g.str("serviceName")}
		if g.has("authority") {
			if auth := g.str("authority"); auth != "" {
				g.fail("authority", say.New("grpc authority is not supported"))
			}
		}
		if g.has("multiMode") && g.boolean("multiMode") {
			g.fail("multiMode", say.New("grpc multiMode is not supported"))
		}
		if v, ok := g.get("mode"); ok {
			switch m := v.(type) {
			case bool:
				if m {
					g.fail("mode", say.New("grpc multi-mode is not supported"))
				}
			case string:
				if m != "" && m != "gun" {
					g.fail("mode", say.Errorf("grpc mode %q is not supported", m))
				}
			default:
				g.fail("mode", say.New("expected true/false or a mode name"))
			}
		}
	case "ws":
		p["network"] = "ws"
		w := st.obj("wsSettings")
		opts := map[string]any{}
		path := w.str("path")
		if path == "" {
			path = "/"
		}
		opts["path"] = path
		host := w.str("host")
		if w.has("headers") {
			h := w.obj("headers")
			if hh := h.str("Host"); hh != "" {
				if host != "" && host != hh {
					h.fail("Host", say.Errorf("contradicts %q", host))
				}
				host = hh
			}
		}
		if host != "" {
			opts["headers"] = map[string]any{"Host": host}
		}
		p["ws-opts"] = opts
	case "", "raw", "tcp":
		p["network"] = "tcp"
		for _, key := range []string{"rawSettings", "tcpSettings"} {
			if !st.has(key) {
				continue
			}
			raw := st.obj(key)
			if raw.has("header") {
				h := raw.obj("header")
				if ht := h.str("type"); ht != "" && ht != "none" {
					h.fail("type", say.Errorf("tcp header %q is not supported", ht))
				}
			}
		}
	default:
		st.fail("network", say.Errorf("transport %q is not supported", network))
	}

	if o.has("mux") {
		m := o.obj("mux")
		if m.boolean("enabled") {
			m.fail("enabled", say.New("the import does not support Mux.Cool yet"))
		}
		// The other keys of a mux that is off change nothing.
		for key := range m.fields {
			m.read[key] = true
		}
	}
	return p
}

// xraySecurity reads the TLS or REALITY side of streamSettings into p.
func xraySecurity(st *object, p map[string]any) {
	fingerprint := func(t *object, fallback string) string {
		name := t.str("fingerprint")
		if name == "" {
			return fallback
		}
		mapped, ok := mapFingerprint(name)
		if !ok {
			t.fail("fingerprint", say.Errorf("fingerprint %q has no known counterpart in the core", name))
		}
		return mapped
	}
	switch sec := st.str("security"); sec {
	case "reality":
		r := st.obj("realitySettings")
		p["tls"] = true
		p["servername"] = r.str("serverName")
		fp := fingerprint(r, fingerprints["chrome"])
		p["client-fingerprint"] = fp
		key := r.str("password")
		if key == "" && r.has("publicKey") {
			key = r.str("publicKey")
		}
		if key == "" {
			r.fail("publicKey", say.New("a REALITY profile needs the public key"))
		}
		opts := map[string]any{"public-key": key}
		if sid := r.strOrInt("shortId"); sid != "" {
			opts["short-id"] = sid
		}
		if carriesMLKEM[fp] {
			opts["support-x25519mlkem768"] = true
		}
		p["reality-opts"] = opts
		// The path of the first request to the cover site and Xray's debug flag;
		// neither changes the tunnel the core opens.
		if r.has("spiderX") {
			r.str("spiderX")
		}
		if r.has("show") {
			r.boolean("show")
		}
	case "tls":
		t := st.obj("tlsSettings")
		p["tls"] = true
		// Xray's debug flag, as under REALITY.
		if t.has("show") {
			t.boolean("show")
		}
		if sni := t.str("serverName"); sni != "" {
			p["servername"] = sni
		}
		if fp := fingerprint(t, ""); fp != "" {
			p["client-fingerprint"] = fp
		}
		if alpn := t.strs("alpn"); len(alpn) > 0 {
			p["alpn"] = alpn
		}
		if t.has("allowInsecure") && t.boolean("allowInsecure") {
			p["skip-cert-verify"] = true
		}
		if names := t.str("verifyPeerCertByName"); names != "" {
			if strings.Contains(names, ",") {
				t.fail("verifyPeerCertByName", say.New("the core checks the certificate against one name, this profile lists several"))
			}
			p["name-cert-verify"] = names
		}
	case "", "none":
	default:
		st.fail("security", say.Errorf("security %q is not supported", sec))
	}
}

var xhttpExtra = map[string]string{
	"xPaddingBytes":        "x-padding-bytes",
	"xPaddingObfsMode":     "x-padding-obfs-mode",
	"xPaddingKey":          "x-padding-key",
	"xPaddingHeader":       "x-padding-header",
	"xPaddingPlacement":    "x-padding-placement",
	"xPaddingMethod":       "x-padding-method",
	"uplinkHTTPMethod":     "uplink-http-method",
	"uplinkDataPlacement":  "uplink-data-placement",
	"uplinkDataKey":        "uplink-data-key",
	"scMaxEachPostBytes":   "sc-max-each-post-bytes",
	"scMinPostsIntervalMs": "sc-min-posts-interval-ms",
	"noGRPCHeader":         "no-grpc-header",
}

// serverExtra are the keys of extra only the server side of Xray reads. A
// panel writes them into the links it gives out; to a client they mean nothing.
var serverExtra = []string{"scStreamUpServerSecs", "scMaxBufferedPosts", "noSSEHeader", "serverMaxHeaderBytes"}

// paddingDefaults are the keys of extra both legs of a split connection use,
// under the core's names, with what Xray takes for one that is not set.
var paddingDefaults = map[string]any{
	"x-padding-bytes": "100-1000", "x-padding-obfs-mode": false, "x-padding-key": "",
	"x-padding-header": "", "x-padding-placement": "", "x-padding-method": "",
}

// zeroMeansDefault are the keys of extra a zero leaves at Xray's default.
var zeroMeansDefault = rangeKeys

// rangeKeys are the keys of extra the core reads as a number or a range.
var rangeKeys = map[string]bool{"xPaddingBytes": true, "scMaxEachPostBytes": true, "scMinPostsIntervalMs": true}

// isRange says whether a value reads as the core's number or range: n or n-m.
func isRange(v any) bool {
	switch t := v.(type) {
	case int:
		return t >= 0
	case string:
		parts := strings.Split(t, "-")
		if len(parts) > 2 {
			return false
		}
		for _, part := range parts {
			if n, err := strconv.Atoi(strings.TrimSpace(part)); err != nil || n < 0 {
				return false
			}
		}
		return true
	}
	return false
}

func canonicalRange(v any) string {
	switch t := v.(type) {
	case int:
		return strconv.Itoa(t)
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case string:
		parts := strings.Split(t, "-")
		for i, p := range parts {
			if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
				parts[i] = strconv.Itoa(n)
			}
		}
		return strings.Join(parts, "-")
	default:
		return fmt.Sprint(v)
	}
}

// isZero says whether a value of extra is 0, or a range from 0 to 0.
func isZero(v any) bool {
	switch t := v.(type) {
	case int:
		return t == 0
	case float64:
		return t == 0
	case string:
		parts := strings.Split(t, "-")
		if len(parts) > 2 {
			return false
		}
		for _, part := range parts {
			if n, err := strconv.Atoi(strings.TrimSpace(part)); err != nil || n != 0 {
				return false
			}
		}
		return true
	}
	return false
}

var xmuxKeys = map[string]string{
	"maxConcurrency":   "max-concurrency",
	"maxConnections":   "max-connections",
	"cMaxReuseTimes":   "c-max-reuse-times",
	"hMaxRequestTimes": "h-max-request-times",
	"hMaxReusableSecs": "h-max-reusable-secs",
}

func xhttpOpts(x *object) map[string]any {
	opts, _ := xhttpLeg(x, false)
	return opts
}

// xhttpLeg reads xhttpSettings: of the connection, or of the download leg
// alone, which has no download leg of its own. It returns extra too, nil
// when there is none.
func xhttpLeg(x *object, download bool) (map[string]any, *object) {
	opts := map[string]any{}
	path := x.str("path")
	if path == "" {
		path = "/"
	}
	opts["path"] = path
	host, mode := x.str("host"), x.str("mode")

	// Without a pool mihomo opens a connection per session, where Xray applies
	// its xmux defaults; a CDN in front then cuts a long upload. So a profile
	// with no xmux gets Xray's defaults spelled out.
	reuse := map[string]any{
		"max-concurrency":     "16-32",
		"max-connections":     "0",
		"c-max-reuse-times":   "0",
		"h-max-request-times": "600-900",
		"h-max-reusable-secs": "1800-3000",
		"h-keep-alive-period": 0,
	}
	var e *object
	if _, ok := x.get("extra"); ok {
		e = x.obj("extra")
		// Throne repeats host and mode inside extra.
		same := func(key, top string) string {
			if !e.has(key) {
				return top
			}
			v := e.str(key)
			if top != "" && v != top {
				e.fail(key, say.Errorf("extra.%s %q contradicts %q", key, v, top))
			}
			return v
		}
		host, mode = same("host", host), same("mode", mode)
		for from, to := range xhttpExtra {
			if !e.has(from) {
				continue
			}
			if from == "noGRPCHeader" {
				opts[to] = e.boolean(from)
				continue
			}
			v := e.scalar(from)
			if rangeKeys[from] && !isRange(v) {
				e.fail(from, say.New("expected a number or a range like 100-1000"))
				continue
			}
			// Xray reads a zero here as its default; the core refuses it or
			// pads with nothing.
			if zeroMeansDefault[from] && isZero(v) {
				continue
			}
			if rangeKeys[from] {
				v = canonicalRange(v)
			}
			opts[to] = v
		}
		for _, key := range serverExtra {
			if e.has(key) {
				e.scalar(key)
			}
		}
		if e.has("xmux") {
			m := e.obj("xmux")
			// A partly set xmux turns the defaults of its other keys off in
			// Xray; one with nothing but zeros keeps them.
			set := map[string]any{}
			for from, to := range xmuxKeys {
				if !m.has(from) {
					continue
				}
				v := m.scalar(from)
				if !isRange(v) {
					m.fail(from, say.New("expected a number or a range like 100-1000"))
					continue
				}
				set[to] = fmt.Sprint(v)
			}
			if m.has("hKeepAlivePeriod") {
				set["h-keep-alive-period"] = m.num("hKeepAlivePeriod")
			}
			allZero := true
			for _, v := range set {
				allZero = allZero && isZero(v)
			}
			if !allZero {
				reuse = set
			}
		}
	}
	if host != "" {
		opts["host"] = host
	}
	if mode != "" {
		opts["mode"] = mode
	}
	opts["reuse-settings"] = reuse
	if e != nil && !download {
		if v, ok := e.get("downloadSettings"); ok && v != nil {
			if mode == "stream-one" {
				e.fail("downloadSettings", say.New("the mode stream-one has no separate download"))
			}
			opts["download-settings"] = downloadSettings(e.obj("downloadSettings"), opts)
		}
	}
	return opts, e
}

// downloadSettings reads the download leg of a split connection: a server, its
// security and its xhttpSettings, whole in themselves. In Xray the leg takes
// nothing from the upload one, while the core fills in from it whatever is
// not said, so everything is said, the empty and the false too.
func downloadSettings(d *object, upload map[string]any) map[string]any {
	server, port := d.str("address"), d.num("port")
	if server == "" {
		d.fail("address", say.New("is missing"))
	}
	if !validPort(port) {
		d.fail("port", say.Errorf("server port %v is not a port", port))
	}
	switch network := d.str("network"); network {
	case "xhttp", "splithttp":
	default:
		d.fail("network", say.Errorf("transport %q is not supported", network))
	}
	out := map[string]any{
		"tls": false, "servername": server, "client-fingerprint": "", "alpn": []string{},
		"skip-cert-verify": false, "name-cert-verify": "",
		// With no key the core uses no REALITY.
		"reality-opts": map[string]any{"public-key": ""},
	}
	xraySecurity(d, out)
	if out["servername"] == "" {
		out["servername"] = server
	}
	out["server"], out["port"] = server, port

	// "splithttp" is what Xray called XHTTP first.
	settings := "xhttpSettings"
	if !d.has(settings) && d.has("splithttpSettings") {
		settings = "splithttpSettings"
	}
	x := newObject(d.at(settings), map[string]any{})
	if d.has(settings) {
		x = d.obj(settings)
	}
	// The mode, and the keys of extra about posts, are the upload's to
	// decide: Xray does not read them here either.
	leg, _ := xhttpLeg(x, true)
	out["path"], out["reuse-settings"] = leg["path"], leg["reuse-settings"]
	// With no host Xray sends the name of the certificate, else the address;
	// the core would send the upload's.
	out["host"], _ = leg["host"].(string)
	if out["host"] == "" {
		out["host"] = out["servername"]
	}
	// Padding is said only where the legs differ: a core that is not the
	// built-in one knows it for the whole connection alone.
	for key, missing := range paddingDefaults {
		up, down := upload[key], leg[key]
		if up == nil {
			up = missing
		}
		if down == nil {
			down = missing
		}
		if up != down {
			out[key] = down
		}
	}
	return out
}

func singTLS(o *object, p map[string]any) {
	t := o.obj("tls")
	if !t.boolean("enabled") {
		t.fail("enabled", say.New("the profile has TLS turned off"))
	}
	p["sni"] = t.str("server_name")
	if alpn := t.strs("alpn"); len(alpn) > 0 {
		p["alpn"] = alpn
	}
}

func singTuic(o *object) map[string]any {
	p := map[string]any{
		"type":     "tuic",
		"server":   o.str("server"),
		"port":     o.num("server_port"),
		"uuid":     o.str("uuid"),
		"password": o.str("password"),
	}
	if cc := o.str("congestion_control"); cc != "" {
		p["congestion-controller"] = cc
	}
	if mode := o.str("udp_relay_mode"); mode != "" {
		p["udp-relay-mode"] = mode
	}
	singTLS(o, p)
	return p
}

func singHysteria2(o *object) map[string]any {
	p := map[string]any{
		"type":     "hysteria2",
		"server":   o.str("server"),
		"port":     o.num("server_port"),
		"password": o.str("password"),
	}
	singTLS(o, p)
	return p
}

// object reads a JSON object and remembers which keys were read, so that
// finish can refuse the ones nobody asked for.
type object struct {
	path     string
	fields   map[string]any
	read     map[string]bool
	children []*object
	errs     *[]error
}

func newObject(path string, fields map[string]any) *object {
	return &object{path: path, fields: fields, read: map[string]bool{}, errs: &[]error{}}
}

func (o *object) at(key string) string {
	if o.path == "" {
		return key
	}
	return o.path + "." + key
}

func (o *object) fail(key string, message error) {
	*o.errs = append(*o.errs, say.Errorf("%s: %w", o.at(key), message))
}

func (o *object) has(key string) bool {
	_, ok := o.fields[key]
	return ok
}

func (o *object) get(key string) (any, bool) {
	o.read[key] = true
	v, ok := o.fields[key]
	return v, ok && v != nil
}

func (o *object) str(key string) string {
	v, ok := o.get(key)
	if !ok {
		return ""
	}
	s, isString := v.(string)
	if !isString {
		o.fail(key, say.New("expected a string"))
	}
	return s
}

func (o *object) strOrInt(key string) string {
	v, ok := o.get(key)
	if !ok {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == float64(int(t)) {
			return strconv.Itoa(int(t))
		}
	}
	o.fail(key, say.New("expected a string or whole number"))
	return ""
}

func (o *object) num(key string) int {
	v, ok := o.get(key)
	if !ok {
		return 0
	}
	f, isNumber := v.(float64)
	if !isNumber || f != float64(int(f)) {
		o.fail(key, say.New("expected a whole number"))
	}
	return int(f)
}

func (o *object) boolean(key string) bool {
	v, ok := o.get(key)
	if !ok {
		return false
	}
	b, isBool := v.(bool)
	if !isBool {
		o.fail(key, say.New("expected true or false"))
	}
	return b
}

// scalar keeps a string, number or boolean as the profile wrote it.
func (o *object) scalar(key string) any {
	v, _ := o.get(key)
	switch t := v.(type) {
	case string, bool:
		return t
	case float64:
		if t == float64(int(t)) {
			return int(t)
		}
		return t
	}
	o.fail(key, say.New("expected a plain value"))
	return nil
}

func (o *object) strs(key string) []string {
	v, ok := o.get(key)
	if !ok {
		return nil
	}
	list, isList := v.([]any)
	if !isList {
		o.fail(key, say.New("expected a list"))
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, isString := item.(string)
		if !isString {
			o.fail(key, say.New("expected a list of strings"))
			return nil
		}
		out = append(out, s)
	}
	return out
}

func (o *object) obj(key string) *object {
	v, ok := o.get(key)
	fields, isObject := v.(map[string]any)
	if !ok || !isObject {
		o.fail(key, say.New("is missing"))
		fields = map[string]any{}
	}
	child := &object{path: o.at(key), fields: fields, read: map[string]bool{}, errs: o.errs}
	o.children = append(o.children, child)
	return child
}

// one reads a one-element list of objects, as Xray writes vnext and users.
func (o *object) one(key string) *object {
	v, ok := o.get(key)
	list, isList := v.([]any)
	if !ok || !isList {
		o.fail(key, say.New("expected a list"))
		return nil
	}
	if len(list) != 1 {
		o.fail(key, say.New("expected one entry"))
		return nil
	}
	fields, isObject := list[0].(map[string]any)
	if !isObject {
		o.fail(key, say.New("expected a list of objects"))
		return nil
	}
	child := &object{path: o.at(key) + "[0]", fields: fields, read: map[string]bool{}, errs: o.errs}
	o.children = append(o.children, child)
	return child
}

func (o *object) unread(into *[]string) {
	for key := range o.fields {
		if !o.read[key] {
			*into = append(*into, o.at(key))
		}
	}
	for _, child := range o.children {
		child.unread(into)
	}
}

func (o *object) finish() error {
	var unread []string
	o.unread(&unread)
	sort.Strings(unread)
	problems := append([]error{}, *o.errs...)
	if len(unread) > 0 {
		problems = append(problems, say.Errorf("unsupported fields: %s", strings.Join(unread, ", ")))
	}
	return say.Join(problems)
}

// allowed is every key a server may carry: exactly what this package writes.
// The privileged side checks a server against it before the core, which runs
// with the rights to change routes, is given anything.
var allowed = map[string]any{
	"type": nil, "server": nil, "port": nil, "uuid": nil, "password": nil,
	"flow": nil, "encryption": nil, "udp": nil, "packet-encoding": nil,
	"tls": nil, "servername": nil, "sni": nil, "alpn": nil,
	"client-fingerprint": nil, "name-cert-verify": nil, "network": nil,
	"congestion-controller": nil, "udp-relay-mode": nil,
	"cipher": nil, "alterId": nil, "skip-cert-verify": nil, "obfs": nil, "obfs-password": nil,
	"ws-opts": map[string]any{
		"path": nil, "headers": map[string]any{"Host": nil},
		"max-early-data": nil, "early-data-header-name": nil,
	},
	"reality-opts": map[string]any{"public-key": nil, "short-id": nil, "support-x25519mlkem768": nil},
	"grpc-opts":    map[string]any{"grpc-service-name": nil},
	"xhttp-opts": map[string]any{
		"path": nil, "host": nil, "mode": nil,
		"x-padding-bytes": nil, "x-padding-obfs-mode": nil, "x-padding-key": nil,
		"x-padding-header": nil, "x-padding-placement": nil, "x-padding-method": nil,
		"uplink-http-method": nil, "uplink-data-placement": nil, "uplink-data-key": nil,
		"sc-max-each-post-bytes": nil, "sc-min-posts-interval-ms": nil, "no-grpc-header": nil,
		"reuse-settings": map[string]any{
			"max-concurrency": nil, "max-connections": nil, "c-max-reuse-times": nil,
			"h-max-request-times": nil, "h-max-reusable-secs": nil, "h-keep-alive-period": nil,
		},
		"download-settings": map[string]any{
			"server": nil, "port": nil, "tls": nil, "servername": nil, "alpn": nil,
			"client-fingerprint": nil, "skip-cert-verify": nil, "name-cert-verify": nil,
			"reality-opts": map[string]any{"public-key": nil, "short-id": nil, "support-x25519mlkem768": nil},
			"path":         nil, "host": nil,
			"x-padding-bytes": nil, "x-padding-obfs-mode": nil, "x-padding-key": nil,
			"x-padding-header": nil, "x-padding-placement": nil, "x-padding-method": nil,
			"reuse-settings": map[string]any{
				"max-concurrency": nil, "max-connections": nil, "c-max-reuse-times": nil,
				"h-max-request-times": nil, "h-max-reusable-secs": nil, "h-keep-alive-period": nil,
			},
		},
	},
}

var serverTypes = map[string]bool{"vless": true, "tuic": true, "hysteria2": true, "trojan": true, "ss": true, "vmess": true}

// Check refuses a server that is not in the shape this package produces.
func Check(s Server) error {
	if s.Name == "" {
		return say.New("the server has no name")
	}
	if t, _ := s.Proxy["type"].(string); !serverTypes[t] {
		return say.Errorf("server type %q is not allowed", s.Proxy["type"])
	}
	if host, _ := s.Proxy["server"].(string); host == "" {
		return say.New("the server has no address")
	}
	if !validPort(s.Proxy["port"]) {
		return say.Errorf("server port %v is not a port", s.Proxy["port"])
	}
	if opts, ok := s.Proxy["xhttp-opts"].(map[string]any); ok {
		if leg, ok := opts["download-settings"].(map[string]any); ok && !validPort(leg["port"]) {
			return say.Errorf("server port %v is not a port", leg["port"])
		}
	}
	return checkKeys("", s.Proxy, allowed)
}

// validPort: a whole number from 1 to 65535, as JSON or this package writes it.
func validPort(v any) bool {
	var port float64
	switch p := v.(type) {
	case int:
		port = float64(p)
	case float64:
		port = p
	default:
		return false
	}
	return port >= 1 && port <= 65535 && port == float64(int(port))
}

func checkKeys(path string, got, want map[string]any) error {
	for key, value := range got {
		nested, known := want[key]
		if !known {
			return say.Errorf("server field %q is not allowed", path+key)
		}
		switch v := value.(type) {
		case map[string]any:
			sub, isObject := nested.(map[string]any)
			if !isObject {
				return say.Errorf("server field %q must be a plain value", path+key)
			}
			if err := checkKeys(path+key+".", v, sub); err != nil {
				return err
			}
		case []any:
			for _, item := range v {
				if _, isString := item.(string); !isString {
					return say.Errorf("server field %q must be a list of strings", path+key)
				}
			}
		case []string, string, bool, int, float64:
			if nested != nil {
				return say.Errorf("server field %q must be an object", path+key)
			}
		default:
			return say.Errorf("server field %q has an unexpected value", path+key)
		}
	}
	return nil
}
