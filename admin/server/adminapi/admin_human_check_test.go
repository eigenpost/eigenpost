package adminapi

import (
	"testing"

	"github.com/eigenpost/eigenpost/core/server/config"
)

// A secret Cloudflare refuses, or can't be asked about, is never kept; a
// good one is, the site key alone then keeps it, and an empty site key
// turns the check off.
func TestSettingsAdminHumanCheck(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t)
	path := "/api/v1/admin/settings/humanCheck"
	for _, c := range []struct{ secret, problem string }{{"wrong", "secret"}, {"down", "unreachable"}} {
		out := f.expect("PUT", path, `{"siteKey":"0x4AAAAAAAexample","secret":"`+c.secret+`"}`, 422, "human_check_secret_failed")
		if out["problem"] != c.problem || out["field"] != "secret" {
			t.Errorf("%s: %v", c.secret, out)
		}
	}
	if out := f.expect("PUT", path, `{"siteKey":"0x4AAAAAAAexample"}`, 400, "invalid_request"); out["field"] != "secret" {
		t.Errorf("no secret: %v", out)
	}
	if out := f.expect("PUT", path, `{"siteKey":"not a key","secret":"good"}`, 400, "invalid_request"); out["field"] != "siteKey" {
		t.Errorf("bad site key: %v", out)
	}
	if _, ok := f.rows.rows[config.KeyHumanCheck]; ok {
		t.Fatal("a refused check was kept")
	}

	out := f.expect("PUT", path, `{"siteKey":"0x4AAAAAAAexample","secret":"good"}`, 200, "")
	if v := out["value"].(map[string]any); v["siteKey"] != "0x4AAAAAAAexample" || v["secretSet"] != true || v["secret"] != nil {
		t.Errorf("on = %v", out)
	}
	f.expect("PUT", path, `{"siteKey":"0x4AAAAAAAother"}`, 200, "")
	if key, secret, err := f.store.HumanCheck(); err != nil || key != "0x4AAAAAAAother" || secret != "good" {
		t.Errorf("in force = %q, %q, %v", key, secret, err)
	}
	f.expect("PUT", path, `{"siteKey":""}`, 200, "")
	if key, _, _ := f.store.HumanCheck(); key != "" {
		t.Errorf("still on with %q", key)
	}
}
