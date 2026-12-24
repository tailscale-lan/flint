# Builds the engine tools and the desktop apps.

# The version comes from the last v* tag: v0.2.0 builds 0.2.0, a commit after it
# 0.2.0-3-gabc1234. The bundle takes the numbers only, and its build number is
# the count of commits, so each build is newer than the one before.
VERSION ?= $(shell git describe --tags --match 'v[0-9]*' 2>/dev/null | sed -E 's/^[^0-9]*v([0-9])/\1/')
ifeq ($(VERSION),)
VERSION := 0.0.0-dev
endif
SHORT := $(firstword $(subst +, ,$(subst -, ,$(VERSION))))
BUILD := $(shell git rev-list --count HEAD 2>/dev/null || echo 1)
# The core leaves out the outbounds the importer never produces: EasyTier and
# ZeroTier, about 12 MB of the core. The tunnel runs on the mips stack, which
# needs no gVisor, so with_gvisor (and Tailscale with it) stays out too.
CORE_TAGS := no_easytier,no_zerotier
# The release workflow sets CHANNEL=release: only such a copy updates itself.
# CHANNEL=dev (or `make app-dev`) builds a side-by-side Flint Dev copy.
CHANNEL ?=
RELEASE := -trimpath -ldflags "-s -w -X github.com/oviron/flint/internal/build.Version=$(VERSION) -X github.com/oviron/flint/internal/build.Channel=$(CHANNEL)"

ifeq ($(CHANNEL),dev)
APP_BUNDLE   := dist/Flint Dev.app
APP_NAME     := Flint Dev
APP_ID       := io.github.oviron.flint.dev
APP_ICON     := AppIconDev
APP_ICON_SRC := macos/Resources/AppIconDev.icns
else
APP_BUNDLE   := dist/Flint.app
APP_NAME     := Flint
APP_ID       := io.github.oviron.flint
APP_ICON     := AppIcon
APP_ICON_SRC := macos/Resources/AppIcon.icns
endif

.PHONY: tools other-cores bridge swift app app-dev linux check version sign-release flintctl flint-core flint-helper

# The command line, the privileged supervisor and the core it runs.
# Separate phony targets let `make -j4 app` compile them alongside the bridge
# and Swift app while still rebuilding on version or flag changes.
tools: flintctl flint-core flint-helper

flintctl:
	go build $(RELEASE) -o flintctl ./cmd/flintctl

flint-core:
	go build -tags $(CORE_TAGS) $(RELEASE) -o flint-core ./cmd/flint-core

# The other lines of the core, for the app to carry; a release has them as
# downloads instead.
other-cores:
ifneq ($(CHANNEL),release)
	bash scripts/cores.sh beside darwin arm64 dist/cores '$(VERSION)' '$(CHANNEL)'
endif

flint-helper:
	go build $(RELEASE) -o flint-helper ./cmd/flint-helper

# The engine as a C library for the app to link.
bridge:
	mkdir -p macos/Bridge
	go build -buildmode=c-archive $(RELEASE) -o macos/Bridge/libflint.a ./bridge

swift: bridge
	cd macos && swift build -c release

# The app carries the tools: its helper is installed from inside the bundle.
app: tools other-cores swift
	rm -rf "$(APP_BUNDLE)"
	mkdir -p "$(APP_BUNDLE)/Contents/MacOS" "$(APP_BUNDLE)/Contents/Resources"
	cp flintctl flint-helper flint-core "$(APP_BUNDLE)/Contents/MacOS/"
ifneq ($(CHANNEL),release)
	cp dist/cores/flint-core-* "$(APP_BUNDLE)/Contents/MacOS/"
endif
	# SwiftPM stamps the binary with the deployment target as its SDK, and the
	# system then draws the app the old way. Put the SDK it was built with.
	vtool -set-build-version macos 15.0 $$(xcrun --show-sdk-version) -replace \
		-output "$(APP_BUNDLE)/Contents/MacOS/Flint" macos/.build/release/Flint
	cp macos/Resources/Info.plist "$(APP_BUNDLE)/Contents/"
	plutil -replace CFBundleIdentifier -string "$(APP_ID)" "$(APP_BUNDLE)/Contents/Info.plist"
	plutil -replace CFBundleName -string "$(APP_NAME)" "$(APP_BUNDLE)/Contents/Info.plist"
	plutil -replace CFBundleDisplayName -string "$(APP_NAME)" "$(APP_BUNDLE)/Contents/Info.plist"
	plutil -replace CFBundleIconFile -string "$(APP_ICON)" "$(APP_BUNDLE)/Contents/Info.plist"
	plutil -replace CFBundleShortVersionString -string $(SHORT) "$(APP_BUNDLE)/Contents/Info.plist"
	plutil -replace CFBundleVersion -string $(BUILD) "$(APP_BUNDLE)/Contents/Info.plist"
	cp -R "$(APP_ICON_SRC)" macos/Resources/PirateIcon.png l10n/en.lproj l10n/ru.lproj l10n/zh-Hans.lproj "$(APP_BUNDLE)/Contents/Resources/"
	codesign --force --deep --sign - "$(APP_BUNDLE)"

app-dev:
	$(MAKE) app CHANNEL=dev

# Flint for Linux, built on Linux: dist/linux/flint/. The packages come from
# linux/build.sh --package.
linux:
	sh linux/build.sh --version '$(VERSION)' --channel '$(CHANNEL)'

check:
	test -z "$$(gofmt -l .)"
	go vet ./...
	go test ./...

version:
	@echo $(VERSION)

# Signs the sums of a published release with the key in this Mac's keychain
# and adds the signature to the release: the app installs only what it signs.
# The sums are signed only once GitHub attests the release workflow made them
# from the tag.
# The key never leaves the keychain for CI.  make sign-release TAG=v0.4.0
sign-release:
	@test -n "$(TAG)" || { echo "make sign-release TAG=vX.Y.Z"; exit 1; }
	mkdir -p dist/sign
	gh release download $(TAG) -R oviron/flint -p SHA256SUMS -D dist/sign --clobber
	gh attestation verify dist/sign/SHA256SUMS -R oviron/flint \
		--signer-workflow oviron/flint/.github/workflows/release.yml --source-ref refs/tags/$(TAG)
	rm -f dist/sign/SHA256SUMS.sig dist/sign/SHA256SUMS.mldsa65.sig
	@FLINT_SIGNING_KEY="$$(security find-generic-password -a flint -s 'Flint release signing key' -w 2>/dev/null || security find-generic-password -a flclash-desktop -s 'FlClash release signing key' -w)" \
		FLINT_MLDSA65_KEY="$$(security find-generic-password -a flint -s 'Flint release ML-DSA-65 signing key' -w)" \
		go run ./cmd/sign-release dist/sign/SHA256SUMS
	gh release upload $(TAG) -R oviron/flint --clobber dist/sign/SHA256SUMS.sig dist/sign/SHA256SUMS.mldsa65.sig
