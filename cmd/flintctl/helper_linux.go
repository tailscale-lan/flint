package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/compile"
	"github.com/oviron/flint/internal/helper"
)

// packageDir is where the packages put the programs. Root runs them there,
// so that an upgrade of the package upgrades the helper too.
const packageDir = "/usr/lib/flint"

func helperUnit() string { return build.Slug() + "-helper.service" }
func unitPath() string   { return "/etc/systemd/system/" + helperUnit() }

// runDir is the directory systemd makes for the service: the socket.
func runDir() string { return "/run/" + build.Slug() }

// copyDir holds the copies root runs of programs from anywhere else: a
// build of one's own, an unpacked archive. What a filesystem says about
// the owner of a file is not trusted elsewhere: a shared folder of a
// virtual machine shows root's files that its host's user can change.
func copyDir() string { return "/usr/local/libexec/" + build.Slug() }

// cmdHelper installs or removes the helper as a systemd service.
//
// The app runs it through pkexec, which says who asked in PKEXEC_UID; sudo
// says it in SUDO_UID; -uid is for root installing it for someone else.
// Package scripts restart the service after an upgrade with
// `systemctl try-restart flint-helper.service`, and remove it with
// `flintctl helper uninstall` before the files go.
func cmdHelper(args []string) error {
	if len(args) == 0 || (args[0] != "install" && args[0] != "uninstall") {
		return errors.New("usage: sudo flintctl helper install [-uid UID] [[-core-dir DIR] -core-line LINE] | uninstall")
	}
	flags := flag.NewFlagSet("helper", flag.ContinueOnError)
	uidFlag := flags.Int("uid", 0, "the user the helper serves, when neither pkexec nor sudo says it")
	chosen := addChosenCoreFlags(flags)
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("run it as root: sudo flintctl helper %s", args[0])
	}
	// The service listens where it always does; a socket named for a helper
	// started by hand has no say in what is installed or removed.
	os.Unsetenv("FLINT_HELPER_SOCK")
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("the helper runs as a systemd service, and this system has no systemctl")
	}
	if args[0] == "uninstall" {
		return uninstall()
	}

	uid := servedUser(*uidFlag)
	if uid <= 0 {
		return errors.New("cannot tell which user to serve: run it through pkexec or sudo from your own account, or pass -uid")
	}
	dir, err := programDir()
	if err != nil {
		return err
	}
	// The chosen core is checked before anything stops. It is kept apart
	// from the programs, under the helper's state, so that a package
	// install and its clean-up of copyDir leave it alone.
	program, err := chosen.check()
	if err != nil {
		return err
	}
	// The copies are made in full before anything that runs is touched: a
	// missing program leaves the installed helper as it was.
	var staged []string
	defer func() {
		for _, tmp := range staged {
			_ = os.Remove(tmp)
		}
	}()
	if dir == copyDir() {
		if err := os.MkdirAll(copyDir(), 0o755); err != nil {
			return err
		}
		// Root runs these copies; they sit where only root can replace them.
		if !rootOnly(copyDir()) {
			return fmt.Errorf("%s or a directory above it may be changed by others than root, so root will not run programs from there", copyDir())
		}
		self, err := selfDir()
		if err != nil {
			return err
		}
		for _, name := range []string{"flint-helper", "flint-core"} {
			tmp, err := stage(filepath.Join(self, name), filepath.Join(copyDir(), name))
			if err != nil {
				return fmt.Errorf("%s must be next to flintctl: %w", name, err)
			}
			staged = append(staged, tmp)
		}
	}
	// Stop what runs now; an error only means there was nothing to stop. A
	// helper stopped under a full guard leaves the host closed, so from here
	// on a failure starts whatever service is there again.
	_ = systemctl("stop", helperUnit())
	installed := false
	defer func() {
		if !installed {
			_ = systemctl("start", helperUnit())
		}
	}()
	for _, tmp := range staged {
		if err := os.Rename(tmp, strings.TrimSuffix(tmp, ".new")); err != nil {
			return err
		}
	}
	staged = nil
	if err := placeChosenCore(program); err != nil {
		return err
	}
	if err := writeAtomicFile(unitPath(), []byte(unit(dir, uid)), 0o644); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	if err := systemctl("enable", helperUnit()); err != nil {
		return err
	}
	if err := systemctl("restart", helperUnit()); err != nil {
		return fmt.Errorf("%w; see %s", err, helper.LogPath())
	}
	// Installed means it answers with this build, not just that files are in place.
	deadline := time.Now().Add(10 * time.Second)
	for {
		status, err := helper.Call(helper.Request{Op: helper.OpStatus}, 3*time.Second)
		if err == nil && status.Current() {
			installed = true
			if dir != copyDir() {
				// Clean up copies of an earlier non-package install only after the new helper runs.
				_ = os.RemoveAll(copyDir())
			}
			fmt.Println("the helper is installed and running")
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the helper was installed but does not answer; see %s", helper.LogPath())
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// servedUser is the user who asked for the install: pkexec always sets the
// caller in PKEXEC_UID; otherwise an explicit -uid wins over SUDO_UID.
func servedUser(flagUID int) int {
	if uid, err := strconv.Atoi(os.Getenv("PKEXEC_UID")); err == nil && uid > 0 {
		return uid
	}
	if flagUID > 0 {
		return flagUID
	}
	if uid, err := strconv.Atoi(os.Getenv("SUDO_UID")); err == nil && uid > 0 {
		return uid
	}
	return 0
}

func selfDir() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		return "", err
	}
	return filepath.Dir(self), nil
}

