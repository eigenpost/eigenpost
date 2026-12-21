package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"time"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/proxyproto"
)

// What the webmail and the admin app tell auth about a request they pass on:
// the app it is to, and the visitor's address. Both replace what a visitor sent.
// Neither lets the service that sends them do more than any visitor can: a session
// is good only at the app it was made in, and takes the person's own sign-in.
const (
	appHeader    = "Eigenpost-App"
	clientHeader = "Eigenpost-Client"
	// appSetup is the admin app's setup signing in the first administrator, who
	// isn't one yet.
	appSetup = "setup"
)

// AuthRoutes are the routes auth answers, wherever people ask for them.
var AuthRoutes = []string{
	"/api/v1/auth/",
	"GET /api/v1/accounts",
	"POST /api/v1/accounts",
	"DELETE /api/v1/accounts/{accountID}",
	"PUT /api/v1/accounts/{accountID}/credentials",
	"PUT /api/v1/accounts/{accountID}/password",
	"PUT /api/v1/accounts/{accountID}/signature-defaults",
	"POST /api/v1/accounts/{accountID}/provider-access",
	"GET /api/v1/preferences",
	"PATCH /api/v1/preferences",
}

// PassToAuth passes a request to app on to auth, at target.
func PassToAuth(target *url.URL, app string) http.Handler {
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = r.In.Host // passkeys, brands and the sign-in rules go by it
			r.Out.Header.Set(appHeader, app)
			r.Out.Header.Set(clientHeader, ClientIP(r.In).String())
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil {
				slog.Default().ErrorContext(r.Context(), "auth isn't answering", "error", err)
			}
			WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "auth_unavailable", "message": "Signing in isn't available right now. Try again in a moment."})
		},
	}
}

// FromServices reads what PassToAuth says of each request, for auth alone: it
// must be reachable by the other services only. A request that names no app is the
// webmail's, the one that is allowed less.
func FromServices(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		switch r.Header.Get(appHeader) {
		case auth.AppAdmin:
			ctx = auth.AdministratorsOnly(auth.WithApp(ctx, auth.AppAdmin))
		case appSetup:
			ctx = auth.WithApp(ctx, auth.AppAdmin)
		default:
			ctx = auth.WithApp(ctx, auth.AppWebmail)
		}
		ip, err := netip.ParseAddr(r.Header.Get(clientHeader))
		if err != nil {
			ip = RemoteAddr(r.RemoteAddr)
		}
		ctx = proxyproto.WithClient(ctx, ip)
		ctx = auth.WithSignInClient(ctx, auth.SignInClient{Address: ip, UserAgent: r.UserAgent()})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ForApp marks every request as one to app.
func ForApp(app string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(auth.WithApp(r.Context(), app)))
	})
}

// SetupLogin signs the first administrator in at auth, at target, as setup
// does: with their password, at the admin app. What auth answers instead of a
// sign-in is an *AuthAnswer.
func SetupLogin(target *url.URL) func(ctx context.Context, req auth.LoginRequest) (auth.LoginResult, error) {
	return func(ctx context.Context, login auth.LoginRequest) (auth.LoginResult, error) {
		body, err := json.Marshal(loginRequestBody{Email: login.Email, Password: login.Password})
		if err != nil {
			return auth.LoginResult{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.JoinPath("/api/v1/auth/login").String(), bytes.NewReader(body))
		if err != nil {
			return auth.LoginResult{}, err
		}
		req.Host = login.Host
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", auth.SignInClientFrom(ctx).UserAgent)
		req.Header.Set(appHeader, appSetup)
		req.Header.Set(clientHeader, login.ClientIP.String())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return auth.LoginResult{}, fmt.Errorf("auth isn't answering: %w", err)
		}
		answer, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err := errors.Join(err, resp.Body.Close()); err != nil {
			return auth.LoginResult{}, fmt.Errorf("auth's answer: %w", err)
		}
		var in struct {
			Status               string    `json:"status"`
			UserID               string    `json:"userId"`
			AccessToken          string    `json:"accessToken"`
			AccessTokenExpiresAt time.Time `json:"accessTokenExpiresAt"`
			SetupRequired        bool      `json:"setupRequired"`
		}
		if err := json.Unmarshal(answer, &in); err != nil || resp.StatusCode != http.StatusOK || in.Status != "ok" {
			return auth.LoginResult{}, &AuthAnswer{Status: resp.StatusCode, Header: resp.Header, Body: answer}
		}
		result := auth.LoginResult{AccessToken: in.AccessToken, AccessTokenExpiresAt: in.AccessTokenExpiresAt, SetupRequired: in.SetupRequired}
		for _, c := range resp.Cookies() {
			if c.Name == auth.SessionCookieName {
				result.Session = auth.Session{Token: c.Value, UserID: in.UserID, ExpiresAt: c.Expires}
			}
		}
		if result.Session.Token == "" {
			return auth.LoginResult{}, errors.New("auth signed in without a session")
		}
		return result, nil
	}
}

// AuthAnswer is auth's answer to a sign-in that isn't done, for the person as
// it is: a wrong password, a second factor to ask for, too many attempts.
type AuthAnswer struct {
	Status int
	Header http.Header
	Body   []byte
}

func (a *AuthAnswer) Error() string { return fmt.Sprintf("auth answered %d", a.Status) }

func (a *AuthAnswer) write(w http.ResponseWriter) {
	for _, name := range []string{"Content-Type", "Retry-After"} {
		if v := a.Header.Get(name); v != "" {
			w.Header().Set(name, v)
		}
	}
	w.WriteHeader(a.Status)
	if _, err := w.Write(a.Body); err != nil {
		slog.Default().Debug("api: write auth's answer", "error", err)
	}
}
