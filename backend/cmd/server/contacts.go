package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eigenpost/webmail/core/server/api"
	"github.com/eigenpost/webmail/core/server/auth"
	"github.com/eigenpost/webmail/core/server/config"
	"github.com/eigenpost/webmail/core/server/contacts"
	"github.com/eigenpost/webmail/core/server/imap"
	"github.com/eigenpost/webmail/core/server/provider"
	"github.com/eigenpost/webmail/core/server/secrets"
	"github.com/eigenpost/webmail/webmail/server/datamove"
	"github.com/eigenpost/webmail/webmail/server/webmailapi"
)

// accountReader is the part of the store contacts need: the person and their primary mailbox.
type accountReader interface {
	GetUserByID(ctx context.Context, id string) (auth.User, error)
	GetMailAccount(ctx context.Context, ownerUserID string, accountID string) (auth.MailAccount, error)
}

// contactsSource opens a person's address book: on the bundled mox for a mailbox there signing in
// with tokens; at Google for a Google primary account, once its person allowed it; else their
// primary mailbox's server's, when the operator named one for its domain; else the one Eigenpost
// keeps.
func contactsSource(cfg *config.Config, accounts accountReader, keyring *secrets.Keyring, pool *pgxpool.Pool, mox moxContacts, google googleContacts) webmailapi.ContactsSource {
	here := webmailapi.ContactsPlace{Kind: webmailapi.ContactsInEigenpost}
	onServer := webmailapi.ContactsPlace{Kind: webmailapi.ContactsOnServer}
	return func(ctx context.Context, caller auth.User) (contacts.Book, webmailapi.ContactsPlace, error) {
		// A request carries only the person's id; their addresses are in the store.
		user, err := accounts.GetUserByID(ctx, caller.ID)
		if err != nil {
			return nil, here, fmt.Errorf("contacts: user: %w", err)
		}
		if book, onMox, err := mox.book(ctx, user); onMox {
			return movedIn(ctx, mox.pool, mox.moves, user, book, err)
		}
		if user.PrimaryAccountID == "" {
			return eigenpostBook(ctx, pool, user), here, nil
		}
		account, err := accounts.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
		if err != nil {
			return nil, onServer, fmt.Errorf("contacts: primary account: %w", err)
		}
		if account.SignInKind == auth.SignInGoogle && google.token != nil {
			return google.open(ctx, user, account)
		}
		server, ok := cfg.ServerFor(domainOf(user.SignInSubject()))
		// An account signed in through Google or Microsoft, or with tokens from
		// a bundled server whose address book isn't used here, has no password
		// for the server's address book, so Eigenpost keeps it.
		if !ok || server.Contacts == nil || account.IsProvider() || account.SignsInWithTokens() {
			return eigenpostBook(ctx, pool, user), here, nil
		}
		secret, err := keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
		if err != nil {
			return nil, onServer, fmt.Errorf("contacts: credentials: %w", err)
		}
		book, err := contacts.NewCardDAVBook(ctx, server.Contacts.URL, account.IMAPUsername, string(secret))
		if err != nil {
			return nil, onServer, err
		}
		return book, onServer, nil
	}
}

// movedIn is book, opened with openErr, with user's contacts kept here moved in. While it can't be
// opened or moved into and their contacts never moved, it is the book kept here, until it can.
func movedIn(ctx context.Context, pool *pgxpool.Pool, moves webmailapi.DataMoves, user auth.User, book *contacts.CardDAVBook, openErr error) (contacts.Book, webmailapi.ContactsPlace, error) {
	onServer := webmailapi.ContactsPlace{Kind: webmailapi.ContactsOnServer}
	err := openErr
	if err == nil {
		if _, _, err = moveContactsInto(ctx, pool, moves, user, book); err == nil {
			return book, onServer, nil
		}
	}
	moved, movedErr := moves.Moved(ctx, user.ID, datamove.Contacts)
	if movedErr != nil || moved {
		return nil, onServer, errors.Join(err, movedErr)
	}
	slog.Default().WarnContext(ctx, "contacts: not moved to the mail server yet; reading the ones kept here", "userID", user.ID, "error", err)
	return eigenpostBook(ctx, pool, user), webmailapi.ContactsPlace{Kind: webmailapi.ContactsInEigenpost}, nil
}

