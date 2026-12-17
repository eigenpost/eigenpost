package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// systemMailServer answers the system mail endpoints as docs/api/system-mail.md
// says, and keeps the bodies it got by path.
func systemMailServer(t *testing.T) (*Client, map[string]map[string]any) {
	t.Helper()
	got := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, secret, ok := r.BasicAuth()
		if !ok || id != testClientID || secret != testSecret || r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("%s: body: %v", r.URL.Path, err)
		}
		got[r.URL.Path] = body
		w.Header().Set("Content-Type", "application/json")
		switch {
		case body["to"] == "refused@example.net":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_address","reason":"to"}`))
		case body["kind"] == "nonsense":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_request","reason":"kind"}`))
		case body["preview"] == true:
			_, _ = w.Write([]byte(`{"subject":"S","text":"T","html":"<p>H</p>"}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL+"/identity/", testClientID, testSecret, WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return c, got
}

func TestSystemMailCalls(t *testing.T) {
	c, got := systemMailServer(t)
	ctx := context.Background()

	msg := SystemMail{Kind: "reset", To: "bob@example.net", Account: "bob@example.org", Language: "de", Values: map[string]string{"link": "https://mail.example.org/reset-password#token=a"}}
	if err := c.SendSystemMail(ctx, msg); err != nil {
		t.Fatal(err)
	}
	if b := got["/identity/system-mail"]; b["kind"] != "reset" || b["to"] != "bob@example.net" || b["account"] != "bob@example.org" || b["language"] != "de" || b["preview"] != nil {
		t.Errorf("send body %v", b)
	}

	r, err := c.PreviewSystemMail(ctx, SystemMail{Kind: "test", To: "dropped@example.net", Look: map[string]string{"name": "Example"}})
	if err != nil || r != (RenderedMail{"S", "T", "<p>H</p>"}) {
		t.Fatalf("preview %v, %v", r, err)
	}
	if b := got["/identity/system-mail"]; b["preview"] != true || b["to"] != nil || b["look"].(map[string]any)["name"] != "Example" {
		t.Errorf("preview body %v", b)
	}

	if err := c.SendSystemMail(ctx, SystemMail{Kind: "test", To: "refused@example.net"}); !errors.Is(err, ErrInvalidAddress) {
		t.Errorf("refused address: %v", err)
	}
	if _, err := c.PreviewSystemMail(ctx, SystemMail{Kind: "nonsense"}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("refused kind: %v", err)
	}

	if err := c.SetMailLooks(ctx, MailLooks{From: "noreply@example.org", Default: map[string]string{"name": "Mail"}, Looks: map[string]any{"example.org": map[string]string{"name": "Example"}}}); err != nil {
		t.Fatal(err)
	}
	if b := got["/identity/system-mail/looks"]; b["from"] != "noreply@example.org" || b["looks"].(map[string]any)["example.org"] == nil {
		t.Errorf("looks body %v", b)
	}
	if err := c.SetMailLanguages(ctx, map[string]string{"bob@example.org": "de", "ann@example.org": ""}); err != nil {
		t.Fatal(err)
	}
	if b := got["/identity/system-mail/languages"]; b["languages"].(map[string]any)["bob@example.org"] != "de" {
		t.Errorf("languages body %v", b)
	}

	wrong, err := NewClient(c.systemMail[:len(c.systemMail)-len("system-mail")], testClientID, "epcs_wrong", WithHTTPClient(c.http))
	if err != nil {
		t.Fatal(err)
	}
	if err := wrong.SendSystemMail(ctx, msg); !errors.Is(err, ErrInvalidClient) {
		t.Errorf("wrong secret: %v", err)
	}
}
