package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/admin/server/upgrade"
	"github.com/eigenpost/eigenpost/core/server/auth"
)

type upgradeAuth struct{ administrator bool }

func (a upgradeAuth) RequireAdministrator(context.Context, string) error {
	if !a.administrator {
		return auth.ErrNotAdministrator
	}
	return nil
}

func (upgradeAuth) WithGrant(ctx context.Context, userID, token string, action auth.VerifyAction, do func(context.Context) error) error {
	if token != "good" || userID != "alice" || action != auth.ActionUpgrade {
		return auth.ErrVerificationRequired
	}
	return do(ctx)
}

type hostService struct {
	status    upgrade.Status
	newestErr error
	err       error
	started   int
}

func (h *hostService) Status(_ context.Context, newest bool) (upgrade.Status, error) {
	if newest && h.newestErr != nil {
		return upgrade.Status{}, h.newestErr
	}
	if !newest {
		h.status.Newest = nil
	}
	return h.status, h.err
}

func (h *hostService) Start(context.Context) (string, error) {
	if h.err != nil {
		return "", h.err
	}
	h.started++
	return "1.0.1", nil
}

func TestUpgradeAdmin(t *testing.T) {
	newest := &upgrade.Release{Version: "1.0.1", Notes: "https://github.com/x", Automatic: true}
	for name, tc := range map[string]struct {
		host         hostService
		notAdmin     bool
		method, path string
		body         string
		status       int
		want         string
	}{
		"status":               {host: hostService{status: upgrade.Status{Version: "1.0.0", Newest: newest}}, path: "?newest", status: 200, want: `{"checked":true,"newest":{"version":"1.0.1","notes":"https://github.com/x","automatic":true},"operation":null,"service":true,"version":"1.0.0"}`},
		"status without check": {host: hostService{status: upgrade.Status{Version: "1.0.0", Newest: newest}}, status: 200, want: `"checked":false,"newest":null`},
		"GitHub unreachable":   {host: hostService{status: upgrade.Status{Version: "1.0.0"}, newestErr: &upgrade.RefusedError{Code: "newest_unknown"}}, path: "?newest", status: 200, want: `"checked":false`},
		"no service":           {host: hostService{err: upgrade.ErrNoService}, path: "?newest", status: 200, want: `{"checked":false,"newest":{"version":"1.2.0","notes":"https://github.com/y","automatic":false},"operation":null,"service":false,"version":"1.0.9"}`},
		"status for a person":  {notAdmin: true, status: 403, want: `administrator_required`},

		"start":                {method: "POST", body: `{"grant":"good"}`, status: 202, want: `{"version":"1.0.1"}`},
		"start, no grant":      {method: "POST", body: `{}`, status: 403, want: `verification_required`},
		"start for a person":   {notAdmin: true, method: "POST", body: `{"grant":"good"}`, status: 403, want: `administrator_required`},
		"start, major":         {host: hostService{err: &upgrade.RefusedError{Code: "major"}}, method: "POST", body: `{"grant":"good"}`, status: 409, want: `"major"`},
		"start, no service":    {host: hostService{err: upgrade.ErrNoService}, method: "POST", body: `{"grant":"good"}`, status: 404, want: `unsupported`},
		"start, GitHub silent": {host: hostService{err: &upgrade.RefusedError{Code: "newest_unknown"}}, method: "POST", body: `{"grant":"good"}`, status: 502, want: `newest_unknown`},
	} {
		t.Run(name, func(t *testing.T) {
			log := &memActivity{}
			watched := 0
			h := NewUpgradeAdminHandlers(UpgradeAdmin{
				Auth: upgradeAuth{administrator: !tc.notAdmin}, Service: &tc.host, Activity: log, Running: "1.0.9",
				NewVersion: func() (string, string, bool) { return "1.2.0", "https://github.com/y", true },
				Started:    func() { watched++ },
			})
			method := tc.method
			if method == "" {
				method = http.MethodGet
			}
			r := httptest.NewRequest(method, "/api/v1/admin/upgrade"+tc.path, strings.NewReader(tc.body))
			w := httptest.NewRecorder()
			withUser(auth.User{ID: "alice"}, h).ServeHTTP(w, r)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) || !json.Valid(w.Body.Bytes()) {
				t.Fatalf("%d %s, want %d with %s", w.Code, w.Body, tc.status, tc.want)
			}
			if tc.status == http.StatusAccepted {
				log.expect(t, "alice upgrade.start 1.0.1")
			} else if len(log.lines()) != 0 || tc.host.started != 0 {
				t.Errorf("logged %v, started %d", log.lines(), tc.host.started)
			}
			if (watched == 1) != (tc.status == http.StatusAccepted) {
				t.Errorf("watched %d times", watched)
			}
		})
	}
}
