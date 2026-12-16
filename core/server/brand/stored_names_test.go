package brand

import (
	"strings"
	"testing"
)

// The page scripts read browser storage under stored names, so a
// browser keeps its brand and its language.
func TestStoredNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, script, want string }{
		{"brand", load, "localStorage.getItem('eigenpost-brand')"},
		{"preferences", language, "localStorage.getItem('eigenpost-preferences')"},
	} {
		if !strings.Contains(tc.script, tc.want) {
			t.Errorf("the %s script doesn't read %s", tc.name, tc.want)
		}
	}
}
