package webmailapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api/apitest"
	"github.com/eigenpost/eigenpost/core/server/imap"
)

// TestDeleteAllRun: a run that outlasts the wait answers 202 with its
// progress, refuses a second start, and its outcome (result or error) is
// read with GET once it ends.
func TestDeleteAllRun(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/accounts/acct1/folders/Trash/delete-all"
	const body = `{"uidValidity":6,"uidNext":1202}`

	tests := []struct {
		name       string
		result     imap.DeleteAllResult
		err        error
		wantStatus int
		wantBody   string
	}{
		{"ends with its result", imap.DeleteAllResult{Count: 1201, Result: imap.DeleteAllDeleted}, nil, http.StatusOK, `"count":1201,"result":"deleted"`},
		{"ends with an error", imap.DeleteAllResult{}, fmt.Errorf("x: %w", &imap.ErrUIDValidityChanged{}), http.StatusConflict, `"uid_validity_changed"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reported := make(chan struct{})
			release := make(chan struct{})
			engine := &fakeEngine{DeleteAllFunc: func(_ string, _, _ uint32, progress func(uint32, uint32)) (imap.DeleteAllResult, error) {
				progress(500, 1201)
				close(reported)
				<-release
				return tt.result, tt.err
			}}
			runs := newDeleteAllRuns()
			runs.wait = 10 * time.Millisecond
			mux := http.NewServeMux()
			mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/delete-all", handleDeleteAll(fixedImapResolver(engine), runs))
			mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/delete-all", handleDeleteAllProgress(runs))
			do := func(method, body string) (int, string) {
				rec := doDraftRequest(t, mux, method, path, body)
				return rec.Code, strings.TrimSpace(rec.Body.String())
			}

			if status, got := do(http.MethodGet, ""); status != http.StatusNotFound {
				t.Fatalf("GET before a run: %d %s, want 404", status, got)
			}
			if status, got := do(http.MethodPost, body); status != http.StatusAccepted || !strings.Contains(got, `"running":true`) {
				t.Fatalf("POST: %d %s, want 202 running", status, got)
			}
			<-reported
			if status, got := do(http.MethodGet, ""); status != http.StatusOK || apitest.CanonicalJSON(t, got) != apitest.CanonicalJSON(t, `{"running":true,"done":500,"total":1201}`) {
				t.Fatalf("GET while running: %d %s", status, got)
			}
			if status, got := do(http.MethodPost, body); status != http.StatusConflict || !strings.Contains(got, `"delete_all_running"`) {
				t.Fatalf("second POST: %d %s, want 409 delete_all_running", status, got)
			}

			close(release)
			deadline := time.Now().Add(2 * time.Second)
			for {
				status, got := do(http.MethodGet, "")
				if !strings.Contains(got, `"running":true`) {
					if status != tt.wantStatus || !strings.Contains(got, tt.wantBody) {
						t.Fatalf("GET after the end: %d %s, want %d %s", status, got, tt.wantStatus, tt.wantBody)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the run never ended")
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}
