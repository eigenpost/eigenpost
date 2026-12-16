// Package release asks GitHub, once a day, whether a newer Eigenpost release is out, so the admin app can
// say so and the administrators are mailed once about it.
package release

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/repeat"
)

// latestURL answers the latest release; prereleases and drafts are never it.
const latestURL = "https://api.github.com/repos/eigenpost/webmail/releases/latest"

const (
	// startDelay lets the server finish starting before the first check.
	startDelay = time.Minute
	every      = 24 * time.Hour
	timeout    = 15 * time.Second
)

// Release is a newer release: its version without "v", and its page.
type Release struct {
	Version string
	URL     string
}

// MailedStore keeps the last version the administrators were mailed about, past restarts.
type MailedStore interface {
	// MailedVersion is "" before the first mail.
	MailedVersion(ctx context.Context) (string, error)
	SetMailedVersion(ctx context.Context, version string) error
}

// Checker checks for a newer release than Running.
type Checker struct {
	// Running is the version this server runs; "" (a development build) never checks.
	Running string
	// On reports whether the administrators want the check; off, nothing is asked.
	On func() bool
	// Mail tells every administrator of rel; nil mails no one. An error means no one got it.
	Mail   func(ctx context.Context, rel Release) error
	Mailed MailedStore
	Logger *slog.Logger

	// url and client are replaced in tests.
	url    string
	client *http.Client

	mu     sync.Mutex
	newest *Release
}

// Run checks after a short delay and then daily, until ctx ends.
func (c *Checker) Run(ctx context.Context) {
	if _, ok := parse(c.Running); !ok {
		return
	}
	wait := startDelay
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		c.Check(ctx)
		wait = every
	}
}

// Available is the newer release the last check found, while the check is on.
func (c *Checker) Available() (Release, bool) {
	if c == nil || !c.On() {
		return Release{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.newest == nil {
		return Release{}, false
	}
	return *c.newest, true
}

// Check asks once and, for a newer release not mailed yet, mails the administrators. A failure is logged and
// left to the next check.
func (c *Checker) Check(ctx context.Context) {
	if !c.On() {
		return
	}
	rel, err := c.latest(ctx)
	if err != nil {
		c.Logger.Warn("could not check for a new Eigenpost version", "error", err)
		return
	}
	running, _ := parse(c.Running)
	got, ok := parse(rel.Version)
	found := ok && newer(got, running)
	c.mu.Lock()
	c.newest = nil
	if found {
		c.newest = &rel
	}
	c.mu.Unlock()
	if !found || c.Mail == nil || c.Mailed == nil {
		return
	}
	mailed, err := c.Mailed.MailedVersion(ctx)
	if err != nil {
		c.Logger.Error("could not read which version the administrators were mailed about", "error", err)
		return
	}
	if mailed == rel.Version {
		return
	}
	if err := c.Mail(ctx, rel); err != nil {
		c.Logger.Error("could not mail the administrators about the new version", "version", rel.Version, "error", err)
		return
	}
	if err := c.Mailed.SetMailedVersion(ctx, rel.Version); err != nil {
		c.Logger.Error("could not keep which version the administrators were mailed about", "version", rel.Version, "error", err)
	}
}

// latest asks GitHub for the latest release, saying nothing about this install but that it is Eigenpost.
func (c *Checker) latest(ctx context.Context) (Release, error) {
	url, client := c.url, c.client
	if url == "" {
		url = latestURL
	}
	if client == nil {
		client = &http.Client{Transport: repeat.Reads(nil), Timeout: timeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Eigenpost")
	resp, err := client.Do(req)
	if err != nil {
		return Release{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Release{}, fmt.Errorf("release: GitHub answered %s", resp.Status)
	}
	var body struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return Release{}, fmt.Errorf("release: read the answer: %w", err)
	}
	// Only a link to GitHub is shown and mailed.
	if !strings.HasPrefix(body.HTMLURL, "https://github.com/") {
		return Release{}, fmt.Errorf("release: unexpected release page %q", body.HTMLURL)
	}
	return Release{Version: strings.TrimPrefix(body.TagName, "v"), URL: body.HTMLURL}, nil
}

// parse reads MAJOR.MINOR.PATCH after an optional "v", ignoring a prerelease or build suffix.
func parse(v string) ([3]int, bool) {
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func newer(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}
