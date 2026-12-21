package webmailapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/imap"
)

func serveStructure(t *testing.T, handler http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// structureJSON decodes rec's body into a generic value for exact
// comparison against the contract's shape.
func structureJSON(t *testing.T, rec *httptest.ResponseRecorder) any {
	t.Helper()
	var got any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return got
}

func mustJSON(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("bad expected JSON: %v", err)
	}
	return v
}

func TestFetchStructure_OK_Shape(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		FetchStructureFunc: func(folder string, uid, uidValidity uint32) (imap.MessageStructure, error) {
			return imap.MessageStructure{
				Headers: imap.MessageHeaders{From: "Alice Example <alice@example.com>", Subject: "Invoice"},
				Size:    20981234,
				Text:    "1",
				HTML:    "2.1",
				Parts: []imap.MessagePart{
					{Path: "1", Type: "text/plain", Charset: "utf-8", Size: 812, Role: imap.PartRoleText},
					{Path: "2.1", Type: "text/html", Charset: "iso-8859-1", Size: 4410, Role: imap.PartRoleHTML},
					{Path: "2.2", Type: "image/png", Size: 5120, ContentID: "logo@example.com", Disposition: "inline", Role: imap.PartRoleInline},
					{Path: "3", Type: "application/pdf", Size: 20971520, Filename: "invoice.pdf", Disposition: "attachment", Role: imap.PartRoleAttachment},
				},
			}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	rec := serveStructure(t, handler, "/api/v1/accounts/acct1/folders/INBOX/messages/42/structure?uidValidity=7")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	want := mustJSON(t, `{
		"headers": {"from": "Alice Example <alice@example.com>", "subject": "Invoice"},
		"size": 20981234,
		"text": "1",
		"html": "2.1",
		"parts": [
			{"path": "1", "type": "text/plain", "charset": "utf-8", "size": 812, "role": "text"},
			{"path": "2.1", "type": "text/html", "charset": "iso-8859-1", "size": 4410, "role": "html"},
			{"path": "2.2", "type": "image/png", "size": 5120, "contentId": "logo@example.com", "disposition": "inline", "role": "inline"},
			{"path": "3", "type": "application/pdf", "size": 20971520, "filename": "invoice.pdf", "disposition": "attachment", "role": "attachment"}
		],
		"senderDomain": "example.com",
		"invitation": null
	}`)
	if got := structureJSON(t, rec); !reflect.DeepEqual(got, want) {
		t.Errorf("body =\n%v\nwant\n%v", got, want)
	}
	if engine.gotFolder != "INBOX" || engine.gotUID != 42 || engine.gotUIDValidity != 7 {
		t.Errorf("FetchStructure(%q, %d, %d), want (INBOX, 42, 7)", engine.gotFolder, engine.gotUID, engine.gotUIDValidity)
	}
}

func TestFetchStructure_OK_NoBodiesNoUIDValidity(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		FetchStructureFunc: func(folder string, uid, uidValidity uint32) (imap.MessageStructure, error) {
			return imap.MessageStructure{Size: 10, Parts: []imap.MessagePart{
				{Path: "1", Type: "application/zip", Size: 10, Role: imap.PartRoleAttachment},
			}}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	rec := serveStructure(t, handler, "/api/v1/accounts/acct1/folders/INBOX/messages/5/structure")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	want := mustJSON(t, `{"headers": {}, "size": 10, "parts": [{"path": "1", "type": "application/zip", "size": 10, "role": "attachment"}], "invitation": null}`)
	if got := structureJSON(t, rec); !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v, want %v", got, want)
	}
	if engine.gotUIDValidity != 0 {
		t.Errorf("uidValidity = %d, want 0 (no check)", engine.gotUIDValidity)
	}
}

// With ?part= the attached message's structure comes back in the same shape,
// read-only: no sender verification, no invitation.
func TestFetchStructure_AttachedPart(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		FetchAttachedStructureFunc: func(folder string, uid uint32, partPath string) (imap.MessageStructure, error) {
			return imap.MessageStructure{Headers: imap.MessageHeaders{Subject: "Lunch"}, Size: 40, Text: "3.1", Parts: []imap.MessagePart{
				{Path: "3.1", Type: "text/plain", Size: 11, Role: imap.PartRoleText},
			}}, nil
		},
	}
	rec := serveStructure(t, NewImapHandlers(fixedImapResolver(engine)), "/api/v1/accounts/acct1/folders/INBOX/messages/5/structure?part=3&uidValidity=9")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	want := mustJSON(t, `{"headers": {"subject": "Lunch"}, "size": 40, "text": "3.1", "parts": [{"path": "3.1", "type": "text/plain", "size": 11, "role": "text"}], "invitation": null}`)
	if got := structureJSON(t, rec); !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v, want %v", got, want)
	}
	if engine.gotPartPath != "3" || engine.gotUIDValidity != 9 {
		t.Errorf("engine got part %q uidValidity %d, want 3 and 9", engine.gotPartPath, engine.gotUIDValidity)
	}
}

func TestFetchStructure_Errors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		target     string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "unknown uid",
			target:     "/api/v1/accounts/acct1/folders/INBOX/messages/99/structure",
			err:        &imap.ErrNotFound{Folder: "INBOX", UID: 99},
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "stale uidValidity",
			target:     "/api/v1/accounts/acct1/folders/INBOX/messages/5/structure?uidValidity=7",
			err:        &imap.ErrUIDValidityChanged{Folder: "INBOX", Want: 7, Got: 8},
			wantStatus: http.StatusConflict,
			wantCode:   "uid_validity_changed",
		},
		{
			name:       "server unreachable",
			target:     "/api/v1/accounts/acct1/folders/INBOX/messages/5/structure",
			err:        &imap.ErrUnavailable{Err: errFake("connection reset")},
			wantStatus: http.StatusBadGateway,
			wantCode:   "imap_unavailable",
		},
		{
			name:       "bad uidValidity",
			target:     "/api/v1/accounts/acct1/folders/INBOX/messages/5/structure?uidValidity=x",
			wantStatus: http.StatusBadRequest,
			wantCode:   "bad_request",
		},
		{
			name:       "bad uid",
			target:     "/api/v1/accounts/acct1/folders/INBOX/messages/abc/structure",
			wantStatus: http.StatusBadRequest,
			wantCode:   "bad_request",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &fakeEngine{
				FetchStructureFunc: func(folder string, uid, uidValidity uint32) (imap.MessageStructure, error) {
					if tt.err == nil {
						t.Fatal("engine called for a request the handler should reject")
					}
					return imap.MessageStructure{}, tt.err
				},
			}
			rec := serveStructure(t, NewImapHandlers(fixedImapResolver(engine)), tt.target)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error != tt.wantCode {
				t.Fatalf("body = %s, want error %q", rec.Body.String(), tt.wantCode)
			}
		})
	}
}

type errFake string

func (e errFake) Error() string { return string(e) }
