package app

import (
	"log/slog"

	"github.com/eigenpost/eigenpost/core/server/config"
)

// LoadOperatorConfig loads the operator configuration at path (EIGENPOST_CONFIG;
// empty = the open configuration) and logs each start-up warning: open
// sign-in and every limit that is off.
func LoadOperatorConfig(logger *slog.Logger, path string) (*config.Config, error) {
	return loadOwnConfig(logger, path, true)
}

// loadOwnConfig is LoadOperatorConfig for a process that runs the admin, or the
// webmail alone, which must not have the bundled server's administrator password.
func loadOwnConfig(logger *slog.Logger, path string, admin bool) (*config.Config, error) {
	load := config.Load
	if !admin {
		load = config.LoadWebmail
	}
	cfg, err := load(path)
	if err != nil {
		return nil, err
	}
	for _, w := range cfg.Warnings() {
		logger.Warn("operator configuration: "+w, "path", path)
	}
	return cfg, nil
}
