package auth

import "testing"

// Stored names: browsers hold the cookie, people hold assistant
// secrets with the prefix, and access tokens in use are signed under the label.
func TestStoredNames(t *testing.T) {
	for _, tc := range []struct{ name, got, want string }{
		{"session cookie", SessionCookieName, "eigenpost_session"},
		{"assistant secret prefix", AssistantSecretPrefix, "eigenpost_ac_"},
		{"access token label", accessTokenContext, "eigenpost-access-token-v2|"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}
