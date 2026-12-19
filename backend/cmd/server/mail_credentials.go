package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/eigenpost/webmail/core/server/auth"
	"github.com/eigenpost/webmail/core/server/identity"
	"github.com/eigenpost/webmail/core/server/imap"
	"github.com/eigenpost/webmail/core/server/provider"
	"github.com/eigenpost/webmail/core/server/secrets"
	"github.com/eigenpost/webmail/core/server/sieve"
	"github.com/eigenpost/webmail/core/server/smtp"
)

// mailCredentials opens what an account signs in to its mail servers with:
// the stored passwords through the keyring, or, for a provider account,
// access tokens from its grant. tokens is nil when no provider is
// configured.
type mailCredentials struct {
	keyring *secrets.Keyring
	tokens  *provider.Tokens
	// identity gives the access tokens of mailboxes on the bundled server,
	// whose IMAP host is bundledIMAPHost; nil when they keep their password.
	identity        *identity.Tokens
	bundledIMAPHost string
}

// signsInWithTokens reports whether account signs in with tokens from the
// bundled server's identity service: an eigenpost account, or a password
// account on the bundled server once the service is set up, whose stored
// password the first token request trades and deletes.
func (c mailCredentials) signsInWithTokens(account auth.MailAccount) bool {
	if account.SignsInWithTokens() {
		return true
	}
	return c.identity != nil && !account.IsProvider() && c.bundledIMAPHost != "" && sameMailHost(account.IMAPHost, c.bundledIMAPHost)
}

// identityToken is account's access token source at the identity service,
// with a refused sign-in as reauth, which marks the account as needing to
// sign in again as a refused password does.
func (c mailCredentials) identityToken(account auth.MailAccount, reauth func(error) error) func(ctx context.Context) (string, error) {
	if c.identity == nil {
		return func(context.Context) (string, error) { return "", reauth(errIdentityOff) }
	}
	source := c.identity.Source(account.OwnerUserID, account.ID)
	return func(ctx context.Context) (string, error) {
		token, err := source(ctx)
		if errors.Is(err, identity.ErrInvalidGrant) {
			return "", reauth(err)
		}
		return token, err
	}
}

func imapReauth(err error) error { return &imap.ErrReauthRequired{Err: err} }

func smtpReauth(err error) error { return &smtp.ErrReauthRequired{Err: err} }

func sieveReauth(err error) error { return &sieve.ErrReauthRequired{Err: err} }

// imapToken is account's access token source for IMAP: a grant the
// provider refused is a refused sign-in, so the account is marked as
// needing to sign in again as for a refused password.
func (c mailCredentials) imapToken(account auth.MailAccount) (func(ctx context.Context) (string, error), error) {
	if c.tokens == nil {
		return nil, fmt.Errorf("account %q signs in through %s, which is not configured", account.ID, account.SignInKind)
	}
	source := c.tokens.Source(account.SignInKind, account.OwnerUserID, account.ID)
	return func(ctx context.Context) (string, error) {
		token, err := source(ctx)
		if errors.Is(err, provider.ErrInvalidGrant) {
			return "", &imap.ErrReauthRequired{Err: err}
		}
		return token, err
	}, nil
}

// smtpToken is imapToken for SMTP.
func (c mailCredentials) smtpToken(account auth.MailAccount) (func(ctx context.Context) (string, error), error) {
	if c.tokens == nil {
		return nil, fmt.Errorf("account %q signs in through %s, which is not configured", account.ID, account.SignInKind)
	}
	source := c.tokens.Source(account.SignInKind, account.OwnerUserID, account.ID)
	return func(ctx context.Context) (string, error) {
		token, err := source(ctx)
		if errors.Is(err, provider.ErrInvalidGrant) {
			return "", &smtp.ErrReauthRequired{Err: err}
		}
		return token, err
	}, nil
}
