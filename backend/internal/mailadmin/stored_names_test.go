package mailadmin

import "testing"

// The web handlers' names are stored names: installed mox
// configurations hold them, and Eigenpost finds its own handlers by them.
func TestStoredNames(t *testing.T) {
	for _, tc := range []struct{ name, got, want string }{
		{"webmail handler", webmailHandler, "eigenpost"},
		{"admin handler prefix", adminHandlerPrefix, "eigenpost-admin-"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}
