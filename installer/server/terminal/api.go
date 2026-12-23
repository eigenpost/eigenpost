package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/eigenpost/eigenpost/installer/server/setup"
)

// Who can sign in, as the setup API has them.
const (
	signInDomains = "domains"
	signInAnyone  = "anyone"
)

// setupClient is the running setup, asked on this server's own loopback as the web server in front asks it for a
// browser.
type setupClient struct {
	base, host string
	cookie     string
	http       *http.Client
}

func newSetupClient(base, host string) *setupClient {
	// The mail server is looked for and tried within a request.
	return &setupClient{base: base, host: host, http: &http.Client{Timeout: 2 * time.Minute}}
}

// refusal is setup saying no.
type refusal struct {
	Status  int    `json:"-"`
	Code    string `json:"error"`
	Field   string `json:"field"`
	Which   string `json:"which"`
	Message string `json:"message"`
}

func (r *refusal) Error() string {
	if r.Which != "" {
		return fmt.Sprintf("The %s server can't be reached.", r.Which)
	}
	return r.Message
}

func (c *setupClient) call(ctx context.Context, method, path string, body, out any) error {
	var sent io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		sent = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v1/setup"+path, sent)
	if err != nil {
		return err
	}
	req.Host = c.host
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cookie != "" {
		// By hand: a cookie jar keeps one for HTTPS from plain HTTP, loopback or not.
		req.AddCookie(&http.Cookie{Name: setup.CookieName, Value: c.cookie})
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	for _, k := range res.Cookies() {
		if k.Name == setup.CookieName {
			c.cookie = k.Value
		}
	}
	if res.StatusCode >= 300 {
		no := &refusal{Status: res.StatusCode}
		if err := json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(no); err != nil || no.Message == "" {
			no.Message = "setup answered " + res.Status
		}
		return no
	}
	if out == nil || res.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// setupState is how far setup is.
type setupState struct {
	Needed            bool    `json:"needed"`
	Step              string  `json:"step"`
	Bundled           bool    `json:"bundled"`
	PasswordMinLength int     `json:"passwordMinLength"`
	Domain            *string `json:"domain"`
}

// state asks how far setup is, giving code first when it is asked for. It waits two minutes for setup to
// answer: a server that just started may take that long.
func (c *setupClient) state(ctx context.Context, code string) (setupState, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for {
		var st setupState
		err := c.call(ctx, http.MethodGet, "", nil, &st)
		if err == nil && st.Needed && st.Step == setup.StepCode {
			if err := c.call(ctx, http.MethodPost, "/code", map[string]string{"code": code}, nil); err != nil {
				return st, err
			}
			err = c.call(ctx, http.MethodGet, "", nil, &st)
		}
		var no *refusal
		switch {
		case err == nil:
			return st, nil
		case errors.As(err, &no) && no.Status == http.StatusNotFound:
			// The admin app is there: setup is done.
			return setupState{Step: setup.StepDone}, nil
		case errors.As(err, &no) && no.Status < 500:
			return st, err
		}
		select {
		case <-ctx.Done():
			return st, fmt.Errorf("setup doesn't answer; see its log: docker logs eigenpost-setup-1 (%w)", err)
		case <-time.After(time.Second):
		}
	}
}
