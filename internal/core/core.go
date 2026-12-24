// Package core runs mihomo inside this process.
package core

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/metacubex/mihomo/adapter"
	tlsC "github.com/metacubex/mihomo/component/tls"
	mconfig "github.com/metacubex/mihomo/config"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/hub/executor"
	"github.com/metacubex/mihomo/log"
	"github.com/metacubex/mihomo/tunnel/statistic"

	"github.com/oviron/flint/internal/compile"
	"github.com/oviron/flint/internal/cores"
	"github.com/oviron/flint/internal/helper"
	"github.com/oviron/flint/internal/say"
)

var mu sync.Mutex

// Apply starts the core with this config, or moves a running core to it.
// A config the core refuses leaves the running one in place.
func Apply(homeDir string, config []byte) error {
	mu.Lock()
	defer mu.Unlock()
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return err
	}
	C.SetHomeDir(homeDir)
	raw, err := mconfig.UnmarshalRawConfig(config)
	if err != nil {
		return say.Errorf("the core refused the config: %w", err)
	}
	for _, proxy := range raw.Proxy {
		adaptFingerprint(proxy)
	}
	parsed, err := mconfig.ParseRawConfig(raw)
	if err != nil {
		return say.Errorf("the core refused the config: %w", err)
	}
	executor.ApplyConfig(parsed, true)
	return nil
}

// adaptFingerprint lets a core of another line run what Flint's import
// writes for the built-in one. The import names the fork's fingerprints,
// such as chrome155 where a server asked for chrome; a core whose mihomo
// lacks the name gets the one it was made from, chrome, and says so in its
// log. A name with no such counterpart is left for the core to refuse.
func adaptFingerprint(proxy map[string]any) {
	// The download leg of XHTTP names a fingerprint of its own.
	if opts, ok := proxy["xhttp-opts"].(map[string]any); ok {
		if leg, ok := opts["download-settings"].(map[string]any); ok {
			adaptName(leg, proxy["name"])
			warnPadding(leg, proxy["name"])
		}
	}
	adaptName(proxy, proxy["name"])
}

// warnPadding says in the log that this core pads the download leg as the
// upload one where the server asked for another padding: only the full line
// tells them apart.
func warnPadding(leg map[string]any, server any) {
	if cores.Self().Line == cores.Full {
		return
	}
	for key := range leg {
		if strings.HasPrefix(key, "x-padding-") {
			log.Warnln("[Flint] this core has no separate padding for the download of %v; choose the full core", server)
			return
		}
	}
}

func adaptName(proxy map[string]any, server any) {
	name, _ := proxy["client-fingerprint"].(string)
	if name == "" || name == "none" || knownFingerprint(name) {
		return
	}
	base := strings.TrimRight(name, "0123456789")
	if base != name && knownFingerprint(base) {
		proxy["client-fingerprint"] = base
		log.Warnln("[Flint] this core has no fingerprint %s; %v uses %s", name, server, base)
	}
}

func knownFingerprint(name string) bool {
	_, ok := tlsC.GetFingerprint(name)
	return ok
}

// Stop closes the listeners and connections of the core.
func Stop() {
	mu.Lock()
	defer mu.Unlock()
	executor.Shutdown()
}

// delaySamples is how many round trips a measurement times.
const delaySamples = 3

