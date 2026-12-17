// Package apitest holds the test doubles and helpers the API packages' tests share.
package apitest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/core/server/access"
	"github.com/eigenpost/webmail/core/server/auth"
	"github.com/eigenpost/webmail/core/server/config"
)

// FakeAuthService is a test double implementing auth.Service, for the API
// packages' handler tests. Each *Func field, when non-nil, backs the
// corresponding method; calling a method whose Func is unset panics,
// surfacing accidental/unexpected invocations, mirroring the convention of
// the webmail's fakeEngine/fakeSender/fakeManager.
type FakeAuthService struct {
	PasswordChangedAtValue      *time.Time
	AcceptInvitationFunc        func(token, password string) (auth.LoginResult, error)
	SetPasswordLinkAddressFunc  func(token string, clientIP netip.Addr) (string, error)
	SetPasswordFromLinkFunc     func(req auth.SetPassword) error
	RecoveryAddressFunc         func(userID string) (auth.RecoveryAddressState, error)
	ChangeRecoveryAddressFunc   func(userID string, proof auth.TwoFactorProof, address string) error
	ConfirmRecoveryAddressFunc  func(token string) error
	RequestPasswordResetFunc    func(email string) error
	ResetPasswordFunc           func(req auth.PasswordReset) error
	ResetAvailable              bool
	PasswordChangeSupportedFunc func(userID string) (bool, error)
	ChangePasswordFunc          func(userID, keepSession string, change auth.PasswordChange) error
	LoginFunc                   func(req auth.LoginRequest) (auth.LoginResult, error)
	CompleteTwoFactorLoginFunc  func(pendingLoginToken, code string, clientIP netip.Addr) (auth.LoginResult, error)
	// The second factor kept by the bundled server, and passkey sign-in.
	CompleteTwoFactorPasskeyFunc func(pendingLoginToken string, assertion json.RawMessage, clientIP netip.Addr) (auth.LoginResult, error)
	PasskeysOn                   bool
	PasskeyOptionsFunc           func(origin string) (auth.PasskeyChallenge, error)
	PasskeyLoginFunc             func(req auth.PasskeyLogin) (auth.LoginResult, error)
	SecondFactorAccountFunc      func(userID string) (auth.MailAccount, error)
	SecondFactorSetupFunc        func(userID string) (bool, error)
	SendTwoFactorEmailFunc       func(pendingLoginToken string, clientIP netip.Addr) error
	CompleteTwoFactorEmailFunc   func(pendingLoginToken, code string, clientIP netip.Addr) (auth.LoginResult, error)
	EmailFactorAddressFunc       func(userID, requested string) (string, bool, error)
	AdoptRecoveryAddressFunc     func(userID, address string) error
	SignOutMailboxFunc           func(adminUserID, mailbox string) error
	LogoutFunc                   func(token string) error
	CurrentUserFunc              func(token string) (auth.User, error)
	GetUserFunc                  func(userID string) (auth.User, error)
	ListAccountsFunc             func(userID string) ([]auth.AccountSummary, error)
	AddAccountFunc               func(userID string, cfg auth.AccountConfig) (auth.AccountSummary, error)
	AddAccountByAddressFunc      func(userID, email, password string) (auth.AccountSummary, error)
	RemoveAccountFunc            func(userID string, accountID string) error
	UpdateCredentialsFunc        func(userID string, accountID string, cfg auth.AccountConfig) error
	EnrollTwoFactorFunc          func(userID string) (auth.TwoFactorEnrollment, error)
	VerifyFunc                   func(userID string, req auth.VerifyRequest) (string, error)
	VerifyPasskeyOptionsFunc     func(userID string, action auth.VerifyAction, origin string) (json.RawMessage, error)
	WithGrantFunc                func(userID, token string, action auth.VerifyAction, do func(ctx context.Context) error) error
	VerifyTwoFactorFunc          func(userID string, code string) ([]string, error)
	DisableTwoFactorFunc         func(userID string) error
	RegenerateRecoveryCodesFunc  func(userID string) ([]string, error)
	AdminDisableTwoFactorFunc    func(adminUserID, targetUserID string) error
	ListRecoveryActionsFunc      func(adminUserID string) ([]auth.RecoveryActionRecord, error)
	MintAccessTokenFunc          func(user auth.User) (string, time.Time, error)
	EndSessionsFunc              func(userID string) error
	ListUsersFunc                func(adminUserID string) ([]auth.UserSummary, error)
	SetAdministratorFunc         func(adminUserID, targetUserID string, administrator bool) (auth.User, error)
	SetSignatureDefaultsFunc     func(userID, accountID string, newID, replyID *string) (auth.AccountSummary, error)
	// NoPassword makes HasPassword answer false, as for a provider user.
	NoPassword               bool
	ProviderSignInFunc       func(p auth.ProviderLogin) (auth.LoginResult, error)
	AddProviderAccountFunc   func(userID string, p auth.ProviderLogin) (auth.AccountSummary, error)
	RenewProviderAccountFunc func(userID, accountID string, p auth.ProviderLogin, switching bool) (auth.AccountSummary, error)
	ListSignInsFunc          func(userID, currentSession string) ([]auth.SignIn, error)
	EndOtherSessionsFunc     func(userID, keepSession string) (int, error)
	ListSessionsFunc         func(userID, currentSession string) ([]auth.LiveSession, error)
	EndSessionFunc           func(userID, sessionID, currentSession string) error
	// TouchSessionFunc, when set, sees every session activity noted.
	TouchSessionFunc func(userID, token string)
}

