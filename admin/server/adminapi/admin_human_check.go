package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/turnstile"
)

// HumanCheckTest asks Cloudflare whether it knows a Turnstile secret:
// turnstile.ErrSecretRefused when it doesn't, turnstile.ErrUnreachable when
// it can't say.
type HumanCheckTest func(ctx context.Context, secret string) error

// putHumanCheck checks the secret, sent or kept, with Cloudflare before a
// site key is saved; an empty site key turns the check off.
func (d SettingsAdmin) putHumanCheck(w http.ResponseWriter, r *http.Request, adminID string, body []byte) {
	key := config.KeyHumanCheck
	var sent struct {
		SiteKey string  `json:"siteKey"`
		Secret  *string `json:"secret"`
	}
	if err := json.Unmarshal(body, &sent); err != nil {
		api.WriteInvalid(w, key, "not a valid value")
		return
	}
	// The value's own checks first, so Cloudflare is asked only about one that can be kept.
	if err := d.Settings.Check(key, body); err != nil {
		api.WriteSettingError(w, r, err)
		return
	}
	if strings.TrimSpace(sent.SiteKey) != "" {
		secret := ""
		if sent.Secret != nil {
			secret = *sent.Secret
		} else {
			kept, err := d.Settings.HumanCheckSecret()
			if err != nil {
				api.WriteInternalError(w, r, err)
				return
			}
			secret = kept
		}
		if secret == "" {
			api.WriteInvalid(w, "secret", "required")
			return
		}
		if d.HumanCheckTest == nil {
			api.WriteInternalError(w, r, errors.New("api: no human check test"))
			return
		}
		err := d.HumanCheckTest(r.Context(), secret)
		problem := ""
		switch {
		case errors.Is(err, turnstile.ErrSecretRefused):
			problem = "secret"
		case errors.Is(err, turnstile.ErrUnreachable):
			problem = "unreachable"
		case err != nil:
			api.WriteInternalError(w, r, err)
			return
		}
		if problem != "" {
			slog.Default().InfoContext(r.Context(), "admin: a human check secret didn't pass its check", "problem", problem, "error", err)
			api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error": "human_check_secret_failed", "problem": problem, "field": "secret", "message": humanCheckMessages[problem],
			})
			return
		}
	}
	entry, err := d.Settings.Put(r.Context(), key, body, adminID)
	if err != nil {
		api.WriteSettingError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "settings."+key, "")
	api.WriteJSON(w, http.StatusOK, entry)
}

var humanCheckMessages = map[string]string{
	"secret":      "Cloudflare refused the secret key.",
	"unreachable": "Cloudflare didn't answer.",
}
