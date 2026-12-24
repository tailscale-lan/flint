// Package cores lets the person choose which build of mihomo runs.
//
// The app carries one core, the built-in line go.mod pins (full). Every
// release also publishes the other lines (internal/cores/lines/*.mod) for
// each system, gzipped, under the release's signed SHA256SUMS. A core
// speaks Flint's frames, which may change from one release to the next, so
// a core is taken only from the release of the app's own version, and is
// downloaded again after the app is updated. A copy built by hand follows no
// release: it carries the other lines beside the built-in one, as
// flint-core-<line>, and downloads nothing.
//
// A downloaded core lives in <data>/cores/<version>/<line>/: the gzipped
// file as the release has it with the signed sums beside it (what the
// helper installer checks again as root), and the unpacked program the app
// runs for the proxy modes. The tunnel runs the core installed with the
// helper; see VerifyDir.
package cores

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oviron/flint/internal/say"
	"github.com/oviron/flint/internal/update"
)

// The lines. Full is built in.
const (
	Compat   = "compat"
	Mainline = "mainline"
	Full     = "full"
)

// BuiltIn is the line the app carries.
const BuiltIn = Full

// Unknown is what Running says when a core runs that is not known yet.
const Unknown = "?"

//go:embed lines/*.mod
var lineFiles embed.FS

// Line is one core the person may choose.
type Line struct {
	ID string `json:"id"`
	// BuiltIn: the app carries it; it needs no download. Every line of a
	// copy built by hand is one.
	BuiltIn bool `json:"builtIn,omitempty"`
	// Mihomo is the version of mihomo it links.
	Mihomo string `json:"mihomo"`
	// State is "ready", "absent" (not downloaded) or "downloading".
	State string `json:"state"`
	// Progress, while downloading, from 0 to 1.
	Progress float64 `json:"progress,omitempty"`
	// Size is the download in bytes, once known.
	Size int64 `json:"size,omitempty"`
	// Error is why the last download of this line failed.
	Error string `json:"error,omitempty"`
}

// State is what the windows show.
type State struct {
	// Selected is the line the person chose.
	Selected string `json:"selected"`
	// Active is the line that runs on the next start, and runs now if the
	// connection started since the choice: the chosen one once it is
	// ready, the built-in one until then.
	Active string `json:"active"`
	// CanDownload: every line can be had, downloaded from the release or
	// carried by the app.
	CanDownload bool   `json:"canDownload"`
	Lines       []Line `json:"lines"`
}

// Manager keeps the downloaded cores and the choice.
type Manager struct {
	// Dir is where the cores and the choice are kept: <data>/cores.
	Dir string
	// Version is the version of the app; Release says it came from the
	// release workflow and has a release to download from.
	Version string
	Release bool
	// BuiltInPath is the core beside the app.
	BuiltInPath string
	// Proxy gives the local port while connected; see update.NewClient.
	Proxy func() string
	// Changed is told when the state changes, the progress of a download
	// too; Settled only when a choice or a core on disk did.
	Changed, Settled func()
	// Running, when set, says which line the core that runs now is, ""
	// when none runs: that core is not removed.
	Running func() string

	// api is the GitHub API, a test server in tests; keys check the sums.
	api  string
	keys update.Keys
	// goos and goarch name the system the cores are for.
	goos, goarch string

	once    sync.Once
	mu      sync.Mutex
	builtIn string // mihomo version of the built-in core, once known
	// choices counts the choices made, so that a download that ends late
	// does not undo a newer one.
	choices     int
	downloading map[string]*Line
	errs        map[string]string
	// hashes caches the SHA-256 of a core file by path, size and time.
	hashes map[string]fileHash
}

type fileHash struct {
	size int64
	mod  time.Time
	sum  string
}

type choice struct {
	Line string `json:"line"`
}

func (m *Manager) init() { m.once.Do(m.setup) }

func (m *Manager) setup() {
	if m.api == "" {
		m.api = "https://api.github.com"
	}
	if m.keys.Ed25519 == nil {
		m.keys = update.ProjectKeys()
	}
	m.goos = cmp.Or(m.goos, runtime.GOOS)
	m.goarch = cmp.Or(m.goarch, runtime.GOARCH)
	if m.downloading == nil {
		m.downloading = map[string]*Line{}
		m.errs = map[string]string{}
		m.hashes = map[string]fileHash{}
	}
}

