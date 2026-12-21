package mailfeatures

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/sieve"
)

// GmailBaseURL is the Gmail API.
const GmailBaseURL = "https://gmail.googleapis.com"

const gmailVacation = "/gmail/v1/users/me/settings/vacation"

// GmailAutoReply is a Google account's auto-reply: Gmail's vacation
// responder (scope gmail.settings.basic). Gmail decides how often a sender is
// answered, so days is Google's.
type GmailAutoReply struct {
	api apiClient
}

// NewGmailAutoReply calls base (GmailBaseURL outside tests) with the account's
// token; a nil client gets a default one.
func NewGmailAutoReply(base string, token TokenSource, client *http.Client) GmailAutoReply {
	return GmailAutoReply{api: newAPIClient(base, token, client)}
}

// GmailUnavailable are the fields Gmail decides itself.
var GmailUnavailable = map[string]string{"days": "google"}

// Get reads the vacation responder.
func (g GmailAutoReply) Get(ctx context.Context) (AutoReplyState, error) {
	var v map[string]any
	if err := g.api.do(ctx, http.MethodGet, gmailVacation, nil, &v); err != nil {
		return AutoReplyState{}, err
	}
	a := sieve.AutoReply{Days: defaultDays}
	a.On, _ = v["enableAutoReply"].(bool)
	a.Subject, _ = v["responseSubject"].(string)
	a.Body, _ = v["responseBodyPlainText"].(string)
	if html, _ := v["responseBodyHtml"].(string); a.Body == "" && html != "" {
		a.Body = imap.HTMLToText(html)
	}
	if ms, ok := gmailTime(v["startTime"]); ok {
		a.Start = time.UnixMilli(ms).UTC().Format(time.DateOnly)
	}
	if ms, ok := gmailTime(v["endTime"]); ok {
		// Gmail's end is the first moment it stops answering: the last day is the one before.
		a.End = time.UnixMilli(ms - 1).UTC().Format(time.DateOnly)
	}
	return AutoReplyState{AutoReply: a, Available: true, Dates: true, Unavailable: GmailUnavailable}, nil
}

// Put writes the vacation responder. Gmail replaces the whole setting, so
// what Eigenpost doesn't show (contacts only, domain only) is read first and
// kept.
func (g GmailAutoReply) Put(ctx context.Context, a sieve.AutoReply) (AutoReplyState, error) {
	var v map[string]any
	if err := g.api.do(ctx, http.MethodGet, gmailVacation, nil, &v); err != nil {
		return AutoReplyState{}, err
	}
	if v == nil {
		v = map[string]any{}
	}
	v["enableAutoReply"] = a.On
	v["responseSubject"] = a.Subject
	v["responseBodyPlainText"] = a.Body
	// Gmail sends the HTML body when there is one.
	delete(v, "responseBodyHtml")
	delete(v, "startTime")
	delete(v, "endTime")
	if a.Start != "" {
		start, err := dayStart(a.Start)
		if err != nil {
			return AutoReplyState{}, err
		}
		v["startTime"] = strconv.FormatInt(start.UnixMilli(), 10)
	}
	if a.End != "" {
		end, err := dayStart(a.End)
		if err != nil {
			return AutoReplyState{}, err
		}
		v["endTime"] = strconv.FormatInt(end.AddDate(0, 0, 1).UnixMilli(), 10)
	}
	if err := g.api.do(ctx, http.MethodPut, gmailVacation, v, nil); err != nil {
		return AutoReplyState{}, err
	}
	return g.Get(ctx)
}

// gmailTime reads one of Gmail's epoch-millisecond times, which its JSON
// carries as a string.
func gmailTime(v any) (int64, bool) {
	switch t := v.(type) {
	case string:
		ms, err := strconv.ParseInt(t, 10, 64)
		return ms, err == nil && ms > 0
	case float64:
		return int64(t), t > 0
	}
	return 0, false
}
