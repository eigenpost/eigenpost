package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"

	"github.com/eigenpost/webmail/core/server/api"
	"github.com/eigenpost/webmail/core/server/auth"
)

// Parts are the services this process is: one of them, or all in the single server.
type Parts struct{ Auth, Admin, Webmail bool }

// AuthURLEnv is where the webmail and the admin app reach auth, such as
// http://auth:8080.
const AuthURLEnv = "EIGENPOST_AUTH_URL"

// authURL is AuthURLEnv's, required of a process auth isn't part of.
func authURL() (*url.URL, error) {
	value := os.Getenv(AuthURLEnv)
	if value == "" {
		return nil, fmt.Errorf("%s is not set: it is where the auth service answers", AuthURLEnv)
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return nil, errors.New(AuthURLEnv + " must be an address such as http://auth:8080")
	}
	return u, nil
}

// app is the one app this process serves, "" for auth and the single server.
func (p Parts) app() string {
	switch p {
	case Parts{Admin: true}:
		return auth.AppAdmin
	case Parts{Webmail: true}:
		return auth.AppWebmail
	}
	return ""
}

// PassToAuth has auth answer its routes asked for here, and returns where it is.
func (s *Server) PassToAuth() *url.URL {
	target, err := authURL()
	if err != nil {
		s.Logger.Error("cannot reach auth", "error", err)
		os.Exit(1)
	}
	proxy := api.PassToAuth(target, s.app())
	for _, route := range api.AuthRoutes {
		s.Mux.Handle(route, proxy)
	}
	return target
}

// handler is the routes behind what this process knows of each request.
func (s *Server) handler(secure func(http.Handler) http.Handler) http.Handler {
	if s.Parts == (Parts{Auth: true}) {
		return api.FromServices(s.Mux) // the service that passes the answer on adds the rest
	}
	var h http.Handler = s.Mux
	if app := s.app(); app != "" {
		h = api.ForApp(app, h)
	}
	return secure(api.WithClientAddress(s.OperatorConfig.TrustedProxies(), h))
}
