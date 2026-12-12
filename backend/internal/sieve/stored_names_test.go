package sieve

import "testing"

// The script's name and its markers are stored names: scripts on
// people's mail servers carry them, so they must never change.
func TestStoredNames(t *testing.T) {
	for _, tc := range []struct{ name, got, want string }{
		{"script name", ScriptName, "eigenpost"},
		{"marker prefix", markerPrefix, "# eigenpost:"},
		{"require marker", requireMarker, "# eigenpost:require"},
		{"auto-reply header", blockHeaderPrefix(blockAutoReply), "# eigenpost:auto-reply "},
		{"auto-reply footer", blockFooter(blockAutoReply), "# eigenpost:auto-reply end"},
		{"rules header", blockHeaderPrefix(blockRules), "# eigenpost:rules "},
		{"rules footer", blockFooter(blockRules), "# eigenpost:rules end"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}
