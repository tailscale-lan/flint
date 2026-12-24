# Flint

Desktop proxy client for macOS, Windows and Linux: a Go engine around the mihomo core
with a native window per system on top. GPL-3.0. The Android app lives in
`oviron/flint-android`; this repository shares no code with it yet.

What exists now: import of servers, routing policies, the config compiler, a
privileged helper that runs the core for the tunnel (a launchd daemon on macOS,
a service on Windows, a systemd service on Linux), the command line, and three
apps: macOS (a menu bar item and an AppKit window), Windows (an icon in the
notification area and a WPF window) and Linux (an icon in the tray and a GTK 4
window with libadwaita).

Each system gets its own native app, and they look and behave alike. What can
be shared is shared: the engine, the model every window draws
(`internal/model`), the strings (`l10n`), the icon (`assets`), and the tray
menu of Windows and Linux (`internal/tray`).

## Constraints

- The built-in core is the `full` layer of `oviron/mihomo`, pinned by the
  `replace` lines in `go.mod`: `compat`, which the phone runs, with the fork's
  Xray client features. Do not move it to another layer or to upstream without
  a decision. The other lines the person may choose (`mainline`, upstream
  mihomo, and `compat`) are the alternate
  module files in `internal/cores/lines`, written from `go.mod` by
  `scripts/cores.sh tidy` (its table holds their versions); run it after any
  change of `go.mod`, a dependency bump included, or CI fails.
- A core speaks Flint's frames, so the app takes a downloaded core only from
  the release of its own version (`internal/cores`), with `SHA256SUMS` signed
  by both release keys. Root never runs what the user side can change: the
  helper installer checks the download again itself and writes its own copy
  (`helper.ChosenCorePath`), and the helper runs that copy only when it is of
  the helper's build (`helper.PickCore`), the built-in core otherwise. A
  choice takes effect at the next start: nothing drops a running connection,
  and its guard, to switch. A helper with another core than the chosen one
  is `CorePending`, which asks for an install only before the tunnel starts,
  unlike `Outdated`.
- A core whose mihomo lacks a fingerprint the import writes runs the one it
  was made from (`core.adaptFingerprint`: `chrome155` → `chrome` on
  `mainline`) and says so in its log.
- An import never drops a field it does not understand: it refuses the entry and
  says which field. A profile that connects with a setting missing is worse
  than one that does not import.
- A server keeps its ID across re-import and rename; selections refer to IDs.
- Entries and compiled configs hold credentials. Files are written `0600`,
  nothing prints an imported line, test fixtures use made-up hosts and keys.
- The windows are native — AppKit on macOS, WPF on Windows, GTK 4 with
  libadwaita on Linux — and stay light: no web view, no cross-platform
  toolkit, no runtime of their own. The Windows window runs on the .NET
  Framework 4.8 every supported Windows carries; its styles are XAML read at
  start (`Theme.xaml`), the rest is built in code. The Linux window is Vala
  built with meson against the system's libraries only, no third-party
  sources; its baseline is GTK 4.14 and libadwaita 1.5 (Ubuntu 24.04), and
  newer API is not used. Closing the window releases it; the app stays in the
  menu bar, the notification area or the tray. On Windows and Linux the window
  is a process of its own (`Flint.Window.exe`, `flint-window`) that talks to
  the host over `internal/agent` and exits when closed.
- Three modes: `proxy` (a local HTTP/SOCKS port only, the default), `system`
  (the port, and the system proxy pointed at it) and `tun` (the whole host).
  A change to one app's behavior is made in the other two as well, or noted
  as a gap. Linux has no system-wide shortcut (`App.NoHotKey`); its system
  proxy is set in GNOME, GNOME-based desktops and KDE Plasma only.
- Only `tun` needs the helper, and it is installed the first time the person
  picks the tunnel. The app runs the other two modes itself, with the same
  `helper.Supervisor` (`helper.RunLocal`); `helper.call` sends each request to
  the side it belongs to. The connection lives with the app: quitting turns off
  every mode, and the core of a crashed app ends on its closed stdin. The
  command line has no supervisor of its own and drives the tunnel only.
