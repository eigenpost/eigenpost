package webmailapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/webmail/server/calendar"
)

func icsFile(events ...string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Test//EN\r\n" + strings.Join(events, "") + "END:VCALENDAR\r\n"
}

func icsEvent(uid, start, end, title, extra string) string {
	return "BEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:" + start + "\r\nDTEND:" + end + "\r\nSUMMARY:" + title + "\r\n" + extra + "END:VEVENT\r\n"
}

func TestCalendarFileRead(t *testing.T) {
	t.Parallel()
	interview := icsFile(icsEvent("interview@example.org", "20261217T150000Z", "20261217T160000Z", "Interview", "LOCATION:Room 1\r\n"))
	weekly := icsFile(icsEvent("weekly@example.org", "20261207T090000Z", "20261207T093000Z", "Stand-up", "RRULE:FREQ=WEEKLY\r\n"))
	var sixty []string
	for i := 60; i > 0; i-- {
		day := fmt.Sprintf("202701%02dT090000Z", i%28+1)
		sixty = append(sixty, icsEvent(fmt.Sprintf("e%d@example.org", i), day, day, fmt.Sprintf("Event %d", i), ""))
	}
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.ics":
			fmt.Fprint(w, interview)
		case "/page":
			fmt.Fprint(w, "<html><body>Hello</body></html>")
		case "/inside":
			http.Redirect(w, r, "http://127.0.0.1:1/a.ics", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(feed.Close)
	// Only the feed server is dialled, as the guarded dialer dials only public addresses.
	allowed := strings.TrimPrefix(feed.URL, "http://")
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != allowed {
			return nil, fmt.Errorf("blocked address %s", address)
		}
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}
	h := NewCalendarFileHandler(calendar.NewFeeds(dial))

	type want struct {
		code   int
		error  string
		events int
		more   float64
		first  map[string]any
	}
	for _, tc := range []struct {
		name string
		url  string
		file string
		want want
	}{
		{name: "ftp", url: "ftp://example.org/a.ics", want: want{code: 400, error: "not_a_calendar_link"}},
		{name: "too long", url: "https://example.org/" + strings.Repeat("a", 2000), want: want{code: 400, error: "not_a_calendar_link"}},
		{name: "interview", url: feed.URL + "/a.ics", want: want{code: 200, events: 1, first: map[string]any{
			"title": "Interview", "start": "2026-12-17T15:00:00Z", "end": "2026-12-17T16:00:00Z", "allDay": false, "timeZone": nil, "location": "Room 1", "repeats": false,
		}}},
		{name: "html", url: feed.URL + "/page", want: want{code: 422, error: "not_a_calendar"}},
		{name: "missing", url: feed.URL + "/gone.ics", want: want{code: 502, error: "calendar_link_unreachable"}},
		{name: "loopback", url: "http://127.0.0.1/a.ics", want: want{code: 502, error: "calendar_link_unreachable"}},
		{name: "private", url: "webcal://10.0.0.5/a.ics", want: want{code: 502, error: "calendar_link_unreachable"}},
		{name: "redirect inside", url: feed.URL + "/inside", want: want{code: 502, error: "calendar_link_unreachable"}},
		{name: "weekly file", file: weekly, want: want{code: 200, events: 1, first: map[string]any{"start": "2026-12-07T09:00:00Z", "repeats": true}}},
		{name: "sixty", file: icsFile(sixty...), want: want{code: 200, events: 50, more: 10, first: map[string]any{"start": "2027-01-01T09:00:00Z"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req *http.Request
			if tc.file != "" {
				var b bytes.Buffer
				mw := multipart.NewWriter(&b)
				part, err := mw.CreateFormFile("file", "invite.ics")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := part.Write([]byte(tc.file)); err != nil {
					t.Fatal(err)
				}
				if err := mw.Close(); err != nil {
					t.Fatal(err)
				}
				req = httptest.NewRequest(http.MethodPost, "/api/v1/calendar-files/read", &b)
				req.Header.Set("Content-Type", mw.FormDataContentType())
			} else {
				b, err := json.Marshal(map[string]string{"url": tc.url})
				if err != nil {
					t.Fatal(err)
				}
				req = httptest.NewRequest(http.MethodPost, "/api/v1/calendar-files/read", bytes.NewReader(b))
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			var out struct {
				Error  string           `json:"error"`
				Events []map[string]any `json:"events"`
				ICS    string           `json:"ics"`
				More   float64          `json:"more"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatalf("body %q: %v", rec.Body.String(), err)
			}
			if rec.Code != tc.want.code || out.Error != tc.want.error || len(out.Events) != tc.want.events || out.More != tc.want.more {
				t.Fatalf("got %d %s", rec.Code, rec.Body.String())
			}
			if tc.want.code == 200 && !strings.HasPrefix(out.ICS, "BEGIN:VCALENDAR") {
				t.Errorf("ics = %q", out.ICS)
			}
			for k, v := range tc.want.first {
				if out.Events[0][k] != v {
					t.Errorf("%s = %v, want %v", k, out.Events[0][k], v)
				}
			}
		})
	}
}
