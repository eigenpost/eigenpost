package app

import (
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/config"
)

// The icon is linked at the mail's links' host, only over https and within the server's limit.
func TestMailLookIcon(t *testing.T) {
	b := &config.Brand{Name: "Example", IconHref: "/brand/icon/abc"}
	for _, tc := range []struct{ webmail, want string }{
		{"https://mail.example.org", "https://mail.example.org/brand/icon/abc"},
		{"http://localhost:8080", ""},
		{"https://" + strings.Repeat("a", 300) + ".example", ""},
	} {
		if got := MailLook(b, tc.webmail).Icon; got != tc.want {
			t.Errorf("%s: icon %q, want %q", tc.webmail, got, tc.want)
		}
	}
	if got := MailLook(&config.Brand{Name: "Example"}, "https://mail.example.org").Icon; got != "" {
		t.Errorf("without an app icon: %q", got)
	}
}