// googleCardDAV is Google's CardDAV server; a person's address book is its default list.
const googleCardDAV = "https://www.googleapis.com/carddav/v1/principals/"

// googleContacts keeps the address book of a person whose primary account signs in through Google
// at Google, over CardDAV with the account's access token, once the person allowed it. Their
// contacts kept here are copied there once, as to mox. The zero value keeps everyone's here.
type googleContacts struct {
	// token gives a Google account's access token, renewed from its grant.
	token func(kind, userID, accountID string) func(ctx context.Context) (string, error)
	// base is googleCardDAV, or a test's server.
	base  string
	pool  *pgxpool.Pool
	moves webmailapi.DataMoves
}

// open opens account's contacts at Google, or while its person hasn't allowed them, or took that
// back at Google, the ones kept here, offering access.
func (g googleContacts) open(ctx context.Context, user auth.User, account auth.MailAccount) (contacts.Book, webmailapi.ContactsPlace, error) {
	notAllowed := webmailapi.ContactsPlace{Kind: webmailapi.ContactsInEigenpost, AccessAccountID: account.ID}
	if !provider.HasScope(account.ProviderScopes, provider.GoogleContactsScope) {
		return eigenpostBook(ctx, g.pool, user), notAllowed, nil
	}
	token := g.token(auth.SignInGoogle, user.ID, account.ID)
	// shortcut: the documented address book, not found from /.well-known/carddav (whose 301 turns
	// PROPFIND into GET in net/http); follow the discovery if Google moves it.
	book, err := contacts.NewSyncCardDAVBookWithToken(g.base+url.PathEscape(account.IMAPUsername)+"/lists/default/", func(ctx context.Context) (string, error) {
		tok, err := token(ctx)
		if errors.Is(err, provider.ErrInvalidGrant) || errors.Is(err, provider.ErrAccessNeeded) {
			return "", fmt.Errorf("%w: %w", contacts.ErrAccessRefused, err)
		}
		return tok, err
	})
	if err == nil {
		// One request first: access taken back at Google is no access, not an outage.
		err = book.Check(ctx)
	}
	if errors.Is(err, contacts.ErrAccessRefused) {
		slog.Default().InfoContext(ctx, "contacts: Google refused the address book; reading the ones kept here", "userID", user.ID, "error", err)
		return eigenpostBook(ctx, g.pool, user), notAllowed, nil
	}
	if g.pool == nil {
		// Without a database (some tests) there is nothing to move.
		return book, webmailapi.ContactsPlace{Kind: webmailapi.ContactsOnServer}, err
	}
	return movedIn(ctx, g.pool, g.moves, user, book, err)
}

// moxContacts keeps the address book of a person whose primary account is a mailbox on the bundled
// mox, signing in with tokens, in mox over CardDAV. Their contacts kept here, and any an import
// holds for them, are copied there once (data_moves), at their first use or by the move at start.
// The zero value keeps everyone's here.
type moxContacts struct {
	accounts accountReader
	creds    mailCredentials
	url      string // the bundled server's CardDAV address
	pool     *pgxpool.Pool
	moves    webmailapi.DataMoves
}

func newMoxContacts(cfg *config.Config, accounts accountReader, creds mailCredentials, pool *pgxpool.Pool, moves webmailapi.DataMoves) moxContacts {
	b, ok := cfg.Bundled()
	if !ok || creds.identity == nil || pool == nil {
		return moxContacts{}
	}
	return moxContacts{accounts: accounts, creds: creds, url: b.ContactsURL, pool: pool, moves: moves}
}

// book opens user's address book on mox, signed in with their primary account's access token;
// onMox is false when it isn't kept there.
func (m moxContacts) book(ctx context.Context, user auth.User) (book *contacts.CardDAVBook, onMox bool, err error) {
	if m.url == "" || user.PrimaryAccountID == "" {
		return nil, false, nil
	}
	account, err := m.accounts.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
	if err != nil {
		return nil, false, fmt.Errorf("contacts: primary account: %w", err)
	}
	if !m.creds.signsInWithTokens(account) {
		return nil, false, nil
	}
	book, err = contacts.NewCardDAVBookWithToken(ctx, m.url, account.IMAPUsername, m.creds.identityToken(account, imapReauth))
	return book, true, err
}

