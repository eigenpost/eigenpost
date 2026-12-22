// Package host is Eigenpost's part on the server itself, outside the containers: the release's bundle, the
// install it runs, and going from one release to the next. The eigenpost command and its root service are
// both made of it. The work on the install is the bundle's engine.sh, which this starts and never replaces.
package host

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"golang.org/x/mod/semver"
)

// ErrBusy means another setup, upgrade or rollback holds the server.
var ErrBusy = errors.New("another setup, upgrade or rollback is running")

// Host is where things are on the server. New has the real places; tests use their own.
type Host struct {
	// Lib holds the bundles, one folder per version, and the links current and previous.
	Lib string
	// Bin is the eigenpost command, a link into the current bundle.
	Bin string
	// Unit is the service's systemd unit; "" where there is no systemd.
	Unit string
	// State holds what the last upgrade or rollback came to.
	State string
	// Releases is the address the newest release's files are under.
	Releases string
	// Dir is the install's folder.
	Dir string
}

const defaultDir = "/opt/eigenpost"

// New is this server. dir is the install's folder, "" for the one used last.
func New(dir string) (*Host, error) {
	h := &Host{
		Lib:      "/usr/local/lib/eigenpost",
		Bin:      "/usr/local/bin/eigenpost",
		State:    "/var/lib/eigenpost",
		Releases: "https://github.com/eigenpost/eigenpost/releases/latest/download",
		Dir:      dir,
	}
	// For tests, as the engine's own.
	if r := os.Getenv("EIGENPOST_RELEASES"); r != "" {
		h.Releases = strings.TrimSuffix(r, "/")
	}
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		h.Unit = "/etc/systemd/system/eigenpost.service"
	}
	if h.Dir != "" {
		return h, nil
	}
	kept, err := os.ReadFile(h.dirFile())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		h.Dir = defaultDir
	case err != nil:
		return nil, err
	default:
		h.Dir = strings.TrimSpace(string(kept))
	}
	return h, nil
}

func (h *Host) dirFile() string { return filepath.Join(h.State, "folder") }

// KeepDir remembers the install's folder for the next command.
func (h *Host) KeepDir() error {
	dir, err := filepath.Abs(h.Dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		return err
	}
	return os.WriteFile(h.dirFile(), []byte(dir+"\n"), 0o600)
}

// Current is the bundle in use, Previous the one before it.
func (h *Host) Current() string  { return filepath.Join(h.Lib, "current") }
func (h *Host) Previous() string { return filepath.Join(h.Lib, "previous") }

// BundleVersion is the version of the bundle in folder dir.
func BundleVersion(dir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, "VERSION"))
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(b))
	if !isVersion(v) {
		return "", fmt.Errorf("%s holds no version: %q", filepath.Join(dir, "VERSION"), v)
	}
	return v, nil
}

var versionForm = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func isVersion(v string) bool { return versionForm.MatchString(v) && semver.IsValid("v"+v) }

// newer reports whether version a is newer than b.
func newer(a, b string) bool { return semver.Compare("v"+a, "v"+b) > 0 }

// Setting is the value of name in the install's .env, "" when it has none.
func (h *Host) Setting(name string) (string, error) {
	f, err := os.Open(filepath.Join(h.Dir, ".env"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	value := ""
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if v, ok := strings.CutPrefix(lines.Text(), name+"="); ok {
			value = v
		}
	}
	return value, lines.Err()
}

// Installed reports whether there is an install in Dir, finished or not.
func (h *Host) Installed() (bool, error) {
	_, err := os.Stat(filepath.Join(h.Dir, ".env"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Version is the version the install runs, from its webmail's image: "" when it runs an image of the
// operator's own, whose version nothing says.
func (h *Host) Version() (string, error) {
	image, err := h.Setting("WEBMAIL_IMAGE")
	if err != nil {
		return "", err
	}
	image, _, _ = strings.Cut(image, "@")
	v := strings.TrimPrefix(image[strings.LastIndex(image, ":")+1:], "v")
	if !isVersion(v) {
		return "", nil
	}
	return v, nil
}

// Supported is an error for an install from before 1.0, when one service was all three: nothing here
// can work on it.
func (h *Host) Supported() error {
	webmail, err := h.Setting("WEBMAIL_IMAGE")
	if err != nil {
		return err
	}
	auth, err := h.Setting("AUTH_IMAGE")
	if err != nil {
		return err
	}
	if webmail != "" && auth == "" {
		return fmt.Errorf("%s holds an Eigenpost from before 1.0, which doesn't upgrade. How to move to 1.0: https://github.com/eigenpost/eigenpost/blob/main/docs/hosting/upgrading.md#to-10\nNothing was changed", h.Dir)
	}
	return nil
}

// SetupLink is the address first-time setup waits at, "" once it is done.
func (h *Host) SetupLink() (string, error) {
	code, err := os.ReadFile(filepath.Join(h.Dir, "admin-keys", "setup-code"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	hosts, err := h.Setting("EIGENPOST_ADMIN_HOSTS")
	if err != nil {
		return "", err
	}
	host, _, _ := strings.Cut(hosts, ",")
	if host == "" || len(strings.TrimSpace(string(code))) == 0 {
		return "", nil
	}
	return "https://" + host + "/setup?code=" + strings.TrimSpace(string(code)), nil
}

// Service is one of the install's containers.
type Service struct{ Name, State string }

// Services are the install's containers, those that did their one job and ended well left out.
func (h *Host) Services() ([]Service, error) {
	engine, err := containerEngine()
	if err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(h.Dir)
	if err != nil {
		return nil, err
	}
	out, err := exec.Command(engine, "ps", "-a",
		"--filter", "label=com.docker.compose.project.working_dir="+dir,
		"--format", "{{.Label \"com.docker.compose.service\"}}\t{{.Status}}").Output()
	if err != nil {
		return nil, fmt.Errorf("%s could not list the services: %w", engine, err)
	}
	var services []Service
	for line := range strings.Lines(string(out)) {
		name, state, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || strings.HasPrefix(state, "Exited (0)") {
			continue
		}
		services = append(services, Service{Name: name, State: state})
	}
	return services, nil
}

// containerEngine is the one the engine script picks too.
func containerEngine() (string, error) {
	for _, engine := range []string{"docker", "podman"} {
		if exec.Command(engine, "info").Run() == nil {
			return engine, nil
		}
	}
	return "", errors.New("no running Docker or Podman found")
}

// Lock keeps every other command and the service from working on the install until the release function
// is called.
func (h *Host) Lock() (release func(), err error) {
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(h.State, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

func now() time.Time { return time.Now().UTC().Truncate(time.Second) }
