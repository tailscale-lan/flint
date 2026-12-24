// Package helper is the privileged side: a small supervisor that runs the core
// with the rights to create the tunnel, and the protocol to talk to it.
//
// The supervisor does not trust its caller. It takes a server and rules,
// checks both and builds the config itself, so nothing the caller sends
// reaches the core as written.
package helper

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/ingest"
	"github.com/oviron/flint/internal/say"
)

// Version says which requests the installed helper understands. Raise it
// whenever the helper or the core it runs has to be reinstalled for the app to
// work: a new rule type, a new server field, a change of this protocol.
const Version = 14

// Operations of Request.Op.
const (
	OpApply  = "apply"
	OpStop   = "stop"
	OpStatus = "status"
	// OpDelay measures a server from inside the running core; with the tunnel
	// off the caller runs the core itself, without privileges.
	OpDelay = "delay"
	// OpClose closes one open connection of the core.
	OpClose = "close"
	// OpExit asks, through the server that runs, what address sites see.
	OpExit = "exit"
	// OpStats reads the traffic counters and the open connections of the core.
	OpStats = "stats"
)

// The measurement of a delay is a connection through the server and a few
// requests for DelayURL over it, timed after the first; DelayTimeout is for
// all of it. See core.Delay. The helper sets both: its caller does not get
// to send the root core wherever it likes.
const (
	DelayURL     = "https://www.gstatic.com/generate_204"
	DelayTimeout = 5 * time.Second
)

// Frames the helper writes to the core: a length, a kind, a body.
const (
	FrameConfig = 'c' // body: the config
	FrameDelay  = 'd' // body: a CoreDelay
	FrameStats  = 's' // no body; the answer carries Stats
	FrameExit   = 'x' // body: a CoreDelay; the answer carries Exit
	FrameClose  = 'k' // body: the ID of a connection
)

// ExitURL is asked through the server for the address the request came from.
// It is Cloudflare's trace page: plain text, no account, and it sees nothing
// but the address of the server.
const ExitURL = "https://www.cloudflare.com/cdn-cgi/trace"

// Exit is where a server lets traffic out.
type Exit struct {
	IP string `json:"ip"`
	// Country is a two-letter code; empty when the service does not know.
	Country string `json:"country,omitempty"`
}

// Stats is the traffic of the core at one moment.
type Stats struct {
	// Up and Down are bytes per second right now; the totals count from the
	// start of the core.
	Up        int64 `json:"up"`
	Down      int64 `json:"down"`
	UpTotal   int64 `json:"upTotal"`
	DownTotal int64 `json:"downTotal"`
	// Connections are the open ones, newest first, at most MaxConnections.
	Connections []Connection `json:"connections"`
	// Open counts all open connections, also those left out of the list.
	Open int `json:"open"`
}

// MaxConnections bounds the list in Stats: an answer has to stay small.
const MaxConnections = 300

// Connection is one open connection as the core sees it.
type Connection struct {
	ID string `json:"id"`
	// Host is the name it goes to, or the address when the name is not known.
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Network string `json:"network"` // tcp or udp
	// Via is where the policy sent it: the server, DIRECT or REJECT.
	Via string `json:"via"`
	// Rule is the rule that decided, as written in the policy.
	Rule     string `json:"rule"`
	Upload   int64  `json:"upload"`
	Download int64  `json:"download"`
	Start    int64  `json:"start"` // unix seconds
}

// CoreDelay asks the core to measure one server.
type CoreDelay struct {
	Proxy     map[string]any `json:"proxy"`
	URL       string         `json:"url"`
	TimeoutMS int            `json:"timeout_ms"`
	// Lang is the language of the answer's error, as Request.Lang.
	Lang string `json:"lang,omitempty"`
}

// CoreReply is the core's answer to a frame, one JSON line.
type CoreReply struct {
	Error string `json:"error,omitempty"`
	Delay int    `json:"delay,omitempty"`
	Stats *Stats `json:"stats,omitempty"`
	Exit  *Exit  `json:"exit,omitempty"`
}

// The ways the core can serve the host, Request.Mode. They differ in what the
// system is told, and in the rights the core runs with.
const (
	// ModeTUN captures the traffic of the whole host through a tunnel device.
	// The core runs as root.
	ModeTUN = "tun"
	// ModeSystem opens the local port and names it as the proxy of the system:
	// programs that follow the system setting go through it.
	ModeSystem = "system"
	// ModeProxy opens the local port and changes nothing else: only programs
	// pointed at the port go through it.
	ModeProxy = "proxy"
)

// Request is one call; a connection carries one request and one response.
type Request struct {
	Op string `json:"op"`
	// Revision orders apply calls: the supervisor refuses one older than what
	// it runs, so a late request cannot undo a newer choice.
	Revision int64         `json:"revision,omitempty"`
	Server   ingest.Server `json:"server,omitempty"`
	Policy   string        `json:"policy,omitempty"`
	Rules    []string      `json:"rules,omitempty"`
	// Mode is how the host is served: ModeTUN, ModeSystem or ModeProxy.
	Mode string `json:"mode,omitempty"`
	// Port is the loopback port for HTTP and SOCKS. The proxy modes need one;
	// with the tunnel it is an extra door, and zero leaves it shut.
	Port int `json:"port,omitempty"`
	// LAN opens the local port to the local network; Auth, when not empty,
	// is the user:password it then asks of everyone but this machine.
	LAN  bool   `json:"lan,omitempty"`
	Auth string `json:"auth,omitempty"`
	// DNS, when not empty, resolves names under the tunnel.
	DNS string `json:"dns,omitempty"`
	// Lang is the language the answer's messages are written in: "ru", "zh-Hans",
	// or anything else for English.
	Lang string `json:"lang,omitempty"`
	// ID names a connection for OpClose.
	ID string `json:"id,omitempty"`
	// Protect asks that nothing go past the core, also when the core dies.
	// With the tunnel that is the full guard; without Protect only IPv6 is
	// closed while the tunnel is up. In the system mode it means the system
	// proxy stays set when the core dies, so that programs stop rather than
	// go out directly.
	Protect bool `json:"protect,omitempty"`
	// OnlyIfRunning asks apply to change a running core and do nothing if
	// nothing is running, so a concurrent stop is never undone.
	OnlyIfRunning bool `json:"onlyIfRunning,omitempty"`
}

