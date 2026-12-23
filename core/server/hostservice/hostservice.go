// Package hostservice reaches the root service on the server, which installs and upgrades Eigenpost. It
// listens on a socket, which only setup's first pages and the admin app are given.
package hostservice

import (
	"context"
	"net"
	"net/http"
	"time"
)

// Socket is where the service listens, on the server and in the containers given its folder.
const Socket = "/run/eigenpost/eigenpost.sock"

// Client is an HTTP client of the service at socket, whatever host a URL names.
func Client(socket string) *http.Client {
	return &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}}
}
