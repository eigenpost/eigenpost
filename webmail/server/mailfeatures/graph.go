package mailfeatures

import (
	"context"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/sieve"
)

// GraphBaseURL is Microsoft Graph.
const GraphBaseURL = "https://graph.microsoft.com"

// GraphAutoReply is a Microsoft account's auto-reply: the mailbox's automatic
// replies in Microsoft Graph (MailboxSettings.ReadWrite). Outlook has no
// subject for it and decides how often a sender is answered.
type GraphAutoReply struct {
	api apiClient
}

// NewGraphAutoReply calls base (GraphBaseURL outside tests) with the
// account's Graph token; a nil client gets a default one.
func NewGraphAutoReply(base string, token TokenSource, client *http.Client) GraphAutoReply {
	return GraphAutoReply{api: newAPIClient(base, token, client)}
}

// GraphUnavailable are the fields Outlook doesn't keep or decides itself.
var GraphUnavailable = map[string]string{"subject": "microsoft", "days": "microsoft"}

type graphDateTime struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

type graphAutoReplies struct {
	Status               string         `json:"status"`
	ExternalAudience     string         `json:"externalAudience,omitempty"`
	InternalReplyMessage string         `json:"internalReplyMessage"`
	ExternalReplyMessage string         `json:"externalReplyMessage"`
	Start                *graphDateTime `json:"scheduledStartDateTime,omitempty"`
	End                  *graphDateTime `json:"scheduledEndDateTime,omitempty"`
}

// Get reads the automatic replies.
func (g GraphAutoReply) Get(ctx context.Context) (AutoReplyState, error) {
	var s graphAutoReplies
	if err := g.api.do(ctx, http.MethodGet, "/v1.0/me/mailboxSettings/automaticRepliesSetting", nil, &s); err != nil {
		return AutoReplyState{}, err
	}
	a := sieve.AutoReply{Days: defaultDays, On: s.Status == "alwaysEnabled" || s.Status == "scheduled"}
	message := s.InternalReplyMessage
	if strings.TrimSpace(message) == "" {
		message = s.ExternalReplyMessage
	}
	a.Body = imap.HTMLToText(message)
	if s.Status == "scheduled" && s.Start != nil && s.End != nil {
		// shortcut: the dates are read as the day in the zone Graph names, not converted to UTC; convert if people report off-by-one days.
		a.Start = graphDay(s.Start.DateTime, 0)
		// Graph's end is the first moment it stops answering: the last day is the one before.
		a.End = graphDay(s.End.DateTime, -time.Nanosecond)
	}
	return AutoReplyState{AutoReply: a, Available: true, Dates: true, Unavailable: GraphUnavailable}, nil
}

// Put writes the automatic replies: the text goes to people inside and
// outside the organisation alike. Dates are both set or neither.
func (g GraphAutoReply) Put(ctx context.Context, a sieve.AutoReply) (AutoReplyState, error) {
	if (a.Start == "") != (a.End == "") {
		return AutoReplyState{}, ErrBothDates
	}
	message := strings.ReplaceAll(html.EscapeString(a.Body), "\n", "<br>")
	s := graphAutoReplies{Status: "disabled", ExternalAudience: "all", InternalReplyMessage: message, ExternalReplyMessage: message}
	if a.Start != "" {
		start, err := dayStart(a.Start)
		if err != nil {
			return AutoReplyState{}, err
		}
		end, err := dayStart(a.End)
		if err != nil {
			return AutoReplyState{}, err
		}
		s.Start = &graphDateTime{DateTime: start.Format("2006-01-02T15:04:05"), TimeZone: "UTC"}
		s.End = &graphDateTime{DateTime: end.AddDate(0, 0, 1).Format("2006-01-02T15:04:05"), TimeZone: "UTC"}
	}
	switch {
	case a.On && a.Start != "":
		s.Status = "scheduled"
	case a.On:
		s.Status = "alwaysEnabled"
	}
	body := map[string]any{"automaticRepliesSetting": s}
	if err := g.api.do(ctx, http.MethodPatch, "/v1.0/me/mailboxSettings", body, nil); err != nil {
		return AutoReplyState{}, err
	}
	return g.Get(ctx)
}

// graphDay is the YYYY-MM-DD day of a Graph dateTime ("2026-11-02T00:00:00.0000000"), moved by
// shift; "" when it doesn't read as one.
func graphDay(dateTime string, shift time.Duration) string {
	if i := strings.IndexByte(dateTime, '.'); i >= 0 {
		dateTime = dateTime[:i]
	}
	t, err := time.Parse("2006-01-02T15:04:05", dateTime)
	if err != nil {
		return ""
	}
	return t.Add(shift).Format(time.DateOnly)
}
