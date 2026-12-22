package preinstall

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/dnspub"
	"github.com/eigenpost/eigenpost/installer/server/answers"
)

const code = "ABCD-EFGH-JKLM-NPQR-STUV-WXYZ"

// fakeDNS holds the names that lead here.
type fakeDNS struct{ here map[string]bool }

func (f *fakeDNS) publish(_ context.Context, _ answers.DNS, hosts []string, _ []dnspub.Record, _ bool) error {
	for _, h := range hosts {
		f.here[h] = true
	}
	return nil
}

func (f *fakeDNS) lookup(_ context.Context, needed []dnspub.Record) ([]dnspub.Status, error) {
	var out []dnspub.Status
	for _, r := range needed {
		var at []dnspub.Record
		if f.here[r.Name] {
			at = append(at, r)
		}
		out = append(out, dnspub.StateOf(r, at))
	}
	return out, nil
}

type rig struct {
	t      *testing.T
	mux    *http.ServeMux
	dns    *fakeDNS
	cookie *http.Cookie
	// asked is what the root service was told to install.
	asked *answers.Answers
}

func newRig(t *testing.T, portsTaken bool) *rig {
	r := &rig{t: t, mux: http.NewServeMux(), dns: &fakeDNS{here: map[string]bool{}}}
	service := http.NewServeMux()
	service.HandleFunc("GET /v1/status", func(w http.ResponseWriter, _ *http.Request) {
		if r.asked == nil {
			io.WriteString(w, `{"operation":{"kind":"upgrade","state":"done"}}`)
			return
		}
		io.WriteString(w, `{"operation":{"kind":"install","state":"running","step":"Images"}}`)
	})
	service.HandleFunc("POST /v1/install", func(w http.ResponseWriter, req *http.Request) {
		r.asked = &answers.Answers{}
		if err := json.NewDecoder(req.Body).Decode(r.asked); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusAccepted)
	})
	srv := httptest.NewServer(service)
	t.Cleanup(srv.Close)
	client := srv.Client()
	client.Transport = toHost{srv.Listener.Addr().String()}
	p := &page{
		code: code, addresses: []netip.Addr{netip.MustParseAddr("192.0.2.10")}, portsTaken: portsTaken,
		limiter: auth.NewLimiter(config.Limit{Attempts: 3, Window: time.Minute}), service: client, dns: r.dns,
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)), session: "the-session",
	}
	p.routes(r.mux)
	return r
}

type toHost struct{ addr string }

func (h toHost) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Host = h.addr
	return http.DefaultTransport.RoundTrip(r)
}

func (r *rig) ask(method, path, body string, want int) map[string]any {
	r.t.Helper()
	req := httptest.NewRequest(method, "/api/v1/setup"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if r.cookie != nil {
		req.AddCookie(r.cookie)
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	if rec.Code != want {
		r.t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body, want)
	}
	for _, c := range rec.Result().Cookies() {
		r.cookie = c
	}
	out := map[string]any{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			r.t.Fatal(err)
		}
	}
	return out
}

func (r *rig) step(want string) {
	r.t.Helper()
	if got := r.ask("GET", "", "", 200)["step"]; got != want {
		r.t.Errorf("step %v, want %s", got, want)
	}
}

func (r *rig) enter() {
	r.t.Helper()
	r.ask("POST", "/code", `{"code":"`+strings.ToLower(code)+`"}`, 204)
}

func TestPages(t *testing.T) {
	r := newRig(t, false)
	for _, path := range []string{"/answers", "/addresses", "/install"} {
		r.ask("POST", path, `{}`, 403)
	}
	r.ask("POST", "/code", `{"code":"AAAA-AAAA-AAAA-AAAA-AAAA-AAAA"}`, 403)
	r.step("code")
	r.enter()
	r.step("choose")
	r.ask("POST", "/install", `{}`, 409)

	if no := r.ask("POST", "/answers", `{"kind":"mail","domain":"example.com","mailHost":"mail.example.com","adminHost":"mail.example.com"}`, 400); no["field"] != "adminHost" {
		t.Errorf("refused %v", no)
	}
	r.ask("POST", "/answers", `{"kind":"mail","domain":"example.com","mailHost":"mail.example.com","adminHost":"admin.example.com"}`, 204)
	r.step("addresses")
	r.dns.here["mail.example.com"] = true
	if got := r.ask("GET", "/addresses", "", 200); got["ready"] != false {
		t.Errorf("ready with one of two names: %v", got)
	}
	r.ask("POST", "/install", `{}`, 409)
	if r.asked != nil {
		t.Fatal("installed before the names lead here")
	}
	if got := r.ask("POST", "/addresses", `{"provider":"desec","fields":{},"token":"s3cret"}`, 200); got["ready"] != true {
		t.Errorf("not ready: %v", got)
	}
	if got, err := json.Marshal(r.ask("GET", "", "", 200)); err != nil || strings.Contains(string(got), "s3cret") {
		t.Errorf("the token is told: %s (%v)", got, err)
	}
	got := r.ask("POST", "/install", `{}`, 200)
	if got["next"] != "https://admin.example.com/setup?code="+code {
		t.Errorf("next %v", got["next"])
	}
	if r.asked == nil || r.asked.DNS == nil || r.asked.DNS.Token != "s3cret" || r.asked.Domain != "example.com" {
		t.Errorf("asked for %+v", r.asked)
	}
	r.step("install")
}

func TestPages_WrongCodesRunOut(t *testing.T) {
	r := newRig(t, false)
	for range 3 {
		r.ask("POST", "/code", `{"code":"x"}`, 403)
	}
	r.ask("POST", "/code", `{"code":"`+code+`"}`, 429)
}

func TestPages_AnotherWebServer(t *testing.T) {
	r := newRig(t, true)
	r.enter()
	r.ask("POST", "/answers", `{"kind":"mail","domain":"example.com","mailHost":"mail.example.com","adminHost":"admin.example.com"}`, 400)
	r.ask("POST", "/answers", `{"kind":"webmail","webmailHost":"webmail.example.com","adminHost":"admin.example.com"}`, 204)
	r.dns.here["webmail.example.com"], r.dns.here["admin.example.com"] = true, true
	if got := r.ask("POST", "/install", `{}`, 200)["forwards"].([]any); len(got) != 2 {
		t.Errorf("forwards %v", got)
	}
}
