package api

import (
	"encoding/json"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/provider"
)

// An account on a bundled server without ManageSieve has no filters or
// auto-reply, and says the server is why; a provider account's auto-reply
// and filters wait for the person to allow them.
func TestAccountFeaturesReason(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		summary auth.AccountSummary
		want    string
	}{
		{"password account", auth.AccountSummary{SignIn: auth.SignInPassword}, `{"filters":true,"autoReply":true}`},
		{"provider account", auth.AccountSummary{SignIn: auth.SignInGoogle}, `{"filters":false,"autoReply":false,"reason":"access"}`},
		{"provider auto-reply allowed", auth.AccountSummary{SignIn: auth.SignInMicrosoft, ProviderScopes: "openid " + provider.GraphMailboxSettingsScope}, `{"filters":false,"autoReply":true,"reason":"access"}`},
		{"provider account allowed", auth.AccountSummary{SignIn: auth.SignInMicrosoft,
			ProviderScopes: "openid " + provider.GraphMailboxSettingsScope + " " + provider.GraphMailReadBasicScope}, `{"filters":true,"autoReply":true}`},
		{"google account allowed", auth.AccountSummary{SignIn: auth.SignInGoogle, ProviderScopes: provider.GmailSettingsScope}, `{"filters":true,"autoReply":true}`},
		{"bundled account", auth.AccountSummary{SignIn: auth.SignInPassword, NoServerSieve: true}, `{"filters":false,"autoReply":false,"reason":"server"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(toAccountSummaryResponse(tc.summary).Features)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("features = %s, want %s", got, tc.want)
			}
		})
	}
}
