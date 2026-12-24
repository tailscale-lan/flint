package cores

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oviron/flint/internal/update"
)

func TestLinesAndVersions(t *testing.T) {
	lines := Lines()
	if len(lines) != 3 || lines[0] != Full || lines[1] != Mainline || lines[2] != Compat {
		t.Fatalf("Lines() = %v, want full, mainline, compat", lines)
	}
	for _, line := range lines[1:] {
		if v := mihomoOf(line); !strings.HasPrefix(v, "v1.") {
			t.Errorf("mihomoOf(%s) = %q", line, v)
		}
	}
	if v := mihomoOf(Compat); !strings.Contains(v, "-compat.") {
		t.Errorf("the compat line pins %q, not a compat release of the fork", v)
	}
	if v := mihomoOf(Mainline); strings.Contains(v, "-") {
		t.Errorf("the mainline pins %q, not an upstream release", v)
	}
}

func TestLineOf(t *testing.T) {
	for version, want := range map[string]string{
		"v1.19.35-compat.2": Compat,
		"v1.19.35-full.1":   Full,
		"v1.19.35-utls.1":   "fork",
	} {
		if got := lineOf(version); got != want {
			t.Errorf("lineOf(%s) = %s, want %s", version, got, want)
		}
	}
}

func TestAsset(t *testing.T) {
	for _, c := range []struct{ goos, goarch, want string }{
		{"darwin", "arm64", "Flint-1.2.3-core-full-macos-arm64.gz"},
		{"windows", "amd64", "Flint-1.2.3-core-full-windows-x64.gz"},
		{"linux", "arm64", "Flint-1.2.3-core-full-linux-arm64.gz"},
	} {
		if got := Asset("1.2.3", Full, c.goos, c.goarch); got != c.want {
			t.Errorf("Asset(%s/%s) = %s, want %s", c.goos, c.goarch, got, c.want)
		}
	}
}

// release is a signed release with one core, served over HTTP.
type testRelease struct {
	keys   update.Keys
	files  map[string][]byte
	server *httptest.Server
}

func newRelease(t *testing.T, version, line, program string, sign bool) *testRelease {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pqKey, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	zw.Write([]byte(program))
	zw.Close()
	name := Asset(version, line, runtime.GOOS, runtime.GOARCH)
	sum := sha256.Sum256(packed.Bytes())
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	r := &testRelease{
		keys:  update.Keys{Ed25519: pub, MLDSA65: pqKey.PublicKey()},
		files: map[string][]byte{name: packed.Bytes(), sumsName: sums},
	}
	if sign {
		r.files[sigName] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sums)))
		pqSig, err := pqKey.Sign(nil, sums, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.files[pqSigName] = []byte(base64.StdEncoding.EncodeToString(pqSig))
	}
	r.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/repos/"+update.Repo+"/releases/tags/v"+version {
			var assets []map[string]any
			for n, b := range r.files {
				assets = append(assets, map[string]any{"name": n, "browser_download_url": r.server.URL + "/files/" + n, "size": len(b)})
			}
			json.NewEncoder(w).Encode(map[string]any{"assets": assets})
			return
		}
		if b, ok := r.files[strings.TrimPrefix(req.URL.Path, "/files/")]; ok {
			w.Write(b)
			return
		}
		http.NotFound(w, req)
	}))
	t.Cleanup(r.server.Close)
	return r
}

func script(info Info) string {
	b, _ := json.Marshal(info)
	return "#!/bin/sh\necho '" + string(b) + "'\n"
}

func newManager(t *testing.T, r *testRelease, version string) *Manager {
	t.Helper()
	dir := t.TempDir()
	builtIn := filepath.Join(dir, "builtin-core")
	if err := os.WriteFile(builtIn, []byte(script(Info{Build: version, Line: Full, Mihomo: "v1.19.35-full.1"})), 0o700); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Dir: filepath.Join(dir, "cores"), Version: version, Release: true, BuiltInPath: builtIn}
	if r != nil {
		m.api, m.keys = r.server.URL, r.keys
	}
	return m
}

func TestSelectDownloadsChecksAndRuns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test core is a shell script")
	}
	r := newRelease(t, "1.2.3", Compat, script(Info{Build: "1.2.3", Line: Compat, Mihomo: "v1.19.35-compat.2"}), true)
	m := newManager(t, r, "1.2.3")
	m.Start()
	if got := m.Path(); got != m.BuiltInPath {
		t.Fatalf("Path before a choice = %s, want the built-in core", got)
	}
	if err := m.Select(context.Background(), Compat); err != nil {
		t.Fatal(err)
	}
	if got, want := m.Path(), filepath.Join(m.Dir, "1.2.3", Compat, "flint-core"); got != want {
		t.Fatalf("Path = %s, want %s", got, want)
	}
	if dir, line := m.HelperCore(); line != Compat || dir == "" {
		t.Fatalf("HelperCore = %q, %q", dir, line)
	}
	program, err := verify(filepath.Join(m.Dir, "1.2.3", Compat), r.keys, "1.2.3", Compat, runtime.GOOS, runtime.GOARCH)
	if err != nil || !strings.Contains(string(program), `"line":"compat"`) {
		t.Fatalf("the kept folder does not check again: %v", err)
	}
	st := m.State()
	if st.Selected != Compat || st.Active != Compat {
		t.Fatalf("State = %+v", st)
	}
	if m.Expected() == "" {
		t.Fatal("Expected is empty")
	}
	// The choice is the file's: another process sees it.
	other := &Manager{Dir: m.Dir, Version: "1.2.3", Release: true, BuiltInPath: m.BuiltInPath}
	if other.Selected() != Compat {
		t.Fatal("the choice is not on disk")
	}
	if err := m.Remove(Compat); err == nil {
		t.Fatal("the chosen core was removed")
	}
	if err := m.Select(context.Background(), Full); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(Compat); err != nil {
		t.Fatal(err)
	}
	if m.Path() != m.BuiltInPath {
		t.Fatal("Path does not fall back to the built-in core")
	}
}

