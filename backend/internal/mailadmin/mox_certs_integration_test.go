//go:build integration

package mailadmin_test

import (
	"errors"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// The test mox lists its handed-in certificates; a build from before the
// fork had them is skipped.
func TestMoxCertificates_Real(t *testing.T) {
	server := moxtest.Real(t)
	m, err := mailadmin.NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Certificates(t.Context()); errors.Is(err, mailadmin.ErrNotSupported) {
		t.Skip("this mox has no handed-in certificates")
	} else if err != nil {
		t.Fatal(err)
	}
}
