package webmailapi

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api/apitest"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/smtp"
	"github.com/eigenpost/eigenpost/webmail/server/schedule"
)

type fakeScheduleStore struct {
	mu        sync.Mutex
	rows      []schedule.Scheduled
	insertErr error
}

func (f *fakeScheduleStore) Insert(ctx context.Context, s schedule.Scheduled) (schedule.Scheduled, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.insertErr != nil {
		return schedule.Scheduled{}, f.insertErr
	}
	s.ID = "row"
	if s.State != schedule.StateHeld {
		s.State, s.QueueID = schedule.StateWaiting, 0
	}
	f.rows = append(f.rows, s)
	return s, nil
}

func (f *fakeScheduleStore) ListByAccount(ctx context.Context, accountID string) ([]schedule.Scheduled, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.rows), nil
}

func (f *fakeScheduleStore) DeleteByUID(ctx context.Context, accountID string, uid uint32) (schedule.Scheduled, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.rows {
		if r.UID != uid {
			continue
		}
		if r.State == schedule.StateSending {
			return schedule.Scheduled{}, schedule.ErrBusy
		}
		f.rows = slices.Delete(f.rows, i, i+1)
		return r, nil
	}
	return schedule.Scheduled{}, schedule.ErrNotFound
}

type fakeScheduleSender struct {
	err error
	got []uint32
	// holdID and holdErr answer Hold; without either it answers
	// schedule.ErrNotHeld, as for an account on another server.
	holdID      int64
	holdErr     error
	held        []time.Time
	takeBackErr error
	takenBack   []int64
}

func (f *fakeScheduleSender) Hold(ctx context.Context, userID, accountID string, cfg smtp.SMTPConfig, raw []byte, sendAt time.Time) (int64, error) {
	if f.holdID == 0 && f.holdErr == nil {
		return 0, schedule.ErrNotHeld
	}
	f.held = append(f.held, sendAt)
	return f.holdID, f.holdErr
}

func (f *fakeScheduleSender) TakeBack(ctx context.Context, row schedule.Scheduled) error {
	f.takenBack = append(f.takenBack, row.QueueID)
	return f.takeBackErr
}

func (f *fakeScheduleSender) SendNow(ctx context.Context, accountID string, uid uint32) error {
	f.got = append(f.got, uid)
	return f.err
}

// schedulingEngine stores what is appended to Scheduled as uid 12 under
// UIDVALIDITY 3.
func schedulingEngine() *fakeEngine {
	return &fakeEngine{
		EnsureFolderFunc: func(name string) (string, error) { return "Scheduled", nil },
		AppendToFunc:     func(string, []string, []byte) (uint32, uint32, error) { return 3, 12, nil },
	}
}

type scheduledFixture struct {
	store  *fakeScheduleStore
	sender *fakeScheduleSender
	engine *fakeEngine
	smtp   SmtpConfigResolver
}

func newScheduledFixture() *scheduledFixture {
	return &scheduledFixture{
		store:  &fakeScheduleStore{},
		sender: &fakeScheduleSender{},
		engine: schedulingEngine(),
		smtp:   fixedConfigResolver(testAccountSMTPConfig),
	}
}

func (f *scheduledFixture) do(t *testing.T, method, path, body string) map[string]any {
	t.Helper()
	h := withUser(auth.User{ID: "user-1"}, NewScheduledHandlers(f.store, f.sender, f.smtp, fixedImapResolver(f.engine), NewAccountLocks()))
	rec := doDraftRequest(t, h, method, path, body)
	out := map[string]any{"status": float64(rec.Code)}
	if rec.Body.Len() > 0 {
		for k, v := range apitest.DecodeBody(t, rec) {
			out[k] = v
		}
	}
	return out
}

const scheduledPath = "/api/v1/accounts/acct1/scheduled"

func scheduleBody(sendAt string, extra string) string {
	return `{"from":"alice@example.com","to":["bob@example.org"],"bcc":["carol@example.net"],"subject":"Hi","textBody":"Hello"` +
		extra + `,"sendAt":"` + sendAt + `"}`
}

func inAnHour() string { return time.Now().Add(time.Hour).UTC().Format(time.RFC3339) }