func TestDownloadRefuses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test core is a shell script")
	}
	for name, c := range map[string]struct {
		sign    bool
		info    Info
		tamper  bool
		release bool
		wantErr string
	}{
		"unsigned":     {sign: false, info: Info{Build: "1.2.3", Line: Compat}, release: true, wantErr: "not signed"},
		"other build":  {sign: true, info: Info{Build: "1.2.2", Line: Compat}, release: true, wantErr: "not compat of 1.2.3"},
		"other line":   {sign: true, info: Info{Build: "1.2.3", Line: Mainline}, release: true, wantErr: "not compat of 1.2.3"},
		"tampered":     {sign: true, info: Info{Build: "1.2.3", Line: Compat}, tamper: true, release: true, wantErr: "not the one the release signed"},
		"hand-built":   {sign: true, info: Info{Build: "1.2.3", Line: Compat}, release: false, wantErr: "built by hand"},
		"unknown line": {sign: true, info: Info{Build: "1.2.3", Line: "nope"}, release: true, wantErr: "no core"},
	} {
		t.Run(name, func(t *testing.T) {
			line := Compat
			if name == "unknown line" {
				line = "nope"
			}
			r := newRelease(t, "1.2.3", Compat, script(c.info), c.sign)
			if c.tamper {
				for n := range r.files {
					if strings.HasSuffix(n, ".gz") {
						r.files[n] = append(r.files[n], 0)
					}
				}
			}
			m := newManager(t, r, "1.2.3")
			m.Release = c.release
			err := m.Select(context.Background(), line)
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("Select = %v, want an error with %q", err, c.wantErr)
			}
			if m.Selected() != Full || m.Path() != m.BuiltInPath {
				t.Fatal("a failed choice changed what runs")
			}
		})
	}
}

func TestVerifyNeedsBothSignatures(t *testing.T) {
	r := newRelease(t, "1.2.3", Compat, "program", true)
	dir := t.TempDir()
	for n, b := range r.files {
		target := n
		if strings.HasSuffix(n, ".gz") {
			target = gzName
		}
		os.WriteFile(filepath.Join(dir, target), b, 0o600)
	}
	if _, err := verify(dir, r.keys, "1.2.3", Compat, runtime.GOOS, runtime.GOARCH); err != nil {
		t.Fatalf("a signed core does not check: %v", err)
	}
	if _, err := verify(dir, r.keys, "1.2.4", Compat, runtime.GOOS, runtime.GOARCH); err == nil {
		t.Fatal("a core of another version checks")
	}
	os.WriteFile(filepath.Join(dir, pqSigName), []byte("\n"), 0o600)
	if _, err := verify(dir, r.keys, "1.2.3", Compat, runtime.GOOS, runtime.GOARCH); err == nil {
		t.Fatal("a core with an empty ML-DSA-65 signature checks")
	}
	os.Remove(filepath.Join(dir, pqSigName))
	if _, err := verify(dir, r.keys, "1.2.3", Compat, runtime.GOOS, runtime.GOARCH); err == nil {
		t.Fatal("a core without the ML-DSA-65 signature checks")
	}
}

// A copy built by hand carries the other lines beside the built-in core: each
// can be chosen, runs from there and is never removed.
func TestCarriedCores(t *testing.T) {
	m := newManager(t, nil, "1.2.3")
	m.Release = false
	dir := filepath.Dir(m.BuiltInPath)
	if st := m.State(); st.CanDownload || st.Selected != Full {
		t.Fatalf("with nothing beside: %+v", st)
	}
	for _, line := range Lines()[1:] {
		if err := os.WriteFile(Beside(dir, line, runtime.GOOS), []byte(line), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	st := m.State()
	if !st.CanDownload || st.Selected != Full || st.Active != Full {
		t.Fatalf("State = %+v", st)
	}
	for _, line := range st.Lines {
		if !line.BuiltIn || line.State != "ready" {
			t.Errorf("%s: %+v", line.ID, line)
		}
	}
	for _, line := range []string{Mainline, Compat} {
		if err := m.Select(context.Background(), line); err != nil {
			t.Fatal(err)
		}
		if got := m.Path(); got != Beside(dir, line, runtime.GOOS) {
			t.Errorf("Path = %s", got)
		}
		if folder, chosen := m.HelperCore(); folder != "" || chosen != line {
			t.Errorf("HelperCore = %q, %q", folder, chosen)
		}
		if b, err := ReadBeside(dir, line, false); err != nil || string(b) != line {
			t.Errorf("ReadBeside = %q, %v", b, err)
		}
	}
	if err := m.Remove(Mainline); err == nil {
		t.Error("a carried core was removed")
	}
	// A release takes no core that is only beside it.
	if _, err := ReadBeside(dir, Compat, true); err == nil {
		t.Error("a release read a core beside it")
	}
	m.Release = true
	if m.Path() != m.BuiltInPath {
		t.Error("a release ran a core beside it")
	}
}
