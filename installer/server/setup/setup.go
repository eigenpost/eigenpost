// Package setup keeps the browser setup of a new install: how far it got,
// and the one-time code that opens it. Setup runs only on an install that had
// nobody when this version first started, until it finishes or someone
// becomes an administrator another way.
package setup

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The steps, in order, as the API names them.
const (
	StepCode          = "code"
	StepServer        = "server"
	StepAdministrator = "administrator"
	StepPurpose       = "signin" // a stored name, from when it asked who may sign in
	StepDone          = "done"
)

// The steps earlier versions had after the purpose: the admin app's
// addresses, which the operator file has, and before that the brand, by which
// everything setup needed was done.
const (
	stepHosts = "hosts"
	stepBrand = "brand"
)

// The mail servers setup can connect.
const (
	ServerBundled  = "bundled"
	ServerExisting = "existing"
)

// CodeFile is the file in the data directory the code is written to.
const CodeFile = "setup-code"

// CookieName is the cookie a browser that gave the code carries. A stored name.
const CookieName = "eigenpost_setup"

// CookieLife is how long the cookie lasts.
const CookieLife = time.Hour

var (
	// ErrDone means setup is over, or the step it was asked for is past:
	// someone else finished it first.
	ErrDone = errors.New("setup: done")
)

// State is how far setup got.
type State struct {
	Step string
	// Server is the mail server chosen, "" until then.
	Server   string
	CodeHash []byte
}

// Store keeps the state. *PostgresStore is the one the server uses.
type Store interface {
	// Load returns the state, false when there is none yet.
	Load(ctx context.Context) (State, bool, error)
	// Init makes the state with step unless there is one already.
	Init(ctx context.Context, step string) error
	// People reports whether anyone has signed in, and whether anyone is an
	// administrator.
	People(ctx context.Context) (users, administrators bool, err error)
	SetCode(ctx context.Context, hash []byte) error
	// Advance moves to step to when the state is at one of from, and
	// reports whether it did.
	Advance(ctx context.Context, from []string, to, server string) (bool, error)
	// Claim makes userID the first administrator and moves to the purpose
	// step, in one write, unless an administrator exists or the step is past
	// the administrator: then ErrDone.
	Claim(ctx context.Context, userID string) error
	// Administrator returns the first administrator's address, "" for none.
	Administrator(ctx context.Context) (string, error)
	// Finish ends setup and forgets the code.
	Finish(ctx context.Context) error
}

// Service is the setup of this install.
type Service struct {
	store   Store
	codeDir string
	log     *slog.Logger
	now     func() time.Time
	// cookieKey signs this run's cookies; after a restart the browser gives
	// the code again.
	cookieKey []byte

	state atomic.Pointer[State]
	// mu keeps one step at a time, so two people at the administrator step
	// can't both create a mailbox.
	mu sync.Mutex
}

// Option changes a Service, for tests.
type Option func(*Service)

// WithClock sets the clock.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// Start reads the state, making it on the first start: done when anyone has
// signed in already, so an existing install never sees setup. While setup
// isn't done, its code is in codeDir/setup-code: the one there, or a new one.
func Start(ctx context.Context, store Store, codeDir string, logger *slog.Logger, opts ...Option) (*Service, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	s := &Service{store: store, codeDir: codeDir, log: logger, now: time.Now, cookieKey: key}
	for _, o := range opts {
		o(s)
	}
	users, admins, err := store.People(ctx)
	if err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	first := StepCode
	if users || admins {
		first = StepDone
	}
	if err := store.Init(ctx, first); err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	if err := s.load(ctx); err != nil {
		return nil, err
	}
	if err := s.finishOldBrandStep(ctx); err != nil {
		return nil, err
	}
	if err := s.finishIfAdministrator(ctx, admins); err != nil {
		return nil, err
	}
	if s.Needed() {
		if err := s.openCode(ctx); err != nil {
			return nil, err
		}
	} else if err := s.removeCodeFile(); err != nil {
		logger.Warn("setup: could not remove the old setup code file", "error", err)
	}
	return s, nil
}

func (s *Service) load(ctx context.Context) error {
	st, ok, err := s.store.Load(ctx)
	if err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	if !ok {
		return errors.New("setup: no state")
	}
	if st.Step == stepHosts {
		st.Step = StepPurpose
	}
	s.state.Store(&st)
	return nil
}

