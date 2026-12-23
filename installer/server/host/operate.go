package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/eigenpost/core/server/dnspub"
)

// What became of an operation.
const (
	Running = "running"
	Done    = "done"
	Failed  = "failed"
)

// Operation is the last install, upgrade or rollback, kept across restarts so that whoever asked can see how it ended.
type Operation struct {
	Kind    string     `json:"kind"`
	From    string     `json:"from"`
	To      string     `json:"to"`
	State   string     `json:"state"`
	Step    string     `json:"step"`
	Error   string     `json:"error,omitempty"`
	Started time.Time  `json:"started"`
	Ended   *time.Time `json:"ended,omitempty"`
}

func (h *Host) operationFile() string { return filepath.Join(h.State, "operation.json") }

// LastOperation is nil when there has been none.
func (h *Host) LastOperation() (*Operation, error) {
	b, err := os.ReadFile(h.operationFile())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var op Operation
	if err := json.Unmarshal(b, &op); err != nil {
		return nil, fmt.Errorf("reading %s: %w", h.operationFile(), err)
	}
	return &op, nil
}

func (h *Host) save(op *Operation) error {
	b, err := json.Marshal(op)
	if err != nil {
		return err
	}
	next := h.operationFile() + ".new"
	if err := os.WriteFile(next, b, 0o600); err != nil {
		return err
	}
	return os.Rename(next, h.operationFile())
}

// CloseInterrupted marks an operation the machine or the service stopped under as failed. Call it with the
// lock held: nothing is running then, whatever the file says.
func (h *Host) CloseInterrupted() error {
	op, err := h.LastOperation()
	if err != nil || op == nil || op.State != Running {
		return err
	}
	ended := now()
	op.State, op.Error, op.Ended = Failed, "interrupted; see eigenpost status, then upgrade again or roll back", &ended
	if op.Kind == "install" {
		op.Error = "interrupted; to go on: eigenpost setup"
	}
	return h.save(op)
}

// operate runs do as the operation op, writing down each step it reports and how it ends.
func (h *Host) operate(op Operation, do func(step func(string)) error) error {
	op.State, op.Started = Running, now()
	if err := h.save(&op); err != nil {
		return err
	}
	var stepErr error
	err := do(func(step string) {
		op.Step = step
		stepErr = errors.Join(stepErr, h.save(&op))
	})
	ended := now()
	op.State, op.Ended = Done, &ended
	if err != nil {
		op.State, op.Error = Failed, err.Error()
	}
	return errors.Join(err, stepErr, h.save(&op))
}

// ErrNewest means there is nothing to upgrade to.
var ErrNewest = errors.New("this is the newest version")

// MajorError means the newest release is a new major version: someone has to read its notes first.
type MajorError struct{ Release Release }

func (e *MajorError) Error() string {
	return fmt.Sprintf("Eigenpost %s is a new major version; read its notes first: %s", e.Release.Version, e.Release.Notes)
}

// Upgradable is the release an upgrade of the install would go to: ErrNewest when there is none, a
// *MajorError with the release when someone has to agree to it first.
func (h *Host) Upgradable(ctx context.Context) (Release, error) {
	installed, err := h.Installed()
	if err != nil {
		return Release{}, err
	}
	if !installed {
		return Release{}, fmt.Errorf("no install in %s", h.Dir)
	}
	version, err := h.Version()
	if err != nil {
		return Release{}, err
	}
	r, err := h.Newest(ctx)
	if err != nil {
		return Release{}, fmt.Errorf("could not ask for the newest version: %w", err)
	}
	if version != "" && !newer(r.Version, version) {
		return Release{}, ErrNewest
	}
	if !r.AutomaticFrom(version) {
		return Release{}, &MajorError{Release: r}
	}
	return r, nil
}

// Upgrade brings the install to r, its output going to out. A failed upgrade has been undone by the engine
// when this returns, unless the error says otherwise. The caller holds the lock.
func (h *Host) Upgrade(ctx context.Context, r Release, out io.Writer) error {
	from, err := h.Version()
	if err != nil {
		return err
	}
	return h.operate(Operation{Kind: "upgrade", From: from, To: r.Version}, func(step func(string)) error {
		bundle := h.Current()
		if v, err := BundleVersion(bundle); err != nil || v != r.Version {
			step("Download")
			bundle, err = h.fetch(ctx, r)
			if err != nil {
				return err
			}
			defer os.RemoveAll(filepath.Dir(bundle))
		}
		if err := h.engine(bundle, out, step, "--yes"); err != nil {
			return err
		}
		return h.Activate(bundle)
	})
}