// Start drops the cores of other versions and fetches the chosen core of
// this version if it is missing, as after an update.
func (m *Manager) Start() {
	m.init()
	if entries, err := os.ReadDir(m.Dir); err == nil {
		for _, e := range entries {
			if e.IsDir() && e.Name() != m.Version {
				_ = os.RemoveAll(filepath.Join(m.Dir, e.Name()))
			}
		}
	}
	// What a download that broke off left.
	if entries, err := os.ReadDir(filepath.Join(m.Dir, m.Version)); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".new") {
				_ = os.RemoveAll(filepath.Join(m.Dir, m.Version, e.Name()))
			}
		}
	}
	go m.ReadBuiltIn()
	if selected := m.Selected(); selected != BuiltIn && m.Release && !m.ready(selected) {
		go func() { _ = m.Download(context.Background(), selected) }()
	}
}

// ReadBuiltIn asks the built-in core which mihomo it links, for State.
func (m *Manager) ReadBuiltIn() {
	if info, err := Run(m.BuiltInPath); err == nil {
		m.mu.Lock()
		m.builtIn = info.Mihomo
		m.mu.Unlock()
		m.changed()
	}
}

// Selected is the line the person chose. It is read from the file each
// time: the command line may choose while the app runs.
func (m *Manager) Selected() string {
	b, err := os.ReadFile(filepath.Join(m.Dir, "selected.json"))
	if err != nil {
		return BuiltIn
	}
	var c choice
	if json.Unmarshal(b, &c) != nil || !known(c.Line) {
		return BuiltIn
	}
	return c.Line
}

func (m *Manager) changed() {
	if m.Changed != nil {
		m.Changed()
	}
}

func (m *Manager) settled() {
	m.changed()
	if m.Settled != nil {
		m.Settled()
	}
}

// Lines are the lines: the built-in one, then mainline, compat and any other
// in the order of their names.
func Lines() []string {
	lines := []string{BuiltIn}
	entries, _ := lineFiles.ReadDir("lines")
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".mod"); ok {
			lines = append(lines, name)
		}
	}
	rank := func(line string) int {
		if i := slices.Index([]string{Mainline, Compat}, line); i >= 0 {
			return i
		}
		return 2
	}
	slices.SortStableFunc(lines[1:], func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })
	return lines
}

func known(line string) bool { return slices.Contains(Lines(), line) }

// mihomoOf reads the mihomo version a line's module file pins: its replace
// when it has one, else its require.
func mihomoOf(line string) string {
	b, err := lineFiles.ReadFile("lines/" + line + ".mod")
	if err != nil {
		return ""
	}
	var required, replaced string
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		switch {
		case len(f) == 5 && f[0] == "replace" && f[1] == mihomoModule && f[2] == "=>":
			replaced = f[4]
		case len(f) == 2 && f[0] == mihomoModule:
			required = f[1]
		case len(f) == 3 && f[0] == "require" && f[1] == mihomoModule:
			required = f[2]
		}
	}
	return cmp.Or(replaced, required)
}

// State is the state now.
func (m *Manager) State() State {
	m.init()
	selected := m.Selected()
	m.mu.Lock()
	defer m.mu.Unlock()
	s := State{Selected: selected, CanDownload: true}
	s.Active = BuiltIn
	for _, id := range Lines() {
		line := Line{ID: id, State: "absent", Error: m.errs[id]}
		switch {
		case id == BuiltIn:
			line.BuiltIn, line.State, line.Mihomo = true, "ready", m.builtIn
		case m.carried(id):
			line.BuiltIn, line.State = true, "ready"
		case m.downloading[id] != nil:
			line = *m.downloading[id]
		case m.readyLocked(id):
			line.State = "ready"
		}
		if id != BuiltIn {
			line.Mihomo = mihomoOf(id)
		}
		if line.State != "ready" && !m.Release {
			s.CanDownload = false
		}
		if id == s.Selected && line.State == "ready" {
			s.Active = id
		}
		s.Lines = append(s.Lines, line)
	}
	return s
}

// dir is where a line's core for this version is kept.
func (m *Manager) dir(line string) string { return filepath.Join(m.Dir, m.Version, line) }

// Beside is where the app keeps the core of a line it carries, next to the
// built-in one in the folder dir.
func Beside(dir, line, goos string) string {
	name := "flint-core-" + line
	if goos == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}

func (m *Manager) beside(line string) string {
	return Beside(filepath.Dir(m.BuiltInPath), line, m.goos)
}

// carried says whether the app carries a line besides the built-in one. A
// release never does: what is beside it did not come with it.
func (m *Manager) carried(line string) bool {
	if m.Release || line == BuiltIn {
		return false
	}
	_, err := os.Stat(m.beside(line))
	return err == nil
}

