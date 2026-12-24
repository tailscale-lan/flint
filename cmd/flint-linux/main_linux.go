// Flint for Linux: the process that stays while the person is signed in. It
// holds the engine and the model, keeps the icon in the panel, and starts the
// window, a program of its own, when it is asked for; the window lives only
// while it is open. It links no toolkit, so it stays light.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/oviron/flint/internal/agent"
	"github.com/oviron/flint/internal/app"
	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/helper"
	"github.com/oviron/flint/internal/model"
	"github.com/oviron/flint/internal/say"
	"github.com/oviron/flint/internal/store"
	"github.com/oviron/flint/internal/telemetry/crash"
	"github.com/oviron/flint/l10n"
)

// appID names the app to the desktop: its .desktop file, icon and window.
var appID = build.AppID()

type host struct {
	lang string
	// exe is the program, in dir; self is the file it was when it started.
	exe      string
	self     os.FileInfo
	dir      string
	socket   string
	listener net.Listener
	model    *model.Model
	agent    *agent.Agent
	tray     *tray

	mu     sync.Mutex
	window *os.Process
	// windowGone is closed when the window's process has ended.
	windowGone chan struct{}
	// later is what was asked of a window that is starting and has not
	// connected yet; it is told when it does.
	later   *activation
	closing bool
	// startup is the token the desktop gave this start to bring a window
	// forward with; it is good for the first window only.
	startup string
	// on: the connection was on, or blocked as its mode promised, when what
	// its mode needs was last there to say so.
	on atomic.Bool

	quitting sync.Once
}

type activation struct{ page, token string }

func main() {
	background := flag.Bool("background", false, "start in the panel, without the window")
	page := flag.String("page", "", "the page to open: servers, routing, connections, log or settings")
	flag.Parse()
	// A package manager tells the Flints it upgraded or removed; caught
	// before anything else, as the signal would end the process otherwise.
	packaged := make(chan os.Signal, 1)
	signal.Notify(packaged, syscall.SIGUSR1)

	lang := language()
	say.SetLanguage(lang)
	exe, err := os.Executable()
	if err != nil {
		fail(lang, err)
	}
	h := &host{lang: lang, exe: exe, dir: filepath.Dir(exe), startup: startupToken()}
	// What runs is this file; a package upgrade puts another in its place.
	h.self, _ = os.Stat(exe)
	// One Flint per person: a second start brings up the first. One that
	// is quitting no longer listens; it is waited for, and this start
	// takes its place.
	var listener net.Listener
	var socket string
	for deadline := time.Now().Add(75 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		listener, socket, err = claim()
		var running *runningError
		if !errors.As(err, &running) {
			break
		}
		action := agentAction(*background, *page, h.startup)
		if err = passOn(socket, h.dir, action); err == nil {
			return
		}
		if !errors.Is(err, errNotListening) || time.Now().After(deadline) {
			fail(lang, err)
		}
	}
	if err != nil {
		fail(lang, err)
	}
	h.listener, h.socket = listener, socket
	// Signing out ends the session's processes with SIGTERM, and its bus
	// with them: either ends the app as Quit does, so the system proxy is
	// put back while the session can still be changed. Caught from the
	// start: the model may turn the tunnel on before the icon is up.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	// The local port and the system proxy run here; the helper is for the
	// tunnel alone. Should this fail, every mode goes to the helper.
	if st, err := store.Open(); err == nil {
		_ = helper.RunLocal(filepath.Join(h.dir, app.CoreName), st.CoreDir())
	}
	h.model = model.New(lang)
	h.agent = &agent.Agent{
		Model:         h.model,
		App:           h.app,
		Open:          h.openToken,
		InstallHelper: h.installHelper,
		RemoveHelper:  h.removeHelper,
		SetLogin:      h.setLogin,
		Quit:          h.quit,
		Hello:         h.hello,
	}
	go func() {
		<-signals
		h.quit()
	}()
	go func() {
		for range packaged {
			h.packageChanged()
		}
	}()
	h.agent.StartTelemetry(lang)
	h.agent.StartCores(h.dir)
	h.model.OnChange(h.keepOn)
	// The host connects by itself, not the model, which tries once: started
	// again after an upgrade, what was on before decides; otherwise the
	// setting to connect at start. The resume is in the environment, not a
	// flag: a version that does not know it still starts.
	h.model.NoAutoConnect = true
	if resume := os.Getenv(resumeEnv); resume != "" {
		os.Unsetenv(resumeEnv)
		if resume == "on" {
			h.reconnect()
		}
	} else {
		h.connectAtStart()
	}
	h.startUpdater()
	go h.agent.Serve(listener)
	h.model.Start()
	t := startTray(h)
	h.mu.Lock()
	h.tray = t
	h.mu.Unlock()
	if !*background {
		go h.open(*page)
	}
	<-t.gone()
	h.quit()
}

