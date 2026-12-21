package adminapp

import (
	"context"
	"net/netip"
	"testing"

	"github.com/eigenpost/eigenpost/admin/server/publicaddr"
	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/mailadmin/moxtest"
)

// The bundled server's listeners give the public addresses: the NAT address
// over the private one it listens on, and none for loopback.
func TestBundledPublicAddresses(t *testing.T) {
	fake := moxtest.New(t)
	fake.SetStaticConfig("Listeners:\n\tpublic:\n\t\tIPs:\n\t\t\t- 10.0.0.5\n\t\tNATIPs:\n\t\t\t- 192.0.2.10\n\tinternal:\n\t\tIPs:\n\t\t\t- 127.0.0.1\n")
	mox, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	b := &app.Bundled{Mox: mox}
	got := publicaddr.New(listening(b), nil).Get(context.Background())
	if got != (publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.10")}) {
		t.Errorf("addresses = %v", got)
	}
	var none *app.Bundled
	if listening(none) != nil {
		t.Error("no bundled server reads listeners")
	}
}
