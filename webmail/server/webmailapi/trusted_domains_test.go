package webmailapi

import (
	"errors"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/config"
)

func TestNormalizeTrustedEntry(t *testing.T) {
	t.Parallel()
	tests := []struct {
		entry, want string
		err         error
	}{
		{"Bob@Example.com", "bob@example.com", nil},
		{"@Example.COM", "@example.com", nil},
		{"@email.example.com.", "@email.example.com", nil},
		{"@example.test", "@example.test", nil},
		{"@gmail.com", "", errFreeMailDomain},
		{"@mail.yahoo.co.uk", "", errFreeMailDomain},
		{"@com", "", config.ErrInvalidAddress},
		{"@co.uk", "", config.ErrInvalidAddress},
		{"@", "", config.ErrInvalidAddress},
		{"@exa mple.com", "", config.ErrInvalidAddress},
		{"@example..com", "", config.ErrInvalidAddress},
		{"@*.example.com", "", config.ErrInvalidAddress},
	}
	for _, tt := range tests {
		got, err := normalizeTrustedEntry(tt.entry)
		if got != tt.want || !errors.Is(err, tt.err) {
			t.Errorf("normalizeTrustedEntry(%q) = %q, %v; want %q, %v", tt.entry, got, err, tt.want, tt.err)
		}
	}
}

func TestSenderOrgDomain(t *testing.T) {
	t.Parallel()
	for from, want := range map[string]string{
		"jobalerts-noreply@example.test": "example.test",
		"News <news@email.example.test>": "example.test",
		"bob@mail.example.co.uk":         "example.co.uk",
		"not an address":                 "",
	} {
		if got := senderOrgDomain(from); got != want {
			t.Errorf("senderOrgDomain(%q) = %q, want %q", from, got, want)
		}
	}
}
