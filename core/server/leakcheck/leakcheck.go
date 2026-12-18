// Package leakcheck finds the goroutines a test leaves running: those started
// after a snapshot that have not ended a moment later. It compares goroutine
// ids, not counts, so goroutines of earlier tests that are still winding down
// make no difference.
package leakcheck

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// Running returns the ids of the goroutines running now.
func Running() map[string]bool {
	ids := make(map[string]bool)
	for _, g := range stacks() {
		ids[id(g)] = true
	}
	return ids
}

// Check fails t if a goroutine started since before is still running two
// seconds on, and prints the stacks of those that are.
func Check(t testing.TB, before map[string]bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var left []string
		for _, g := range stacks() {
			if !before[id(g)] {
				left = append(left, g)
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutine(s) left running:\n\n%s", len(left), strings.Join(left, "\n\n"))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// stacks returns the stack of every goroutine, one string each.
func stacks() []string {
	buf := make([]byte, 1<<16)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			return strings.Split(string(buf[:n]), "\n\n")
		}
		buf = make([]byte, 2*len(buf))
	}
}

// id is a stack's "goroutine N" header.
func id(stack string) string {
	head, _, _ := strings.Cut(stack, " [")
	return head
}
