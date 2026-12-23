package terminal

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/eigenpost/eigenpost/core/server/dnspub"
	"github.com/eigenpost/eigenpost/installer/server/answers"
	"github.com/eigenpost/eigenpost/installer/server/host"
)

// What setup and status come to.
const (
	stateDone         = "done"
	stateWaiting      = "waiting"
	stateInvalid      = "invalid"
	stateFailed       = "failed"
	stateNotInstalled = "not_installed"
)

// exits are the exit statuses, 0 for the others: a status that was told is a success whatever it says.
var exits = map[string]int{stateFailed: 1, stateInvalid: 2, stateWaiting: 3}

// problem is an option that is missing or can't be.
type problem struct {
	Option  string `json:"option"`
	Message string `json:"message"`
}

// Report is the outcome of setup, and what status says. Its JSON is for scripts and AI agents.
type Report struct {
	State string `json:"state"`
	// Step is where setup waits or failed.
	Step    string `json:"step,omitempty"`
	Message string `json:"message"`
	// Problems are the answers to give or change.
	Problems []problem `json:"problems,omitempty"`
	// Link opens the rest of setup in a browser.
	Link    string `json:"link,omitempty"`
	Webmail string `json:"webmail,omitempty"`
	Admin   string `json:"admin,omitempty"`
	// Records are the DNS records that aren't there yet.
	Records []dnspub.Status `json:"records,omitempty"`
	// ZoneFiles hold every record the mail server needs, to import at the DNS provider.
	ZoneFiles []string `json:"zoneFiles,omitempty"`
	// Forwards are what a web server of the operator's own must pass on.
	Forwards []forward `json:"forwards,omitempty"`
	Checks   []check   `json:"checks,omitempty"`

	Folder    string          `json:"folder,omitempty"`
	Version   string          `json:"version,omitempty"`
	Newest    string          `json:"newest,omitempty"`
	Services  []host.Service  `json:"services,omitempty"`
	Operation *host.Operation `json:"operation,omitempty"`
}

type forward struct {
	Host string `json:"host"`
	To   string `json:"to"`
}

func (r *Report) addresses(a answers.Answers) {
	r.Webmail = "https://" + a.WebHost()
	if a.AdminHost != "" {
		r.Admin = "https://" + a.AdminHost
	}
}

func (r *Report) writeJSON(out io.Writer) error {
	e := json.NewEncoder(out)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	return e.Encode(r)
}

// write says it to a person.
func (r *Report) write(out io.Writer) {
	fmt.Fprintf(out, "\n%s\n", r.Message)
	for _, p := range r.Problems {
		fmt.Fprintf(out, "  %s: %s\n", p.Option, p.Message)
	}
	if r.Link != "" {
		fmt.Fprintf(out, "\n  %s\n", r.Link)
	}
	if r.State == stateDone {
		fmt.Fprintf(out, "\n  Webmail    %s\n", r.Webmail)
		if r.Admin != "" {
			fmt.Fprintf(out, "  Admin app  %s\n", r.Admin)
		}
	}
	if len(r.Forwards) > 0 {
		fmt.Fprintln(out, "\nFor your web server to pass on, with the Host header and X-Forwarded-For:")
		for _, f := range r.Forwards {
			fmt.Fprintf(out, "  https://%s to %s\n", f.Host, f.To)
		}
	}
	r.writeOutside(out)
}

func (r *Report) writeOutside(out io.Writer) {
	writeRecords(out, r.Records)
	if len(r.ZoneFiles) > 0 {
		fmt.Fprintln(out, "\nOr import these at your DNS provider:")
		for _, f := range r.ZoneFiles {
			fmt.Fprintf(out, "  %s\n", f)
		}
	}
	writeChecks(out, r.Checks)
}

func writeRecords(out io.Writer, records []dnspub.Status) {
	if len(records) == 0 {
		return
	}
	fmt.Fprintln(out, "\nDNS records to set:")
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, s := range records {
		now := ""
		if len(s.Found) > 0 {
			now = "  (now " + strings.Join(s.Found, ", ") + ")"
		}
		fmt.Fprintf(table, "  %s\t%s\t%s%s\n", s.Type, s.Name, s.Value, now)
	}
	table.Flush()
}

func writeChecks(out io.Writer, checks []check) {
	if len(checks) == 0 {
		return
	}
	fmt.Fprintln(out, "\nChecks:")
	for _, c := range checks {
		mark := "ok"
		if !c.OK {
			mark = "!!"
		}
		fmt.Fprintf(out, "  %s  %s\n", mark, c.Message)
	}
}
