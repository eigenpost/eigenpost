package mailadmin

import (
	"context"
	"time"
)

// MoxCertificate is a certificate handed to mox, which serves it for the
// names it covers before its own ACME.
type MoxCertificate struct {
	Names    []string
	NotAfter time.Time
}

// CertificateAdd hands mox a certificate chain and its private key, both
// PEM. mox checks the pair, the dates and the names, and replaces one it has
// with the same first name. An upstream mox is ErrNotSupported.
func (m *Mox) CertificateAdd(ctx context.Context, chainPEM, keyPEM string) error {
	return m.callWithin(ctx, callTimeout, "CertificateAdd", []any{chainPEM, keyPEM}, nil, []string{keyPEM})
}

// Certificates lists the certificates handed to mox.
func (m *Mox) Certificates(ctx context.Context) ([]MoxCertificate, error) {
	var out []MoxCertificate
	if err := m.call(ctx, "Certificates", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CertificateRemove removes the handed-in certificate whose first name is
// name; mox goes back to its own for those names.
func (m *Mox) CertificateRemove(ctx context.Context, name string) error {
	return m.call(ctx, "CertificateRemove", []any{name}, nil)
}