- Nothing the unprivileged side sends reaches the root core as written: the
  helper accepts only the server shape `ingest` produces and rules `policy`
  produces. A new server field or rule type has to be added to those checks.
- "On" means the tunnel device exists, not that the core accepted a config.
- While connected, a change made through `app.change` (the chosen server and
  policy, mode, port, LAN, auth, DNS, protection) is kept only after what runs
  has taken it: an edit the core refuses, such as a port another program
  holds, is not written, or the next change of anything would apply it
  unasked. The rules of the policy in use (`WritePolicy`) go the same way.
  Settings of the app alone, such as connecting at launch, are written
  directly.
- Every step that changes what runs and what is kept holds the store
  (`store.Hold`, a file lock in the data folder), so programs on one store
  take turns: changes, turning on, removals and restoring a backup. Turning
  off does not wait for it.
- Telemetry is opt-in: nothing is queued or sent before the person answers
  (`internal/telemetry`, switches in Settings › System, `flintctl telemetry`),
  and a build without `build.Channel` sends nothing. Only the host (the app)
  sends; the helper and `flint-core` only write their crash files, the window
  has no network code for it. Addresses are not in the code: the embedded
  `telemetry/endpoints.json` serves a build for 180 days from its `vcs.time`,
  the copy of the file on `main` (read at most daily, with consent) wins for
  30 days, and `enabled: false` in it stops every copy. Texts are cleaned by
  the rules of Android's `TelemetryScrubber`, one to one with the shared cases
  file `internal/telemetry/testdata/telemetry_scrub_cases.json`; Android is the
  source of truth, so a rule change goes to both repositories and both case
  files. Nothing sent may carry a server, key, address, host name, user name
  or home path; `PRIVACY.md` says what is sent and changes with it.
- Public files are in English and carry no private context.

## Layout

- `internal/ingest` — what the user pastes → servers in mihomo's proxy shape.
- `internal/policy` — routing policy documents, the built-in ones included: the
  countries and their entries follow the country bypass of Anywhere
  (`NodePassProject/Anywhere`), its sites that no GeoSite list holds are in
  `countries/*.txt`.
- `internal/compile` — server + policy → the config the core runs.
- `internal/core` — mihomo inside a process.
- `internal/cores` — the choice of core: the lines, downloads from this
  version's release and their checks; `flint-core -version` says what a core
  is. `scripts/cores.sh` writes the lines' module files, builds their cores
  for the release and checks them.
- `internal/helper` — the supervisor and its protocol: privileged in the
  helper for the tunnel, in the app for the other modes. It checks the server
  and the rules it is handed and builds the config itself; it links no core
  code. The Linux parts are here too: the nftables guard (`table inet
  flint`), the system proxy of GNOME and KDE, which the app sets as the user,
  and the check of who connects to the socket (`SO_PEERCRED`).