func TestScheduleMessage_Created(t *testing.T) {
	t.Parallel()
	f := newScheduledFixture()
	sendAt := inAnHour()
	got := f.do(t, http.MethodPost, scheduledPath, scheduleBody(sendAt, `,"origin":{"folder":"INBOX","uid":42,"uidValidity":7,"action":"reply"}`))

	if got["status"] != float64(http.StatusCreated) || got["uid"] != float64(12) || got["uidValidity"] != float64(3) || got["sendAt"] != sendAt {
		t.Fatalf("response %v, want 201 uid 12 uidValidity 3 sendAt %s", got, sendAt)
	}
	if v, present := got["draftRemoved"]; !present || v != nil {
		t.Errorf("draftRemoved = %v (present %v), want null without draftUid", v, present)
	}
	if f.engine.gotName != "Scheduled" || f.engine.gotFolder != "Scheduled" || !slices.Equal(f.engine.gotAdd, []string{`\Seen`}) {
		t.Errorf("appended to %q (ensured %q) with %v, want Scheduled with \\Seen", f.engine.gotFolder, f.engine.gotName, f.engine.gotAdd)
	}
	if !bytes.Contains(f.engine.gotRaw, []byte("Bcc: <carol@example.net>")) {
		t.Errorf("stored message lacks Bcc, which it is sent to:\n%s", f.engine.gotRaw)
	}
	if len(f.store.rows) != 1 {
		t.Fatalf("%d rows, want 1", len(f.store.rows))
	}
	row := f.store.rows[0]
	want := schedule.Origin{Folder: "INBOX", UID: 42, UIDValidity: 7, Kind: "reply"}
	if row.UserID != "user-1" || row.AccountID != "acct1" || row.Folder != "Scheduled" || row.UID != 12 || row.UIDValidity != 3 ||
		formatSendAt(row.SendAt) != sendAt || row.Origin == nil || *row.Origin != want {
		t.Errorf("row = %+v origin %+v", row, row.Origin)
	}
}

func TestScheduleMessage_RemovesResumedDraft(t *testing.T) {
	t.Parallel()
	for name, deleteErr := range map[string]error{"removed": nil, "not removed": errors.New("imap: NO")} {
		t.Run(name, func(t *testing.T) {
			f := newScheduledFixture()
			var deleted []uint32
			f.engine.DeleteDraftFunc = func(uid uint32) error {
				deleted = append(deleted, uid)
				return deleteErr
			}
			got := f.do(t, http.MethodPost, scheduledPath, scheduleBody(inAnHour(), `,"draftUid":813`))
			if got["status"] != float64(http.StatusCreated) || got["draftRemoved"] != (deleteErr == nil) {
				t.Fatalf("response %v, want 201 draftRemoved %v", got, deleteErr == nil)
			}
			if !slices.Equal(deleted, []uint32{813}) {
				t.Errorf("drafts deleted %v, want [813]", deleted)
			}
		})
	}
}

func TestScheduleMessage_Refused(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	tests := []struct {
		name   string
		body   string
		smtp   SmtpConfigResolver
		status int
		code   string
	}{
		{"sendAt missing", `{"from":"alice@example.com","to":["bob@example.org"],"textBody":"Hello"}`, nil, 400, "invalid_request"},
		{"sendAt not RFC 3339", scheduleBody("tomorrow", ""), nil, 400, "invalid_request"},
		{"sendAt under a minute ahead", scheduleBody(now.Add(30*time.Second).Format(time.RFC3339), ""), nil, 400, "invalid_request"},
		{"sendAt in the past", scheduleBody(now.Add(-time.Hour).Format(time.RFC3339), ""), nil, 400, "invalid_request"},
		{"sendAt over a year ahead", scheduleBody(now.AddDate(1, 0, 2).Format(time.RFC3339), ""), nil, 400, "invalid_request"},
		{"no recipient", `{"from":"alice@example.com","textBody":"Hello","sendAt":"` + inAnHour() + `"}`, nil, 400, "invalid_request"},
		{"bad recipient", `{"from":"alice@example.com","to":["not an address"],"textBody":"Hello","sendAt":"` + inAnHour() + `"}`, nil, 400, "invalid_request"},
		{"bad origin", scheduleBody(inAnHour(), `,"origin":{"folder":"INBOX","uid":42,"uidValidity":7,"action":"archive"}`), nil, 400, "invalid_request"},
		{"keepAttachments without a draft", scheduleBody(inAnHour(), `,"keepAttachments":["2"]`), nil, 400, "invalid_request"},
		{"no outgoing server", scheduleBody(inAnHour(), ""), func(context.Context, string) (smtp.SMTPConfig, error) {
			return smtp.SMTPConfig{}, config.ErrSMTPNotConfigured
		}, 409, "smtp_not_configured"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newScheduledFixture()
			f.engine.AppendToFunc = nil // a call panics: nothing may be stored
			if tt.smtp != nil {
				f.smtp = tt.smtp
			}
			got := f.do(t, http.MethodPost, scheduledPath, tt.body)
			if got["status"] != float64(tt.status) || got["error"] != tt.code {
				t.Fatalf("response %v, want %d %s", got, tt.status, tt.code)
			}
			if len(f.store.rows) != 0 {
				t.Error("a row was stored")
			}
		})
	}
}

