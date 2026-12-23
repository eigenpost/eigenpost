package host

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/eigenpost/eigenpost/core/server/hostservice"
)

//go:embed eigenpost.service
var unit []byte

const (
	archiveName = "eigenpost-server.tar.gz"
	// The bundle is some 15 MB: anything near these isn't one.
	maxManifest = 1 << 20
	maxArchive  = 200 << 20
	maxUnpacked = 500 << 20
)

// Release is release.json, what a release says of itself.
type Release struct {
	Version string `json:"version"`
	// AutoFrom is the oldest version that upgrades to this one without steps by hand.
	AutoFrom string `json:"autoFrom"`
	Notes    string `json:"notes"`
	SHA256   string `json:"sha256"`
}

// AutomaticFrom reports whether an install of version v ("" unknown) upgrades to r without steps by hand.
func (r Release) AutomaticFrom(v string) bool {
	return v != "" && isVersion(r.AutoFrom) && !newer(r.AutoFrom, v)
}

func (h *Host) get(ctx context.Context, name string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.Releases+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Eigenpost")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("%s answered %s", req.URL, res.Status)
	}
	return res.Body, nil
}

// Newest asks which release is the newest.
func (h *Host) Newest(ctx context.Context) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, err := h.get(ctx, "release.json")
	if err != nil {
		return Release{}, err
	}
	defer body.Close()
	var r Release
	if err := json.NewDecoder(io.LimitReader(body, maxManifest)).Decode(&r); err != nil {
		return Release{}, fmt.Errorf("reading the newest release: %w", err)
	}
	if !isVersion(r.Version) || len(r.SHA256) != sha256.Size*2 {
		return Release{}, errors.New("the newest release names no version or checksum")
	}
	return r, nil
}

// fetch downloads r's bundle, checks it and unpacks it under Lib. The caller removes the folder's parent.
func (h *Host) fetch(ctx context.Context, r Release) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := os.MkdirAll(h.Lib, 0o755); err != nil {
		return "", err
	}
	body, err := h.get(ctx, archiveName)
	if err != nil {
		return "", err
	}
	defer body.Close()
	work, err := os.MkdirTemp(h.Lib, "download.")
	if err != nil {
		return "", err
	}
	bundle, err := unpackChecked(body, r, work)
	if err != nil {
		os.RemoveAll(work)
		return "", err
	}
	return bundle, nil
}

func unpackChecked(body io.Reader, r Release, work string) (string, error) {
	f, err := os.OpenFile(filepath.Join(work, archiveName), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(body, maxArchive+1))
	if err != nil {
		return "", fmt.Errorf("downloading Eigenpost %s: %w", r.Version, err)
	}
	if n > maxArchive {
		return "", errors.New("the download is too large to be a release")
	}
	// Checked whole before a byte of it is unpacked.
	if got := hex.EncodeToString(sum.Sum(nil)); got != strings.ToLower(r.SHA256) {
		return "", fmt.Errorf("the download of Eigenpost %s doesn't match its checksum; try again", r.Version)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	if err := unpack(f, work); err != nil {
		return "", fmt.Errorf("unpacking Eigenpost %s: %w", r.Version, err)
	}
	bundle := filepath.Join(work, "eigenpost-server")
	v, err := BundleVersion(bundle)
	if err != nil {
		return "", err
	}
	if v != r.Version {
		return "", fmt.Errorf("the download is Eigenpost %s, not %s", v, r.Version)
	}
	return bundle, nil
}

// unpack writes the archive's folders and files under dir, and nothing outside it.
func unpack(archive io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	zipped, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	files := tar.NewReader(io.LimitReader(zipped, maxUnpacked))
	for {
		head, err := files.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(head.Name)
		switch head.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, head.FileInfo().Mode().Perm()&0o755)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, files)
			if err := errors.Join(err, f.Close()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s is neither a file nor a folder", head.Name)
		}
	}
}

// Activate makes the bundle in folder dir the current one: the eigenpost command and the service are its
// own from then on. The one it replaces is kept as previous, for a rollback; older ones go.
func (h *Host) Activate(dir string) error {
	version, err := BundleVersion(dir)
	if err != nil {
		return err
	}
	place := filepath.Join(h.Lib, version)
	if same, err := sameFolder(dir, place); err != nil {
		return err
	} else if !same {
		if err := h.placeBundle(dir, place); err != nil {
			return err
		}
	}
	before, err := os.Readlink(h.Current())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if before != "" && before != version {
		if err := link(before, h.Previous()); err != nil {
			return err
		}
	}
	if err := link(version, h.Current()); err != nil {
		return err
	}
	if err := h.wire(); err != nil {
		return err
	}
	return h.removeOldBundles()
}

func sameFolder(a, b string) (bool, error) {
	x, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	y, err := os.Stat(b)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && os.SameFile(x, y), err
}

// placeBundle copies the bundle to its place, whole or not at all.
func (h *Host) placeBundle(dir, place string) error {
	if err := os.MkdirAll(h.Lib, 0o755); err != nil {
		return err
	}
	work, err := os.MkdirTemp(h.Lib, "download.")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	next := filepath.Join(work, "next")
	if err := os.CopyFS(next, os.DirFS(dir)); err != nil {
		return err
	}
	program := filepath.Join(next, "bin", "eigenpost-"+runtime.GOARCH)
	if err := os.Chmod(program, 0o755); err != nil {
		return fmt.Errorf("this release has no eigenpost command for this machine: %w", err)
	}
	if err := os.Symlink(filepath.Base(program), filepath.Join(next, "bin", "eigenpost")); err != nil {
		return err
	}
	if err := os.Chmod(next, 0o755); err != nil {
		return err
	}
	// The same version again: the old folder steps aside first, as a folder can't be replaced in one step.
	if err := os.Rename(place, filepath.Join(work, "old")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(next, place)
}

// link points the link at path to target, in one step.
func link(target, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	next := path + ".new"
	if err := os.Remove(next); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Symlink(target, next); err != nil {
		return err
	}
	return os.Rename(next, path)
}

// wire puts the command on the path and, with systemd, has the service start with the machine.
func (h *Host) wire() error {
	if err := link(filepath.Join(h.Current(), "bin", "eigenpost"), h.Bin); err != nil {
		return err
	}
	if h.Unit == "" {
		return nil
	}
	if err := os.WriteFile(h.Unit, unit, 0o644); err != nil {
		return err
	}
	// After a restart of the machine Podman starts the admin app, which has this folder mounted, before the service makes it.
	if err := os.WriteFile("/etc/tmpfiles.d/eigenpost.conf", []byte("d "+filepath.Dir(hostservice.Socket)+" 0755 root root\n"), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "eigenpost.service"}} {
		if out, err := exec.Command("systemctl", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl %s: %w: %s", strings.Join(args, " "), err, out)
		}
	}
	return nil
}

// StartService starts the service, or starts it again on a new release's program.
func (h *Host) StartService() error {
	if h.Unit == "" {
		return nil
	}
	if out, err := exec.Command("systemctl", "restart", "eigenpost.service").CombinedOutput(); err != nil {
		return fmt.Errorf("starting the eigenpost service: %w: %s", err, out)
	}
	return nil
}

func (h *Host) removeOldBundles() error {
	keep := map[string]bool{}
	for _, l := range []string{h.Current(), h.Previous()} {
		target, err := os.Readlink(l)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		keep[target] = true
	}
	entries, err := os.ReadDir(h.Lib)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() && isVersion(e.Name()) && !keep[e.Name()] {
			if err := os.RemoveAll(filepath.Join(h.Lib, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
