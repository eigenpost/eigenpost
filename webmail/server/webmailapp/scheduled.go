package webmailapp

import (
	"context"

	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/imap/pool"
	"github.com/eigenpost/eigenpost/core/server/smtp"
	"github.com/eigenpost/eigenpost/webmail/server/schedule"
)

// scheduleAccounts reaches an account's servers for the scheduler, which
// runs outside any request: the account is read fresh from the store each
// time, so a changed password or a removed account applies to the next send.
type scheduleAccounts struct {
	getAccount func(ctx context.Context, userID, accountID string) (auth.MailAccount, error)
	creds      app.MailCredentials
	dialFor    auth.DialPolicy
	pool       *pool.Pool
}

func (a scheduleAccounts) Mailbox(ctx context.Context, userID, accountID string) (schedule.Mailbox, error) {
	account, err := a.getAccount(ctx, userID, accountID)
	if err != nil {
		return nil, err
	}
	cfg, err := mailboxConfig(a.creds, a.dialFor, account)
	if err != nil {
		return nil, err
	}
	lease, err := a.pool.Lease(ctx, userID, cfg)
	if err != nil {
		return nil, err
	}
	return lease, nil
}

func (a scheduleAccounts) Outgoing(ctx context.Context, userID, accountID string) (smtp.SMTPConfig, error) {
	account, err := a.getAccount(ctx, userID, accountID)
	if err != nil {
		return smtp.SMTPConfig{}, err
	}
	return smtpConfigFor(a.creds, a.dialFor, account)
}