func (f *FakeAuthService) ListSessions(ctx context.Context, userID, currentSession string) ([]auth.LiveSession, error) {
	if f.ListSessionsFunc != nil {
		return f.ListSessionsFunc(userID, currentSession)
	}
	panic("FakeAuthService: ListSessionsFunc not set")
}

func (f *FakeAuthService) EndSession(ctx context.Context, userID, sessionID, currentSession string) error {
	if f.EndSessionFunc != nil {
		return f.EndSessionFunc(userID, sessionID, currentSession)
	}
	panic("FakeAuthService: EndSessionFunc not set")
}

func (f *FakeAuthService) TouchSession(ctx context.Context, userID, token string) {
	if f.TouchSessionFunc != nil {
		f.TouchSessionFunc(userID, token)
	}
}

func (f *FakeAuthService) ListSignIns(ctx context.Context, userID, currentSession string) ([]auth.SignIn, error) {
	if f.ListSignInsFunc != nil {
		return f.ListSignInsFunc(userID, currentSession)
	}
	panic("FakeAuthService: ListSignInsFunc not set")
}

func (f *FakeAuthService) EndOtherSessions(ctx context.Context, userID, keepSession string) (int, error) {
	if f.EndOtherSessionsFunc != nil {
		return f.EndOtherSessionsFunc(userID, keepSession)
	}
	panic("FakeAuthService: EndOtherSessionsFunc not set")
}

func (f *FakeAuthService) HasPassword(ctx context.Context, userID string) (bool, error) {
	return !f.NoPassword, nil
}

func (f *FakeAuthService) ProviderSignIn(ctx context.Context, p auth.ProviderLogin) (auth.LoginResult, error) {
	if f.ProviderSignInFunc != nil {
		return f.ProviderSignInFunc(p)
	}
	panic("FakeAuthService: ProviderSignInFunc not set")
}

func (f *FakeAuthService) AddProviderAccount(ctx context.Context, userID string, p auth.ProviderLogin) (auth.AccountSummary, error) {
	if f.AddProviderAccountFunc != nil {
		return f.AddProviderAccountFunc(userID, p)
	}
	panic("FakeAuthService: AddProviderAccountFunc not set")
}

func (f *FakeAuthService) RenewProviderAccount(ctx context.Context, userID, accountID string, p auth.ProviderLogin, switching bool) (auth.AccountSummary, error) {
	if f.RenewProviderAccountFunc != nil {
		return f.RenewProviderAccountFunc(userID, accountID, p, switching)
	}
	panic("FakeAuthService: RenewProviderAccountFunc not set")
}

func (f *FakeAuthService) Login(ctx context.Context, req auth.LoginRequest) (auth.LoginResult, error) {
	if f.LoginFunc != nil {
		return f.LoginFunc(req)
	}
	panic("FakeAuthService: LoginFunc not set")
}

