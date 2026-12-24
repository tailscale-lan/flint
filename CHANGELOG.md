# Changelog

## [Unreleased]

Simplified Chinese, a policy for each country, and `full` as the built-in core.

- All systems: the apps are in Simplified Chinese when the system is, the engine's messages included. The Windows installer stays in English and Russian.
- All systems: a built-in policy for each country of Anywhere's country bypass: the UAE, Belarus, China, Cuba, Iran, Russia, Saudi Arabia, Turkey and Vietnam (`cn-direct` and so on). Local addresses, the country's zones, its known sites and its addresses go directly, the rest through the server. **Russia direct** now takes the `.su`, `.moscow`, `.tatar` and other zones and addresses in Russia too.
- All systems: XHTTP servers with a separate download (`downloadSettings`) import, and the settings only a server reads, such as `scStreamUpServerSecs`, no longer refuse a link. Such a server cannot be copied as a link yet.
- All systems: the built-in core is now `full` (`oviron/mihomo` `v1.19.35-full.5`), which is `compat` plus the fork's Xray client features; `compat` is a download of the release, as `mainline` is. Whoever never chose a core moves to `full`.
- All systems: a copy built by hand carries all three cores, so each can be chosen there; it could run only the built-in one before.

## [0.5.1] - 2026-12-18

YAML integer serialization fix and dedicated Windows TUN adapter.

- All systems: normalize whole-number `float64` values (from `state.json` and helper JSON RPC) to `int64` in `compile.Proxy` and before `adapter.ParseProxy` in `core`, preventing `yaml.v3` from emitting scientific notation (`1e+06`) on large values such as `xhttp-opts.sc-max-each-post-bytes`; also store canonical decimal strings for XHTTP range keys on import.
- Windows: name Flint's TUN adapter `Flint` (`tun.device: Flint`) instead of the default `Meta`, and require both `net.FlagUp` and exact device-name matching on Windows (`Flint`) and Linux (`flint`) in `tunName()` so third-party TUN adapters in `198.18.0.0/16` are never misidentified as Flint's tunnel.

## [0.5.0] - 2026-12-18

Collapsible server groups, manual server folders, and Clash YAML import parity.

- All systems: collapsible group headers on the **All Servers** tab with native disclosure chevrons, click and keyboard (`Enter`/`Space`) toggling, hidden server counts when collapsed, persisted UI preferences, temporary reveal during active search, and always-expanded single-group tabs across macOS, Windows, and Linux.
- All systems: manual server folders via **Move to Group…** (single and multi-selection) in the server context menu and `flintctl group [-to NAME] SERVER...`, preserving server IDs and the active selection, disambiguating name collisions, and refusing subscription-owned servers or subscription group names.
- All systems: expanded Clash YAML import parity tests covering `proxies:`-only YAML, full Clash configs, empty `proxies: []`, and invalid YAML on import and subscription refresh.

## [0.4.0] - 2026-12-18

Happ-gated subscriptions and full Xray JSON configs.

- All systems: subscriptions without a custom client name now fetch concurrently with `User-Agent: Flint/0.1` and `User-Agent: Happ/3.6.0` plus a random per-install `x-hwid` UUID (stored locally in `state.json` and disclosed in [PRIVACY.md](PRIVACY.md)), picking the response with more valid servers and keeping the honest response on a tie.
- All systems: subscription import and editing now resolve `happ://add/<url>` wrapper links and `http(s)://<host>/happ?token|id=...` web launcher URLs (`/api/sub?...`) across macOS, Windows, Linux, and `flintctl`. Encrypted `happ://crypt*` links are explicitly refused.
- All systems: `ParseAll` now imports full Xray JSON config objects and arrays (`{"remarks": "...", "outbounds": [...]}`), including base64-wrapped JSON subscriptions, skipping non-proxy outbounds (`freedom`, `blackhole`, `dns`, `loopback`), deduplicating identical endpoints, and still refusing any unknown field on proxy outbounds.

## [0.3.2] - 2026-12-17

Log scrollbar fix.