- `internal/store` — state on disk (`~/.config/flint` on Linux); `$FLINT_HOME`
  overrides the directory and marks the windows as a test, and a file named
  `portable` beside the program puts it in `data\` next to it.
- `internal/app` — what the product does; the command line and the windows call
  the same functions here.
- `cmd/flintctl` — the command line. `cmd/flint-helper` — the supervisor,
  root. `cmd/flint-core` — the core process the supervisor runs.
- `internal/bridge` — the engine behind one call: a JSON request in, a JSON
  reply out. `bridge` exports it as a C library for the macOS app.
- `internal/model` — the state a front end draws and the rules for changing
  it; `internal/agent` serves it to a window in another process, one JSON
  object per line (up to 16 MB), and the bridge hands the same messages to
  the macOS app.
- `internal/telemetry` — consent, crash files and their parsing, the queues,
  the cleaning of texts and the sending to Bugsink and Aptabase; the host only.
  `telemetry/endpoints.json` — their addresses, embedded in the build.
- `internal/tray` — the menu of the tray icon and the shield it draws, for the
  Windows and Linux hosts.
- `internal/wfp`, `internal/winproxy` — the Windows firewall guard and the
  WinINet system proxy.
- `cmd/flint-windows` — `Flint.exe`: the icon in the notification area,
  the engine and the model; it runs the proxy modes, starts the window and
  installs the helper.
- `cmd/flint-linux` — `flint`: the icon in the tray (StatusNotifierItem and
  `com.canonical.dbusmenu` over D-Bus, no toolkit, no cgo), the engine and the
  model; it runs the proxy modes, starts `flint-window` from beside it and
  installs the helper with `pkexec flintctl helper install`. One per user:
  the lock and the agent's socket are in `$XDG_RUNTIME_DIR/flint`, and a
  second start brings up the first one's window. It connects at start
  itself (`connectAtStart`, `model.NoAutoConnect`): it waits for the helper
  and tries a few times within two minutes, as it does after an upgrade,
  where the model tries once.
- `windows` — the WPF window, a C# project; it builds with the .NET SDK on any
  system (`dotnet build windows/Flint.Window -c Release`).
- `linux/window` — the GTK window, Vala with meson. Each page keeps to its own
  files (`src/pages/<name>.vala`, `src/servers/`) with its own `sources +=`
  line in `meson.build`; what pages share is in `src/` (`types.vala` is the
  model, `agent.vala` the connection). A window action with keys is added
  with `MainWindow.add_keyed`, which turns it off while a dialog is open so
  the keys stay with the dialog; `win.quit` is added apart, so Ctrl+Q quits
  under a dialog too. QR codes are the meson option `qr`,
  on by default (`-Dqr=disabled` builds without them).
- `linux/data` — the `.desktop` file, the AppStream metainfo, the polkit
  action for `flintctl helper`, the icons and the Debian copyright. The app ID
  is `io.github.oviron.flint` everywhere: desktop file, icons, D-Bus, Wayland.
- `linux/build.sh` — builds the five programs into `dist/linux/flint/` and,
  with `--package`, the packages; `linux/nfpm.yaml` describes the packages
  (`flint-desktop`: `/usr/lib/flint`, links in `/usr/bin`) and
  `linux/scripts` holds their scripts. After an upgrade they restart the
  helper and send SIGUSR1 to every `flint` whose program was replaced; it
  starts again as the new version (same process, `syscall.Exec`) and tries
  for a minute to turn back on what was on. Before removal they send SIGTERM to every `flint`
  running from `/usr/lib/flint`, which turns its connection off and quits,
  then remove the helper the package installed.
- `macos` — the AppKit app, a Swift package that links the bridge.
- `l10n` — the strings of every app, keyed by their English text, in the
  macOS formats; `ru.lproj` holds the Russian, `zh-Hans.lproj` the
  Simplified Chinese (the engine's messages are in `internal/say`). The Windows parts read the same
  files, and the Linux window carries them as resources.
- `assets` — the app icons (`icon-1024.png` and `icon-pirate-1024.png`).

## Checks

```sh
make check        # gofmt, go vet, go test
make app          # tools, bridge, Swift build, dist/Flint.app (ad hoc signed)
make app-dev      # CHANNEL=dev: dist/Flint Dev.app (io.github.oviron.flint.dev, flint-dev store/port/helper)
scripts/cores.sh tidy   # after a change of go.mod: the other lines' module files
```

A change that touches mihomo's side (`internal/core`, `cmd/flint-core`) is
also tested on the other lines: `go test -modfile=internal/cores/lines/<line>.mod
./internal/core/...`. A hand-built copy has no release: it
carries the other lines beside the built-in core (`flint-core-<line>`, from
`scripts/cores.sh beside`), and the helper installer copies the chosen one
from there as it does the built-in one; a release ignores such files. The downloads are checked end to end on a pre-release tag.

A change to telemetry also runs the shared scrub cases (`go test ./internal/telemetry`)
and, in a test run with a scratch `FLINT_HOME`, checks that nothing is queued
before consent and that the queues hold their limits. A dev build
(`CHANNEL=dev`) started with `FLINT_CRASH_TEST=app` (or `core`) crashes on
purpose, to check that the report reaches Bugsink at the next start; other
builds ignore it.

The app needs only the Command Line Tools to build. Look at a change to the
window in the running app before calling it done: `open dist/Flint.app`.

On Windows, with Go and the .NET SDK:

```powershell
windows\build.ps1   # everything into dist\windows\Flint; -SkipGo, -SkipWindow
```

`Flint.exe` starts the window from `window\` beside it; the helper is
installed when the tunnel is first picked, or with `flintctl helper install`
as administrator. Look at a window change in the running app on Windows too, and
keep the three apps saying and doing the same.

On Linux (Ubuntu 24.04, or newer, with the packages the CI job installs: valac,
meson, ninja-build, pkg-config and the `-dev` packages of GTK 4, libadwaita,
json-glib, libqrencode and zbar):

```sh
linux/build.sh    # make linux; the five programs into dist/linux/flint
                  # --skip-go, --skip-window; --package needs nfpm
