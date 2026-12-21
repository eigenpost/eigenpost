package webmailapi

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/imap"
)

// The vectors of contracts/attachments.md, "Test vectors: zip names".
func TestZipEntryNames(t *testing.T) {
	t.Parallel()
	named := func(names ...string) []imap.MessagePart {
		parts := make([]imap.MessagePart, len(names))
		for i, name := range names {
			parts[i] = imap.MessagePart{Filename: name, Type: "application/octet-stream"}
		}
		return parts
	}
	typed := func(mediaType string) []imap.MessagePart {
		return []imap.MessagePart{{Type: mediaType}}
	}
	tests := []struct {
		parts []imap.MessagePart
		want  []string
	}{
		{named("report.pdf", "report.pdf", "Report.PDF"), []string{"report.pdf", "report (2).pdf", "Report (3).PDF"}},
		{named("a.txt", "a (2).txt", "a.txt"), []string{"a.txt", "a (2).txt", "a (3).txt"}},
		{named("../../etc/passwd"), []string{"_.._etc_passwd"}},
		{named(".."), []string{"attachment.bin"}},
		{typed("image/jpeg"), []string{"attachment.jpg"}},
		{typed("application/vnd.ms-excel"), []string{"attachment.ms-excel"}},
		{typed("application/x-zip-compressed"), []string{"attachment.zip-compressed"}},
		{typed("image/svg+xml"), []string{"attachment.svg"}},
		{named("README", "README"), []string{"README", "README (2)"}},
		{named("a:b?.txt"), []string{"a_b_.txt"}},
	}
	for _, tt := range tests {
		if got := zipEntryNames(tt.parts); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("zipEntryNames(%+v) = %q, want %q", tt.parts, got, tt.want)
		}
	}
	for subject, want := range map[string]string{"Invoice 12/2026": "Invoice 12_2026.zip", "": "attachments.zip", " ..Hi.. ": "Hi.zip"} {
		if got := zipName(subject); got != want {
			t.Errorf("zipName(%q) = %q, want %q", subject, got, want)
		}
	}
}

// zipEngine has a body part, an inline image and attachments named in
// files; failAt names a part whose fetch fails.
func zipEngine(files map[string]string, failAt string) *fakeEngine {
	return &fakeEngine{
		FetchStructureFunc: func(string, uint32, uint32) (imap.MessageStructure, error) {
			return imap.MessageStructure{
				Headers: imap.MessageHeaders{Subject: "Invoices"},
				Parts: []imap.MessagePart{
					{Path: "1", Type: "text/plain", Role: imap.PartRoleText},
					{Path: "2", Type: "image/png", ContentID: "logo", Role: imap.PartRoleInline},
					{Path: "3", Type: "application/pdf", Filename: "a.pdf", Role: imap.PartRoleAttachment},
					{Path: "4", Type: "application/pdf", Filename: "a.pdf", Role: imap.PartRoleAttachment},
				},
			}, nil
		},
		FetchBodyPartFunc: func(folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
			if partPath == failAt {
				return nil, imap.BodyPartMeta{}, &imap.ErrUnavailable{Err: errors.New("dropped")}
			}
			return io.NopCloser(strings.NewReader(files[partPath])), imap.BodyPartMeta{}, nil
		},
	}
}

func TestDownloadAttachments(t *testing.T) {
	t.Parallel()
	handler := NewImapHandlers(fixedImapResolver(zipEngine(map[string]string{"3": "first", "4": "second"}, "")))
	rec := serveStructure(t, handler, "/api/v1/accounts/acct1/folders/INBOX/messages/7/attachments")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/zip" {
		t.Errorf("Content-Type = %q", got)
	}
	if got, want := rec.Header().Get("Content-Disposition"), "attachment; filename*=UTF-8''Invoices.zip"; got != want {
		t.Errorf("Content-Disposition = %q, want %q", got, want)
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("zip: %v", err)
	}
	got := map[string]string{}
	var order []string
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		content, _ := io.ReadAll(rc)
		_ = rc.Close()
		got[f.Name] = string(content)
		order = append(order, f.Name)
	}
	if want := []string{"a.pdf", "a (2).pdf"}; !reflect.DeepEqual(order, want) {
		t.Errorf("entries = %q, want %q (attachments only, in order)", order, want)
	}
	if got["a.pdf"] != "first" || got["a (2).pdf"] != "second" {
		t.Errorf("contents = %q", got)
	}
}

func TestDownloadAttachments_NoneIsNotFound(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{FetchStructureFunc: func(string, uint32, uint32) (imap.MessageStructure, error) {
		return imap.MessageStructure{Parts: []imap.MessagePart{{Path: "1", Type: "text/plain", Role: imap.PartRoleText}}}, nil
	}}
	rec := serveStructure(t, NewImapHandlers(fixedImapResolver(engine)), "/api/v1/accounts/acct1/folders/INBOX/messages/7/attachments")
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

// A part failing after the status is sent aborts the response: the client
// sees a failed download, never a zip that looks complete.
func TestDownloadAttachments_FailureAborts(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(NewImapHandlers(fixedImapResolver(zipEngine(map[string]string{"3": "first"}, "4"))))
	defer srv.Close()
	// Small responses are still buffered when the abort comes, so the
	// request itself may fail instead of the body.
	resp, err := http.Get(srv.URL + "/api/v1/accounts/acct1/folders/INBOX/messages/7/attachments")
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(resp.Body); err == nil {
		t.Error("reading the body succeeded, want it cut off")
	}
}
