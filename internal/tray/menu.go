// Package tray is what the icon in the notification area says and offers,
// as the macOS menu bar item does: the state at a glance and the choices
// people change most. The Windows and Linux hosts draw it each in their own
// way from what is here, so the two show and say the same.
package tray

import (
	"cmp"
	"slices"

	"github.com/oviron/flint/internal/agent"
	"github.com/oviron/flint/internal/app"
	"github.com/oviron/flint/internal/bridge"
	"github.com/oviron/flint/internal/model"
	"github.com/oviron/flint/l10n"
)

// State names the icon for a snapshot: off, on, blocked, warning or busy.
func State(s model.Snapshot) string {
	switch {
	case s.Busy:
		return "busy"
	case s.HelperReady && s.Status.Blocked:
		return "blocked"
	case !s.HelperReady || (s.Status.Running && !s.Status.Captured):
		return "warning"
	case s.Status.Running:
		return "on"
	}
	return "off"
}

// Headline is the state in a few words, as the macOS app says it.
func Headline(lang string, s model.Snapshot) string {
	st := s.Status
	switch {
	// Only the tunnel needs the helper.
	case !s.HelperReady && !st.Installed:
		return l10n.T(lang, "Helper is not installed")
	case !s.HelperReady:
		return l10n.T(lang, "Helper needs an update")
	case st.Blocked && st.Mode == "system":
		return l10n.T(lang, "The proxy is down")
	case st.Blocked:
		return l10n.T(lang, "Internet is blocked")
	case !st.Running:
		return l10n.T(lang, "Off")
	case !st.Captured:
		return l10n.T(lang, "Not working")
	}
	return l10n.T(lang, "Connected")
}

// PolicyTitle names the built-in policies for people.
func PolicyTitle(lang, name string) string {
	switch name {
	case "all":
		return l10n.T(lang, "Everything through the server")
	case "lan-direct":
		return l10n.T(lang, "Local addresses direct")
	case "ae-direct":
		return l10n.T(lang, "UAE direct")
	case "by-direct":
		return l10n.T(lang, "Belarus direct")
	case "cn-direct":
		return l10n.T(lang, "China direct")
	case "cu-direct":
		return l10n.T(lang, "Cuba direct")
	case "ir-direct":
		return l10n.T(lang, "Iran direct")
	case "ru-direct":
		return l10n.T(lang, "Russia direct")
	case "sa-direct":
		return l10n.T(lang, "Saudi Arabia direct")
	case "tr-direct":
		return l10n.T(lang, "Turkey direct")
	case "vn-direct":
		return l10n.T(lang, "Vietnam direct")
	}
	return name
}

// Item is a line of the menu; one with no Title is a separator.
type Item struct {
	// Key names what the item does across menus: the same key, the same
	// choice. Empty means the title says it.
	Key      string
	Title    string
	Action   func()
	Disabled bool
	Checked  bool
	// Choice: the item is one of a set, of which Checked marks the one
	// chosen.
	Choice bool
	Bold   bool
	Sub    []Item
}

// Separator divides the menu.
var Separator = Item{}

// Host is what the menu acts on.
type Host struct {
	Agent *agent.Agent
	Lang  string
	// Open shows the window, at a page if not empty.
	Open func(page string)
	// Update installs the release offered, or opens its page.
	Update func()
	Quit   func()
}

// Items is the menu for the state now, as on macOS.
func Items(h Host) []Item {
	m := h.Agent.Model
	s := m.Snapshot()
	lang := h.Lang
	T := func(key string) string { return l10n.T(lang, key) }
	st := s.Status
	var selected bool
	for _, server := range s.View.Servers {
		selected = selected || server.ID == s.View.Selected
	}

	state := Headline(lang, s)
	if st.Running && st.Server != "" {
		state += ": " + st.Server
	}
	items := []Item{{Key: "state", Title: state, Disabled: true}}
	toggle := T("Connect")
	if st.Running {
		toggle = T("Disconnect")
	} else if st.Blocked {
		toggle = T("Connect Again")
	}
	items = append(items, Item{Key: "toggle", Title: toggle, Action: m.Toggle, Disabled: !s.HelperReady || s.Busy || !(st.Running || selected)})
	if s.HelperReady && st.Blocked {
		items = append(items, Item{Key: "unblock", Title: T("Unblock"), Action: m.TurnOff, Disabled: s.Busy})
	}
	items = append(items, Separator)

	var servers []Item
	groups := map[string]bool{}
	for _, server := range s.View.Servers {
		groups[server.Group] = true
	}
	ordered := slices.Clone(s.View.Servers)
	slices.SortStableFunc(ordered, func(a, b app.Server) int { return cmp.Compare(a.Group, b.Group) })
	last := "\x00"
	for _, server := range ordered {
		if len(groups) > 1 && server.Group != last {
			title := server.Group
			if title == "default" {
				// The servers added by hand, as the window names them.
				title = T("Added by Hand")
			}
			servers = append(servers, Item{Key: "group:" + server.Group, Title: title, Disabled: true, Bold: true})
		}
		last = server.Group
		id := server.ID
		servers = append(servers, Item{Key: "server:" + id, Title: server.Name, Choice: true, Checked: id == s.View.Selected, Action: func() { m.Change(selectServer(id), false, nil) }})
	}
	if len(servers) == 0 {
		servers = append(servers, Item{Key: "servers:empty", Title: T("No servers yet"), Disabled: true})
	}
	items = append(items, Item{Key: "servers", Title: T("Server"), Sub: servers})

	policies := []Item{}
	for _, p := range s.View.Policies {
		name := p.Name
		policies = append(policies, Item{Key: "policy:" + name, Title: PolicyTitle(lang, name), Choice: true, Checked: name == s.View.Policy, Action: func() { m.Change(selectPolicy(name), false, nil) }})
	}
	items = append(items, Item{Key: "routing", Title: T("Routing"), Sub: policies})

	var modes []Item
	for _, mode := range [][2]string{{"proxy", "Port Only"}, {"system", "System Proxy"}, {"tun", "TUN"}} {
		name := mode[0]
		modes = append(modes, Item{Key: "mode:" + name, Title: T(mode[1]), Choice: true, Checked: name == s.View.Mode, Action: func() {
			if name != m.Snapshot().View.Mode {
				// The tunnel installs the helper first, if it has to.
				h.Agent.SetMode(name, nil)
			}
		}})
	}
	items = append(items, Item{Key: "mode", Title: T("Mode"), Sub: modes, Disabled: s.Busy}, Separator)
	items = append(items,
		Item{Key: "open", Title: T("Open Flint"), Action: func() { h.Open("") }, Bold: true},
		Item{Key: "settings", Title: T("Settings…"), Action: func() { h.Open("settings") }},
		Separator,
	)
	if u := h.Agent.Updater; u != nil {
		if up := u.State(); up.Latest != "" {
			items = append(items, Item{Key: "update", Title: l10n.F(lang, "Update to %@…", up.Latest), Action: h.Update, Disabled: up.Installing}, Separator)
		}
	}
	items = append(items, Item{Key: "quit", Title: T("Quit Flint"), Action: h.Quit})
	return items
}

func selectServer(id string) bridge.Request   { return bridge.Request{Op: "select", Server: id} }
func selectPolicy(name string) bridge.Request { return bridge.Request{Op: "select", Policy: name} }
