package live

import "time"

// Config tunes the live-update Hub; NewHub fills zero fields with the
// defaults.
type Config struct {
	// PollInterval is how often a folder is checked for changes on a
	// server without IDLE.
	PollInterval time.Duration
	// RecoveryWindow is how long events are kept for Last-Event-ID replay.
	RecoveryWindow time.Duration
	// ProbeInterval is how often the account of an open folder is probed
	// for whether its mail server answers.
	ProbeInterval time.Duration
}

// Default values.
const (
	DefaultPollInterval   = 60 * time.Second
	DefaultRecoveryWindow = 10 * time.Minute
	DefaultProbeInterval  = 30 * time.Second
)
