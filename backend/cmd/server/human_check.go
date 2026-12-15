package main

import (
	"fmt"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/turnstile"
)

// humanCheck checks the operator file's human check: its site key and the
// secret in the environment go together. Either one alone would leave the
// operator thinking the check is on when it isn't, so it stops the start.
// What the admin app stores wins over both (settings.Store.HumanCheck).
func humanCheck(cfg *config.Config, getenv func(string) string) error {
	siteKey, secret := cfg.TurnstileSiteKey(), getenv(turnstile.SecretEnv)
	switch {
	case siteKey != "" && secret == "":
		return fmt.Errorf("turnstile.siteKey is set but %s is not: set both, or neither to turn the human check off", turnstile.SecretEnv)
	case siteKey == "" && secret != "":
		return fmt.Errorf("%s is set but the operator file has no turnstile.siteKey: set both, or neither to turn the human check off", turnstile.SecretEnv)
	}
	return nil
}