// program is the unpacked core of a line.
func (m *Manager) program(line string) string {
	if m.carried(line) {
		return m.beside(line)
	}
	return filepath.Join(m.dir(line), programName(m.goos))
}

func programName(goos string) string {
	if goos == "windows" {
		return "flint-core.exe"
	}
	return "flint-core"
}

func (m *Manager) runningLine() string {
	if m.Running == nil {
		return ""
	}
	return m.Running()
}

func (m *Manager) busy(line string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.downloading[line] != nil
}

func (m *Manager) ready(line string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readyLocked(line)
}

func (m *Manager) readyLocked(line string) bool {
	if line == BuiltIn {
		return true
	}
	if !m.Release {
		return m.carried(line)
	}
	// The folder is put in place whole; a program left without its
	// archive, as Windows may leave a file in use, is not a core to run.
	for _, path := range []string{m.program(line), filepath.Join(m.dir(line), gzName)} {
		if _, err := os.Stat(path); err != nil {
			return false
		}
	}
	return true
}

// Path is the core to run now: the chosen one once it is ready, else the
// built-in one.
func (m *Manager) Path() string {
	if m == nil {
		return ""
	}
	m.init()
	selected := m.Selected()
	m.mu.Lock()
	defer m.mu.Unlock()
	if selected != BuiltIn && m.readyLocked(selected) {
		return m.program(selected)
	}
	return m.BuiltInPath
}

// HelperCore is the chosen core for the helper installer to check and
// copy (flintctl helper install -core-dir DIR -core-line LINE): its folder
// and its line; no folder for a line the app carries, which the installer
// takes from beside itself, and no line when the built-in core runs. A download of the chosen
// core under way is waited for, up to two minutes, so that one prompt
// installs the helper with it, as after an update of the app.
func (m *Manager) HelperCore() (dir, line string) {
	if m == nil {
		return "", ""
	}
	m.init()
	selected := m.Selected()
	if selected == BuiltIn {
		return "", ""
	}
	for deadline := time.Now().Add(2 * time.Minute); m.busy(selected) && time.Now().Before(deadline); {
		time.Sleep(250 * time.Millisecond)
	}
	if !m.ready(selected) {
		return "", ""
	}
	if m.carried(selected) {
		return "", selected
	}
	return m.dir(selected), selected
}

// Expected is the SHA-256 of the core Path names, which the helper's core
// has to be for the tunnel; "" when it cannot be read.
func (m *Manager) Expected() string {
	if m == nil {
		return ""
	}
	path := m.Path()
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	m.mu.Lock()
	if h, ok := m.hashes[path]; ok && h.size == info.Size() && h.mod.Equal(info.ModTime()) {
		m.mu.Unlock()
		return h.sum
	}
	m.mu.Unlock()
	sum, err := HashFile(path)
	if err != nil {
		return ""
	}
	m.mu.Lock()
	m.hashes[path] = fileHash{size: info.Size(), mod: info.ModTime(), sum: sum}
	m.mu.Unlock()
	return sum
}

// HashFile is the SHA-256 of a file, in hex.
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Select makes line the chosen one. A line that is not ready is fetched
// first; the choice holds only once it is.
func (m *Manager) Select(ctx context.Context, line string) error {
	m.init()
	if !known(line) {
		return say.Errorf("there is no core %q", line)
	}
	if line != BuiltIn && !m.Release && !m.carried(line) {
		return say.New("this copy was built by hand: other cores come with releases")
	}
	m.mu.Lock()
	m.choices++
	choice := m.choices
	m.mu.Unlock()
	before := m.Selected()
	// A download of the line already under way, as after an update, is
	// waited for rather than refused.
	for m.busy(line) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if line != BuiltIn && !m.ready(line) {
		if err := m.Download(ctx, line); err != nil {
			return err
		}
	}
	// A newer choice made while this one downloaded stands.
	// So does one the command line made meanwhile.
	m.mu.Lock()
	newer := m.choices != choice
	m.mu.Unlock()
	if newer || m.Selected() != before {
		return nil
	}
	err := m.save(line)
	m.settled()
	return err
}

func (m *Manager) save(line string) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(choice{Line: line})
	// A name of its own: the app and the command line may write at once.
	f, err := os.CreateTemp(m.Dir, "selected-*.json")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(m.Dir, "selected.json"))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// Remove deletes a downloaded core that is not chosen.