```

It builds for the machine it runs on, with no cross-compiling of the window.
`dist/linux/flint/flint` starts the window beside it; look at a window change
in the running app. A Vala warning fails CI. To keep a test run apart from
your own Flint, point `HOME`, `XDG_CONFIG_HOME` and `XDG_RUNTIME_DIR` (the
lock and the agent's socket) at scratch directories; `FLINT_HOME` also moves
the state, but titles the window as a test. Without a desktop, run the host
under `dbus-run-session` and
`weston --backend=headless --renderer=pixman --shell=kiosk-shell.so --debug`
with `GDK_BACKEND=wayland`; `weston-screenshooter` takes the picture, and the
window's actions are reachable on that bus (`org.gtk.Actions` of
`io.github.oviron.flint` at `/io/github/oviron/flint/window/1`).
`TestNftAcceptsTheRules` checks the guard with `nft -c` and runs only as root
with `nft` installed; CI skips it.

CI (`.github/workflows/ci.yml`) runs on `main` and pull requests into
it, but not for changes to the READMEs, `LICENSE` or `docs/` alone. It runs
gitleaks; the Go checks on Linux (with `-race`), macOS and Windows; govulncheck
for every build; and builds the three apps. It also checks that the other
lines' module files follow `go.mod`, tests and scans their cores, and checks
that each built core says the line it is. The Linux job also runs
shellcheck on the scripts, builds the packages, validates the desktop file
and the metainfo, runs lintian on the deb, and installs each x64 package in a
clean Ubuntu, Fedora and Arch container, runs `flintctl version` and
`flint-window --help`, checks the files and removes it. Nothing there starts
the host, the window or the helper service.

A `v*` tag runs `release.yml`: the version comes from the tag, the notes from
the tag's section in `CHANGELOG.md` (rename `[Unreleased]` to the version
before tagging). Linux packages are built on Ubuntu 24.04 runners of each
architecture. Each system's job also builds the other lines' cores
(`Flint-<version>-core-<line>-<os>-<arch>.gz`); the release has all ten or
is not published. Third-party actions are pinned by SHA. Only its builds carry
`build.Channel=release` and look for updates (`internal/update`): installed
macOS and Windows copies install them, Linux and portable copies open the
release page. After it publishes, `make sign-release TAG=v…` checks the
attestation of `SHA256SUMS` and signs it with the Ed25519 and ML-DSA-65 keys
in the maintainer's keychain, which CI never gets. The public halves are
`update.PublicKey` and `update.MLDSA65PublicKey`; a release whose
`SHA256SUMS.sig` is missing or does not check is not offered, and its cores
are not downloaded until both signatures are there.
