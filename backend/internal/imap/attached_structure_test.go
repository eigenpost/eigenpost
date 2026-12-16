package imap

import (
	"errors"
	"reflect"
	"testing"
)

// fixtureForwarded carries two attached messages: a multipart one with its
// own attachment, and a plain-text one.
const fixtureForwarded = `From: alice@example.com
To: bob@example.org
Subject: Two forwards
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="mix"

--mix
Content-Type: text/plain; charset=utf-8

See attached.
--mix
Content-Type: message/rfc822

From: carol@example.net
Subject: Quarterly report
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="inner"

--inner
Content-Type: text/html; charset=utf-8

<p>Numbers inside.</p>
--inner
Content-Type: application/pdf
Content-Disposition: attachment; filename="q3.pdf"

PDFBYTES
--inner--
--mix
Content-Type: message/rfc822

From: dave@example.com
Subject: Lunch

Noon works.
--mix--
`

func TestFetchAttachedStructure(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 7, Body: mimeFixture(fixtureForwarded)},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, err := s.FetchAttachedStructure(ctx, "INBOX", 7, 0, "2")
	if err != nil {
		t.Fatalf("FetchAttachedStructure(2) error = %v", err)
	}
	if got.Headers.Subject != "Quarterly report" || got.Headers.From != "carol@example.net" {
		t.Errorf("headers = %+v, want the attached message's", got.Headers)
	}
	if got.HTML != "2.1" || got.Text != "" {
		t.Errorf("text, html = %q, %q; want \"\", \"2.1\"", got.Text, got.HTML)
	}
	want := []partSummary{
		{Path: "2.1", Type: "text/html", Charset: "utf-8", Role: PartRoleHTML},
		{Path: "2.2", Type: "application/pdf", Disposition: "attachment", Filename: "q3.pdf", Role: PartRoleAttachment},
	}
	if parts := summarize(got.Parts); !reflect.DeepEqual(parts, want) {
		t.Errorf("parts =\n%+v\nwant\n%+v", parts, want)
	}

	// Its parts are served like the message's own.
	if body, _ := readPart(t, s, "2.2"); string(body) != "PDFBYTES" {
		t.Errorf("part 2.2 = %q, want PDFBYTES", body)
	}

	// A single-part attached message's body is <path>.1.
	single, err := s.FetchAttachedStructure(ctx, "INBOX", 7, 0, "3")
	if err != nil {
		t.Fatalf("FetchAttachedStructure(3) error = %v", err)
	}
	if single.Text != "3.1" || len(single.Parts) != 1 || single.Parts[0].Path != "3.1" {
		t.Errorf("single-part attached = text %q parts %+v, want 3.1", single.Text, single.Parts)
	}
	if body, _ := readPart(t, s, "3.1"); string(body) != "Noon works." {
		t.Errorf("part 3.1 = %q, want the attached body", body)
	}

	// A part that isn't an attached message is not found.
	var notFound *ErrNotFound
	if _, err := s.FetchAttachedStructure(ctx, "INBOX", 7, 0, "1"); !errors.As(err, &notFound) {
		t.Errorf("FetchAttachedStructure(1) error = %v, want ErrNotFound", err)
	}

	// The list names the outer attachments, not the inner ones.
	list, _, err := s.FetchMessagesByUID(ctx, "INBOX", []uint32{7}, true)
	if err != nil {
		t.Fatalf("FetchMessagesByUID() error = %v", err)
	}
	var paths []string
	for _, p := range list[0].Attachments {
		paths = append(paths, p.Path+" "+p.Filename)
	}
	if want := []string{"2 Quarterly report.eml", "3 Lunch.eml"}; !reflect.DeepEqual(paths, want) || !list[0].HasAttachments {
		t.Errorf("list attachments = %q, want %q", paths, want)
	}
}