// Status is what the supervisor knows to be true right now.
type Status struct {
	// Running: the core process is alive with a config it accepted.
	Running bool `json:"running"`
	// Captured: what the mode promises is in place: the tunnel device is
	// present, or the local port answers. Only this, not Running, means
	// traffic can go through.
	Captured bool   `json:"captured"`
	Mode     string `json:"mode,omitempty"`
	Port     int    `json:"port,omitempty"`
	// LAN: the port is open to the local network, not only to this host.
	LAN      bool      `json:"lan,omitempty"`
	Server   string    `json:"server,omitempty"`
	Policy   string    `json:"policy,omitempty"`
	Revision int64     `json:"revision,omitempty"`
	Since    time.Time `json:"since,omitempty"`
	// Guard is the guard that is on: GuardIPv6, GuardFull or none.
	Guard string `json:"guard,omitempty"`
	// GuardProblem says why the guard that was asked for is not on.
	GuardProblem string `json:"guard_problem,omitempty"`
	// guardErr is what GuardProblem is written from, in the language of the
	// request that asks.
	guardErr error
	// Blocked: the core is gone and what Protect asked for holds: the full
	// guard, so that nothing leaves the host but local traffic, or the system
	// proxy, so that programs which follow it stay offline. It lasts until
	// the core is back or it is turned off.
	Blocked bool `json:"blocked,omitempty"`
	// Version is the Version of the helper that answers; a helper from before
	// versions existed leaves it zero.
	Version int `json:"version,omitempty"`
	// Build is the version of the app the helper was installed from. A new
	// release may change the helper or the core it runs without a new
	// protocol, so a helper of another build is installed again.
	Build string `json:"build,omitempty"`
	// Core is the core that runs, or that the next start runs when none
	// does.
	Core *CoreID `json:"core,omitempty"`
}

// Current says whether the helper that answered is the one this app carries.
func (s Status) Current() bool { return s.Version == Version && s.Build == build.Version }

// Response answers a request. Status is set also when Error is.
type Response struct {
	Error  string `json:"error,omitempty"`
	Status Status `json:"status"`
	// Delay answers OpDelay, in milliseconds.
	Delay int `json:"delay,omitempty"`
	// Stats answers OpStats.
	Stats *Stats `json:"stats,omitempty"`
	// Exit answers OpExit.
	Exit *Exit `json:"exit,omitempty"`
}

// Call sends one request to the supervisor.
func Call(req Request, timeout time.Duration) (Status, error) {
	resp, err := call(req, timeout)
	return resp.Status, err
}

// CloseConnection closes one open connection of the running core.
func CloseConnection(id string) error {
	_, err := call(Request{Op: OpClose, ID: id}, 10*time.Second)
	return err
}

// ReadExit asks where the server that runs lets traffic out.
func ReadExit() (Exit, error) { return ExitOf(ingest.Server{}) }

// ExitOf asks through one server, not the running one, where it lets traffic
// out. It needs a running core to ask from.
func ExitOf(server ingest.Server) (Exit, error) {
	resp, err := call(Request{Op: OpExit, Server: server}, DelayTimeout+10*time.Second)
	if err != nil || resp.Exit == nil {
		return Exit{}, err
	}
	return *resp.Exit, nil
}

// ReadStats reads the traffic of the running core.
func ReadStats() (Stats, error) {
	resp, err := call(Request{Op: OpStats}, 10*time.Second)
	if err != nil || resp.Stats == nil {
		return Stats{}, err
	}
	return *resp.Stats, nil
}

// Delay measures a server through the running core.
func Delay(server ingest.Server) (int, error) {
	resp, err := call(Request{Op: OpDelay, Server: server}, DelayTimeout+10*time.Second)
	return resp.Delay, err
}

// remote sends one request to the installed helper.
func remote(req Request, timeout time.Duration) (Response, error) {
	var resp Response
	req.Lang = say.Language()
	conn, err := dial(3 * time.Second)
	// A helper restarting, as after an upgrade, brings back the tunnel it
	// left: a request waits for it, or an order to stop, or a setting the
	// tunnel takes, would be undone by the tunnel coming back.
	wait := resumeWithin
	if timeout > 0 && timeout < wait {
		wait = timeout
	}
	deadline := time.Now().Add(wait)
	for retryDuringRestore(err) && restoring() && time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		conn, err = dial(3 * time.Second)
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return resp, errNotInstalled
		}
		if errors.Is(err, os.ErrPermission) {
			return resp, say.New("the helper was installed for another user")
		}
		return resp, say.Errorf("the helper does not answer: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return resp, err
	}
	if err := json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&resp); err != nil {
		return resp, say.Errorf("the helper gave no answer: %w", err)
	}
	if resp.Error != "" {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}