func (f *FakeAuthService) CompleteTwoFactorLogin(ctx context.Context, pendingLoginToken string, code string, clientIP netip.Addr) (auth.LoginResult, error) {
	if f.CompleteTwoFactorLoginFunc != nil {
		return f.CompleteTwoFactorLoginFunc(pendingLoginToken, code, clientIP)
	}
	panic("FakeAuthService: CompleteTwoFactorLoginFunc not set")
}

func (f *FakeAuthService) Logout(ctx context.Context, token string) error {
	if f.LogoutFunc != nil {
		return f.LogoutFunc(token)
	}
	panic("FakeAuthService: LogoutFunc not set")
}

func (f *FakeAuthService) CurrentUser(ctx context.Context, token string) (auth.User, error) {
	if f.CurrentUserFunc != nil {
		return f.CurrentUserFunc(token)
	}
	panic("FakeAuthService: CurrentUserFunc not set")
}

func (f *FakeAuthService) GetUser(ctx context.Context, userID string) (auth.User, error) {
	if f.GetUserFunc != nil {
		return f.GetUserFunc(userID)
	}
	panic("FakeAuthService: GetUserFunc not set")
}

func (f *FakeAuthService) SetAccountSignatureDefaults(ctx context.Context, userID string, accountID string, newID *string, replyID *string) (auth.AccountSummary, error) {
	if f.SetSignatureDefaultsFunc != nil {
		return f.SetSignatureDefaultsFunc(userID, accountID, newID, replyID)
	}
	return auth.AccountSummary{}, errors.New("FakeAuthService: SetAccountSignatureDefaults not set")
}

func (f *FakeAuthService) ListAccounts(ctx context.Context, userID string) ([]auth.AccountSummary, error) {
	if f.ListAccountsFunc != nil {
		return f.ListAccountsFunc(userID)
	}
	panic("FakeAuthService: ListAccountsFunc not set")
}

func (f *FakeAuthService) AddAccount(ctx context.Context, userID string, cfg auth.AccountConfig) (auth.AccountSummary, error) {
	if f.AddAccountFunc != nil {
		return f.AddAccountFunc(userID, cfg)
	}
	panic("FakeAuthService: AddAccountFunc not set")
}

func (f *FakeAuthService) AddAccountByAddress(ctx context.Context, userID, email, password string) (auth.AccountSummary, error) {
	if f.AddAccountByAddressFunc != nil {
		return f.AddAccountByAddressFunc(userID, email, password)
	}
	panic("FakeAuthService: AddAccountByAddressFunc not set")
}

func (f *FakeAuthService) RemoveAccount(ctx context.Context, userID string, accountID string) error {
	if f.RemoveAccountFunc != nil {
		return f.RemoveAccountFunc(userID, accountID)
	}
	panic("FakeAuthService: RemoveAccountFunc not set")
}

func (f *FakeAuthService) UpdateCredentials(ctx context.Context, userID string, accountID string, cfg auth.AccountConfig) error {
	if f.UpdateCredentialsFunc != nil {
		return f.UpdateCredentialsFunc(userID, accountID, cfg)
	}
	panic("FakeAuthService: UpdateCredentialsFunc not set")
}

func (f *FakeAuthService) ChangeMailPassword(ctx context.Context, userID string, accountID string, password string) error {
	panic("FakeAuthService: ChangeMailPassword not set")
}

func (f *FakeAuthService) EnrollTwoFactor(ctx context.Context, userID string, _ auth.TwoFactorProof) (auth.TwoFactorEnrollment, error) {
	if f.EnrollTwoFactorFunc != nil {
		return f.EnrollTwoFactorFunc(userID)
	}
	panic("FakeAuthService: EnrollTwoFactorFunc not set")
}

func (f *FakeAuthService) VerifyTwoFactor(ctx context.Context, userID string, code string) ([]string, error) {
	if f.VerifyTwoFactorFunc != nil {
		return f.VerifyTwoFactorFunc(userID, code)
	}
	panic("FakeAuthService: VerifyTwoFactorFunc not set")
}

func (f *FakeAuthService) RecoveryAddress(ctx context.Context, userID string) (auth.RecoveryAddressState, error) {
	if f.RecoveryAddressFunc != nil {
		return f.RecoveryAddressFunc(userID)
	}
	panic("FakeAuthService: RecoveryAddressFunc not set")
}

