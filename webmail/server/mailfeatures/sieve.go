package mailfeatures

import (
	"context"
	"errors"

	"github.com/eigenpost/eigenpost/core/server/sieve"
)

// SieveManager is what the Sieve auto-reply needs from ManageSieve: the script
// operations and the server's extensions. *sieve.Pool and *sieve.Client implement it.
type SieveManager interface {
	sieve.Manager
	Extensions(ctx context.Context, cfg sieve.SieveConfig) (sieve.Extensions, error)
}

// SieveAutoReply is the auto-reply as a block Eigenpost owns in the account's
// active Sieve script, so the rest of the script is left as the person or
// another client wrote it.
type SieveAutoReply struct {
	Manager SieveManager
	Config  sieve.SieveConfig
	// From is the address for :from and :addresses, "" to leave them out;
	// asked only when saving.
	From func(ctx context.Context) (string, error)
}

// Get reads the auto-reply from the active script. A server without
// vacation reads as unavailable; no active script, or one without a
// recognised block, as off.
func (s SieveAutoReply) Get(ctx context.Context) (AutoReplyState, error) {
	ext, err := s.Manager.Extensions(ctx, s.Config)
	var unsupported *sieve.ErrUnsupported
	if errors.As(err, &unsupported) || (err == nil && !ext.Has("vacation")) {
		return AutoReplyState{}, nil
	}
	if err != nil {
		return AutoReplyState{}, err
	}
	return s.read(ctx, ext)
}

// Put writes the auto-reply block into the active script, replacing any
// block there; with no active script, into Eigenpost's own, activated.
func (s SieveAutoReply) Put(ctx context.Context, a sieve.AutoReply) (AutoReplyState, error) {
	ext, err := s.Manager.Extensions(ctx, s.Config)
	var unsupported *sieve.ErrUnsupported
	if errors.As(err, &unsupported) || (err == nil && !ext.Has("vacation")) {
		return AutoReplyState{}, ErrUnsupported
	}
	if err != nil {
		return AutoReplyState{}, err
	}
	if (a.Start != "" || a.End != "") && !datesSupported(ext) {
		return AutoReplyState{}, ErrNoDates
	}
	from := ""
	if s.From != nil {
		if from, err = s.From(ctx); err != nil {
			return AutoReplyState{}, err
		}
	}
	block, err := sieve.AutoReplyBlock(a, from)
	if err != nil {
		return AutoReplyState{}, err
	}
	if err := s.save(ctx, block); err != nil {
		return AutoReplyState{}, err
	}
	return s.read(ctx, ext)
}

func (s SieveAutoReply) read(ctx context.Context, ext sieve.Extensions) (AutoReplyState, error) {
	state := AutoReplyState{Available: true, Dates: datesSupported(ext), AutoReply: sieve.AutoReply{Days: defaultDays}}
	scripts, err := s.Manager.ListScripts(ctx, s.Config)
	if err != nil {
		return AutoReplyState{}, err
	}
	active := ""
	for _, script := range scripts {
		if script.Active {
			active = script.Name
			break
		}
	}
	if active == "" {
		return state, nil
	}
	script, err := s.Manager.GetScript(ctx, s.Config, active)
	if err != nil {
		return AutoReplyState{}, err
	}
	if a, ok := sieve.ParseAutoReply(script.Content); ok {
		state.AutoReply = a
	}
	return state, nil
}

// datesSupported reports whether the server can limit the auto-reply to
// dates: currentdate needs "date", its :value match "relational".
func datesSupported(ext sieve.Extensions) bool {
	return ext.Has("date") && ext.Has("relational")
}

// save writes block into the active script, replacing any block there. With
// no active script it writes Eigenpost's own script (keeping anything else
// already in it) and activates it.
func (s SieveAutoReply) save(ctx context.Context, block string) error {
	scripts, err := s.Manager.ListScripts(ctx, s.Config)
	if err != nil {
		return err
	}
	name, exists := "", false
	for _, script := range scripts {
		if script.Active {
			name, exists = script.Name, true
			break
		}
	}
	activate := name == ""
	if activate {
		name = sieve.AutoReplyScriptName
		for _, script := range scripts {
			exists = exists || script.Name == name
		}
	}
	content := ""
	if exists {
		script, err := s.Manager.GetScript(ctx, s.Config, name)
		if err != nil {
			return err
		}
		content = script.Content
	}
	if err := s.Manager.PutScript(ctx, s.Config, name, sieve.InsertAutoReply(content, block)); err != nil {
		return err
	}
	if activate {
		return s.Manager.SetActive(ctx, s.Config, name)
	}
	return nil
}
