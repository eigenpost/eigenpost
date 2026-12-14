package datamove

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"
)

// fakes keeps everything the job reads and moves in memory: alice is on mox
// with two accounts of waiting mail and trusted senders; bob is elsewhere;
// carol's mox can't be reached.
type fakes struct {
	mu      sync.Mutex
	waiting map[string]map[string]int // by user, then account: messages waiting
	trusted map[string]int            // by user: addresses in the store
	moved   map[string]int            // by user: trusted senders moved
	onMox   map[string]bool
	down    map[string]bool
	calls   int
}

func newFakes() *fakes {
	return &fakes{
		waiting: map[string]map[string]int{"alice": {"a1": 2, "a2": 1}, "bob": {"b1": 1}, "carol": {"c1": 1}},
		trusted: map[string]int{"alice": 3, "bob": 2, "carol": 1},
		moved:   map[string]int{},
		onMox:   map[string]bool{"alice": true, "carol": true},
		down:    map[string]bool{"carol": true},
	}
}

func (f *fakes) People(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for u, accounts := range f.waiting {
		for _, n := range accounts {
			if n > 0 && !slices.Contains(out, u) {
				out = append(out, u)
			}
		}
	}
	for u := range f.trusted {
		if _, ok := f.moved[u]; !ok && !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out, nil
}

func (f *fakes) WaitingAccounts(_ context.Context, userID string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for a, n := range f.waiting[userID] {
		if n > 0 {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakes) Moved(_ context.Context, userID, kind string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.moved[userID]
	return ok, nil
}

func (f *fakes) HoldWaiting(_ context.Context, userID, accountID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if !f.onMox[userID] {
		return 0, nil
	}
	if f.down[userID] {
		return 0, errors.New("tokens can't be renewed")
	}
	n := f.waiting[userID][accountID]
	f.waiting[userID][accountID] = 0
	return n, nil
}

func (f *fakes) MoveTrustedSenders(_ context.Context, userID string) (int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if !f.onMox[userID] {
		return 0, false, nil
	}
	if f.down[userID] {
		return 0, false, errors.New("tokens can't be renewed")
	}
	f.moved[userID] = f.trusted[userID]
	return f.trusted[userID], true, nil
}

func (f *fakes) state() (alice, carol int, aliceMoved, carolMoved bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, aliceMoved = f.moved["alice"]
	_, carolMoved = f.moved["carol"]
	return f.waiting["alice"]["a1"] + f.waiting["alice"]["a2"], f.waiting["carol"]["c1"], aliceMoved, carolMoved
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestJob_MovesThoseOnMoxAndSkipsTheUnreachable(t *testing.T) {
	f := newFakes()
	j := New(f, f, f, quiet())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	j.Run(ctx)
	alice, carol, aliceMoved, carolMoved := f.state()
	if alice != 0 || !aliceMoved || f.moved["alice"] != 3 {
		t.Fatalf("alice: %d waiting, trusted moved %v (%d); want everything moved", alice, aliceMoved, f.moved["alice"])
	}
	if carol != 1 || carolMoved {
		t.Fatalf("carol: %d waiting, trusted moved %v; want her skipped", carol, carolMoved)
	}

	// Her next sign-in, with fresh tokens, moves her.
	f.mu.Lock()
	f.down["carol"] = false
	f.mu.Unlock()
	j.SignedIn("carol")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, carol, _, carolMoved := f.state(); carol == 0 && carolMoved {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("carol wasn't moved at her sign-in")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestJob_SecondRunChangesNothing(t *testing.T) {
	f := newFakes()
	f.down = map[string]bool{}
	j := New(f, f, f, quiet())
	j.Run(context.Background())
	before := len(f.moved)

	// Only bob, who isn't on mox, is still found; nothing of his moves.
	j.Run(context.Background())
	if len(f.moved) != before {
		t.Fatalf("moved %d people, then %d", before, len(f.moved))
	}
	if f.waiting["bob"]["b1"] != 1 {
		t.Fatal("bob's waiting message was touched")
	}
}

func TestJob_SignedInBeforeRunDoesNothing(t *testing.T) {
	f := newFakes()
	New(f, f, f, quiet()).SignedIn("alice")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls != 0 {
		t.Fatalf("%d calls before Run", f.calls)
	}
}
