package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/oviron/flint/internal/app"
	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/cores"
	"github.com/oviron/flint/internal/helper"
	"github.com/oviron/flint/internal/store"
)

// chosenCoreFlags are the flags of helper install that hand it the core the
// person chose in place of the built-in one.
type chosenCoreFlags struct{ dir, line *string }

func addChosenCoreFlags(flags *flag.FlagSet) chosenCoreFlags {
	return chosenCoreFlags{
		dir:  flags.String("core-dir", "", "the folder of a downloaded core to run in place of the built-in one"),
		line: flags.String("core-line", "", "the line of that core: "+strings.Join(cores.Lines()[1:], ", ")),
	}
}

// check reads and checks the chosen core before anything is stopped: the
// signature of the release, that it is this build's line for this system,
// and its hash. A copy built by hand carries the lines beside flintctl. What
// is checked is what placeChosenCore writes; nil is the
// built-in core.
func (f chosenCoreFlags) check() ([]byte, error) {
	if *f.dir == "" && *f.line == "" {
		return nil, nil
	}
	if *f.dir == "" {
		self, err := os.Executable()
		if err != nil {
			return nil, err
		}
		program, err := cores.ReadBeside(filepath.Dir(self), *f.line, build.Released())
		if err != nil {
			return nil, fmt.Errorf("the chosen core did not check: %w", err)
		}
		return program, nil
	}
	program, err := cores.VerifyDir(*f.dir, build.Version, *f.line)
	if err != nil {
		return nil, fmt.Errorf("the chosen core did not check: %w", err)
	}
	return program, nil
}

// placeChosenCore writes the checked core where the helper takes it at
// start, or removes the one there when program is nil, so that the helper
// runs the built-in core. Call it with the helper stopped.
func placeChosenCore(program []byte) error {
	path := helper.ChosenCorePath()
	if program == nil {
		return retry(func() error {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		})
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, program, 0o700); err != nil {
		return err
	}
	return retry(func() error { return os.Rename(tmp, path) })
}

// retry tries for a while: on Windows a program cannot be replaced or
// removed while it runs, and the core of the helper just stopped may take a
// moment to end.
func retry(f func() error) error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := f()
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// cmdCore lists the cores or chooses one; the app and the helper take the
// choice at the next start.
func cmdCore(args []string) error {
	m, err := coreManager(true)
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "list" {
		st := m.State()
		for _, line := range st.Lines {
			mark := " "
			if line.ID == st.Selected {
				mark = "*"
			}
			note := line.State
			if line.BuiltIn {
				note = "built in"
			}
			if line.Error != "" {
				note += ": " + line.Error
			}
			fmt.Printf("%s %-9s %-20s %s\n", mark, line.ID, line.Mihomo, note)
		}
		if !st.CanDownload {
			fmt.Println("this copy was built by hand: other cores come with releases")
		}
		return nil
	}
	if args[0] == "use" && len(args) == 2 {
		if err := m.Select(context.Background(), args[1]); err != nil {
			return err
		}
		fmt.Printf("the %s core runs from the next start\n", args[1])
		run, quoted := "sudo flintctl", func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
		if runtime.GOOS == "windows" {
			run, quoted = "as administrator: flintctl", func(s string) string { return `"` + s + `"` }
		}
		if dir, line := m.HelperCore(); dir == "" && line != "" {
			fmt.Printf("for the tunnel, install the helper with it, %s helper install -core-line %s\n", run, line)
		} else if dir != "" {
			fmt.Printf("for the tunnel, install the helper with it, %s helper install -core-dir %s -core-line %s\n", run, quoted(dir), line)
		} else {
			fmt.Printf("for the tunnel, install the helper again, %s helper install\n", run)
		}
		return nil
	}
	return errors.New("usage: flintctl core [list] | use " + strings.Join(cores.Lines(), " | "))
}

// coreManager is the choice of core as the app keeps it; asked, it learns
// the built-in core's version, which takes running it.
func coreManager(ask bool) (*cores.Manager, error) {
	dir, err := store.Dir()
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	m := &cores.Manager{
		Dir:         filepath.Join(dir, "cores"),
		Version:     build.Version,
		Release:     build.Released(),
		BuiltInPath: filepath.Join(filepath.Dir(self), app.CoreName),
	}
	if ask {
		m.ReadBuiltIn()
	}
	return m, nil
}
