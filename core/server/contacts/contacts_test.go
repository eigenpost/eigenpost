package contacts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"
)

const phoneCard = "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:abc\r\nFN:Alice Doe\r\nN:Doe;Alice;;;\r\n" +
	"EMAIL;TYPE=work:Alice@Example.org\r\nTEL:+1 555 0100\r\nNOTE:met at the fair\r\nEND:VCARD\r\n"

func readOne(t *testing.T, raw string) vcard.Card {
	t.Helper()
	cards, err := ReadCards(strings.NewReader(raw), 10)
	if err != nil || len(cards) != 1 {
		t.Fatalf("ReadCards = %v, %v", cards, err)
	}
	return cards[0]
}

func TestFromCardAndEdit(t *testing.T) {
	c, ok := FromCard(readOne(t, phoneCard))
	if !ok || c.ID != "abc" || c.Name != "Alice Doe" || c.Note != "met at the fair" {
		t.Fatalf("FromCard = %+v, %v", c, ok)
	}
	if len(c.Addresses) != 1 || c.Addresses[0] != "alice@example.org" {
		t.Fatalf("addresses = %v", c.Addresses)
	}
	edited := c.WithEdits("Alice D.", []string{"alice@example.org", "alice@example.net"}, "").Card()
	if edited.Value(vcard.FieldTelephone) != "+1 555 0100" {
		t.Error("the phone number was lost")
	}
	if edited.PreferredValue(vcard.FieldFormattedName) != "Alice D." || edited.Value(vcard.FieldNote) != "" {
		t.Errorf("edits not written: %v", edited)
	}
	if len(edited[vcard.FieldEmail]) != 2 || edited[vcard.FieldEmail][0].Params.Get(vcard.ParamType) != "work" {
		t.Errorf("addresses = %v", edited[vcard.FieldEmail])
	}
}

func TestCardWithoutAddressIsSkipped(t *testing.T) {
	raw := "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Nobody\r\nEND:VCARD\r\n"
	if _, ok := FromCard(readOne(t, raw)); ok {
		t.Error("a card without an address became a contact")
	}
}

func TestReadCardsLimit(t *testing.T) {
	if _, err := ReadCards(strings.NewReader(phoneCard+phoneCard), 1); err != ErrTooMany {
		t.Errorf("err = %v, want ErrTooMany", err)
	}
}

func TestExportReadsBack(t *testing.T) {
	c, _ := FromCard(readOne(t, phoneCard))
	var buf bytes.Buffer
	if err := WriteCards(&buf, []Contact{c, New("", []string{"bob@example.net"}, "").withID()}); err != nil {
		t.Fatal(err)
	}
	cards, err := ReadCards(&buf, 10)
	if err != nil || len(cards) != 2 || cards[1].PreferredValue(vcard.FieldFormattedName) != "bob@example.net" {
		t.Fatalf("read back %v, %v", cards, err)
	}
}

// memoryBackend is a one-person CardDAV server.
type memoryBackend struct {
	mu      sync.Mutex
	objects map[string]vcard.Card
}

const (
	principal = "/test/"
	home      = "/test/contacts/"
	book      = "/test/contacts/default/"
)

func (b *memoryBackend) CurrentUserPrincipal(context.Context) (string, error)   { return principal, nil }
func (b *memoryBackend) AddressBookHomeSetPath(context.Context) (string, error) { return home, nil }
func (b *memoryBackend) ListAddressBooks(context.Context) ([]carddav.AddressBook, error) {
	return []carddav.AddressBook{{Path: book, Name: "Contacts"}}, nil
}
func (b *memoryBackend) GetAddressBook(_ context.Context, p string) (*carddav.AddressBook, error) {
	return &carddav.AddressBook{Path: book, Name: "Contacts"}, nil
}
func (b *memoryBackend) CreateAddressBook(context.Context, *carddav.AddressBook) error { return nil }
func (b *memoryBackend) DeleteAddressBook(context.Context, string) error               { return nil }
func (b *memoryBackend) GetAddressObject(_ context.Context, p string, _ *carddav.AddressDataRequest) (*carddav.AddressObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	card, ok := b.objects[p]
	if !ok {
		return nil, http.ErrMissingFile
	}
	return &carddav.AddressObject{Path: p, Card: card}, nil
}
func (b *memoryBackend) ListAddressObjects(_ context.Context, _ string, _ *carddav.AddressDataRequest) ([]carddav.AddressObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []carddav.AddressObject
	for p, card := range b.objects {
		out = append(out, carddav.AddressObject{Path: p, Card: card})
	}
	return out, nil
}
func (b *memoryBackend) QueryAddressObjects(ctx context.Context, p string, _ *carddav.AddressBookQuery) ([]carddav.AddressObject, error) {
	return b.ListAddressObjects(ctx, p, nil)
}
func (b *memoryBackend) PutAddressObject(_ context.Context, p string, card vcard.Card, opts *carddav.PutAddressObjectOptions) (*carddav.AddressObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.objects[p]; ok && opts.IfNoneMatch.IsWildcard() {
		return nil, webdav.NewHTTPError(http.StatusPreconditionFailed, errors.New("exists"))
	}
	// As mox: a card needs a UID, used by one card only.
	uid := card.Value(vcard.FieldUID)
	if uid == "" {
		return nil, carddav.NewPreconditionError(carddav.PreconditionValidAddressData)
	}
	for other, c := range b.objects {
		if other != p && c.Value(vcard.FieldUID) == uid {
			return nil, carddav.NewPreconditionError(carddav.PreconditionNoUIDConflict)
		}
	}
	b.objects[p] = card
	return &carddav.AddressObject{Path: p, Card: card}, nil
}
func (b *memoryBackend) DeleteAddressObject(_ context.Context, p string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.objects, p)
	return nil
}