// startupToken takes the token the desktop gave this start to bring a
// window forward with, so that no later window reuses it.
func startupToken() string {
	token := os.Getenv("XDG_ACTIVATION_TOKEN")
	if token == "" {
		token = os.Getenv("DESKTOP_STARTUP_ID")
	}
	os.Unsetenv("XDG_ACTIVATION_TOKEN")
	os.Unsetenv("DESKTOP_STARTUP_ID")
	return token
}

// language is the language of the session, if the app speaks it.
func language() string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANGUAGE", "LANG"} {
		if v := os.Getenv(name); v != "" {
			if name == "LANGUAGE" {
				v, _, _ = strings.Cut(v, ":")
			}
			if v == "" {
				continue
			}
			return l10n.Locale(v)
		}
	}
	return "en"
}

func agentAction(background bool, page, token string) agent.Message {
	if background {
		return agent.Message{Action: "refresh"}
	}
	return agent.Message{Action: "open", Page: page, Token: token}
}

// fail says why Flint cannot start, where the person sees it, and exits.
func fail(lang string, err error) {
	alert(say.In(lang, err))
	os.Exit(1)
}

// open shows the window, starting it if it is not running.
func (h *host) open(page string) { h.openToken(page, "") }

// errQuitting: this Flint takes no more requests.
var errQuitting = errors.New("Flint is quitting")

// openToken is open for a start that brought a startup token, with which the
// window may come forward; the host's own token serves its first window.
func (h *host) openToken(page, token string) error {
	h.mu.Lock()
	if h.closing {
		h.mu.Unlock()
		return errQuitting
	}
	if token == "" {
		token, h.startup = h.startup, ""
	}
	h.mu.Unlock()
	if h.agent.Activate(page, token) {
		h.mu.Lock()
		// Newer than what waited for the window to connect.
		h.later = nil
		h.mu.Unlock()
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return errQuitting
	}
	// Started and not yet connected: it shows itself when it is, and is
	// told then what was asked since.
	if h.window != nil {
		h.later = &activation{page, token}
		return nil
	}
	args := []string{"--socket", h.socket}
	// The window keeps its own settings beside the engine's.
	if dir, err := store.Dir(); err == nil {
		args = append(args, "--data", dir)
	}
	if page != "" {
		args = append(args, "--page", page)
	}
	cmd := exec.Command(filepath.Join(h.dir, "flint-window"), args...)
	cmd.Env = os.Environ()
	if token != "" {
		name := "DESKTOP_STARTUP_ID"
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			name = "XDG_ACTIVATION_TOKEN"
		}
		cmd.Env = append(cmd.Env, name+"="+token)
	}
	// The end of what the window writes is kept, for the record of a crash;
	// the terminal, if any, still shows it all.
	tail := crash.NewTail(64 << 10)
	cmd.Stdout, cmd.Stderr = os.Stdout, io.MultiWriter(os.Stderr, tail)
	if err := cmd.Start(); err != nil {
		go alert(say.In(h.lang, say.Errorf("the window did not open: %w", err)))
		return nil
	}
	h.window = cmd.Process
	gone := make(chan struct{})
	h.windowGone = gone
	go func() {
		cmd.Wait()
		h.mu.Lock()
		h.window, h.later = nil, nil
		closing := h.closing
		h.mu.Unlock()
		close(gone)
		if !closing {
			h.agent.Telemetry.Exited("window", cmd.ProcessState, tail.Bytes())
		}
	}()
	return nil
}

// hello tells a window that has just connected what was asked while it was
// starting: another page, or a newer token to come forward with.
func (h *host) hello() {
	h.mu.Lock()
	later := h.later
	h.later = nil
	h.mu.Unlock()
	if later != nil {
		h.agent.Activate(later.page, later.token)
	}
}

