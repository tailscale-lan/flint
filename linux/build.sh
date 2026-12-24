#!/bin/sh
# Builds Flint for Linux into dist/linux/flint/: the host with the icon in the
# tray (flint), the core, the helper and the command line from the Go sources,
# and the window (flint-window): Vala on GTK 4 and libadwaita, built with meson
# for the machine it runs on. With --package it then makes the packages of
# that machine's architecture into dist/linux/ with nfpm (linux/nfpm.yaml):
# deb and rpm, and on x86_64 the one for Arch Linux.
#
#   linux/build.sh [--version X.Y.Z] [--channel release] [--skip-go] [--skip-window] [--package]
#
# --channel release is for the release workflow: only such a copy updates
# itself.
#
# The version comes from the last v* tag, as in the Makefile: v0.2.0 builds
# 0.2.0, a commit after it 0.2.0-3-gabc1234.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
out="$root/dist/linux/flint"
version=''
channel=''
go=1
window=1
package=0

while [ $# -gt 0 ]; do
	case $1 in
	--version)
		[ $# -ge 2 ] || { echo "missing value for --version" >&2; exit 2; }
		version=$2; shift ;;
	--channel)
		[ $# -ge 2 ] || { echo "missing value for --channel" >&2; exit 2; }
		channel=$2
		[ "$channel" = dev ] && out="$root/dist/linux/flint-dev"
		shift ;;
	--skip-go) go=0 ;;
	--skip-window) window=0 ;;
	--package) package=1 ;;
	*) echo "usage: linux/build.sh [--version X.Y.Z] [--channel release] [--skip-go] [--skip-window] [--package]" >&2; exit 2 ;;
	esac
	shift
done

cd "$root"
if [ -z "$version" ]; then
	version=$(git describe --tags --match 'v[0-9]*' 2>/dev/null | sed -E 's/^[^0-9]*v([0-9])/\1/')
	[ -n "$version" ] || version=0.0.0-dev
fi
# Everything is built for this machine: the window cannot be cross-compiled.
# The names of the files say x64 and arm64, as those of the other systems do.
case $(uname -m) in
x86_64) arch=amd64; name=x64; formats='deb rpm archlinux' ;;
aarch64) arch=arm64; name=arm64; formats='deb rpm' ;;
*) echo "Flint for Linux is built on x86_64 and aarch64, not $(uname -m)" >&2; exit 1 ;;
esac
mkdir -p "$out"

if [ "$go" = 1 ]; then
	export GOOS=linux GOARCH="$arch" CGO_ENABLED=0
	ldflags="-s -w -X github.com/oviron/flint/internal/build.Version=$version -X github.com/oviron/flint/internal/build.Channel=$channel"
	go build -trimpath -ldflags "$ldflags" -o "$out/flint" ./cmd/flint-linux
	# The same tags as CORE_TAGS in the Makefile.
	go build -tags no_easytier,no_zerotier -trimpath -ldflags "$ldflags" -o "$out/flint-core" ./cmd/flint-core
	# The other lines of the core come with a release as downloads; a copy
	# built by hand carries them.
	rm -f "$out"/flint-core-*
	if [ "$channel" != release ] && [ "$package" != 1 ]; then
		bash scripts/cores.sh beside linux "$(go env GOARCH)" "$out" "$version" "$channel"
	fi
	go build -trimpath -ldflags "$ldflags" -o "$out/flintctl" ./cmd/flintctl
	go build -trimpath -ldflags "$ldflags" -o "$out/flint-helper" ./cmd/flint-helper
fi

if [ "$window" = 1 ]; then
	build="$root/dist/linux/window-build"
	# QR codes are part of the app: the window links libqrencode and zbar.
	if [ -f "$build/build.ninja" ]; then
		meson setup --reconfigure -Dqr=enabled "$build" linux/window
	else
		meson setup -Dqr=enabled "$build" linux/window
	fi
	meson compile -C "$build"
	strip -o "$out/flint-window" "$build/flint-window"
fi
echo "built $out"

if [ "$package" = 1 ]; then
	for format in $formats; do
		ext=$format
		pkgversion=$version
		if [ "$format" = archlinux ]; then
			ext=pkg.tar.zst
			# nfpm leaves the pre-release out of an Arch version
			# (goreleaser/nfpm#1199). pacman is given 0.5.0rc.1 or 0.5.0pre1,
			# which it puts before 0.5.0, and 0.5.0.r3.gabc1234 after a tag.
			pkgversion=$(echo "$version" | sed -E 's/-([0-9]+)-g([0-9a-f]+)$/.r\1.g\2/; s/-([0-9])/pre\1/; s/-//g')
		fi
		file="dist/linux/Flint-$version-linux-$name.$ext"
		rm -f "$file"
		VERSION=$pkgversion ARCH=$arch nfpm package -f linux/nfpm.yaml -p "$format" -t "$file"
	done
fi