func TestScheduleMessage_StoreFailureRemovesTheCopy(t *testing.T) {
	t.Parallel()
	f := newScheduledFixture()
	f.store.insertErr = errors.New("database down")
	var removed []uint32
	f.engine.DeleteUIDFunc = func(folder string, uid, uidValidity uint32) error {
		removed = append(removed, uid)
		return nil
	}
	got := f.do(t, http.MethodPost, scheduledPath, scheduleBody(inAnHour(), ""))
	if got["status"] != float64(http.StatusInternalServerError) {
		t.Fatalf("response %v, want 500", got)
	}
	if !slices.Equal(removed, []uint32{12}) {
		t.Errorf("removed %v, want the stored copy 12", removed)
	}
}

func TestListScheduled(t *testing.T) {
	t.Parallel()
	sendAt := time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)
	t.Run("folder and items", func(t *testing.T) {
		f := newScheduledFixture()
		f.engine.FindFolderFunc = func(string) (string, error) { return "Scheduled", nil }
		f.store.rows = []schedule.Scheduled{
			{UID: 12, UIDValidity: 3, SendAt: sendAt, State: schedule.StateWaiting},
			{UID: 13, UIDValidity: 3, SendAt: sendAt.Add(time.Hour), State: schedule.StateFailed, Failure: schedule.FailureAuth},
		}
		h := withUser(auth.User{ID: "user-1"}, NewScheduledHandlers(f.store, f.sender, f.smtp, fixedImapResolver(f.engine), NewAccountLocks()))
		rec := doDraftRequest(t, h, http.MethodGet, scheduledPath, "")
		want := `{"folder":"Scheduled","items":[` +
			`{"uid":12,"uidValidity":3,"sendAt":"2026-11-28T08:00:00Z","state":"waiting","failure":null},` +
			`{"uid":13,"uidValidity":3,"sendAt":"2026-11-28T09:00:00Z","state":"failed","failure":"auth"}]}`
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
			t.Fatalf("status %d body\n%s\nwant\n%s", rec.Code, rec.Body.String(), want)
		}
	})

	t.Run("no folder yet", func(t *testing.T) {
		f := newScheduledFixture()
		f.engine.FindFolderFunc = func(string) (string, error) { return "", &imap.ErrNotFound{Folder: "Scheduled"} }
		h := withUser(auth.User{ID: "user-1"}, NewScheduledHandlers(f.store, f.sender, f.smtp, fixedImapResolver(f.engine), NewAccountLocks()))
		rec := doDraftRequest(t, h, http.MethodGet, scheduledPath, "")
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"folder":null,"items":[]}` {
			t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
		}
	})
}

func TestSendScheduledNow(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		err    error
		status int
		code   any
	}{
		{"started", nil, http.StatusAccepted, nil},
		{"no schedule", schedule.ErrNotFound, http.StatusNotFound, "not_found"},
		{"being sent", schedule.ErrBusy, http.StatusConflict, "schedule_busy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newScheduledFixture()
			f.sender.err = tt.err
			got := f.do(t, http.MethodPost, scheduledPath+"/12/send", "")
			if got["status"] != float64(tt.status) || got["error"] != tt.code {
				t.Fatalf("response %v, want %d %v", got, tt.status, tt.code)
			}
			if !slices.Equal(f.sender.got, []uint32{12}) {
				t.Errorf("sent %v, want [12]", f.sender.got)
			}
		})
	}
}

func TestCancelScheduled(t *testing.T) {
	t.Parallel()
	waiting := schedule.Scheduled{UID: 12, UIDValidity: 3, Folder: "Scheduled", State: schedule.StateWaiting, SendAt: time.Now().Add(time.Hour)}

	t.Run("moved to Drafts", func(t *testing.T) {
		f := newScheduledFixture()
		f.store.rows = []schedule.Scheduled{waiting}
		f.engine.MoveToDraftsFunc = func(string, uint32, uint32) (uint32, error) { return 41, nil }
		got := f.do(t, http.MethodPost, scheduledPath+"/12/cancel", "")
		if got["status"] != float64(http.StatusOK) || got["draftUid"] != float64(41) {
			t.Fatalf("response %v, want 200 draftUid 41", got)
		}
		if f.engine.gotFolder != "Scheduled" || f.engine.gotUID != 12 || f.engine.gotUIDValidity != 3 {
			t.Errorf("moved %s %d %d, want Scheduled 12 3", f.engine.gotFolder, f.engine.gotUID, f.engine.gotUIDValidity)
		}
		if len(f.store.rows) != 0 {
			t.Error("schedule kept after cancel")
		}
	})

	for name, tc := range map[string]struct {
		state  schedule.State
		status int
		code   string
	}{
		"no schedule": {"", http.StatusNotFound, "not_found"},
		"being sent":  {schedule.StateSending, http.StatusConflict, "schedule_busy"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newScheduledFixture()
			if tc.state != "" {
				row := waiting
				row.State = tc.state
				f.store.rows = []schedule.Scheduled{row}
			}
			got := f.do(t, http.MethodPost, scheduledPath+"/12/cancel", "")
			if got["status"] != float64(tc.status) || got["error"] != tc.code {
				t.Fatalf("response %v, want %d %s", got, tc.status, tc.code)
			}
		})
	}

	t.Run("server unreachable: a waiting schedule stays", func(t *testing.T) {
		f := newScheduledFixture()
		f.store.rows = []schedule.Scheduled{waiting}
		f.engine.MoveToDraftsFunc = func(string, uint32, uint32) (uint32, error) {
			return 0, &imap.ErrUnavailable{Err: errors.New("connection reset")}
		}
		got := f.do(t, http.MethodPost, scheduledPath+"/12/cancel", "")
		if got["status"] != float64(http.StatusBadGateway) {
			t.Fatalf("response %v, want 502", got)
		}
		if len(f.store.rows) != 1 || f.store.rows[0].UID != 12 {
			t.Errorf("rows %v, want the schedule restored", f.store.rows)
		}
	})
}

func TestScheduleMessage_HeldByMox(t *testing.T) {
	t.Parallel()
	f := newScheduledFixture()
	f.sender.holdID = 41
	sendAt := inAnHour()
	got := f.do(t, http.MethodPost, scheduledPath, scheduleBody(sendAt, ""))
	if got["status"] != float64(http.StatusCreated) || got["uid"] != float64(12) {
		t.Fatalf("response %v, want 201 uid 12", got)
	}
	if len(f.sender.held) != 1 || f.sender.held[0].Format(time.RFC3339) != sendAt {
		t.Errorf("held %v, want once until %s", f.sender.held, sendAt)
	}
	if len(f.store.rows) != 1 || f.store.rows[0].State != schedule.StateHeld || f.store.rows[0].QueueID != 41 {
		t.Errorf("rows %+v, want one held with queue id 41", f.store.rows)
	}
}

func TestScheduleMessage_HeldButNotListedStaysScheduled(t *testing.T) {
	t.Parallel()
	f := newScheduledFixture()
	f.sender.holdErr = schedule.ErrNotQueued
	got := f.do(t, http.MethodPost, scheduledPath, scheduleBody(inAnHour(), ""))
	if got["status"] != float64(http.StatusCreated) {
		t.Fatalf("response %v, want 201: mox sends it at its time", got)
	}
	if len(f.store.rows) != 1 || f.store.rows[0].State != schedule.StateHeld || f.store.rows[0].QueueID != 0 {
		t.Errorf("rows %+v, want one held without a queue id", f.store.rows)
	}
}

func TestScheduleMessage_HoldRefusedRemovesTheCopy(t *testing.T) {
	t.Parallel()
	f := newScheduledFixture()
	f.sender.holdErr = &smtp.SendRejected{Err: errors.New("550 no")}
	var removed []uint32
	f.engine.DeleteUIDFunc = func(folder string, uid, uidValidity uint32) error {
		removed = append(removed, uid)
		return nil
	}
	got := f.do(t, http.MethodPost, scheduledPath, scheduleBody(inAnHour(), ""))
	if got["status"] != float64(http.StatusUnprocessableEntity) || got["error"] != "send_rejected" {
		t.Fatalf("response %v, want 422 send_rejected as Send answers", got)
	}
	if !slices.Equal(removed, []uint32{12}) || len(f.store.rows) != 0 {
		t.Errorf("removed %v, rows %v; want the copy removed and no row", removed, f.store.rows)
	}
}

func TestScheduleMessage_HeldButNotRecordedIsTakenBack(t *testing.T) {
	t.Parallel()
	f := newScheduledFixture()
	f.sender.holdID = 41
	f.store.insertErr = errors.New("database down")
	f.engine.DeleteUIDFunc = func(string, uint32, uint32) error { return nil }
	got := f.do(t, http.MethodPost, scheduledPath, scheduleBody(inAnHour(), ""))
	if got["status"] != float64(http.StatusInternalServerError) {
		t.Fatalf("response %v, want 500", got)
	}
	if !slices.Equal(f.sender.takenBack, []int64{41}) {
		t.Errorf("taken back %v, want 41", f.sender.takenBack)
	}
}

func TestListScheduled_HeldShowsWaiting(t *testing.T) {
	t.Parallel()
	f := newScheduledFixture()
	f.engine.FindFolderFunc = func(string) (string, error) { return "Scheduled", nil }
	f.store.rows = []schedule.Scheduled{{UID: 12, UIDValidity: 3, SendAt: time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC), State: schedule.StateHeld, QueueID: 41}}
	h := withUser(auth.User{ID: "user-1"}, NewScheduledHandlers(f.store, f.sender, f.smtp, fixedImapResolver(f.engine), NewAccountLocks()))
	rec := doDraftRequest(t, h, http.MethodGet, scheduledPath, "")
	want := `{"folder":"Scheduled","items":[{"uid":12,"uidValidity":3,"sendAt":"2026-11-28T08:00:00Z","state":"waiting","failure":null}]}`
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("status %d body\n%s\nwant\n%s", rec.Code, rec.Body.String(), want)
	}
}

func TestCancelScheduled_Held(t *testing.T) {
	t.Parallel()
	held := schedule.Scheduled{UID: 12, UIDValidity: 3, Folder: "Scheduled", State: schedule.StateHeld, QueueID: 41, SendAt: time.Now().Add(time.Hour)}

	t.Run("taken back, then moved to Drafts", func(t *testing.T) {
		f := newScheduledFixture()
		f.store.rows = []schedule.Scheduled{held}
		f.engine.MoveToDraftsFunc = func(string, uint32, uint32) (uint32, error) { return 41, nil }
		got := f.do(t, http.MethodPost, scheduledPath+"/12/cancel", "")
		if got["status"] != float64(http.StatusOK) || got["draftUid"] != float64(41) {
			t.Fatalf("response %v, want 200 draftUid 41", got)
		}
		if !slices.Equal(f.sender.takenBack, []int64{41}) || len(f.store.rows) != 0 {
			t.Errorf("taken back %v, rows %v; want 41 and no row", f.sender.takenBack, f.store.rows)
		}
	})

	t.Run("already sending", func(t *testing.T) {
		f := newScheduledFixture()
		f.store.rows = []schedule.Scheduled{held}
		f.sender.takeBackErr = schedule.ErrAlreadySending
		f.engine.MoveToDraftsFunc = func(string, uint32, uint32) (uint32, error) {
			t.Error("moved to Drafts while mox sends it")
			return 0, nil
		}
		got := f.do(t, http.MethodPost, scheduledPath+"/12/cancel", "")
		if got["status"] != float64(http.StatusConflict) || got["error"] != "already_sending" {
			t.Fatalf("response %v, want 409 already_sending", got)
		}
		if len(f.store.rows) != 1 || f.store.rows[0].State != schedule.StateHeld || f.store.rows[0].QueueID != 41 {
			t.Errorf("rows %+v, want the held row kept", f.store.rows)
		}
	})

	t.Run("taken back, not moved: the webmail sends it", func(t *testing.T) {
		f := newScheduledFixture()
		f.store.rows = []schedule.Scheduled{held}
		f.engine.MoveToDraftsFunc = func(string, uint32, uint32) (uint32, error) {
			return 0, &imap.ErrUnavailable{Err: errors.New("connection reset")}
		}
		got := f.do(t, http.MethodPost, scheduledPath+"/12/cancel", "")
		if got["status"] != float64(http.StatusBadGateway) {
			t.Fatalf("response %v, want 502", got)
		}
		if len(f.store.rows) != 1 || f.store.rows[0].State != schedule.StateWaiting || f.store.rows[0].QueueID != 0 {
			t.Errorf("rows %+v, want it back waiting", f.store.rows)
		}
	})
}
