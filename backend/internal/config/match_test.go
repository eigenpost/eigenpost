package config

import (
	"errors"
	"testing"
)

// Contract vectors: docs/api/server-config.md#test-vectors-address-patterns,
// first table, verbatim.
func TestPatternMatchContractVectors(t *testing.T) {
	tests := []struct {
		pattern string
		address string
		match   bool
	}{
		{"example.com", "alice@example.com", true},
		{"example.com", "Alice@Example.COM ", true},
		{"example.com", "alice@mail.example.com", false},
		{"*.example.com", "alice@mail.example.com", true},
		{"*.example.com", "alice@example.com", false},
		{"*@example.com", "bob@example.com", true},
		{"sales-*@example.com", "sales-eu@example.com", true},
		{"sales-*@example.com", "sales@example.com", false},
		{"sales*@example.com", "sales@example.com", true},
		{"alice@example.org", "alice@example.org", true},
		{"alice@example.org", "alice2@example.org", false},
		{"*", "anyone@example.net", true},
	}
	for _, tt := range tests {
		t.Run(tt.pattern+"|"+tt.address, func(t *testing.T) {
			p, err := ParsePattern(tt.pattern)
			if err != nil {
				t.Fatalf("ParsePattern(%q): %v", tt.pattern, err)
			}
			if got := p.Match(tt.address); got != tt.match {
				t.Errorf("Match(%q, %q) = %v, want %v", tt.pattern, tt.address, got, tt.match)
			}
		})
	}
}

// The matching rules beyond the contract vectors.
func TestPatternMatchRules(t *testing.T) {
	tests := []struct {
		pattern string
		address string
		match   bool
	}{
		{"*.example.net", "erin@sales.example.net", true},
		{"*.example.net", "erin@example.net", false},
		{"bob@example.com", "  BOB@example.COM\t", true},
		{"SALES-*@Example.com", "sales-eu@example.com", true},
		{"a*b@example.com", "ab@example.com", true},
		{"*a*b*@ex*.com", "xaybzab@example.com", true},
		{"*a*b@example.com", "ba@example.com", false},
		{"alice*", "alice@example.com", false},
		{"*@example.com", "a@b@example.com", false},
	}
	for _, tt := range tests {
		p, err := ParsePattern(tt.pattern)
		if err != nil {
			t.Fatalf("ParsePattern(%q): %v", tt.pattern, err)
		}
		if got := p.Match(tt.address); got != tt.match {
			t.Errorf("Match(%q, %q) = %v, want %v", tt.pattern, tt.address, got, tt.match)
		}
	}
}

func TestParsePatternErrors(t *testing.T) {
	for _, p := range []string{"", "   ", "@example.com", "alice@", "a@b@example.com", "alice @example.com"} {
		if _, err := ParsePattern(p); err == nil {
			t.Errorf("ParsePattern(%q): want an error", p)
		}
	}
}

func TestNormalizeAddress(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"alice@example.com", "alice@example.com", true},
		{"  Alice@Example.COM \n", "alice@example.com", true},
		{"", "", false},
		{"   ", "", false},
		{"alice", "", false},
		{"@example.com", "", false},
		{"alice@", "", false},
		{"a@b@example.com", "", false},
		{"@", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := NormalizeAddress(tt.in)
			if tt.ok {
				if err != nil || got != tt.want {
					t.Errorf("NormalizeAddress(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
				}
				return
			}
			if !errors.Is(err, ErrInvalidAddress) {
				t.Errorf("NormalizeAddress(%q) error = %v, want ErrInvalidAddress", tt.in, err)
			}
		})
	}
}
