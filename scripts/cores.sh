#!/usr/bin/env bash
# The cores a release offers besides the built-in one.
#
# The built-in core is the line go.mod pins (full). Each other line is the
# same module with other replace lines, kept as an alternate module file in
# internal/cores/lines/<line>.mod (and .sum), which `go build -modfile` uses.
# The app embeds those files to show each line's mihomo version before it is
# downloaded.
#
#   scripts/cores.sh tidy
#       writes the alternate module files again from go.mod; CI fails when
#       they differ from what is committed, so run it after every change of
#       go.mod (a dependency bump included).
#   scripts/cores.sh build GOOS GOARCH OUTDIR VERSION CHANNEL
#       builds every line for one system into
#       OUTDIR/Flint-VERSION-core-LINE-OS-ARCH.gz, with the flags the
#       built-in core is built with.
#   scripts/cores.sh beside GOOS GOARCH OUTDIR VERSION CHANNEL
#       builds the same cores into OUTDIR/flint-core-LINE, not packed, for a
#       copy built by hand: it has no release to download them from.
#   scripts/cores.sh vulncheck GOVULNCHECK GOOS/GOARCH...
#       runs govulncheck on each line's core for those systems, in a
#       scratch copy of the tree where the line's module files are go.mod
#       and go.sum: govulncheck takes no -modfile.
#   scripts/cores.sh check OUTDIR VERSION
#       unpacks the cores built for this machine and checks that each says
#       it is the line and the version it is named for.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
lines_dir="$root/internal/cores/lines"

# One line per core: its name, then the go mod edit flags that turn go.mod
# into it. A new fork release is a change of the version here.
lines=(
	"mainline -dropreplace=github.com/metacubex/mihomo -dropreplace=github.com/metacubex/utls"
	"compat -replace=github.com/metacubex/mihomo=github.com/oviron/mihomo@v1.19.35-compat.7"
)

# The same tags as CORE_TAGS in the Makefile.
core_tags=no_easytier,no_zerotier

tidy() {
	mkdir -p "$lines_dir"
	cd "$root"
	for entry in "${lines[@]}"; do
		read -r name edits <<<"$entry"
		mod="$lines_dir/$name.mod"
		cp go.mod "$mod"
		cp go.sum "$lines_dir/$name.sum"
		# shellcheck disable=SC2086 # the edits are separate flags
		go mod edit -modfile="$mod" $edits
		go mod tidy -modfile="$mod"
	done
}

build() {
	[ $# -eq 6 ] || { echo "usage: $0 build | beside GOOS GOARCH OUTDIR VERSION CHANNEL" >&2; exit 2; }
	local how=$1
	shift
	local goos=$1 goarch=$2 out=$3 version=$4 channel=$5 os arch ext=
	case $goos/$goarch in
	darwin/arm64 | windows/amd64 | windows/arm64 | linux/amd64 | linux/arm64) ;;
	*) echo "no cores for $goos/$goarch" >&2; exit 2 ;;
	esac
	read -r os arch <<<"$(names "$goos" "$goarch")"
	[ "$goos" = windows ] && ext=.exe
	mkdir -p "$out"
	out=$(cd "$out" && pwd)
	cd "$root"
	local ldflags="-s -w -X github.com/oviron/flint/internal/build.Version=$version -X github.com/oviron/flint/internal/build.Channel=$channel"
	# Linux and Windows cores are built without cgo, as the built-in ones are;
	# on macOS the toolchain's default, as make builds it.
	local cgo=0
	[ "$goos" = darwin ] && cgo=$(go env CGO_ENABLED)
	local work
	work=$(mktemp -d)
	trap 'rm -rf "$work"' RETURN
	for entry in "${lines[@]}"; do
		read -r name _ <<<"$entry"
		CGO_ENABLED=$cgo GOOS=$goos GOARCH=$goarch go build -modfile="$lines_dir/$name.mod" -tags "$core_tags" \
			-trimpath -ldflags "$ldflags" -o "$work/flint-core$ext" ./cmd/flint-core
		if [ "$how" = beside ]; then
			mv "$work/flint-core$ext" "$out/flint-core-$name$ext"
			continue
		fi
		gzip -9 -n -c "$work/flint-core$ext" >"$out/Flint-$version-core-$name-$os-$arch.gz"
		rm "$work/flint-core$ext"
	done
}

# names prints the system's name and architecture as the files say them.
names() {
	case $1 in darwin) printf macos ;; *) printf '%s' "$1" ;; esac
	case $2 in amd64) printf ' x64' ;; *) printf ' %s' "$2" ;; esac
}

check() {
	[ $# -eq 2 ] || { echo "usage: $0 check OUTDIR VERSION" >&2; exit 2; }
	local out=$1 version=$2 os arch ext='' work said
	read -r os arch <<<"$(names "$(go env GOHOSTOS)" "$(go env GOHOSTARCH)")"
	[ "$os" = windows ] && ext=.exe
	work=$(mktemp -d)
	trap 'rm -rf "$work"' RETURN
	for entry in "${lines[@]}"; do
		read -r name _ <<<"$entry"
		gunzip -c "$out/Flint-$version-core-$name-$os-$arch.gz" >"$work/core$ext"
		chmod +x "$work/core$ext"
		said=$("$work/core$ext" -version)
		echo "$name: $said"
		if [[ $said != *"\"build\":\"$version\",\"line\":\"$name\""* ]]; then
			echo "the $name core is not $name of $version" >&2
			exit 1
		fi
	done
}

vulncheck() {
	[ $# -ge 2 ] || { echo "usage: $0 vulncheck GOVULNCHECK GOOS/GOARCH..." >&2; exit 2; }
	local bin=$1 work system
	shift
	cd "$root"
	work=$(mktemp -d)
	trap 'git -C "$root" worktree remove --force "$work/tree" >/dev/null 2>&1; rm -rf "$work"' RETURN
	git worktree add --detach "$work/tree" >/dev/null
	for entry in "${lines[@]}"; do
		read -r name _ <<<"$entry"
		cp "$lines_dir/$name.mod" "$work/tree/go.mod"
		cp "$lines_dir/$name.sum" "$work/tree/go.sum"
		for system in "$@"; do
			echo "$name $system"
			(cd "$work/tree" && GOOS=${system%/*} GOARCH=${system#*/} "$bin" -tags "$core_tags" ./cmd/flint-core)
		done
	done
}

case ${1:-} in
tidy) tidy ;;
vulncheck) shift; vulncheck "$@" ;;
build | beside) build "$@" ;;
check) shift; check "$@" ;;
*) echo "usage: $0 tidy | build | beside GOOS GOARCH OUTDIR VERSION CHANNEL | check OUTDIR VERSION | vulncheck GOVULNCHECK GOOS/GOARCH..." >&2; exit 2 ;;
esac
