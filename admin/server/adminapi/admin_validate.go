package adminapi

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/eigenpost/eigenpost/core/server/api"
)

// What the dashboard checks before asking the bundled mail server, so a
// mistake is answered in Eigenpost's words on the field it is in, and what it
// says when the server refuses anyway. The server's refusals are about its
// own parsing and configuration files, worded for its log, so they go to the
// log and never to the screen.

// validDomain reports whether d, as normalDomain leaves it, is a domain name
// the mail server can take: dot-separated labels of letters, digits and
// inner hyphens, at least two of them. Letters may be any script's, as in an
// internationalised name; spaces, underscores and other punctuation may not.
func validDomain(d string) bool {
	if d == "" || len(d) > 253 || !utf8.ValidString(d) {
		return false
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !validLabel(label) {
			return false
		}
	}
	return true
}

func validLabel(label string) bool {
	if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
		return false
	}
	for _, c := range label {
		switch {
		case c == '-', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c > unicode.MaxASCII && (unicode.IsLetter(c) || unicode.IsDigit(c) || unicode.IsMark(c)):
		default:
			return false
		}
	}
	return true
}

// validAddress reports whether address, trimmed, is local@domain with a
// valid domain and a local part without control characters. Space is allowed
// only inside a quoted local part, as mail addresses allow.
func validAddress(address string) bool {
	address = strings.TrimSpace(address)
	at := strings.LastIndexByte(address, '@')
	if at < 0 {
		return false
	}
	local, domain := address[:at], api.NormalDomain(address[at+1:])
	if local == "" || len(local) > 64 || !utf8.ValidString(local) || !validDomain(domain) {
		return false
	}
	quoted := len(local) >= 2 && strings.HasPrefix(local, `"`) && strings.HasSuffix(local, `"`)
	for _, c := range local {
		if unicode.IsControl(c) || (unicode.IsSpace(c) && !quoted) || (c == '@' && !quoted) {
			return false
		}
	}
	return true
}
