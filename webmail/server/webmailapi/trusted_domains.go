package webmailapi

import (
	"errors"
	"net/mail"
	"strings"
	"unicode"

	"golang.org/x/net/publicsuffix"

	"github.com/eigenpost/eigenpost/core/server/config"
)

// errFreeMailDomain refuses trusting a whole free-mail domain (400 free_mail_domain): anyone can have
// an address there.
var errFreeMailDomain = errors.New("api: trusted senders: free-mail domain")

// freeMailDomains are the organisation domains anyone can sign up at, so trusting one whole would
// trust strangers.
var freeMailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true,
	"outlook.com": true, "hotmail.com": true, "live.com": true, "msn.com": true,
	"yahoo.com": true, "yahoo.co.uk": true, "yahoo.co.jp": true, "yahoo.fr": true, "yahoo.de": true,
	"yahoo.it": true, "yahoo.es": true, "yahoo.ca": true, "yahoo.com.au": true, "yahoo.com.br": true,
	"yahoo.co.in": true, "ymail.com": true,
	"icloud.com": true, "me.com": true, "mac.com": true,
	"aol.com": true,
	"gmx.com": true, "gmx.net": true, "gmx.de": true, "web.de": true,
	"proton.me": true, "protonmail.com": true,
	"mail.com":   true,
	"yandex.com": true, "yandex.ru": true, "mail.ru": true,
	"zoho.com": true, "fastmail.com": true, "hey.com": true,
	"qq.com": true, "163.com": true,
}

// orgDomain is domain with one label below its public suffix (email.example.com → example.com), lower
// case; "" when domain is a public suffix itself or not a domain.
func orgDomain(domain string) string {
	org, err := publicsuffix.EffectiveTLDPlusOne(strings.TrimSuffix(strings.ToLower(domain), "."))
	if err != nil {
		return ""
	}
	return org
}

// senderOrgDomain is the organisation domain of a From header's address, "" when there is none.
func senderOrgDomain(from string) string {
	address, err := mail.ParseAddress(from)
	if err != nil {
		return ""
	}
	_, domain, _ := strings.Cut(address.Address, "@")
	return orgDomain(domain)
}

// normalizeTrustedEntry checks and lower-cases a trusted-senders entry: an address, or "@" and a domain
// under a public suffix. config.ErrInvalidAddress for anything else; errFreeMailDomain for a domain
// within a free-mail one.
func normalizeTrustedEntry(entry string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(entry))
	domain, isDomain := strings.CutPrefix(e, "@")
	if !isDomain {
		return config.NormalizeAddress(e)
	}
	domain = strings.TrimSuffix(domain, ".")
	if !validDomain(domain) {
		return "", config.ErrInvalidAddress
	}
	org := orgDomain(domain)
	if org == "" {
		return "", config.ErrInvalidAddress
	}
	if freeMailDomains[org] {
		return "", errFreeMailDomain
	}
	return "@" + domain, nil
}

// validDomain reports whether every label of domain is 1-63 letters, digits or hyphens.
func validDomain(domain string) bool {
	for label := range strings.SplitSeq(domain, ".") {
		if label == "" || len(label) > 63 || strings.IndexFunc(label, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-'
		}) >= 0 {
			return false
		}
	}
	return true
}
