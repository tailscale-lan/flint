// flintctl manages servers and routing policies and drives the tunnel.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/oviron/flint/internal/app"
	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/compile"
	"github.com/oviron/flint/internal/helper"
	"github.com/oviron/flint/internal/store"
)

const usage = `usage:
  flintctl import [-group NAME] [FILE...]   add servers: Throne links or profile JSON, one per line (stdin without FILE)
  flintctl list                             show servers and policies
  flintctl select SERVER [-policy NAME]     choose the server (ID or name) and, optionally, the policy;
                                              a running tunnel moves to the new choice
  flintctl group [-to NAME] SERVER...       move manual servers to a group (omit -to for Added by Hand)
  flintctl policy import NAME FILE          add a routing policy from a rules file
  flintctl policy remove NAME               delete an imported policy
  flintctl on | off | status                turn the tunnel (mode tun) on or off through the helper, or show it;
                                              the local port and the system proxy run in the app
  flintctl sub add NAME URL                 add a group that is filled from a subscription address
  flintctl sub update [NAME] | remove NAME  read a subscription again (all that are due without NAME), or delete it
  flintctl mode tun | system | proxy        capture everything, set the system proxy, or only open the local port
  flintctl port N                           the loopback port for HTTP and SOCKS
  flintctl protect on | off                 whether traffic may leave past the tunnel, also when the core dies
  flintctl lan on | off                     let other devices on the local network use the port
  flintctl auth < FILE                      user:password other devices give (empty line: none)
  flintctl dns [ADDRESS]                    the resolver in TUN mode: an IP, https://… or tls://… (none: default)
  flintctl connections | close ID           list the open connections, or close one
  flintctl exit                             ask through the running server what address sites see
  flintctl delay [SERVER...]                measure servers one by one: a connection and a small request
  flintctl helper install | uninstall       set up or remove the privileged helper (run with sudo)
  flintctl core [list] | use LINE           show the cores, or choose one: full (built in), mainline, compat;
                                              it runs from the next start, in the tunnel once the helper is installed again
  flintctl config -tun | -local-port N      print the config the core would run (it contains credentials)
  flintctl telemetry status | on [-crashes-only] | off
                                            crash reports and usage statistics: show what is set, send them
                                              (only crash reports with -crashes-only), or send nothing
  flintctl version                          print the version
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	commands := map[string]func(*store.Store, []string) error{
		"import": cmdImport,
		"list":   cmdList,
		"select": cmdSelect,
		"group":  cmdGroup,
		"policy": cmdPolicy,
		"config": cmdConfig,
		"on":     cmdOn,
		"off":    cmdOff,
		"status": cmdStatus,
		"delay":  cmdDelay,
		"exit": func(*store.Store, []string) error {
			exit, err := helper.ReadExit()
			if err != nil {
				return err
			}
			fmt.Println(exit.IP, exit.Country)
			return nil
		},
		"sub": cmdSub,
		"mode": func(st *store.Store, args []string) error {
			if len(args) != 1 {
				return errors.New("usage: flintctl mode tun | system | proxy")
			}
			return app.SetMode(st, args[0])
		},
		"port": func(st *store.Store, args []string) error {
			if len(args) != 1 {
				return errors.New("usage: flintctl port N")
			}
			port, err := strconv.Atoi(args[0])
			if err != nil {
				return errors.New("usage: flintctl port N")
			}
			return app.SetPort(st, port)
		},
		"protect": func(st *store.Store, args []string) error {
			if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
				return errors.New("usage: flintctl protect on | off")
			}
			return app.Protect(st, args[0] == "on")
		},
		"lan": func(st *store.Store, args []string) error {
			if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
				return errors.New("usage: flintctl lan on | off")
			}
			return app.SetLAN(st, args[0] == "on")
		},
		// The password is read from stdin so that it stays out of the
		// process list and the shell history.
		"auth": func(st *store.Store, args []string) error {
			if len(args) != 0 {
				return errors.New("usage: flintctl auth < FILE (one line user:password; empty asks for none)")
			}
			line, err := bufio.NewReader(os.Stdin).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			return app.SetAuth(st, line)
		},
		"connections": func(*store.Store, []string) error {
			stats, err := helper.ReadStats()
			if err != nil {
				return err
			}
			for _, c := range stats.Connections {
				fmt.Printf("%s\t%s\t%s:%d\t%s\n", c.ID, c.Network, c.Host, c.Port, c.Via)
			}
			return nil
		},
		"close": func(_ *store.Store, args []string) error {
			if len(args) != 1 {
				return errors.New("usage: flintctl close ID")
			}
			return helper.CloseConnection(args[0])
		},
		"dns": func(st *store.Store, args []string) error {
			if len(args) > 1 {
				return errors.New("usage: flintctl dns [ADDRESS]")
			}
			return app.SetDNS(st, strings.Join(args, ""))
		},
	}
	if os.Args[1] == "version" {
		fmt.Println(build.Version)
		return
	}
	if os.Args[1] == "telemetry" {
		if err := cmdTelemetry(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "flintctl:", err)
			os.Exit(1)
		}
		return
	}
	if os.Args[1] == "core" {
		if err := cmdCore(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "flintctl:", err)
			os.Exit(1)
		}
		return
	}
	if os.Args[1] == "helper" {
		// Runs as root: it must not create the user's store with root as owner.
		if err := cmdHelper(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "flintctl:", err)
			os.Exit(1)
		}
		return
	}
	// Measurements run the chosen core, as the app's do.
	if m, err := coreManager(false); err == nil {
		app.ChosenCore = m.Path
	}
	command, ok := commands[os.Args[1]]
	if !ok {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	st, err := store.Open()
	if err == nil {
		err = command(st, os.Args[2:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "flintctl:", err)
		os.Exit(1)
	}
}

func cmdImport(st *store.Store, args []string) error {
	flags := flag.NewFlagSet("import", flag.ContinueOnError)
	group := flags.String("group", "default", "group to put the servers in")
	if err := flags.Parse(args); err != nil {
		return err
	}
	var parts []string
	read := func(r io.Reader) error {
		raw, err := io.ReadAll(io.LimitReader(r, 4<<20))
		if err != nil {
			return err
		}
		if text := strings.TrimSpace(string(raw)); text != "" {
			parts = append(parts, text)
		}
		return nil
	}
	if flags.NArg() == 0 {
		if err := read(os.Stdin); err != nil {
			return err
		}
	}
	for _, path := range flags.Args() {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		err = read(f)
		f.Close()
		if err != nil {
			return err
		}
	}
	result, err := app.Import(st, *group, strings.Join(parts, "\n"))
	for _, server := range result.Imported {
		fmt.Printf("%s  %s\n", server.ID, server.Name)
	}
	for _, failure := range result.Failed {
		// The line itself is not echoed: it holds credentials.
		fmt.Fprintf(os.Stderr, "entry %d: not imported: %s\n", failure.Entry, failure.Reason)
	}
	for _, w := range result.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s: %s\n", w.Name, w.Reason)
	}
	if err != nil {
		return err
	}
	if len(result.Failed) > 0 {
		return fmt.Errorf("%d of %d entries were not imported", len(result.Failed), len(result.Failed)+len(result.Imported))
	}
	return nil
}

func cmdList(st *store.Store, _ []string) error {
	view, err := app.Snapshot(st)
	if err != nil {
		return err
	}
	mark := func(on bool) string {
		if on {
			return "*"
		}
		return " "
	}
	fmt.Println("servers:")
	for _, e := range view.Servers {
		fmt.Printf(" %s %s  %-10s %-22s %s\n", mark(e.ID == view.Selected), e.ID, e.Group, e.Protocol, e.Name)
	}
	fmt.Println("policies:")
	for _, p := range view.Policies {
		fmt.Printf(" %s %s\n", mark(p.Name == view.Policy), p.Name)
	}
	return nil
}

func cmdSelect(st *store.Store, args []string) error {
	flags := flag.NewFlagSet("select", flag.ContinueOnError)
	policyName := flags.String("policy", "", "routing policy to switch to")
	// Accept the flag on either side of the server name.
	var ref string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		ref, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if ref == "" && flags.NArg() == 1 {
		ref = flags.Arg(0)
	}
	if ref == "" && *policyName == "" {
		return errors.New("name a server, a policy, or both")
	}
	return app.Select(st, ref, *policyName)
}

func cmdGroup(st *store.Store, args []string) error {
	flags := flag.NewFlagSet("group", flag.ContinueOnError)
	to := flags.String("to", "", "target group (empty for Added by Hand)")
	var refs []string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-to" || args[i] == "--to" {
			flagArgs = append(flagArgs, args[i])
			if i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		if strings.HasPrefix(args[i], "-to=") || strings.HasPrefix(args[i], "--to=") {
			flagArgs = append(flagArgs, args[i])
			continue
		}
		refs = append(refs, args[i])
	}
	if err := flags.Parse(flagArgs); err != nil {
		return err
	}
	refs = append(refs, flags.Args()...)
	if len(refs) == 0 {
		return errors.New("usage: flintctl group [-to NAME] SERVER...")
	}
	state, err := st.Load()
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		entry, err := state.Find(ref)
		if err != nil {
			return err
		}
		ids = append(ids, entry.ID)
	}
	return app.SetGroup(st, ids, *to)
}

func cmdSub(st *store.Store, args []string) error {
	report := func(result app.ImportResult, err error) error {
		fmt.Printf("servers read: %d, entries not read: %d\n", len(result.Imported), len(result.Failed))
		for _, f := range result.Failed {
			fmt.Printf("  entry %d: %s\n", f.Entry, f.Reason)
		}
		for _, w := range result.Warnings {
			fmt.Fprintf(os.Stderr, "  warning: %s: %s\n", w.Name, w.Reason)
		}
		return err
	}
	switch {
	case len(args) == 3 && args[0] == "add":
		return report(app.AddSubscription(st, args[1], args[2]))
	case len(args) == 2 && args[0] == "update":
		return report(app.UpdateSubscription(st, args[1]))
	case len(args) == 1 && args[0] == "update":
		n, err := app.UpdateDue(st)
		fmt.Printf("subscriptions read: %d\n", n)
		return err
	case len(args) == 2 && args[0] == "remove":
		return app.RemoveSubscription(st, args[1])
	}
	return errors.New("usage: flintctl sub add NAME URL | update [NAME] | remove NAME")
}

// cmdDelay measures the named servers, or all of them, one after another.
func cmdDelay(st *store.Store, args []string) error {
	if len(args) == 0 {
		view, err := app.Snapshot(st)
		if err != nil {
			return err
		}
		for _, e := range view.Servers {
			args = append(args, e.ID)
		}
	}
	for _, ref := range args {
		name := ref
		if state, err := st.Load(); err == nil {
			if entry, err := state.Find(ref); err == nil {
				name = entry.Name
			}
		}
		if ms, err := app.Delay(st, ref); err != nil {
			fmt.Printf("%-22s failed: %v\n", name, err)
		} else {
			fmt.Printf("%-22s %d ms\n", name, ms)
		}
	}
	return nil
}

func cmdPolicy(st *store.Store, args []string) error {
	if len(args) == 2 && args[0] == "remove" {
		return app.RemovePolicy(st, args[1])
	}
	if len(args) != 3 || args[0] != "import" {
		return errors.New("usage: flintctl policy import NAME FILE | policy remove NAME")
	}
	text, err := os.ReadFile(args[2])
	if err != nil {
		return err
	}
	return app.WritePolicy(st, args[1], string(text))
}

// current compiles the config for the selected server and policy.
func current(st *store.Store, args []string, command string) ([]byte, string, error) {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	port := flags.Int("local-port", 0, "loopback port of the HTTP/SOCKS listener")
	tun := flags.Bool("tun", false, "capture the traffic of the whole host")
	if err := flags.Parse(args); err != nil {
		return nil, "", err
	}
	if *port == 0 && !*tun {
		return nil, "", errors.New("say how to capture: -tun or -local-port N")
	}
	state, err := st.Load()
	if err != nil {
		return nil, "", err
	}
	if state.Selected == "" {
		return nil, "", errors.New("no server is selected: flintctl select SERVER")
	}
	entry, err := state.Find(state.Selected)
	if err != nil {
		return nil, "", err
	}
	pol, err := st.Policy(state.Policy)
	if err != nil {
		return nil, "", err
	}
	config, err := compile.Config(compile.Input{Server: entry.Server, Policy: pol, LocalPort: *port, TUN: *tun, OS: runtime.GOOS, RemoteDNS: state.DNS})
	summary := fmt.Sprintf("server %s, policy %s", entry.Name, pol.Name)
	if *tun {
		summary += ", TUN"
	}
	if *port != 0 {
		summary += fmt.Sprintf(", 127.0.0.1:%d", *port)
	}
	return config, summary, err
}

func cmdConfig(st *store.Store, args []string) error {
	config, _, err := current(st, args, "config")
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(config)
	return err
}
