package contacts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/eigenpost/webmail/backend/internal/repeat"
)

// ErrUnavailable reports a mail server whose address book couldn't be reached.
var ErrUnavailable = errors.New("contacts: the mail server's address book can't be reached")

// CardDAVBook is a person's address book on their mail server.
type CardDAVBook struct {
	client *carddav.Client
	book   string
}

// bookPaths remembers where each person's address book is, so finding it costs one lookup.
var bookPaths sync.Map

// NewCardDAVBook opens username's first address book at url. It follows a redirect only on the same
// server, so the password never goes anywhere else; servers send /.well-known/carddav on that way.
func NewCardDAVBook(ctx context.Context, url, username, password string) (*CardDAVBook, error) {
	return openCardDAVBook(ctx, url, username, webdav.HTTPClientWithBasicAuth(newHTTPClient(), username, password))
}

// NewCardDAVBookWithToken opens username's first address book at url, signing in with the access
// token from token instead of a password: a mailbox on Eigenpost's own mail server.
func NewCardDAVBookWithToken(ctx context.Context, url, username string, token func(context.Context) (string, error)) (*CardDAVBook, error) {
	return openCardDAVBook(ctx, url, username, bearerClient{c: newHTTPClient(), token: token})
}

func newHTTPClient() statusClient {
	return statusClient{&http.Client{Transport: repeat.Reads(nil), Timeout: 20 * time.Second, CheckRedirect: sameServer}}
}

func openCardDAVBook(ctx context.Context, url, username string, httpClient webdav.HTTPClient) (*CardDAVBook, error) {
	client, err := carddav.NewClient(httpClient, url)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	key := url + "\x00" + username
	if book, ok := bookPaths.Load(key); ok {
		return &CardDAVBook{client: client, book: book.(string)}, nil
	}
	principal, err := client.FindCurrentUserPrincipal(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	home, err := client.FindAddressBookHomeSet(ctx, principal)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	books, err := client.FindAddressBooks(ctx, home)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if len(books) == 0 {
		return nil, fmt.Errorf("%w: no address book", ErrUnavailable)
	}
	bookPaths.Store(key, books[0].Path)
	return &CardDAVBook{client: client, book: books[0].Path}, nil
}

// statusError is an answer other than a success; go-webdav's own error type is internal. A
// conflict keeps the start of its body, which names the precondition that failed.
type statusError struct {
	code int
	body string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("contacts: the server answered %d %s", e.code, http.StatusText(e.code))
}

// statusClient turns every answer but a success into a statusError.
type statusClient struct{ c *http.Client }

func (s statusClient) Do(req *http.Request) (*http.Response, error) {
	resp, err := s.c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		se := &statusError{code: resp.StatusCode}
		var err error
		if resp.StatusCode == http.StatusConflict {
			var body []byte
			body, err = io.ReadAll(io.LimitReader(resp.Body, 4096))
			se.body = string(body)
		}
		return nil, errors.Join(se, err, resp.Body.Close())
	}
	return resp, nil
}

// bearerClient signs each request with an access token instead of a password.
type bearerClient struct {
	c     webdav.HTTPClient
	token func(ctx context.Context) (string, error)
}

func (b bearerClient) Do(req *http.Request) (*http.Response, error) {
	token, err := b.token(req.Context())
	if err != nil {
		return nil, fmt.Errorf("contacts: no access token: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return b.c.Do(req)
}

func sameServer(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}

// List implements Book.
func (b *CardDAVBook) List(ctx context.Context) ([]Contact, error) {
	objects, err := b.client.QueryAddressBook(ctx, b.book, &carddav.AddressBookQuery{
		DataRequest: carddav.AddressDataRequest{AllProp: true},
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	list := []Contact{}
	for _, object := range objects {
		c, ok := FromCard(object.Card)
		if !ok {
			continue
		}
		if c.ID == "" {
			c.ID = strings.TrimSuffix(path.Base(object.Path), ".vcf")
		}
		c.href = object.Path
		list = append(list, c)
	}
	Sort(list)
	return list, nil
}

// Save implements Book.
func (b *CardDAVBook) Save(ctx context.Context, c Contact) (Contact, error) {
	c = c.withID()
	href := c.href
	if href == "" {
		href = path.Join(b.book, c.ID+".vcf")
	}
	card := c.Card()
	object, err := b.client.PutAddressObject(ctx, href, card, nil)
	if err != nil {
		return Contact{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	// The server answers with where it put the card, not the card itself.
	saved, _ := FromCard(card)
	saved.href = object.Path
	return saved, nil
}

// Add puts c in the book unless it has it already, under the same id or another card with its UID,
// and reports whether it did. The book's own copy is never replaced. A card the server refuses for
// any other reason is an error, so it isn't counted as moved.
func (b *CardDAVBook) Add(ctx context.Context, c Contact) (bool, error) {
	c = c.withID() // a card without UID is refused
	href := path.Join(b.book, hrefName(c.ID)+".vcf")
	_, err := b.client.PutAddressObject(ctx, href, c.Card(), &carddav.PutAddressObjectOptions{IfNoneMatch: webdav.ConditionalMatch("*")})
	var se *statusError
	if errors.As(err, &se) && (se.code == http.StatusPreconditionFailed || se.code == http.StatusConflict && strings.Contains(se.body, "no-uid-conflict")) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return true, nil
}

// safeName is what an id may hold to name its card on the server as it is.
var safeName = regexp.MustCompile(`^[A-Za-z0-9._:@-]{1,200}$`)

// hrefName is the card's name on the server: its id, or for an id another server gave that a URL
// can't carry as it is, a hash of it, the same each time.
func hrefName(id string) string {
	if safeName.MatchString(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:16])
}

// Delete implements Book.
func (b *CardDAVBook) Delete(ctx context.Context, id string) error {
	list, err := b.List(ctx)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.ID == id {
			if err := b.client.RemoveAll(ctx, c.href, nil); err != nil {
				return fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
			return nil
		}
	}
	return nil
}