func (h *host) quit() {
	h.quitting.Do(func() {
		h.agent.Close()
		h.mu.Lock()
		// No window opens from now on, and a new start waits for the lock,
		// which goes with this process, instead of reaching one that leaves.
		h.closing = true
		h.listener.Close()
		if h.window != nil {
			h.window.Signal(syscall.SIGTERM)
		}
		t := h.tray
		h.mu.Unlock()
		t.remove()
		// Quitting turns the connection off, whatever the mode.
		h.model.Quit()
		os.Exit(0)
	})
}

func (h *host) app() agent.App {
	// There is no system-wide shortcut on Linux yet: Wayland gives one only
	// through a portal.
	a := agent.App{Lang: h.lang, Login: h.login(), NoHotKey: true, Version: build.Version}
	if h.agent != nil {
		a.Telemetry = h.agent.TelemetryState()
	}
	if h.agent != nil && h.agent.Updater != nil {
		s := h.agent.Updater.State()
		a.Update = &s
	}
	return a
}

// installHelper installs the helper, through the system's password prompt.
func (h *host) installHelper() error {
	// The chosen core, if it is not the built-in one.
	return h.elevated("install", h.agent.CoreArgs(), say.Errorf("the helper was not installed; to see why, run %s as administrator", "flintctl helper install"))
}

// removeHelper removes the helper and what it keeps, through the system's
// password prompt.
func (h *host) removeHelper() error {
	return h.elevated("uninstall", nil, say.Errorf("the helper was not removed; to see why, run %s as administrator", "flintctl helper uninstall"))
}

// elevated runs the command line's helper command as root through polkit
// and waits for it. failed says what did not happen, with the command to run
// by hand.
func (h *host) elevated(verb string, extra []string, failed error) error {
	flintctl := filepath.Join(h.dir, "flintctl")
	cmd := exec.Command("pkexec", append([]string{flintctl, "helper", verb}, extra...)...)
	// Keep pkexec's own stderr in English so we can distinguish a missing
	// authentication agent or a dismissed KDE prompt on non-English desktops;
	// the polkit agent dialog runs in the session daemon's own locale.
	cmd.Env = append(os.Environ(), "LC_MESSAGES=C")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if out.Len() > 0 {
		// Run through the prompt, the command has no terminal to say why.
		fmt.Fprintf(os.Stderr, "pkexec %s helper %s:\n%s", flintctl, verb, out.Bytes())
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exit) && exit.ExitCode() == 126:
		// The person dismissed the prompt.
		return agent.ErrCancelled
	case errors.Is(err, exec.ErrNotFound),
		errors.As(err, &exit) && exit.ExitCode() == 127 && bytes.Contains(out.Bytes(), []byte("authentication agent")):
		return errors.New(say.In(h.lang, say.Errorf("nothing here can ask for the administrator's password; run %s in a terminal", "sudo "+flintctl+" helper "+verb)))
	case errors.As(err, &exit) && exit.ExitCode() == 127 && bytes.Contains(out.Bytes(), []byte("Not authorized")) && couldAsk(flintctl):
		// polkit-kde does not say the prompt was dismissed, only that it was
		// not passed: pkexec says "Not authorized", as it does when the
		// system would not let anyone in. A prompt that could have let the
		// person in, and did not, was cancelled. A program pkexec cannot
		// run fails with 127 too, but says so otherwise.
		return agent.ErrCancelled
	}
	return errors.New(say.In(h.lang, failed))
}

// polkitAction is the action of the helper's commands of the package, in
// linux/data/io.github.oviron.flint.policy; another copy of flintctl is run
// under pkexec's own action.
const polkitAction = "io.github.oviron.flint.helper"

// couldAsk says polkit gives this process the action pkexec ran the program
// under for a password: a prompt came and was not passed. pkcheck says 2 for
// that, without asking; 1 is a plain no. Only root may pass pkexec's details,
// so a rule that refuses the program alone, not the action, reads as a
// prompt dismissed.
func couldAsk(program string) bool {
	action := "org.freedesktop.policykit.exec"
	if program == "/usr/lib/flint/flintctl" {
		action = polkitAction
	}
	err := exec.Command("pkcheck", "--action-id", action, "--process", strconv.Itoa(os.Getpid())).Run()
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 2
}

// alert tells the person something went wrong: on the terminal, if any, and
// as a desktop notification.
func alert(text string) {
	fmt.Fprintln(os.Stderr, "flint:", text)
	notify(text)
}
