package main

import (
	"context"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/mcp"
)

// userMail is a mail session opened for a user named outright: a pooled
// lease, or a session of its own with the pool off.
type userMail interface {
	mcp.MailReader
	api.AccountMetadata
}

// trustedSendersOnServer opens the User's primary account when it is a
// mailbox on the bundled server signing in with tokens, where the trusted
// senders live with the account; nil for every other account, whose list
// stays in the store.
func trustedSendersOnServer(store auth.Store, creds mailCredentials, open func(ctx context.Context, userID, accountID string) (userMail, error)) api.OpenAccountMetadata {
	return func(ctx context.Context, userID string) (api.AccountMetadata, error) {
		user, err := store.GetUserByID(ctx, userID)
		if err != nil {
			return nil, err
		}
		if user.PrimaryAccountID == "" {
			return nil, nil
		}
		account, err := store.GetMailAccount(ctx, userID, user.PrimaryAccountID)
		if err != nil {
			return nil, err
		}
		if !creds.signsInWithTokens(account) {
			return nil, nil
		}
		md, err := open(ctx, userID, account.ID)
		if err != nil {
			return nil, err
		}
		return md, nil
	}
}
