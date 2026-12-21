package webmailapp

import (
	"context"

	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/webmail/server/mcp"
	"github.com/eigenpost/eigenpost/webmail/server/webmailapi"
)

// userMail is a mail session opened for a user named outright: a pooled
// lease.
type userMail interface {
	mcp.MailReader
	webmailapi.AccountMetadata
}

// trustedSendersOnServer opens the User's primary account when it is a
// mailbox on the bundled server signing in with tokens, where the trusted
// senders live with the account; nil for every other account, whose list
// stays in the store.
func trustedSendersOnServer(store auth.Store, creds app.MailCredentials, open func(ctx context.Context, userID, accountID string) (userMail, error)) webmailapi.OpenAccountMetadata {
	return func(ctx context.Context, userID string) (webmailapi.AccountMetadata, error) {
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
		if !creds.SignsInWithTokens(account) {
			return nil, nil
		}
		md, err := open(ctx, userID, account.ID)
		if err != nil {
			return nil, err
		}
		return md, nil
	}
}
