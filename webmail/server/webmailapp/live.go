package webmailapp

import (
	"context"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/webmail/server/live"
)

// liveWatchResolver reads an account's current IMAP settings from the
// store for a restarting live watch, which has no request to read them
// from.
func liveWatchResolver(lookup func(ctx context.Context, userID, accountID string) (auth.MailAccount, error), creds app.MailCredentials, dialFor auth.DialPolicy) live.Resolver {
	return func(ctx context.Context, userID, accountID string) (imap.SessionConfig, error) {
		account, err := lookup(ctx, userID, accountID)
		if err != nil {
			return imap.SessionConfig{}, err
		}
		return imapSessionConfig(creds, dialFor, account)
	}
}

// notifySource reads what a user's notification stream watches: whether
// notifications are on (the page's stream counts while they are off),
// every account whose credentials work with its
// notified folders, and the person's own addresses. resume, when set, says
// where a user's notifier should resume (push keeps that for the people it
// watches); nil starts every notifier fresh.
func notifySource(service auth.Service, store auth.Store, creds app.MailCredentials, dialFor auth.DialPolicy, resume func(userID string) map[string]map[string]live.FolderPosition) live.NotifySource {
	return func(ctx context.Context, userID string) (live.NotifyChoices, error) {
		prefs, _, err := store.GetPreferences(ctx, userID)
		if err != nil {
			return live.NotifyChoices{}, err
		}
		user, err := service.GetUser(ctx, userID)
		if err != nil {
			return live.NotifyChoices{}, err
		}
		summaries, err := service.ListAccounts(ctx, userID)
		if err != nil {
			return live.NotifyChoices{}, err
		}
		choices := live.NotifyChoices{On: prefs.Flag("notifications"), Own: api.OwnAddresses(user, summaries)}
		if resume != nil {
			choices.Resume = resume(userID)
		}
		for _, summary := range summaries {
			// An account whose credentials stopped working would only log
			// in and fail every round; it notifies again once updated.
			if summary.CredentialStatus != auth.CredentialStatusOK {
				continue
			}
			account, err := store.GetMailAccount(ctx, userID, summary.ID)
			if err != nil {
				return live.NotifyChoices{}, err
			}
			cfg, err := imapSessionConfig(creds, dialFor, account)
			if err != nil {
				return live.NotifyChoices{}, err
			}
			choices.Accounts = append(choices.Accounts, live.NotifyAccount{Config: cfg, Folders: prefs.NotifyFolders(summary.ID)})
		}
		return choices, nil
	}
}
