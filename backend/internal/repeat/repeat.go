// Package repeat sends a read to another server once more when it failed for a passing reason: a
// dropped connection, or a 502, 503 or 504. Writes are never sent twice.
package repeat

import (
	"errors"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"
)

// pause is the wait before the second try.
const pause = 500 * time.Millisecond

// reads are the methods that change nothing on the server, WebDAV's included.
var reads = map[string]bool{
	http.MethodGet: true, http.MethodHead: true, http.MethodOptions: true, "PROPFIND": true, "REPORT": true,
}

// Reads wraps base (http.DefaultTransport when nil) so a read is sent once more after a passing
// failure. The client's own timeout covers both tries.
func Reads(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return transport{base: base}
}

type transport struct{ base http.RoundTripper }

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if !reads[req.Method] || !passing(req, resp, err) {
		return resp, err
	}
	again := req.Clone(req.Context())
	if req.Body != nil && req.Body != http.NoBody {
		// A body that can't be read again can't be sent again.
		if req.GetBody == nil {
			return resp, err
		}
		body, bodyErr := req.GetBody()
		if bodyErr != nil {
			return resp, err
		}
		again.Body = body
	}
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-req.Context().Done():
		return resp, err
	case <-timer.C:
	}
	if resp != nil {
		// Read to the end so the connection can be used again.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
	}
	return t.base.RoundTrip(again)
}

// passing reports a failure worth one more try: a 502, 503 or 504, or, while the caller still
// waits, a connection that was refused, dropped or timed out. Anything else (a name that doesn't
// exist, a certificate that doesn't verify, an address the dial policy refuses) won't change.
func passing(req *http.Request, resp *http.Response, err error) bool {
	if err == nil {
		return resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout
	}
	if req.Context().Err() != nil {
		return false
	}
	var netErr net.Error
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || (errors.As(err, &netErr) && netErr.Timeout())
}