func (f *FakeAuthService) ChangeRecoveryAddress(ctx context.Context, userID string, proof auth.TwoFactorProof, address string) error {
	if f.ChangeRecoveryAddressFunc != nil {
		return f.ChangeRecoveryAddressFunc(userID, proof, address)
	}
	panic("FakeAuthService: ChangeRecoveryAddressFunc not set")
}

func (f *FakeAuthService) ConfirmRecoveryAddress(ctx context.Context, token string, _ auth.TwoFactorProof) error {
	if f.ConfirmRecoveryAddressFunc != nil {
		return f.ConfirmRecoveryAddressFunc(token)
	}
	panic("FakeAuthService: ConfirmRecoveryAddressFunc not set")
}

func (f *FakeAuthService) PasswordChangedAt(ctx context.Context, userID string) (*time.Time, error) {
	return f.PasswordChangedAtValue, nil
}

func (f *FakeAuthService) PasswordResetAvailable() bool { return f.ResetAvailable }

func (f *FakeAuthService) VerificationOptions(ctx context.Context, userID string, action auth.VerifyAction) (auth.VerifyOptions, error) {
	panic("FakeAuthService: VerificationOptions not set")
}

func (f *FakeAuthService) SendVerificationCode(ctx context.Context, userID string, _ netip.Addr) error {
	panic("FakeAuthService: SendVerificationCode not set")
}

func (f *FakeAuthService) Verify(ctx context.Context, userID string, req auth.VerifyRequest) (string, error) {
	if f.VerifyFunc != nil {
		return f.VerifyFunc(userID, req)
	}
	panic("FakeAuthService: Verify not set")
}

func (f *FakeAuthService) VerifyPasskeyOptions(ctx context.Context, userID string, action auth.VerifyAction, origin string) (json.RawMessage, error) {
	if f.VerifyPasskeyOptionsFunc != nil {
		return f.VerifyPasskeyOptionsFunc(userID, action, origin)
	}
	panic("FakeAuthService: VerifyPasskeyOptions not set")
}

func (f *FakeAuthService) WithGrant(ctx context.Context, userID, token string, action auth.VerifyAction, do func(ctx context.Context) error) error {
	if f.WithGrantFunc != nil {
		return f.WithGrantFunc(userID, token, action, do)
	}
	panic("FakeAuthService: WithGrant not set")
}

func (f *FakeAuthService) InvitationsAvailable(ctx context.Context, by auth.Inviter) (bool, error) {
	panic("FakeAuthService: InvitationsAvailable not set")
}

func (f *FakeAuthService) RequireAdministrator(ctx context.Context, userID string) error {
	panic("FakeAuthService: RequireAdministrator not set")
}

func (f *FakeAuthService) TestSystemMail(ctx context.Context, adminID string, mailer auth.SystemMailer) error {
	panic("FakeAuthService: TestSystemMail not set")
}

func (f *FakeAuthService) MailNewVersion(ctx context.Context, version, link string) error {
	panic("FakeAuthService: MailNewVersion not set")
}

func (f *FakeAuthService) LastAdministratorMailbox(ctx context.Context, adminUserID, address string) (bool, error) {
	panic("FakeAuthService: LastAdministratorMailbox not set")
}

func (f *FakeAuthService) CreateInvitation(ctx context.Context, by auth.Inviter, address, recoveryAddress string) (auth.Invitation, error) {
	panic("FakeAuthService: CreateInvitation not set")
}

func (f *FakeAuthService) ListInvitations(ctx context.Context, by auth.Inviter) ([]auth.Invitation, error) {
	panic("FakeAuthService: ListInvitations not set")
}

func (f *FakeAuthService) ResendInvitation(ctx context.Context, by auth.Inviter, id string) error {
	panic("FakeAuthService: ResendInvitation not set")
}

func (f *FakeAuthService) CancelInvitation(ctx context.Context, by auth.Inviter, id string) error {
	panic("FakeAuthService: CancelInvitation not set")
}

func (f *FakeAuthService) BeginHandoff(ctx context.Context, userID string) (string, error) {
	panic("FakeAuthService: BeginHandoff not expected")
}

