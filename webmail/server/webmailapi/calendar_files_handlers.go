package webmailapi

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/webmail/server/calendar"
)

// CalendarFileReadRoute reads a calendar file, from a link or uploaded, before it is added.
const CalendarFileReadRoute = "POST /api/v1/calendar-files/read"

// maxCalendarFileURL is the longest link read, in characters.
const maxCalendarFileURL = 2000

// NewCalendarFileHandler serves CalendarFileReadRoute, fetching links through feeds once and
// keeping nothing. Mount it behind RequireAccessToken.
func NewCalendarFileHandler(feeds *calendar.Feeds) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
			var ok bool
			if body, ok = readImportFile(w, r); !ok {
				return
			}
		} else {
			var in struct {
				URL string `json:"url"`
			}
			if !api.DecodeJSON(w, r, &in, api.InvalidRequestBody) {
				return
			}
			link, err := calendar.NormalizeFeedURL(in.URL)
			if err != nil || utf8.RuneCountInString(strings.TrimSpace(in.URL)) > maxCalendarFileURL {
				api.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "not_a_calendar_link", "message": "Not a calendar link"})
				return
			}
			if body, err = feeds.ReadFile(r.Context(), link); err != nil {
				api.LogMailError(r, "calendar_link_unreachable", err)
				api.WriteJSON(w, http.StatusBadGateway, map[string]any{"error": "calendar_link_unreachable", "message": api.FeedUnreachableMessage})
				return
			}
		}
		previews, more, err := calendar.Previews(body)
		switch {
		case errors.Is(err, calendar.ErrNotACalendar):
			api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "not_a_calendar", "message": "Not a calendar"})
			return
		case err != nil:
			api.WriteInternalError(w, r, err)
			return
		}
		out := map[string]any{"events": previews, "ics": string(body)}
		if more > 0 {
			out["more"] = more
		}
		api.WriteJSON(w, http.StatusOK, out)
	})
}