// Rollback puts back the snapshot the last upgrade made, and the command and service of that version.
// The caller holds the lock and has asked the operator.
func (h *Host) Rollback(out io.Writer) error {
	from, err := h.Version()
	if err != nil {
		return err
	}
	return h.operate(Operation{Kind: "rollback", From: from}, func(step func(string)) error {
		if err := h.engine(h.Current(), out, step, "--rollback", "--yes"); err != nil {
			return err
		}
		version, err := h.Version()
		if err != nil {
			return err
		}
		// A version from before the command has no bundle here; this one's can still upgrade it again.
		if before, err := BundleVersion(h.Previous()); err == nil && before == version {
			place, err := filepath.EvalSymlinks(h.Previous())
			if err != nil {
				return err
			}
			return h.Activate(place)
		}
		return nil
	})
}

// SameVersion is an error unless the current bundle is the version the install runs: its engine would
// upgrade the install otherwise, on the way to whatever it was asked.
func (h *Host) SameVersion() error {
	version, err := h.Version()
	if err != nil {
		return err
	}
	bundle, err := BundleVersion(h.Current())
	if err != nil {
		return err
	}
	if version != "" && version != bundle {
		return fmt.Errorf("the install in %s runs Eigenpost %s and this is %s's command; run eigenpost upgrade first", h.Dir, version, bundle)
	}
	return nil
}

// engine runs the engine script of a bundle on the install and reports its steps.
func (h *Host) engine(bundle string, out io.Writer, step func(string), args ...string) error {
	return h.engineWith(bundle, out, step, nil, args...)
}

// engineWith is engine with more environment variables.
func (h *Host) engineWith(bundle string, out io.Writer, step func(string), env []string, args ...string) error {
	watch := &watcher{out: out, step: step}
	// Not tied to a context: stopped halfway it would leave the install between two versions.
	cmd := exec.Command("sh", append([]string{filepath.Join(bundle, "engine.sh"), "--dir", h.Dir}, args...)...)
	cmd.Stdout, cmd.Stderr = watch, watch
	cmd.Env = append(os.Environ(), env...)
	if err := cmd.Run(); err != nil {
		if watch.reason != "" {
			return errors.New(watch.reason)
		}
		return fmt.Errorf("the engine stopped: %w", err)
	}
	return nil
}

// Change runs the engine script on a finished install with options that add to it, its output going to out. The
// caller holds the lock.
func (h *Host) Change(out io.Writer, env []string, args ...string) error {
	return h.engineWith(h.Current(), out, func(string) {}, env, append([]string{"--yes"}, args...)...)
}

// DNSRecords is every record the install's mail server needs, and whether the internet sees it.
func (h *Host) DNSRecords(ctx context.Context) ([]dnspub.Status, error) {
	engine, err := containerEngine()
	if err != nil {
		return nil, err
	}
	args := []string{"compose", "--project-directory", h.Dir, "-f", filepath.Join(h.Dir, "compose.yaml")}
	if own := filepath.Join(h.Dir, "compose.override.yaml"); exists(own) {
		args = append(args, "-f", own)
	}
	args = append(args, "--env-file", filepath.Join(h.Dir, ".env"), "run", "--rm", "--no-deps", "-T", "admin", "dns", "check")
	cmd := exec.CommandContext(ctx, engine, args...)
	var said bytes.Buffer
	cmd.Stderr = &said
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("could not check the DNS records: %w: %s", err, strings.TrimSpace(said.String()))
	}
	var records []dnspub.Status
	return records, json.Unmarshal(out, &records)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Attached is the engine script of the current bundle on the terminal the command was given, for what the
// operator answers or reads as it goes.
func (h *Host) Attached(args ...string) error {
	cmd := exec.Command("sh", append([]string{filepath.Join(h.Current(), "engine.sh"), "--dir", h.Dir}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// watcher passes the engine's output on and picks its steps and the reason it failed out of it.
type watcher struct {
	out    io.Writer
	step   func(string)
	mu     sync.Mutex
	line   []byte
	reason string
}

func (w *watcher) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.line = append(w.line, p...)
	for {
		line, rest, ok := bytes.Cut(w.line, []byte("\n"))
		if !ok {
			break
		}
		w.read(string(line))
		w.line = rest
	}
	return w.out.Write(p)
}

func (w *watcher) read(line string) {
	if s, ok := strings.CutPrefix(line, "==> "); ok {
		w.step(s)
	} else if s, ok := strings.CutPrefix(line, "eigenpost: "); ok {
		w.reason = s
	}
}