func (f *FakeAuthService) RedeemHandoff(ctx context.Context, token string, _ netip.Addr) (auth.LoginResult, error) {
	panic("FakeAuthService: RedeemHandoff not expected")
}

func (f *FakeAuthService) AcceptInvitation(ctx context.Context, token, password string, _ netip.Addr) (auth.LoginResult, error) {
	if f.AcceptInvitationFunc != nil {
		return f.AcceptInvitationFunc(token, password)
	}
	panic("FakeAuthService: AcceptInvitationFunc not set")
}

func (f *FakeAuthService) RequestPasswordReset(ctx context.Context, email string, _ netip.Addr) error {
	if f.RequestPasswordResetFunc != nil {
		return f.RequestPasswordResetFunc(email)
	}
	panic("FakeAuthService: RequestPasswordResetFunc not set")
}

func (f *FakeAuthService) ResetPassword(ctx context.Context, req auth.PasswordReset) error {
	if f.ResetPasswordFunc != nil {
		return f.ResetPasswordFunc(req)
	}
	panic("FakeAuthService: ResetPasswordFunc not set")
}

func (f *FakeAuthService) PasswordChangeSupported(ctx context.Context, userID string) (bool, error) {
	if f.PasswordChangeSupportedFunc != nil {
		return f.PasswordChangeSupportedFunc(userID)
	}
	panic("FakeAuthService: PasswordChangeSupportedFunc not set")
}

func (f *FakeAuthService) ChangePassword(ctx context.Context, userID, keepSession string, change auth.PasswordChange) error {
	if f.ChangePasswordFunc != nil {
		return f.ChangePasswordFunc(userID, keepSession, change)
	}
	panic("FakeAuthService: ChangePasswordFunc not set")
}

func (f *FakeAuthService) DisableTwoFactor(ctx context.Context, userID string, _ auth.TwoFactorProof) error {
	if f.DisableTwoFactorFunc != nil {
		return f.DisableTwoFactorFunc(userID)
	}
	panic("FakeAuthService: DisableTwoFactorFunc not set")
}

func (f *FakeAuthService) RegenerateRecoveryCodes(ctx context.Context, userID string, _ auth.TwoFactorProof) ([]string, error) {
	if f.RegenerateRecoveryCodesFunc != nil {
		return f.RegenerateRecoveryCodesFunc(userID)
	}
	panic("FakeAuthService: RegenerateRecoveryCodesFunc not set")
}

func (f *FakeAuthService) AdminDisableTwoFactor(ctx context.Context, adminUserID string, targetUserID string) error {
	if f.AdminDisableTwoFactorFunc != nil {
		return f.AdminDisableTwoFactorFunc(adminUserID, targetUserID)
	}
	panic("FakeAuthService: AdminDisableTwoFactorFunc not set")
}

func (f *FakeAuthService) ListRecoveryActions(ctx context.Context, adminUserID string) ([]auth.RecoveryActionRecord, error) {
	if f.ListRecoveryActionsFunc != nil {
		return f.ListRecoveryActionsFunc(adminUserID)
	}
	panic("FakeAuthService: ListRecoveryActionsFunc not set")
}

func (f *FakeAuthService) MintAccessToken(ctx context.Context, user auth.User) (string, time.Time, error) {
	if f.MintAccessTokenFunc != nil {
		return f.MintAccessTokenFunc(user)
	}
	panic("FakeAuthService: MintAccessTokenFunc not set")
}

func (f *FakeAuthService) EndSessions(ctx context.Context, userID string) error {
	if f.EndSessionsFunc != nil {
		return f.EndSessionsFunc(userID)
	}
	panic("FakeAuthService: EndSessionsFunc not set")
}

func (f *FakeAuthService) ListUsers(ctx context.Context, adminUserID string) ([]auth.UserSummary, error) {
	if f.ListUsersFunc != nil {
		return f.ListUsersFunc(adminUserID)
	}
	panic("FakeAuthService: ListUsersFunc not set")
}

func (f *FakeAuthService) SetAdministrator(ctx context.Context, adminUserID, targetUserID string, administrator bool) (auth.User, error) {
	if f.SetAdministratorFunc != nil {
		return f.SetAdministratorFunc(adminUserID, targetUserID, administrator)
	}
	panic("FakeAuthService: SetAdministratorFunc not set")
}