// finishOldBrandStep ends a setup an earlier version left at the brand step,
// which setup no longer has: everything it needed was done by then.
func (s *Service) finishOldBrandStep(ctx context.Context) error {
	if s.current().Step != stepBrand {
		return nil
	}
	s.log.Info("setup: setup was at the brand step, which is no longer one, so it is done")
	return s.finish(ctx)
}

// finishIfAdministrator ends a setup that hasn't made an administrator
// when one exists anyway.
func (s *Service) finishIfAdministrator(ctx context.Context, admins bool) error {
	if !admins || !beforeAdministrator(s.current().Step) {
		return nil
	}
	s.log.Info("setup: an administrator exists, so setup is done")
	return s.finish(ctx)
}

// steps is every step in order.
var steps = []string{StepCode, StepServer, StepAdministrator, StepPurpose, StepDone}

func order(step string) int { return slices.Index(steps, step) }

func beforeAdministrator(step string) bool {
	return step == StepCode || step == StepServer || step == StepAdministrator
}

func (s *Service) current() State { return *s.state.Load() }

// Needed reports whether setup is still to finish. It reads no database, so
// every request may ask.
func (s *Service) Needed() bool {
	st := s.state.Load()
	return st != nil && st.Step != StepDone
}

// State returns how far setup got, first checking whether an administrator
// appeared another way meanwhile.
func (s *Service) State(ctx context.Context) (State, error) {
	if beforeAdministrator(s.current().Step) {
		_, admins, err := s.store.People(ctx)
		if err != nil {
			return State{}, fmt.Errorf("setup: %w", err)
		}
		s.mu.Lock()
		err = s.finishIfAdministrator(ctx, admins)
		s.mu.Unlock()
		if err != nil {
			return State{}, err
		}
	}
	st := s.current()
	st.CodeHash = nil
	return st, nil
}

// codeAlphabet is letters and digits, without those read as one another.
const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// openCode keeps the code in the code file, making one when there is none, and logs it.
func (s *Service) openCode(ctx context.Context) error {
	code, err := KeepCode(s.codeDir)
	if err != nil {
		if code == "" {
			return fmt.Errorf("setup: %w", err)
		}
		// The log has it too, so setup can still go on.
		s.log.Warn("setup: could not write the setup code file", "error", err)
	}
	hash := hashCode(code)
	if err := s.store.SetCode(ctx, hash); err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	st := s.current()
	st.CodeHash = hash
	s.state.Store(&st)
	s.log.Info("setup: open the admin app's address to set up this server, with this code", "setupCode", code, "file", s.codePath())
	return nil
}

var codeForm = regexp.MustCompile(`^[A-Z0-9]{4}(-[A-Z0-9]{4}){5}$`)