func (m *Manager) Remove(line string) error {
	m.init()
	if line == BuiltIn || !known(line) || m.carried(line) {
		return say.Errorf("there is no downloaded core %q", line)
	}
	if m.Selected() == line {
		return say.New("the chosen core cannot be removed; choose another first")
	}
	if running := m.runningLine(); running == line || running == Unknown {
		return say.New("the core runs; it can be removed once the connection is off")
	}
	m.mu.Lock()
	if m.downloading[line] != nil {
		m.mu.Unlock()
		return say.New("the core is being downloaded")
	}
	delete(m.errs, line)
	m.mu.Unlock()
	err := os.RemoveAll(m.dir(line))
	m.settled()
	return err
}

// Asset is the release file of a line's core for a system.
func Asset(version, line, goos, goarch string) string {
	os := map[string]string{"darwin": "macos", "windows": "windows", "linux": "linux"}[goos]
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[goarch]
	return "Flint-" + version + "-core-" + line + "-" + os + "-" + arch + ".gz"
}

// The files of a downloaded core.
const (
	gzName    = "core.gz"
	sumsName  = "SHA256SUMS"
	sigName   = "SHA256SUMS.sig"
	pqSigName = "SHA256SUMS.mldsa65.sig"
)

// maxCore bounds a core, packed and unpacked.
const maxCore = 256 << 20

type release struct {
	Assets []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// Download fetches a line's core for this version from this version's
// release, checks it and unpacks it.
func (m *Manager) Download(ctx context.Context, line string) error {
	m.init()
	if line == BuiltIn || !known(line) {
		return say.Errorf("there is no core %q to download", line)
	}
	if !m.Release {
		return say.New("this copy was built by hand: other cores come with releases")
	}
	m.mu.Lock()
	if m.downloading[line] != nil {
		m.mu.Unlock()
		return say.New("the core is being downloaded")
	}
	progress := &Line{ID: line, State: "downloading"}
	m.downloading[line] = progress
	delete(m.errs, line)
	m.mu.Unlock()
	m.changed()
	err := m.download(ctx, line, progress)
	m.mu.Lock()
	delete(m.downloading, line)
	if err != nil {
		m.errs[line] = err.Error()
	}
	m.mu.Unlock()
	m.settled()
	return err
}

func (m *Manager) download(ctx context.Context, line string, progress *Line) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	client := update.NewClient(m.Proxy)
	var r release
	b, err := m.get(ctx, client, m.api+"/repos/"+update.Repo+"/releases/tags/v"+m.Version, 1<<20, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return say.Errorf("GitHub's answer does not read: %w", err)
	}
	find := func(name string) (string, int64) {
		for _, a := range r.Assets {
			if a.Name == name {
				return a.URL, a.Size
			}
		}
		return "", 0
	}
	name := Asset(m.Version, line, m.goos, m.goarch)
	coreURL, size := find(name)
	sumsURL, _ := find(sumsName)
	sigURL, _ := find(sigName)
	if coreURL == "" {
		return say.Errorf("the release has no %s", name)
	}
	pqURL, _ := find(pqSigName)
	if sumsURL == "" || sigURL == "" || pqURL == "" {
		return say.New("the release is not signed with the project's key")
	}
	files := map[string][]byte{}
	for _, f := range []struct{ name, url string }{{sumsName, sumsURL}, {sigName, sigURL}} {
		if files[f.name], err = m.get(ctx, client, f.url, 64<<10, nil); err != nil {
			return err
		}
	}
	if files[pqSigName], err = m.get(ctx, client, pqURL, 16<<10, nil); err != nil {
		return err
	}
	if !m.keys.Check(files[sumsName], files[sigName], files[pqSigName]) {
		return say.New("the release is not signed with the project's key")
	}
	m.mu.Lock()
	progress.Size = size
	m.mu.Unlock()
	files[gzName], err = m.get(ctx, client, coreURL, maxCore, func(n int64) {
		if size > 0 {
			m.mu.Lock()
			progress.Progress = float64(n) / float64(size)
			m.mu.Unlock()
			m.changed()
		}
	})
	if err != nil {
		return err
	}
	dir := m.dir(line)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), line+"-*.new")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(tmp, name), b, 0o600); err != nil {
			return err
		}
	}
	program, err := verify(tmp, m.keys, m.Version, line, m.goos, m.goarch)
	if err != nil {
		return err
	}
	path := filepath.Join(tmp, programName(m.goos))
	if err := os.WriteFile(path, program, 0o700); err != nil {
		return err
	}
	// The program has to say it is the line of this version.
	info, err := Run(path)
	if err != nil {
		return say.Errorf("the downloaded core does not run: %w", err)
	}
	if info.Build != m.Version || info.Line != line {
		return say.Errorf("the downloaded core is %s of %s, not %s of %s", info.Line, info.Build, line, m.Version)
	}
	_ = os.RemoveAll(dir)
	return os.Rename(tmp, dir)
}