func (f *FakeAuthService) SendSetPasswordLink(ctx context.Context, adminUserID, mailbox, sendTo string) error {
	panic("FakeAuthService: SendSetPasswordLink not expected")
}

func (f *FakeAuthService) SetPasswordLinksAvailable(mailbox string) bool {
	panic("FakeAuthService: SetPasswordLinksAvailable not expected")
}

func (f *FakeAuthService) SetPasswordLinkAddress(ctx context.Context, token string, clientIP netip.Addr) (string, error) {
	if f.SetPasswordLinkAddressFunc != nil {
		return f.SetPasswordLinkAddressFunc(token, clientIP)
	}
	panic("FakeAuthService: SetPasswordLinkAddressFunc not set")
}

func (f *FakeAuthService) SetPasswordFromLink(ctx context.Context, req auth.SetPassword) error {
	if f.SetPasswordFromLinkFunc != nil {
		return f.SetPasswordFromLinkFunc(req)
	}
	panic("FakeAuthService: SetPasswordFromLinkFunc not set")
}

func (f *FakeAuthService) CompleteTwoFactorPasskey(ctx context.Context, pendingLoginToken string, assertion json.RawMessage, clientIP netip.Addr) (auth.LoginResult, error) {
	if f.CompleteTwoFactorPasskeyFunc != nil {
		return f.CompleteTwoFactorPasskeyFunc(pendingLoginToken, assertion, clientIP)
	}
	panic("FakeAuthService: CompleteTwoFactorPasskeyFunc not set")
}

func (f *FakeAuthService) PasskeysAvailable() bool { return f.PasskeysOn }

func (f *FakeAuthService) SendTwoFactorEmail(ctx context.Context, pendingLoginToken string, clientIP netip.Addr) error {
	if f.SendTwoFactorEmailFunc != nil {
		return f.SendTwoFactorEmailFunc(pendingLoginToken, clientIP)
	}
	panic("FakeAuthService: SendTwoFactorEmailFunc not set")
}

func (f *FakeAuthService) CompleteTwoFactorEmail(ctx context.Context, pendingLoginToken, code string, clientIP netip.Addr) (auth.LoginResult, error) {
	if f.CompleteTwoFactorEmailFunc != nil {
		return f.CompleteTwoFactorEmailFunc(pendingLoginToken, code, clientIP)
	}
	panic("FakeAuthService: CompleteTwoFactorEmailFunc not set")
}

func (f *FakeAuthService) EmailFactorAddress(ctx context.Context, userID, requested string) (string, bool, error) {
	if f.EmailFactorAddressFunc != nil {
		return f.EmailFactorAddressFunc(userID, requested)
	}
	panic("FakeAuthService: EmailFactorAddressFunc not set")
}

func (f *FakeAuthService) AdoptRecoveryAddress(ctx context.Context, userID, address string) error {
	if f.AdoptRecoveryAddressFunc != nil {
		return f.AdoptRecoveryAddressFunc(userID, address)
	}
	panic("FakeAuthService: AdoptRecoveryAddressFunc not set")
}

func (f *FakeAuthService) PasskeyOptions(ctx context.Context, origin string) (auth.PasskeyChallenge, error) {
	if f.PasskeyOptionsFunc != nil {
		return f.PasskeyOptionsFunc(origin)
	}
	panic("FakeAuthService: PasskeyOptionsFunc not set")
}

func (f *FakeAuthService) PasskeyLogin(ctx context.Context, req auth.PasskeyLogin) (auth.LoginResult, error) {
	if f.PasskeyLoginFunc != nil {
		return f.PasskeyLoginFunc(req)
	}
	panic("FakeAuthService: PasskeyLoginFunc not set")
}

func (f *FakeAuthService) SecondFactorAccount(ctx context.Context, userID string) (auth.MailAccount, error) {
	if f.SecondFactorAccountFunc != nil {
		return f.SecondFactorAccountFunc(userID)
	}
	panic("FakeAuthService: SecondFactorAccountFunc not set")
}

func (f *FakeAuthService) SecondFactorSetup(ctx context.Context, userID string) (bool, error) {
	if f.SecondFactorSetupFunc != nil {
		return f.SecondFactorSetupFunc(userID)
	}
	panic("FakeAuthService: SecondFactorSetupFunc not set")
}

