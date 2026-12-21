package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
)

// Service is the one this process is.
type Service string

const (
	Auth    Service = "auth"
	Admin   Service = auth.AppAdmin
	Webmail Service = auth.AppWebmail
)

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

// PassToAuth has auth answer its routes asked for here, and returns where it is.
func (s *Server) PassToAuth() *url.URL {
	target, err := authURL()
	if err != nil {
		s.Logger.Error("cannot reach auth", "error", err)
		os.Exit(1)
	}
	proxy := api.PassToAuth(target, string(s.Service))
	for _, route := range api.AuthRoutes {
		s.Mux.Handle(route, proxy)
	}
	return target
}

// handler is the routes behind what this process knows of each request.
func (s *Server) handler(secure func(http.Handler) http.Handler) http.Handler {
	if s.Service == Auth {
		return api.FromServices(s.Mux) // the service that passes the answer on adds the rest
	}
	return secure(api.WithClientAddress(s.OperatorConfig.TrustedProxies(), api.ForApp(string(s.Service), s.Mux)))
}
