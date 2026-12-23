package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/eigenpost/eigenpost/installer/server/host"
)

// Status says what runs, whether there is a newer version, and what outside this server still needs doing.
func Status(ctx context.Context, h *host.Host, asJSON bool) error {
	r, note, err := status(ctx, h)
	if err != nil {
		return err
	}
	if asJSON {
		return r.writeJSON(os.Stdout)
	}
	r.writeStatus(os.Stdout, note)
	return nil
}

// status is the report, and how to reach setup's first pages while they are open.
func status(ctx context.Context, h *host.Host) (r Report, note string, err error) {
	r.Folder = h.Dir
	installed, err := h.Installed()
	if err != nil {
		return r, "", err
	}
	if r.Operation, err = h.LastOperation(); err != nil {
		return r, "", err
	}
	if !installed {
		r.State, r.Message = stateNotInstalled, fmt.Sprintf("Eigenpost isn't set up in %s.", h.Dir)
		note, err = h.PageNote()
		return r, note, err
	}
	version, err := h.Version()
	if err != nil {
		return r, "", err
	}
	r.Version = version
	var major *host.MajorError
	newest, err := h.Upgradable(ctx)
	switch {
	case err == nil:
		r.Newest = newest.Version
		r.Message = fmt.Sprintf("Version %s is out: eigenpost upgrade", newest.Version)
	case errors.Is(err, host.ErrNewest):
		r.Newest, r.Message = version, "This is the newest version."
	case errors.As(err, &major):
		r.Newest, r.Message = major.Release.Version, major.Error()
	default:
		r.Message = "Newest version unknown: " + err.Error()
	}
	if r.Link, err = h.SetupLink(); err != nil {
		return r, "", err
	}
	switch {
	case r.Operation != nil && r.Operation.State == host.Running:
		r.State = stateWaiting
	case r.Operation != nil && r.Operation.State == host.Failed:
		r.State = stateFailed
	case r.Link != "":
		r.State = stateWaiting
	default:
		r.State = stateDone
	}
	if r.Services, err = h.Services(); err != nil {
		return r, "", err
	}
	slices.SortFunc(r.Services, func(a, b host.Service) int { return strings.Compare(a.Name, b.Name) })
	a, err := h.Answers()
	if err != nil {
		return r, "", err
	}
	r.addresses(a)
	// Halfway, everything outside would look wrong.
	if r.Operation == nil || r.Operation.State != host.Running {
		r.outside(ctx, h, a)
	}
	return r, "", nil
}

func (r *Report) writeStatus(out io.Writer, note string) {
	if r.State == stateNotInstalled {
		fmt.Fprintln(out, r.Message)
		if op := r.Operation; op != nil && op.State == host.Failed {
			fmt.Fprintf(out, "The last %s failed: %s\n", op.Kind, op.Error)
		}
		if note != "" {
			fmt.Fprintf(out, "\n%s\nOr here: eigenpost setup\n", note)
			return
		}
		fmt.Fprintln(out, "To set it up: eigenpost setup")
		return
	}
	version := r.Version
	if version == "" {
		version = "(images of your own)"
	}
	fmt.Fprintf(out, "Eigenpost %s in %s\n%s\n", version, r.Folder, r.Message)
	if op := r.Operation; op != nil && op.State == host.Running {
		fmt.Fprintf(out, "Running now: %s (%s)\n", op.Kind, op.Step)
	} else if op != nil && op.State == host.Failed {
		fmt.Fprintf(out, "The last %s, %s, failed: %s\n", op.Kind, op.Started.Format("2006-01-02 15:04 UTC"), op.Error)
	}
	if r.Link != "" {
		fmt.Fprintln(out, "Set up:", r.Link)
		fmt.Fprintln(out, "Or here: eigenpost setup")
	}
	fmt.Fprintln(out)
	table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	for _, s := range r.Services {
		fmt.Fprintf(table, "%s\t%s\n", s.Name, s.State)
	}
	table.Flush()
	r.writeOutside(out)
}