- Windows: the Log page now shows a vertical scrollbar when the log overflows, instead of scrolling only with the mouse wheel.
- Linux: the Log page now keeps its vertical scrollbar visible instead of auto-hiding it as an overlay.

## [0.3.1] - 2026-12-13

Fixes of the windows on Linux and Windows.

- Linux: on a Wayland desktop without the settings portal, as sway or a bare compositor, Settings and the sidebar are no longer squeezed to their narrowest width: GTK reported no resolution there, and libadwaita sized its columns from it.
- Linux: the buttons under **Reports and statistics** no longer spill over the Backup group when the window is wide; they share one line, or wrap and make the row taller.
- Windows: the mode buttons and the tips of the status card follow a change of language while the window is open.

## [0.3.0] - 2026-12-13

A choice of core, and mihomo v1.19.35.

- All systems: the built-in core is now mihomo v1.19.35 (`oviron/mihomo` `v1.19.35-compat.2`). Among the upstream changes: PROCESS-NAME and PROCESS-PATH rules no longer miss when a process exits during the lookup, domains are lowercased before rule matching, expired XHTTP connections are no longer reused, ShadowTLS v2 works with X25519MLKEM768, and several IPv6 fixes in TUN.
- All systems: **Settings › System › Core** chooses which mihomo runs: `compat` (built in, recommended), `mainline` (upstream mihomo v1.19.35) or `full` (`compat` plus the fork's Xray client features). `flintctl core [list] | use LINE` does the same. The other cores are downloaded from the release of the same Flint version, only once both release signatures (Ed25519 and ML-DSA-65) and the file's hash check, and again after each update. The choice takes effect at the next connection; for TUN, Flint asks once to install the helper again, which checks the download itself before running it and falls back to the built-in core whenever its copy is not of its version. See [Cores](README.md#cores).
- All systems: `mainline` has no Chrome 155 fingerprint, which Flint writes for servers that ask for `chrome`; that core runs them as `chrome` and says so in its log. `full` runs imported servers as `compat` does: Flint's import does not write the settings of its extra features yet.
- All systems: the helper is installed again after this update, because its protocol changed.

## [0.2.5] - 2026-12-10

Optional crash reports and usage statistics, off until you agree.

- All systems: the first time the window opens, Flint asks whether it may send crash reports and short usage statistics, and sends nothing until you answer. **Settings › System** has a switch for each, **Report a Problem…** and **Delete Unsent**; `flintctl telemetry status | on | off` does the same from the command line. What is sent, where it goes and how long it is kept: [PRIVACY.md](PRIVACY.md).
- All systems: a failure of the app, the core, the helper or the window (and on macOS a crash the system recorded) is sent if you agreed to crash reports; otherwise it is kept on the computer and the window offers to send it once. Texts and logs are cleaned of servers, keys, addresses and home paths before they leave. A build without a release or dev channel sends nothing.

## [0.2.4] - 2026-12-09

XHTTP share links with padding and connection reuse parameters.

- All systems: a VLESS XHTTP link that carries `x_padding_bytes`, `no_grpc_header`, `sc_max_each_post_bytes`, `sc_min_posts_interval_ms` or the connection reuse parameters (`max_concurrency`, `max_connections`, `max_reuse_times`, `max_request_times`, `max_reusable_secs`, `keep_alive_period`) now imports instead of being refused as having unsupported parameters. They are read as the same settings in `extra`; a link where the two disagree is refused and says which one.
- All systems: in an XHTTP link or Throne profile, a zero `xPaddingBytes`, `scMaxEachPostBytes` or `scMinPostsIntervalMs`, and an `xmux` of nothing but zeros, now mean Xray's defaults, as in Xray: before, the core refused such a server or sent no padding. `noGRPCHeader` has to be `true` or `false`, and padding, post size, interval and `xmux` values a number or a range such as `100-1000`: a server where they are not is refused at import instead of failing on connect.

## [0.2.3] - 2026-12-07

Hybrid post-quantum release signatures and settings concurrency fixes.

- Added hybrid **Ed25519 + ML-DSA-65** (`crypto/mldsa`) release signing (`SHA256SUMS.sig` + `SHA256SUMS.mldsa65.sig`) and dual verification in the updater (`#29`), preserving `SHA256SUMS.sig` for existing installed releases.
- Prevented `flintctl` from silently saving settings that would not apply while the desktop app holds an active local proxy/system-proxy core (`#15`).
- Prevented a concurrent settings change from restarting a connection that was just turned off (`OnlyIfRunning` on `change()`, `#16`).

## [0.2.2] - 2026-12-07

Post-quantum TLS defaults and weak-cipher import warnings.

- Enabled Go hybrid post-quantum TLS (`tlsmlkem`, `tlssecpmlkem`) and disabled legacy TLS SHA-1 / sub-1024-bit RSA defaults in `go.mod` (`#25`).
- Added non-blocking warnings during server and subscription import when a Shadowsocks or VMess profile uses `aes-128-*`, `auto`, or legacy stream ciphers (`#26`), recommending `aes-256-gcm`, `2022-blake3-aes-256-gcm`, `chacha20-poly1305`, or VLESS + TLS/REALITY.
- Added `CONTRIBUTING.md` (with DCO sign-off) and `CODE_OF_CONDUCT.md`.

## [0.2.1] - 2026-12-02

Tabbed Settings across macOS, Windows, and Linux.

- Settings now split into three tabs — **General**, **Network**, and **System** — across all three desktop apps, keeping the selected tab across language/theme changes on Windows and Linux.
- macOS Settings window is now resizable (`minSize` 480×340), scrolls cleanly per tab on smaller screens, remembers its window frame, fixes multiline label wrapping so long descriptions never clip next to wide fields, and adds the **Backup** controls alongside the File menu items.
- Edited text fields (local port, login, DNS) commit automatically when switching tabs or closing Settings on macOS, Windows, and Linux.

## [0.2.0] - 2026-11-29

Flint for Linux.

- Linux app: `flint` runs the engine with an icon in the tray (StatusNotifierItem) and starts a GTK 4 and libadwaita window, `flint-window`, with the servers, routing, connections, log and settings pages. It needs GTK 4.14 and libadwaita 1.5: Ubuntu 24.04+, Debian 13+, current Fedora, Arch.
- The three modes on Linux: the local port, the system proxy of GNOME and KDE Plasma, and TUN through a systemd helper, installed through polkit the first time TUN is picked, with an optional nftables guard for the computer's own traffic.
- Packages named `flint-desktop`: deb and rpm for x64 and arm64, and a package for Arch Linux on x86_64. Upgrading the package restarts the helper it installed with no new password prompt, and a running Flint starts again as the new version and tries to turn back on what was on; removing the package quits a running Flint and removes that helper. A new release is offered in the app and installed with the package manager.
- All systems: a change of what the connection runs with (the chosen server and policy, mode, port, LAN sharing, DNS, protection, or an edit of the routing policy in use from the window or `flintctl policy import`) made while connected is kept only once the core has taken it, and a change that cannot be saved is not applied; changes from the app and `flintctl` take turns so what is kept is what ran last. Update checks offer a release only if it carries a build for this system, policy list errors name the list in the app's language, and on Windows and Linux a window message over 16 MB disconnects instead of growing memory.

## [0.1.0] - 2026-11-28

First release of Flint.

- Native macOS (AppKit) and Windows (WPF on .NET Framework 4.8) apps sharing a single Go engine and `oviron/mihomo` (`compat`) core.
- Three modes: local HTTP/SOCKS port (default), system proxy, and TUN via a privileged helper with optional traffic guard (pf on macOS, WFP on Windows).
- Import from share links (VLESS, Hysteria2, TUIC, Trojan, Shadowsocks, VMess), base64 subscriptions, Xray JSON, Clash configs, Throne entries, and QR codes.
- Built-in and custom routing policies, warm latency tests, exit country/IP lookup, live connections and traffic graph, private JSON backup and restore.
- Signed self-updates from GitHub Releases (Ed25519-verified `SHA256SUMS.sig`) and Windows portable mode.
- Optional Captain Flint pirate icon in Settings and GPL-3.0 license notices.
