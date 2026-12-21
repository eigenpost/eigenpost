// Package setupapp is a new install's browser setup as a service: it answers at
// the admin app's address until setup is done, then stops, and the admin app,
// which waits for that, takes the address over.
package setupapp

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/secrets"
	"github.com/eigenpost/eigenpost/installer/server/setup"
	"github.com/eigenpost/eigenpost/installer/server/setupapi"
)

// Open reads how far setup got and makes its one code.
func Open(s *app.Server) *setup.Service {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	state, err := setup.Start(ctx, &setup.PostgresStore{Pool: s.DBPool}, app.DataDir(secrets.Path()), s.Logger)
	if err != nil {
		s.Logger.Error("could not read the setup's state", "error", err)
		os.Exit(1)
	}
	return state
}

// Mount serves setup on every host, so its link works wherever the web server
// passes on to here.
func Mount(s *app.Server, state *setup.Service) {
	target, err := app.AuthURL()
	if err != nil {
		s.Logger.Error("cannot reach auth", "error", err)
		os.Exit(1)
	}
	s.AdminHere = func(string) bool { return true }
	done := make(chan struct{})
	s.Finished = done
	d := setupapi.Setup{
		State: state, Auth: accounts{s.AuthService, api.SetupLogin(target)}, Settings: s.OperatorSettings,
		BundledServer: s.Bundled.MailServer(), RefreshBundled: app.RefreshDomains(s.Resolver, s.Notices),
		Discover: app.DiscoverServer(s.Resolver), FindSieve: app.FindSieve, Test: app.TestServer(s.Logger),
		Access: s.Rules, Config: s.OperatorConfig,
		Limiter: auth.NewLimiter(s.OperatorConfig.Limits().SignIn), SecureCookies: app.SecureCookies(),
		Finished: sync.OnceFunc(func() { close(done) }),
	}
	if server := s.Bundled.Server(); server != nil {
		d.Bundled = server
	}
	handler := setupapi.New(d)
	for _, pattern := range setupapi.Routes {
		s.Mux.Handle(pattern, handler)
	}
}

// accounts are the accounts as setup uses them, signing in at auth.
type accounts struct {
	auth.Service
	login func(context.Context, auth.LoginRequest) (auth.LoginResult, error)
}

func (a accounts) Login(ctx context.Context, req auth.LoginRequest) (auth.LoginResult, error) {
	return a.login(ctx, req)
}