func TestCardDAVBook(t *testing.T) {
	backend := &memoryBackend{objects: map[string]vcard.Card{path.Join(book, "abc.vcf"): readOne(t, phoneCard)}}
	server := httptest.NewServer(&carddav.Handler{Backend: backend})
	defer server.Close()
	ctx := context.Background()

	b, err := NewCardDAVBook(ctx, server.URL+"/.well-known/carddav", "alice@example.org", "secret")
	if err != nil {
		t.Fatal(err)
	}
	list, err := b.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "Alice Doe" {
		t.Fatalf("List = %+v, %v", list, err)
	}

	saved, err := b.Save(ctx, list[0].WithEdits("Alice D.", list[0].Addresses, ""))
	if err != nil || saved.Name != "Alice D." {
		t.Fatalf("Save = %+v, %v", saved, err)
	}
	if backend.objects[path.Join(book, "abc.vcf")].Value(vcard.FieldTelephone) == "" {
		t.Error("the server's card lost its phone number")
	}

	added, err := b.Save(ctx, New("Bob", []string{"bob@example.net"}, ""))
	if err != nil || added.ID == "" {
		t.Fatalf("Save new = %+v, %v", added, err)
	}
	if list, _ := b.List(ctx); len(list) != 2 {
		t.Fatalf("after add: %d contacts", len(list))
	}
	if err := b.Delete(ctx, added.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := b.List(ctx); len(list) != 1 {
		t.Fatalf("after delete: %d contacts", len(list))
	}
}

// A mailbox on Eigenpost's own mail server signs in with its access token, and the move adds what
// the book hasn't got, leaving its own copies as they are.
func TestCardDAVBookWithTokenAdd(t *testing.T) {
	backend := &memoryBackend{objects: map[string]vcard.Card{path.Join(book, "abc.vcf"): readOne(t, phoneCard)}}
	handler := &carddav.Handler{Backend: backend}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	ctx := context.Background()

	b, err := NewCardDAVBookWithToken(ctx, server.URL+"/.well-known/carddav", "token@example.org", func(context.Context) (string, error) { return "tok", nil })
	if err != nil {
		t.Fatal(err)
	}
	mine := New("Alice Changed", []string{"alice@example.org"}, "")
	mine.ID = "abc"
	if added, err := b.Add(ctx, mine); err != nil || added {
		t.Fatalf("Add over the server's card = %v, %v; want skipped", added, err)
	}
	if backend.objects[path.Join(book, "abc.vcf")].PreferredValue(vcard.FieldFormattedName) == "Alice Changed" {
		t.Error("Add replaced the server's card")
	}
	// The same UID under another name is the server's card too.
	twin := New("Alice Twin", []string{"alice@example.org"}, "")
	twin.ID = "abc-twin"
	twin.card = vcard.Card{}
	twin.card.SetValue(vcard.FieldUID, "abc")
	if added, err := b.Add(ctx, twin); err != nil || added {
		t.Fatalf("Add with the server's UID = %v, %v; want skipped", added, err)
	}
	// A new contact, still without an id, gets one.
	if added, err := b.Add(ctx, New("Erin", []string{"erin@example.org"}, "")); err != nil || !added {
		t.Fatalf("Add without an id = %v, %v; want added", added, err)
	}
	odd := New("Carol", []string{"carol@example.net"}, "")
	odd.ID = "a/b c"
	if added, err := b.Add(ctx, odd); err != nil || !added {
		t.Fatalf("Add = %v, %v", added, err)
	}
	list, err := b.List(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	for _, c := range list {
		if c.Name == "Carol" && c.ID != "a/b c" {
			t.Errorf("Carol's id = %q, want the one she was added with", c.ID)
		}
	}

	if _, err := NewCardDAVBookWithToken(ctx, server.URL+"/.well-known/carddav", "other@example.org", func(context.Context) (string, error) { return "", errors.New("no grant") }); !errors.Is(err, ErrUnavailable) {
		t.Errorf("without a token: %v, want ErrUnavailable", err)
	}
}

// googleCardDAV is a fake of Google's CardDAV: a known address book, bearer tokens only, listed by
// sync-collection and multiget, with no addressbook-query.
func googleCardDAV(t *testing.T, backend *memoryBackend) *httptest.Server {
	t.Helper()
	handler := &carddav.Handler{Backend: backend}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer google-tok":
		case "Bearer revoked":
			w.WriteHeader(http.StatusForbidden)
			return
		case "Bearer down":
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		default:
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != "REPORT" {
			handler.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		switch {
		case strings.Contains(string(body), "addressbook-query"):
			w.WriteHeader(http.StatusNotImplemented)
		case strings.Contains(string(body), "sync-collection"):
			backend.mu.Lock()
			var out strings.Builder
			out.WriteString(`<?xml version="1.0"?><multistatus xmlns="DAV:">`)
			for p := range backend.objects {
				out.WriteString(`<response><href>` + p + `</href><propstat><prop><getetag>"1"</getetag></prop><status>HTTP/1.1 200 OK</status></propstat></response>`)
			}
			out.WriteString(`<sync-token>https://example.com/sync/1</sync-token></multistatus>`)
			backend.mu.Unlock()
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			if _, err := io.WriteString(w, out.String()); err != nil {
				t.Error(err)
			}
		default:
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			handler.ServeHTTP(w, r)
		}
	}))
}

