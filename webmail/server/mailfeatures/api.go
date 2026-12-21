package mailfeatures

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/eigenpost/eigenpost/core/server/provider"
)

// TokenSource hands out the access token a provider API takes.
type TokenSource func(ctx context.Context) (string, error)

// apiTimeout bounds one call to a provider's API.
const apiTimeout = 20 * time.Second

// apiClient calls one provider's JSON API with a bearer token.
type apiClient struct {
	base   string
	token  TokenSource
	client *http.Client
}

func newAPIClient(base string, token TokenSource, client *http.Client) apiClient {
	if client == nil {
		client = &http.Client{Timeout: apiTimeout}
	}
	return apiClient{base: base, token: token, client: client}
}

// do sends in (when not nil) as JSON and decodes the answer into out (when
// not nil). A refusal for want of access (401, 403) is provider.ErrAccessNeeded;
// any other failure, provider.ErrUnavailable, and a 400 ErrRejected as well. Answers are never quoted in errors.
func (c apiClient) do(ctx context.Context, method, path string, in, out any) error {
	token, err := c.token(ctx)
	if err != nil {
		return err
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("mailfeatures: %s %s: %w: %w", method, path, provider.ErrUnavailable, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("mailfeatures: %s %s: %d: %w", method, path, resp.StatusCode, provider.ErrAccessNeeded)
	case resp.StatusCode == http.StatusBadRequest:
		return fmt.Errorf("mailfeatures: %s %s: %d: %w: %w", method, path, resp.StatusCode, ErrRejected, provider.ErrUnavailable)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return fmt.Errorf("mailfeatures: %s %s: %d: %w", method, path, resp.StatusCode, provider.ErrUnavailable)
	}
	if out == nil {
		return nil
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
	if errors.Is(err, io.EOF) {
		// Gmail answers a list with nothing in it, such as no filters, with an empty body.
		return nil
	}
	if err != nil {
		return fmt.Errorf("mailfeatures: %s %s: the answer is not JSON: %w: %w", method, path, provider.ErrUnavailable, err)
	}
	return nil
}

// dayStart is the start of a YYYY-MM-DD day in UTC, the clock the Sieve
// auto-reply's dates are read on too.
func dayStart(day string) (time.Time, error) {
	return time.Parse(time.DateOnly, day)
}