// Delay measures a server: it opens a connection to the URL through it, makes
// one request to pay for the handshakes, then times a few more over the same
// connection and gives the middle one, in milliseconds. That is one round
// trip to a site through the server, which is what people mean by its ping.
//
// The number is always a measurement. A server that answered the first
// request and not the ones that are timed has no number: it failed.
// It needs no running config, and it leaves a running one alone.
func Delay(proxy map[string]any, rawURL string, timeout time.Duration) (int, error) {
	link, err := through(proxy, rawURL, timeout)
	if err != nil {
		return 0, err
	}
	defer link.close()
	request := func() (time.Duration, error) {
		start := time.Now()
		resp, err := link.do(http.MethodHead)
		if err != nil {
			return 0, err
		}
		_ = resp.Body.Close()
		return time.Since(start), nil
	}
	if _, err := request(); err != nil {
		return 0, link.fail(err)
	}
	samples := make([]time.Duration, 0, delaySamples)
	for range delaySamples {
		took, err := request()
		if err != nil {
			return 0, link.fail(err)
		}
		samples = append(samples, took)
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	return max(int(samples[len(samples)/2]/time.Millisecond), 1), nil
}

// Exit asks a service on the far side of a server where the request came
// from: the address sites see and its country. The request goes through the
// server whatever the routing policy says, so the answer is about the server.
func Exit(proxy map[string]any, rawURL string, timeout time.Duration) (helper.Exit, error) {
	link, err := through(proxy, rawURL, timeout)
	if err != nil {
		return helper.Exit{}, err
	}
	defer link.close()
	resp, err := link.do(http.MethodGet)
	if err != nil {
		return helper.Exit{}, link.fail(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if err != nil {
		return helper.Exit{}, link.fail(err)
	}
	exit, ok := parseTrace(string(body))
	if resp.StatusCode != http.StatusOK || !ok {
		return helper.Exit{}, say.Errorf("the service did not say the address (status %d)", resp.StatusCode)
	}
	return exit, nil
}

// parseTrace reads the key=value lines of Cloudflare's trace page.
func parseTrace(body string) (helper.Exit, bool) {
	var exit helper.Exit
	for _, line := range strings.Split(body, "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "ip":
			if addr, err := netip.ParseAddr(value); err == nil {
				exit.IP = addr.String()
			}
		case "loc":
			// A two-letter country code; XX and T1 mean it is not known.
			if len(value) == 2 && value != "XX" && value != "T1" {
				exit.Country = strings.ToUpper(value)
			}
		}
	}
	return exit, exit.IP != ""
}

// link is one connection to the host of a URL through a server, and requests
// over it.
type link struct {
	client http.Client
	url    string
	ctx    context.Context
	close  func()
	wait   time.Duration
}

func (l *link) do(method string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(l.ctx, method, l.url, nil)
	if err != nil {
		return nil, err
	}
	return l.client.Do(req)
}

// fail says "no answer" for an error that is the deadline passing.
func (l *link) fail(err error) error {
	if l.ctx.Err() != nil {
		return say.Errorf("no answer in %d ms", l.wait.Milliseconds())
	}
	return err
}

func parseProxy(proxy map[string]any) (C.ProxyAdapter, error) {
	adaptFingerprint(proxy)
	normalized, _ := compile.NormalizeNumbers(proxy).(map[string]any)
	p, err := adapter.ParseProxy(normalized)
	if err != nil {
		return nil, say.Errorf("the core refused the server: %w", err)
	}
	return p, nil
}

func through(proxy map[string]any, rawURL string, timeout time.Duration) (*link, error) {
	p, err := parseProxy(proxy)
	if err != nil {
		return nil, err
	}
	target, err := url.Parse(rawURL)
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	port := target.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[target.Scheme]
	}
	var destination C.Metadata
	if err := destination.SetRemoteAddress(net.JoinHostPort(target.Hostname(), port)); err != nil {
		_ = p.Close()
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	l := &link{url: rawURL, ctx: ctx, wait: timeout}
	conn, err := p.DialContext(ctx, &destination)
	if err != nil {
		err = l.fail(err)
		cancel()
		_ = p.Close()
		return nil, err
	}
	// One connection for every request: a second dial would measure another
	// handshake, not a round trip.
	dialed := false
	l.client = http.Client{
		Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				if dialed {
					return nil, say.New("the connection to the server closed between requests")
				}
				dialed = true
				return conn, nil
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	l.close = func() {
		l.client.CloseIdleConnections()
		_ = conn.Close()
		cancel()
		_ = p.Close()
	}
	return l, nil
}

// Stats reads the traffic counters and the open connections.
func Stats() helper.Stats {
	manager := statistic.DefaultManager
	stats := helper.Stats{Connections: []helper.Connection{}}
	stats.Up, stats.Down = manager.Now()
	stats.UpTotal, stats.DownTotal = manager.Total()
	manager.Range(func(tracker statistic.Tracker) bool {
		info := tracker.Info()
		meta := info.Metadata
		if meta == nil {
			return true
		}
		host := meta.Host
		if host == "" {
			host = meta.DstIP.String()
		}
		via := ""
		if len(info.Chain) > 0 {
			// The chain runs from the outbound that carries the connection up
			// to the group the rule named.
			via = info.Chain[0]
		}
		rule := info.Rule
		if info.RulePayload != "" {
			rule += "," + info.RulePayload
		}
		stats.Connections = append(stats.Connections, helper.Connection{
			ID:       info.UUID.String(),
			Host:     host,
			Port:     int(meta.DstPort),
			Network:  meta.NetWork.String(),
			Via:      via,
			Rule:     rule,
			Upload:   info.UploadTotal.Load(),
			Download: info.DownloadTotal.Load(),
			Start:    info.Start.Unix(),
		})
		return true
	})
	stats.Open = len(stats.Connections)
	sort.Slice(stats.Connections, func(i, j int) bool {
		a, b := stats.Connections[i], stats.Connections[j]
		if a.Start != b.Start {
			return a.Start > b.Start
		}
		return a.ID < b.ID
	})
	if len(stats.Connections) > helper.MaxConnections {
		stats.Connections = stats.Connections[:helper.MaxConnections]
	}
	return stats
}

// Close closes one open connection, and says whether it was there.
func Close(id string) bool {
	tracker := statistic.DefaultManager.Get(id)
	if tracker == nil {
		return false
	}
	_ = tracker.Close()
	return true
}
