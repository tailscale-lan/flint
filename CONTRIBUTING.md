# Contributing to Flint

Thank you for considering a contribution to Flint! Please read [`AGENTS.md`](AGENTS.md) and [`SECURITY.md`](SECURITY.md) before making substantial changes.

## Developer Certificate of Origin (DCO)

Every commit **must** include a `Signed-off-by` trailer certifying the [Developer Certificate of Origin](https://developercertificate.org/):

```sh
git commit -s -m "Describe the observable behavior change"
```

Pull requests without DCO sign-off on all commits cannot be merged.

## Development Setup

- **Go:** `1.26`+ (see `go.mod`)
- **macOS:** Xcode Command Line Tools (`make check`, `make app`)
- **Windows:** .NET SDK (`windows\build.ps1`)
- **Linux:** `valac`, `meson`, `ninja-build`, `pkg-config`, GTK 4.14+, libadwaita 1.5+, `json-glib`, `libqrencode`, `zbar` (`linux/build.sh`)

```sh
make check   # gofmt, go vet, go test
make app     # macOS: tools, bridge, Swift build, dist/Flint.app
```

## Coding Conventions

- **English everywhere:** Source code, comments, tests, documentation, commit messages, and PRs use English (except the translations in `l10n/` and `internal/say`).
- **Native UIs:** No web views, no cross-platform toolkits. Changes to one app's behavior must be applied to macOS, Windows, and Linux (or noted as an explicit gap).
- **No dropped fields on import:** An importer must never silently ignore an unknown field; refuse the entry and name the field.
- **No secrets in code or logs:** Files with credentials use `0600`; tests use made-up hosts and keys.

## Pull Request Checklist

- [ ] Commits signed off with `git commit -s` (DCO)
- [ ] `make check` passes locally (and platform app build where applicable)
- [ ] macOS, Windows, and Linux behavior and `l10n/` kept in sync
- [ ] Relevant tests and documentation (`README.md`, `CHANGELOG.md`) updated