// programDir is where root runs the helper from: packageDir when flintctl
// runs from there and only root can change what is there, and otherwise
// copyDir, where the programs are copied.
func programDir() (string, error) {
	if build.Dev() {
		return copyDir(), nil
	}
	dir, err := selfDir()
	if err != nil {
		return "", err
	}
	if dir != packageDir {
		return copyDir(), nil
	}
	for _, name := range []string{"flint-helper", "flint-core"} {
		if !rootOnly(filepath.Join(dir, name)) {
			return copyDir(), nil
		}
	}
	return dir, nil
}

// rootOnly reports whether only root can change the file at path: the file,
// every directory above it, and any symlink target along the way belong to
// root and are not group- or world-writable.
func rootOnly(path string) bool {
	return rootOnlyDepth(filepath.Clean(path), 8)
}

func rootOnlyDepth(path string, depth int) bool {
	if depth < 0 {
		return false
	}
	for {
		info, err := os.Lstat(path)
		if err != nil {
			return false
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 {
			return false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return false
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(path), target)
			}
			if !rootOnlyDepth(filepath.Clean(target), depth-1) {
				return false
			}
		} else if info.Mode().Perm()&0o022 != 0 {
			return false
		}
		parent := filepath.Dir(path)
		if parent == path {
			return true
		}
		path = parent
	}
}

// unit is the service. systemd sends the stop signal to the helper alone
// (KillMode=mixed): the helper ends the core itself, so that the core takes
// its routes, rules and resolver with it in order.
func unit(dir string, uid int) string {
	return fmt.Sprintf(`[Unit]
Description=Flint helper: runs the core for the tunnel
Documentation=https://github.com/oviron/flint

[Service]
ExecStart=%s -uid %d -core %s
Restart=always
RestartSec=1
KillMode=mixed
TimeoutStopSec=20
RuntimeDirectory=%s
RuntimeDirectoryMode=0755
StandardOutput=append:%s
StandardError=append:%s

[Install]
WantedBy=multi-user.target
`, filepath.Join(dir, "flint-helper"), uid, filepath.Join(dir, "flint-core"),
		filepath.Base(runDir()), helper.LogPath(), helper.LogPath())
}

// uninstall removes the service and everything it may have left: a helper
// that was killed leaves its firewall rules, the routing rules of a core that
// died, and the state of both. The files go either way; what could not be
// put back is the answer.
func uninstall() error {
	_ = systemctl("disable", "--now", helperUnit())
	// Nothing is taken from a helper that still runs.
	if exec.Command("systemctl", "is-active", "--quiet", helperUnit()).Run() == nil {
		return fmt.Errorf("the service %s did not stop, so nothing was removed", helperUnit())
	}
	var errs []error
	errs = append(errs, helper.NewGuard().Release(), helper.ClearTunnel())
	// The device is gone with the core; should it not be, its resolver goes.
	if _, err := exec.LookPath("resolvectl"); err == nil {
		_ = exec.Command("resolvectl", "revert", compile.LinuxDevice).Run()
	}
	// The tunnel the stop above left for a next helper, with its server.
	for _, path := range []string{unitPath(), helper.LogPath(), helper.ResumeFile()} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	_ = systemctl("daemon-reload")
	_ = systemctl("reset-failed", helperUnit())
	for _, path := range []string{copyDir(), runDir(), helper.StateDir()} {
		if err := os.RemoveAll(path); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	fmt.Println("the helper is removed")
	return nil
}

func writeAtomicFile(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".new"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// stage writes a copy of from next to to, under a name of its own, owned by
// root; renaming it over to is what puts it in place.
func stage(from, to string) (string, error) {
	src, err := os.Open(from)
	if err != nil {
		return "", err
	}
	defer src.Close()
	tmp := to + ".new"
	_ = os.Remove(tmp)
	dst, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		os.Remove(tmp)
		return "", err
	}
	if err := dst.Chown(0, 0); err != nil {
		dst.Close()
		os.Remove(tmp)
		return "", err
	}
	if err := dst.Sync(); err != nil {
		dst.Close()
		os.Remove(tmp)
		return "", err
	}
	if err := dst.Close(); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}