// moveContactsInto copies user's contacts kept here into book unless they were before, and the
// cards an import holds for them every time, as one may come later. moved is false when nothing was
// moved now.
func moveContactsInto(ctx context.Context, pool *pgxpool.Pool, moves webmailapi.DataMoves, user auth.User, book *contacts.CardDAVBook) (count int, moved bool, err error) {
	done, err := moves.Moved(ctx, user.ID, datamove.Contacts)
	if err != nil {
		return 0, false, err
	}
	if !done {
		if count, err = contacts.MoveStored(ctx, pool, user.ID, book); err != nil {
			return 0, false, err
		}
	}
	if _, err := contacts.ClaimImportedInto(ctx, pool, user.SignInSubject(), book); err != nil {
		return 0, false, err
	}
	if done {
		return 0, false, nil
	}
	if err := moves.RecordMove(ctx, user.ID, datamove.Contacts, count); err != nil {
		return 0, false, err
	}
	return count, true, nil
}

// MoveContacts moves userID's contacts to mox when it keeps theirs; the move job's mover.
func (m moxContacts) MoveContacts(ctx context.Context, userID string) (count int, moved bool, err error) {
	if m.url == "" {
		return 0, false, nil
	}
	user, err := m.accounts.GetUserByID(ctx, userID)
	if err != nil {
		return 0, false, err
	}
	book, onMox, err := m.book(ctx, user)
	if !onMox || err != nil {
		return 0, false, err
	}
	return moveContactsInto(ctx, m.pool, m.moves, user, book)
}

// eigenpostBook is the address book Eigenpost keeps for user, with any contacts an
// import copied for their address moved in first. Contacts that can't be
// moved now stay waiting for the next time, so the book still opens. Without
// a database (some tests) there is nothing to move.
func eigenpostBook(ctx context.Context, pool *pgxpool.Pool, user auth.User) contacts.Book {
	if pool == nil {
		return contacts.NewPostgresBook(pool, user.ID)
	}
	if _, err := contacts.ClaimImported(ctx, pool, user.ID, user.SignInSubject()); err != nil {
		slog.Default().ErrorContext(ctx, "contacts: moving in imported contacts failed", "userID", user.ID, "error", err)
	}
	return contacts.NewPostgresBook(pool, user.ID)
}

func domainOf(address string) string {
	_, domain, _ := strings.Cut(address, "@")
	return strings.ToLower(domain)
}

// authservFor names the server whose sender verdicts count for an account: the servers entry's
// authservId, else the one its IMAP host's provider uses (providerAuthservID). "" when the account can't be read, so nothing counts.
func authservFor(cfg *config.Config, accounts accountReader) func(*http.Request, string) string {
	return func(r *http.Request, accountID string) string {
		caller, ok := api.UserFromContext(r.Context())
		if !ok {
			return ""
		}
		account, err := accounts.GetMailAccount(r.Context(), caller.ID, accountID)
		if err != nil {
			return ""
		}
		domain := domainOf(account.IMAPUsername)
		if domain == "" {
			user, err := accounts.GetUserByID(r.Context(), caller.ID)
			if err != nil {
				return ""
			}
			domain = domainOf(user.SignInSubject())
		}
		if server, ok := cfg.ServerFor(domain); ok && server.AuthservID != "" {
			return server.AuthservID
		}
		return providerAuthservID(account.IMAPHost)
	}
}

// providerAuthservID is the name an account's IMAP host signs its verdicts with: Gmail's receiving
// servers for Google, none for Microsoft (Exchange Online writes its own verdict on top, without one),
// else the host itself.
func providerAuthservID(imapHost string) string {
	host := strings.TrimSuffix(strings.ToLower(imapHost), ".")
	switch {
	case host == "imap.gmail.com":
		return webmailapi.GoogleAuthservID
	case imap.MicrosoftHost(host):
		return webmailapi.NoAuthservID
	}
	return host
}