// KeepCode is the code in folder dir's code file, or a new one written there: the link someone has goes on
// working after a restart. With an error it still answers a new code that could not be written, if any.
func KeepCode(dir string) (string, error) {
	if dir != "" {
		kept, err := os.ReadFile(filepath.Join(dir, CodeFile))
		if code := strings.TrimSpace(string(kept)); err == nil && codeForm.MatchString(code) {
			return code, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	var b strings.Builder
	for i, c := range raw {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		// 256 is a multiple of 32, so every letter is as likely.
		b.WriteByte(codeAlphabet[int(c)%len(codeAlphabet)])
	}
	return b.String(), writeCodeFile(dir, b.String())
}

// SameCode reports whether typed is code, in constant time.
func SameCode(typed, code string) bool {
	return subtle.ConstantTimeCompare(hashCode(typed), hashCode(code)) == 1
}

// hashCode hashes a code as typed: case, spaces and dashes don't count.
func hashCode(code string) []byte {
	norm := strings.Map(func(r rune) rune {
		switch {
		case r == '-' || r == ' ' || r == '\t':
			return -1
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		}
		return r
	}, code)
	sum := sha256.Sum256([]byte(norm))
	return sum[:]
}

func (s *Service) codePath() string {
	if s.codeDir == "" {
		return ""
	}
	return filepath.Join(s.codeDir, CodeFile)
}

// writeCodeFile writes the code readable by its owner only, replacing any
// earlier one.
func writeCodeFile(dir, code string) error {
	if dir == "" {
		return errors.New("no data directory (EIGENPOST_DATA_DIR)")
	}
	path := filepath.Join(dir, CodeFile)
	tmp, err := os.CreateTemp(dir, ".setup-code-*")
	if err != nil {
		return err
	}
	if _, err := tmp.WriteString(code + "\n"); err != nil {
		return errors.Join(err, tmp.Close(), os.Remove(tmp.Name()))
	}
	if err := tmp.Close(); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return nil
}

func (s *Service) removeCodeFile() error {
	path := s.codePath()
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// CheckCode reports whether code is this setup's.
func (s *Service) CheckCode(code string) bool {
	st := s.current()
	if st.Step == StepDone || len(st.CodeHash) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(hashCode(code), st.CodeHash) == 1
}

// Cookie returns a new cookie value for a browser that gave the code, and
// when it expires.
func (s *Service) Cookie() (string, time.Time) {
	expires := s.now().Add(CookieLife).Truncate(time.Second)
	stamp := strconv.FormatInt(expires.Unix(), 10)
	return stamp + "." + s.sign(stamp, s.current().CodeHash), expires
}

func (s *Service) sign(stamp string, codeHash []byte) string {
	mac := hmac.New(sha256.New, s.cookieKey)
	mac.Write(codeHash)
	mac.Write([]byte(stamp))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// ValidCookie reports whether value is a live cookie for this setup's code.
func (s *Service) ValidCookie(value string) bool {
	st := s.current()
	if st.Step == StepDone || len(st.CodeHash) == 0 {
		return false
	}
	stamp, mac, ok := strings.Cut(value, ".")
	if !ok {
		return false
	}
	unix, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || !s.now().Before(time.Unix(unix, 0)) {
		return false
	}
	return hmac.Equal([]byte(mac), []byte(s.sign(stamp, st.CodeHash)))
}

// CodeGiven moves from the code step to the server step.
func (s *Service) CodeGiven(ctx context.Context) error {
	return s.advance(ctx, []string{StepCode}, StepServer, "")
}

// ChooseServer keeps the mail server chosen, for the administrator step.
func (s *Service) ChooseServer(ctx context.Context, kind string) error {
	return s.advance(ctx, []string{StepCode, StepServer, StepAdministrator}, StepAdministrator, kind)
}

func (s *Service) advance(ctx context.Context, from []string, to, server string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	moved, err := s.store.Advance(ctx, from, to, server)
	if err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	if !moved {
		// Reload: another process may have moved on.
		if err := s.load(ctx); err != nil {
			return err
		}
		if order(s.current().Step) > order(from[len(from)-1]) {
			return ErrDone
		}
		return nil
	}
	st := s.current()
	st.Step = to
	if server != "" {
		st.Server = server
	}
	s.state.Store(&st)
	return nil
}

// Administrator runs create, which creates or signs in the first
// administrator and returns their user id, then makes them the first
// administrator. One runs at a time; a second finds setup past this step and
// gets ErrDone without create running. When the claim is lost, undo runs.
func (s *Service) Administrator(ctx context.Context, create func(ctx context.Context) (userID string, err error), undo func(ctx context.Context)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !beforeAdministrator(s.current().Step) {
		return ErrDone
	}
	if _, admins, err := s.store.People(ctx); err != nil {
		return fmt.Errorf("setup: %w", err)
	} else if admins {
		return ErrDone
	}
	userID, err := create(ctx)
	if err != nil {
		return err
	}
	if err := s.store.Claim(ctx, userID); err != nil {
		undo(context.WithoutCancel(ctx))
		if errors.Is(err, ErrDone) {
			// Another server process got there first.
			if loadErr := s.load(ctx); loadErr != nil {
				return errors.Join(err, loadErr)
			}
		}
		return err
	}
	st := s.current()
	st.Step = StepPurpose
	s.state.Store(&st)
	return nil
}

// AdministratorAddress is the first administrator's address, "" before there
// is one.
func (s *Service) AdministratorAddress(ctx context.Context) (string, error) {
	return s.store.Administrator(ctx)
}

// Finish ends setup: the code and its cookies stop working.
func (s *Service) Finish(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current().Step == StepDone {
		return ErrDone
	}
	return s.finish(ctx)
}

func (s *Service) finish(ctx context.Context) error {
	if err := s.store.Finish(ctx); err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	s.state.Store(&State{Step: StepDone, Server: s.current().Server})
	if err := s.removeCodeFile(); err != nil {
		s.log.Warn("setup: could not remove the setup code file", "error", err)
	}
	return nil
}
