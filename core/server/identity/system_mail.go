package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// On the bundled server, the server makes and sends Eigenpost's own mail: it
// renders each message in the person's language and the look of their
// address's brand, which the webmail hands over ahead of time, and sends it
// from the domain's sender. The webmail asks for what only it starts (links,
// invitations, the test message) and renders here only for other servers.
// These calls sign in as the client, never as a person. Contract:
// docs/api/system-mail.md.

// SystemMail is one message to have the server make.
type SystemMail struct {
	Kind string `json:"kind"`
	// To is the recipient; "" for a preview.
	To string `json:"to,omitempty"`
	// Account is the address the message is about, which picks its brand and
	// the person's language.
	Account  string            `json:"account,omitempty"`
	Language string            `json:"language,omitempty"`
	Values   map[string]string `json:"values,omitempty"`
	// Look is the brand look to use instead of the account's, as JSON;
	// nil for the account's.
	Look any `json:"look,omitempty"`
	// From is the sender to use, an address on the server, instead of the
	// account's domain's; "" for that one.
	From    string `json:"from,omitempty"`
	Preview bool   `json:"preview,omitempty"`
}

// RenderedMail is a message as its recipient reads it.
type RenderedMail struct {
	Subject string `json:"subject"`
	Text    string `json:"text"`
	HTML    string `json:"html"`
}

// SendSystemMail has the server render msg and queue it. ErrInvalidAddress
// for a recipient or sender it refused, ErrInvalidRequest for a message it
// refused; anything else ErrUnavailable or ErrInvalidClient.
func (c *Client) SendSystemMail(ctx context.Context, msg SystemMail) error {
	msg.Preview = false
	return c.appCall(ctx, "sending system mail", c.systemMail, msg, http.StatusNoContent, nil)
}

// PreviewSystemMail has the server render msg without sending it.
func (c *Client) PreviewSystemMail(ctx context.Context, msg SystemMail) (RenderedMail, error) {
	msg.Preview, msg.To = true, ""
	var out RenderedMail
	err := c.appCall(ctx, "previewing system mail", c.systemMail, msg, http.StatusOK, &out)
	return out, err
}

// MailLooks are the brand looks of system mail, as JSON, and its sender.
type MailLooks struct {
	// From is the System emails address, used for a domain without a noreply
	// on the server.
	From    string         `json:"from"`
	Default any            `json:"default"`
	Looks   map[string]any `json:"looks"`
}

// SetMailLooks replaces the looks the server makes system mail in.
func (c *Client) SetMailLooks(ctx context.Context, looks MailLooks) error {
	return c.appCall(ctx, "handing over the system mail looks", c.systemMail+"/looks", looks, http.StatusNoContent, nil)
}

// SetMailLanguages sets the language of the people with these addresses on
// the server, "" for none; others keep theirs.
func (c *Client) SetMailLanguages(ctx context.Context, languages map[string]string) error {
	body := map[string]any{"languages": languages}
	return c.appCall(ctx, "handing over system mail languages", c.systemMail+"/languages", body, http.StatusNoContent, nil)
}

// appCall posts body as JSON as the client, and reads the answer into result
// when it has status want.
func (c *Client) appCall(ctx context.Context, step, endpoint string, body any, want int, result any) error {
	buf, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("identity: %s: %w", step, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(buf))
	if err != nil {
		return fmt.Errorf("identity: %s: %w", step, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(c.clientID, c.secret)
	resp, err := c.http.Do(req)
	if err != nil {
		return c.failed(ctx, step, err)
	}
	defer closeBody(resp)
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxRendered))
	if err != nil {
		return c.failed(ctx, step, err)
	}
	switch resp.StatusCode {
	case want:
		if result != nil && json.Unmarshal(answer, result) != nil {
			return fmt.Errorf("identity: %s: unreadable answer: %w", step, ErrUnavailable)
		}
		return nil
	case http.StatusUnauthorized:
		return fmt.Errorf("identity: %s: %w", step, ErrInvalidClient)
	case http.StatusBadRequest:
		var refusal errorAnswer
		if err := json.Unmarshal(answer, &refusal); err == nil && refusal.Error == "invalid_address" {
			return fmt.Errorf("identity: %s: %s: %w", step, safeCode(refusal.Reason), ErrInvalidAddress)
		}
		return fmt.Errorf("identity: %s: %s: %w", step, safeCode(refusal.Reason), ErrInvalidRequest)
	}
	return fmt.Errorf("identity: %s: status %d: %w", step, resp.StatusCode, ErrUnavailable)
}

// maxRendered bounds a rendered message's answer: its HTML is a few kilobytes.
const maxRendered = 256 << 10
