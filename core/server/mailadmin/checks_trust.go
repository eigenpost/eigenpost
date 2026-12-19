package mailadmin

import "slices"

// DMARCReportsElsewhere is mox's error for a DMARC record whose reports go to
// another address than mox's own, often a DMARC report service. Mail is
// delivered and trusted either way, so it alone doesn't make a domain not ready.
const DMARCReportsElsewhere = "Configured DMARC reporting address is not present in record."

// SendsTrusted reports whether a domain's last DNS check, as kept, found
// nothing that makes other servers refuse or distrust mail sent from it.
func SendsTrusted(checks []MoxCheck) bool {
	return !slices.ContainsFunc(checks, func(c MoxCheck) bool {
		return slices.Contains([]string{"SPF", "DKIM", "DMARC"}, c.Area) && Blocking(c)
	})
}

// Blocking reports whether a check has an error that stops mail.
func Blocking(c MoxCheck) bool {
	return slices.ContainsFunc(c.Errors, func(e string) bool { return c.Area != "DMARC" || e != DMARCReportsElsewhere })
}
