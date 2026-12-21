package webmailapp

import (
	"context"

	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/webmail/server/live"
	"github.com/eigenpost/eigenpost/webmail/server/webmailapi"
)

// mailboxesOf finds people's own mailboxes on the bundled server, for their
// junk settings and their Rejects and report folders; nil without one.
func mailboxesOf(b *app.Bundled) *webmailapi.BundledMailboxes {
	if b == nil {
		return nil
	}
	return webmailapi.NewBundledMailboxes(b.Webmail, b.Config.IMAP.Host)
}

// quietBundledFolders keeps each bundled account's Rejects folder and the
// folders its domain reports are filed in out of notifications and unseen
// counts, as Spam is; none without the bundled server.
func quietBundledFolders(mailboxes *webmailapi.BundledMailboxes, account func(ctx context.Context, userID, accountID string) (auth.MailAccount, error)) []live.HubOption {
	if mailboxes == nil {
		return nil
	}
	return []live.HubOption{live.WithQuietFolders(func(ctx context.Context, userID, accountID string) ([]string, error) {
		a, err := account(ctx, userID, accountID)
		if err != nil {
			return nil, err
		}
		return mailboxes.Quiet(ctx, a)
	})}
}
