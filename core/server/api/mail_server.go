package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/discovery"
	"github.com/eigenpost/eigenpost/core/server/settings"
)

// What setup and the admin app both answer about a mail server someone names and a setting they save.

// WriteSettingError answers a value the settings can't take, or a failure.
func WriteSettingError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *config.SettingError
	switch {
	case errors.Is(err, settings.ErrUnknownKey):
		WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no such setting"})
	case errors.As(err, &invalid):
		field := invalid.Field
		if field == "" {
			field = invalid.Key
		}
		WriteInvalid(w, field, invalid.Reason)
	default:
		WriteInternalError(w, r, err)
	}
}

// WriteUnreachable says which of a mail server's parts didn't answer.
func WriteUnreachable(w http.ResponseWriter, which string) {
	WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{
		"error": "mail_server_unreachable", "which": which, "message": "The mail server didn't answer.",
	})
}

// ServerJSON is a mail server as the API shows it.
func ServerJSON(s config.Server) map[string]any {
	endpoint := func(e config.Endpoint) map[string]any {
		return map[string]any{"host": e.Host, "port": e.Port, "tls": string(e.TLS)}
	}
	var sieve any
	if s.Sieve != nil {
		sieve = endpoint(*s.Sieve)
	}
	return map[string]any{"imap": endpoint(s.IMAP), "smtp": endpoint(s.SMTP), "sieve": sieve}
}

// DiscoveredNothing tells a discovery that found nothing from one that
// failed: discovery giving up in its own time, while the request still waits,
// found nothing either.
func DiscoveredNothing(ctx context.Context, err error) bool {
	return errors.Is(err, discovery.ErrNotFound) || errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
}