// get fetches a URL, up to limit bytes, telling seen how many came.
func (m *Manager) get(ctx context.Context, client *http.Client, url string, limit int64, seen func(int64)) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flint/"+m.Version)
	resp, err := client.Do(req)
	if err != nil {
		// The address says nothing to the person; what went wrong does.
		var uerr *neturl.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return nil, say.Errorf("GitHub did not answer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, say.Errorf("GitHub answered %s", resp.Status)
	}
	var buf bytes.Buffer
	var body io.Reader = io.LimitReader(resp.Body, limit+1)
	if seen != nil {
		body = &counter{r: body, seen: seen}
	}
	if _, err := io.Copy(&buf, body); err != nil {
		return nil, say.Errorf("the download broke off: %w", err)
	}
	if int64(buf.Len()) > limit {
		return nil, say.New("GitHub's answer is larger than expected")
	}
	return buf.Bytes(), nil
}

type counter struct {
	r    io.Reader
	n    int64
	last time.Time
	seen func(int64)
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if time.Since(c.last) > 200*time.Millisecond || err != nil {
		c.last = time.Now()
		c.seen(c.n)
	}
	return n, err
}

// ReadBeside reads the core of a line the app carries, for the helper
// installer: like the built-in one it comes from the installer's own folder.
// A release carries none and takes a core only by VerifyDir.
func ReadBeside(dir, line string, release bool) ([]byte, error) {
	if release || line == BuiltIn || !known(line) {
		return nil, say.Errorf("there is no core %q", line)
	}
	return os.ReadFile(Beside(dir, line, runtime.GOOS))
}

// VerifyDir checks a downloaded core's folder as the helper installer does,
// as root: the sums are signed with the project's key, they name the file
// of this build's line for this system, and the gzipped file is the one
// they name. It returns the unpacked program, read once: what is checked is
// what is written.
func VerifyDir(dir, version, line string) ([]byte, error) {
	if line == BuiltIn || !known(line) {
		return nil, say.Errorf("there is no core %q", line)
	}
	return verify(dir, update.ProjectKeys(), version, line, runtime.GOOS, runtime.GOARCH)
}

func verify(dir string, keys update.Keys, version, line, goos, goarch string) ([]byte, error) {
	read := func(name string, limit int64) ([]byte, error) {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, limit+1))
		if err == nil && int64(len(b)) > limit {
			err = say.Errorf("%s is larger than expected", name)
		}
		return b, err
	}
	sums, err := read(sumsName, 64<<10)
	if err != nil {
		return nil, err
	}
	sig, err := read(sigName, 4<<10)
	if err != nil {
		return nil, err
	}
	// A core needs both signatures: what root runs is held to more than an
	// update, which takes a release signed before ML-DSA-65 was added.
	pqSig, err := read(pqSigName, 16<<10)
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(bytes.TrimSpace(pqSig)) == 0) {
		return nil, say.New("the core is not signed with the project's key")
	}
	if err != nil {
		return nil, err
	}
	if !keys.Check(sums, sig, pqSig) {
		return nil, say.New("the core is not signed with the project's key")
	}
	want, err := update.HashOf(sums, Asset(version, line, goos, goarch))
	if err != nil {
		return nil, err
	}
	packed, err := read(gzName, maxCore)
	if err != nil {
		return nil, err
	}
	got := sha256.Sum256(packed)
	if hex.EncodeToString(got[:]) != want {
		return nil, say.New("the core is not the one the release signed")
	}
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, say.Errorf("the core does not unpack: %w", err)
	}
	program, err := io.ReadAll(io.LimitReader(zr, maxCore+1))
	if err != nil {
		return nil, say.Errorf("the core does not unpack: %w", err)
	}
	if len(program) > maxCore {
		return nil, say.New("the core is larger than expected")
	}
	return program, nil
}

// Run asks a core what it is.
func Run(path string) (Info, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-version")
	hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return Info{}, err
	}
	var info Info
	if err := json.Unmarshal(out, &info); err != nil {
		return Info{}, say.Errorf("the core answered nonsense: %w", err)
	}
	return info, nil
}
