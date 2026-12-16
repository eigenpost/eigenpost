package setup

import "testing"

// The cookie's name is a stored name: a browser midway through
// setup holds it.
func TestStoredNames(t *testing.T) {
	if CookieName != "eigenpost_setup" {
		t.Errorf("CookieName = %q, want eigenpost_setup", CookieName)
	}
}