func (f *FakeAuthService) SignOutMailbox(ctx context.Context, adminUserID, mailbox string) error {
	if f.SignOutMailboxFunc != nil {
		return f.SignOutMailboxFunc(adminUserID, mailbox)
	}
	panic("FakeAuthService: SignOutMailboxFunc not set")
}

// TokenKey returns a fresh, random 32-byte AES-256 master key, to construct
// a real *auth.TokenSigner for RequireAccessToken (mirroring crypto_test.go's
// testKey, which lives in package auth's tests and so isn't reachable here).
func TokenKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("generate test key: %v", err)
	}
	return key
}

// ErrNotOwned is a stand-in ownership-check failure (this middleware
// doesn't care about a specific error type, only that one occurred).
var ErrNotOwned = &NotOwnedError{}

type NotOwnedError struct{}

func (e *NotOwnedError) Error() string { return "not owned" }

// StoredRules is a configuration with the access rules stored, no bundled
// server.
func StoredRules(t *testing.T, rules []config.AccessRuleInput) *config.Config {
	t.Helper()
	cfg, err := config.Parse(nil)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	stored, err := config.NewAccessRules(rules, false)
	if err != nil {
		t.Fatalf("config.NewAccessRules: %v", err)
	}
	if err := cfg.Apply(config.Overrides{Access: &stored}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return cfg
}

// ParseLists is an evaluator over the stored rules.
func ParseLists(t *testing.T, rules []config.AccessRuleInput) access.Evaluator {
	t.Helper()
	return access.Evaluator{Config: StoredRules(t, rules)}
}

// SignInRule lets match sign in or not; adding stays on.
func SignInRule(match string, signIn bool) config.AccessRuleInput {
	return config.AccessRuleInput{Match: match, SignIn: signIn, AddAccount: true}
}

// SignInOnly lets only matches sign in, less the refuse ones.
func SignInOnly(matches []string, refuse ...string) []config.AccessRuleInput {
	out := []config.AccessRuleInput{SignInRule(config.AccessAll, false)}
	for _, m := range matches {
		out = append(out, SignInRule(m, true))
	}
	for _, m := range refuse {
		out = append(out, SignInRule(m, false))
	}
	return out
}

// EndedSessions records EndSessions calls on a FakeAuthService.
type EndedSessions struct {
	mu    sync.Mutex
	users []string
}

func (e *EndedSessions) Service() *FakeAuthService {
	return &FakeAuthService{EndSessionsFunc: func(userID string) error {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.users = append(e.users, userID)
		return nil
	}}
}

func (e *EndedSessions) Got() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.users...)
}

func AccessTokenFor(t *testing.T, enc *auth.TokenSigner, userID, signIn string) string {
	t.Helper()
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: userID, ExpiresAt: time.Now().Add(auth.AccessTokenTTL), SignIn: signIn})
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}
	return token
}

func AddAccountRequestJSON() string {
	return `{
		"imap": {"host": "mail.example.org", "port": 993, "tlsMode": "tls", "username": "alice@example.org", "secret": "hunter3"},
		"smtp": {"host": "mail.example.org", "port": 587, "tlsMode": "starttls", "username": "alice@example.org", "secret": "smtp-secret"},
		"sieve": null
	}`
}

// APIErrorBody mirrors the shared error body shape (docs/api/errors.md).
type APIErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// SyncBuffer is a bytes.Buffer safe for a log handler and a test to share.
type SyncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *SyncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *SyncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// CaptureLog routes slog's default logger into a buffer for the rest of
// the test.
func CaptureLog(t *testing.T) *SyncBuffer {
	t.Helper()
	buf := &SyncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

func DecodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return got
}

// CanonicalJSON re-encodes a JSON document so two documents compare equal
// whatever their key order or spacing.
func CanonicalJSON(t *testing.T, doc string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatalf("CanonicalJSON(%s): %v", doc, err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("CanonicalJSON(%s): %v", doc, err)
	}
	return string(out)
}

func WantStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, want, rec.Body.String())
	}
}

var _ auth.Service = (*FakeAuthService)(nil)
