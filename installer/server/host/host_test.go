package host

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/installer/server/answers"
)

// fakeEngine stands in for engine.sh: it writes the version of its own bundle into the install, as the real
// one does with its images, unless the install has a file named broken.
const fakeEngine = `set -e
dir=$2
echo "==> Snapshot"
if [ "$3" = --rollback ]; then
	cp "$dir/.env.before" "$dir/.env"
	exit 0
fi
[ ! -e "$dir/broken" ] || { echo "eigenpost: the webmail did not start" >&2; echo "==> Undoing the upgrade"; exit 1; }
cp "$dir/.env" "$dir/.env.before"
echo "WEBMAIL_IMAGE=ghcr.io/eigenpost/webmail:$(cat "$(dirname "$0")/VERSION")" >"$dir/.env"
echo "==> Done"
`

func bundleFiles(version string) map[string]string {
	return map[string]string{
		"VERSION":                         version + "\n",
		"engine.sh":                       fakeEngine,
		"bin/eigenpost-" + runtime.GOARCH: "program of " + version,
	}
}

func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	zipped := gzip.NewWriter(&b)
	w := tar.NewWriter(zipped)
	for _, dir := range []string{"eigenpost-server/", "eigenpost-server/bin/"} {
		if err := w.WriteHeader(&tar.Header{Name: dir, Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		if err := w.WriteHeader(&tar.Header{Name: "eigenpost-server/" + name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), zipped.Close()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// server is a host running version, whose newest release is newest.
func newServer(t *testing.T, version, newest string) (h *Host, release *Release) {
	t.Helper()
	root := t.TempDir()
	packed := archive(t, bundleFiles(newest))
	sum := sha256.Sum256(packed)
	release = &Release{Version: newest, AutoFrom: strings.SplitN(newest, ".", 2)[0] + ".0.0", Notes: "https://example.org/notes", SHA256: hex.EncodeToString(sum[:])}
	mux := http.NewServeMux()
	mux.HandleFunc("/release.json", func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(release) })
	mux.HandleFunc("/"+archiveName, func(w http.ResponseWriter, _ *http.Request) { w.Write(packed) })
	site := httptest.NewServer(mux)
	t.Cleanup(site.Close)
	h = &Host{
		Lib: filepath.Join(root, "lib"), Bin: filepath.Join(root, "bin", "eigenpost"),
		State: filepath.Join(root, "state"), Releases: site.URL, Dir: filepath.Join(root, "install"),
	}
	unpacked := filepath.Join(root, "unpacked")
	for name, body := range bundleFiles(version) {
		write(t, filepath.Join(unpacked, name), body)
	}
	write(t, filepath.Join(h.Dir, ".env"), "AUTH_IMAGE=ghcr.io/eigenpost/auth:"+version+"\nWEBMAIL_IMAGE=ghcr.io/eigenpost/webmail:"+version+"\n")
	if err := h.Activate(unpacked); err != nil {
		t.Fatal(err)
	}
	return h, release
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// expect checks which version the install runs and whose the eigenpost command is.
func expect(t *testing.T, h *Host, version string) {
	t.Helper()
	if v, err := h.Version(); err != nil || v != version {
		t.Errorf("the install runs %q (%v), want %s", v, err, version)
	}
	if b, err := os.ReadFile(h.Bin); err != nil || string(b) != "program of "+version {
		t.Errorf("the command is %q (%v), want %s's", b, err, version)
	}
	left, err := filepath.Glob(filepath.Join(h.Lib, "download.*"))
	if err != nil || len(left) > 0 {
		t.Errorf("left behind: %v (%v)", left, err)
	}
}

func upgradeNow(t *testing.T, h *Host) error {
	t.Helper()
	release, err := h.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	r, err := h.Upgradable(context.Background())
	if err != nil {
		return err
	}
	return h.Upgrade(context.Background(), r, io.Discard)
}

func TestUpgradeAndRollback(t *testing.T) {
	h, _ := newServer(t, "1.0.0", "1.2.0")
	expect(t, h, "1.0.0")
	if err := upgradeNow(t, h); err != nil {
		t.Fatal(err)
	}
	expect(t, h, "1.2.0")
	if op, err := h.LastOperation(); err != nil || op.State != Done || op.From != "1.0.0" || op.To != "1.2.0" || op.Step != "Done" {
		t.Errorf("operation %+v (%v)", op, err)
	}
	if err := upgradeNow(t, h); !errors.Is(err, ErrNewest) {
		t.Errorf("a second upgrade: %v, want ErrNewest", err)
	}
	if err := h.Rollback(io.Discard); err != nil {
		t.Fatal(err)
	}
	expect(t, h, "1.0.0")
}

func TestUpgrade_FailedKeepsTheOldVersion(t *testing.T) {
	h, _ := newServer(t, "1.0.0", "1.2.0")
	write(t, filepath.Join(h.Dir, "broken"), "")
	if err := upgradeNow(t, h); err == nil || err.Error() != "the webmail did not start" {
		t.Errorf("error %v, want the engine's reason", err)
	}
	expect(t, h, "1.0.0")
	if op, err := h.LastOperation(); err != nil || op.State != Failed || op.Error != "the webmail did not start" || op.Ended == nil {
		t.Errorf("operation %+v (%v)", op, err)
	}
}

func TestUpgrade_WrongChecksumChangesNothing(t *testing.T) {
	h, release := newServer(t, "1.0.0", "1.2.0")
	release.SHA256 = strings.Repeat("0", 64)
	if err := upgradeNow(t, h); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("error %v, want the checksum's", err)
	}
	expect(t, h, "1.0.0")
}

func TestUpgradable_MajorVersionIsAskedAbout(t *testing.T) {
	h, _ := newServer(t, "1.4.0", "2.0.0")
	var major *MajorError
	if err := upgradeNow(t, h); !errors.As(err, &major) || major.Release.Version != "2.0.0" || major.Release.Notes == "" {
		t.Fatalf("%v, want a MajorError with the release and its notes", err)
	}
	expect(t, h, "1.4.0")
	if err := h.Upgrade(t.Context(), major.Release, io.Discard); err != nil {
		t.Errorf("once agreed to: %v", err)
	}
	expect(t, h, "2.0.0")
}

func TestSupported_RefusesFromBefore1(t *testing.T) {
	h, _ := newServer(t, "1.0.0", "1.0.0")
	if err := h.Supported(); err != nil {
		t.Errorf("1.0.0: %v", err)
	}
	write(t, filepath.Join(h.Dir, ".env"), "WEBMAIL_IMAGE=ghcr.io/eigenpost/webmail:0.19.0\n")
	if err := h.Supported(); err == nil || !strings.Contains(err.Error(), "#to-10") {
		t.Errorf("0.19.0: %v, want the guide", err)
	}
	h.Dir = filepath.Join(t.TempDir(), "none")
	if err := h.Supported(); err != nil {
		t.Errorf("no install: %v", err)
	}
}

func TestUnpack_StaysInItsFolder(t *testing.T) {
	for name, head := range map[string]*tar.Header{
		"a path out": {Name: "../out", Typeflag: tar.TypeReg, Mode: 0o644},
		"a link out": {Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc"},
	} {
		var b bytes.Buffer
		zipped := gzip.NewWriter(&b)
		w := tar.NewWriter(zipped)
		if err := errors.Join(w.WriteHeader(head), w.Close(), zipped.Close()); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(t.TempDir(), "in")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := unpack(&b, dir); err == nil {
			t.Errorf("%s was unpacked", name)
		}
	}
}

func TestLock_OneAtATime(t *testing.T) {
	h, _ := newServer(t, "1.0.0", "1.0.0")
	release, err := h.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Lock(); !errors.Is(err, ErrBusy) {
		t.Errorf("a second lock: %v, want ErrBusy", err)
	}
	release()
	again, err := h.Lock()
	if err != nil {
		t.Fatalf("after the release: %v", err)
	}
	again()
}

func TestCloseInterrupted(t *testing.T) {
	h, _ := newServer(t, "1.0.0", "1.0.0")
	write(t, h.operationFile(), `{"kind":"upgrade","state":"running","step":"Images"}`)
	if err := h.CloseInterrupted(); err != nil {
		t.Fatal(err)
	}
	if op, err := h.LastOperation(); err != nil || op.State != Failed || op.Ended == nil {
		t.Errorf("operation %+v (%v), want it failed", op, err)
	}
}

func TestService(t *testing.T) {
	h, _ := newServer(t, "1.0.0", "1.2.0")
	upgraded := make(chan struct{})
	s := &server{host: h, logger: slog.New(slog.DiscardHandler), upgraded: func() { close(upgraded) }}
	call := func(method, path string) (int, map[string]any) {
		t.Helper()
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, httptest.NewRequest(method, path, nil))
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return w.Code, body
	}
	if code, body := call("GET", "/v1/status"); code != 200 || body["version"] != "1.0.0" || body["newest"] != nil {
		t.Errorf("status %d %v", code, body)
	}
	if code, body := call("GET", "/v1/status?newest"); code != 200 || body["newest"].(map[string]any)["version"] != "1.2.0" {
		t.Errorf("newest %d %v", code, body)
	}

	held, err := h.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if code, body := call("POST", "/v1/upgrade"); code != 409 || body["error"] != "busy" {
		t.Errorf("upgrade beside another %d %v", code, body)
	}
	held()

	if code, body := call("POST", "/v1/upgrade"); code != 202 || body["version"] != "1.2.0" {
		t.Fatalf("upgrade %d %v", code, body)
	}
	s.work.Wait()
	<-upgraded
	expect(t, h, "1.2.0")
	if code, body := call("POST", "/v1/upgrade"); code != 409 || body["error"] != "newest" {
		t.Errorf("upgrade of the newest %d %v", code, body)
	}
}

func TestService_RefusesMajor(t *testing.T) {
	h, _ := newServer(t, "1.0.0", "2.0.0")
	s := &server{host: h, logger: slog.New(slog.DiscardHandler)}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/upgrade", nil))
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"major"`) {
		t.Errorf("answer %d %s", w.Code, w.Body)
	}
	expect(t, h, "1.0.0")
}

// ask sends body to the service's path and answers the status and what it said.
func (s *server) testAsk(t *testing.T, path, body string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	return rec.Code, rec.Body.String()
}

func TestInstallRequest(t *testing.T) {
	h, _ := newServer(t, "1.0.0", "1.0.0")
	s := &server{host: h, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), upgraded: func() {}}
	const good = `{"kind":"mail","domain":"example.com","mailHost":"mail.example.com","adminHost":"admin.example.com"}`
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"an option as a name":  {strings.Replace(good, "example.com", "--rollback", 1), http.StatusBadRequest},
		"something it doesn't": {strings.Replace(good, "{", `{"image":"evil",`, 1), http.StatusBadRequest},
		"on an install":        {good, http.StatusConflict},
	} {
		if got, said := s.testAsk(t, "/v1/install", tc.body); got != tc.want {
			t.Errorf("%s: %d %s, want %d", name, got, said, tc.want)
		}
	}
	// A failed install from the browser is tried again, with the same names only.
	if err := h.save(&Operation{Kind: "install", State: Failed}); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(h.Dir, ".env"), "AUTH_IMAGE=a\nWEBMAIL_IMAGE=b\nEIGENPOST_DOMAIN=example.com\nEIGENPOST_MAIL_HOST=mail.example.com\nEIGENPOST_ADMIN_HOSTS=admin.example.com\n")
	a := answers.Answers{Kind: answers.KindMail, Domain: "example.com", MailHost: "mail.example.com", AdminHost: "admin.example.com"}
	if err := h.Installable(a); err != nil {
		t.Errorf("again: %v", err)
	}
	a.Domain = "example.org"
	if err := h.Installable(a); !errors.Is(err, ErrInstalled) {
		t.Errorf("again with another name: %v", err)
	}
}