func TestSyncCardDAVBook(t *testing.T) {
	backend := &memoryBackend{objects: map[string]vcard.Card{path.Join(book, "abc.vcf"): readOne(t, phoneCard)}}
	for i := range multigetBatch + 1 {
		c := New("Someone", []string{fmt.Sprintf("p%d@example.net", i)}, "").withID()
		backend.objects[path.Join(book, c.ID+".vcf")] = c.Card()
	}
	server := googleCardDAV(t, backend)
	defer server.Close()
	ctx := context.Background()

	b, err := NewSyncCardDAVBookWithToken(server.URL+book, func(context.Context) (string, error) { return "google-tok", nil })
	if err != nil {
		t.Fatal(err)
	}
	list, err := b.List(ctx)
	if err != nil || len(list) != multigetBatch+2 {
		t.Fatalf("List = %d, %v", len(list), err)
	}
	added, err := b.Save(ctx, New("Bob", []string{"bob@example.net"}, ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Delete(ctx, added.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := b.List(ctx); err != nil || len(list) != multigetBatch+2 {
		t.Fatalf("after add and delete: %d, %v", len(list), err)
	}

	if err := b.Check(ctx); err != nil {
		t.Errorf("Check: %v", err)
	}

	refused, err := NewSyncCardDAVBookWithToken(server.URL+book, func(context.Context) (string, error) { return "", errors.New("no grant") })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := refused.List(ctx); !errors.Is(err, ErrUnavailable) {
		t.Errorf("without a token: %v, want ErrUnavailable", err)
	}

	// Access taken back answers 403, a token that can't be had says so itself: both are refusals.
	// A server that is down is only unreachable.
	for name, tc := range map[string]struct {
		token   func(context.Context) (string, error)
		refused bool
	}{
		"revoked":       {func(context.Context) (string, error) { return "revoked", nil }, true},
		"no token":      {func(context.Context) (string, error) { return "", ErrAccessRefused }, true},
		"unknown token": {func(context.Context) (string, error) { return "other", nil }, true},
		"down":          {func(context.Context) (string, error) { return "down", nil }, false},
	} {
		b, err := NewSyncCardDAVBookWithToken(server.URL+book, tc.token)
		if err != nil {
			t.Fatal(err)
		}
		err = b.Check(ctx)
		if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrAccessRefused) != tc.refused {
			t.Errorf("%s: Check = %v, want refused %v", name, err, tc.refused)
		}
	}
}
