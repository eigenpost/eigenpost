package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runCmd runs the config command against path and returns the exit code and
// both outputs.
func runCmd(t *testing.T, path string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := RunCommand(append([]string{"--file", path}, args...), &out, &errOut, "")
	return code, out.String(), errOut.String()
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "eigenpost.yaml")
	if err := os.WriteFile(p, []byte(body), 0o640); err != nil {
		t.Fatal(err)
	}
	return p
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mustLoad(t *testing.T, path string) *Config {
	t.Helper()
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load after edit: %v\n%s", err, readFile(t, path))
	}
	return c
}

const commented = `# Operator configuration.
# Second header line.

# Who may sign in.
signin:
  allow: ["example.com"] # the main domain
  block: ["bob@example.com"]

# Mail servers.
servers:
  - domains: ["example.com", "example.org"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}

# Proxies.
trustProxy: ["172.16.0.0/12"]
`

func TestEditKeepsCommentsAndOrder(t *testing.T) {
	p := writeConfig(t, commented)
	code, out, errOut := runCmd(t, p, "server-remove", "Example.ORG")
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if want := "Removed example.org from servers[0] (imap mail.example.com).\n"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	got := readFile(t, p)
	want := strings.Replace(commented, `["example.com", "example.org"]`, `["example.com"]`, 1)
	if got != want {
		t.Errorf("file after edit:\n%s\nwant:\n%s", got, want)
	}
	if _, ok := mustLoad(t, p).ServerFor("example.org"); ok {
		t.Error("example.org still has a server")
	}
}

func TestEditKeepsModeAndLeavesNoTempFiles(t *testing.T) {
	p := writeConfig(t, commented)
	if code, _, errOut := runCmd(t, p, "server-remove", "example.org"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", info.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("directory holds %q, want only the config file", names)
	}
}

func TestEditInvalidRefusedFileUnchanged(t *testing.T) {
	p := writeConfig(t, commented)
	for _, args := range [][]string{
		{"server-remove", "alice@example.com"},
		{"server-remove", "not valid"},
		{"server-remove"},
		// The list commands are gone: access is set on the admin app's Access page.
		{"domain-add", "example.org"},
		{"allow", "signin", "example.org"},
		{"frobnicate"},
	} {
		code, out, errOut := runCmd(t, p, args...)
		if code == 0 {
			t.Errorf("%q: exit 0, want an error (stdout %q)", args, out)
		}
		if errOut == "" {
			t.Errorf("%q: no error message", args)
		}
		if got := readFile(t, p); got != commented {
			t.Errorf("%q changed the file", args)
		}
	}
}

func TestEditInvalidFileRefused(t *testing.T) {
	bad := commented + "surprise: true\n"
	p := writeConfig(t, bad)
	code, _, errOut := runCmd(t, p, "server-remove", "example.org")
	if code == 0 || !strings.Contains(errOut, "surprise") {
		t.Errorf("code %d, stderr %q; want the validation error", code, errOut)
	}
	if got := readFile(t, p); got != bad {
		t.Errorf("file changed:\n%s", got)
	}

	// An older list key holding the wrong kind of value is refused too.
	scalar := "signin: open\n"
	p = writeConfig(t, scalar)
	if code, _, _ := runCmd(t, p, "server-remove", "example.org"); code == 0 {
		t.Error("signin: <scalar> accepted")
	}
	if got := readFile(t, p); got != scalar {
		t.Errorf("file changed:\n%s", got)
	}
}

func TestEditMissingFileCreatesNothing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none.yaml")
	if code, _, _ := runCmd(t, missing, "server-remove", "example.com"); code == 0 {
		t.Error("server-remove on a missing file exited 0")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("server-remove created the file: %v", err)
	}
}

func TestEditThroughSymlinkKeepsLink(t *testing.T) {
	real := writeConfig(t, commented)
	link := filepath.Join(t.TempDir(), "link.yaml")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if code, _, errOut := runCmd(t, link, "server-remove", "example.org"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if strings.Contains(readFile(t, real), "example.org") {
		t.Error("the link's target was not edited")
	}
}

func TestShow(t *testing.T) {
	p := writeConfig(t, commented)
	code, out, errOut := runCmd(t, p, "show")
	if code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	want := "File: " + p + `

servers:
  example.com, example.org
default: none
turnstile: none
`
	if out != want {
		t.Errorf("show:\n%s\nwant:\n%s", out, want)
	}

	if code, _, errOut := runCmd(t, filepath.Join(t.TempDir(), "none.yaml"), "show"); code == 0 || errOut == "" {
		t.Error("show on a missing file succeeded")
	}
}

func TestCommandNeedsAFile(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := RunCommand([]string{"show"}, &out, &errOut, ""); code != exitUsage {
		t.Errorf("code %d, want %d", code, exitUsage)
	}
	if !strings.Contains(errOut.String(), "EIGENPOST_CONFIG") {
		t.Errorf("stderr %q", errOut.String())
	}
	// EIGENPOST_CONFIG is used without --file.
	p := writeConfig(t, commented)
	out.Reset()
	if code := RunCommand([]string{"show"}, &out, &errOut, p); code != 0 || !strings.Contains(out.String(), "example.org") {
		t.Errorf("code %d, stdout %q", code, out.String())
	}
}

// chownCall is one call to the chown seam.
type chownCall struct {
	name     string
	uid, gid int
}

// fakeOwnerSeams replaces geteuid and chown for one test. chown records its
// calls and returns err.
func fakeOwnerSeams(t *testing.T, euid int, err error) *[]chownCall {
	t.Helper()
	var calls []chownCall
	oldEuid, oldChown := geteuid, chown
	geteuid = func() int { return euid }
	chown = func(name string, uid, gid int) error {
		calls = append(calls, chownCall{name, uid, gid})
		return err
	}
	t.Cleanup(func() { geteuid, chown = oldEuid, oldChown })
	return &calls
}

func ownerOfPath(t *testing.T, path string) fileOwner {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	o, ok := ownerOf(info)
	if !ok {
		t.Skip("no file owners on this platform")
	}
	return o
}

func TestEditNotRootKeepsOwnerWithoutChown(t *testing.T) {
	calls := fakeOwnerSeams(t, 1000, nil)
	p := writeConfig(t, commented)
	before := ownerOfPath(t, p)
	if code, _, errOut := runCmd(t, p, "server-remove", "example.org"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	if len(*calls) != 0 {
		t.Errorf("chown called as non-root: %+v", *calls)
	}
	if after := ownerOfPath(t, p); after != before {
		t.Errorf("owner %+v, want %+v", after, before)
	}
}

func TestEditAsRootChownsToOriginalOwner(t *testing.T) {
	calls := fakeOwnerSeams(t, 0, nil)
	p := writeConfig(t, commented)
	want := ownerOfPath(t, p)
	if code, _, errOut := runCmd(t, p, "server-remove", "example.org"); code != 0 {
		t.Fatalf("stderr %q", errOut)
	}
	if len(*calls) != 1 {
		t.Fatalf("chown calls %+v, want one", *calls)
	}
	c := (*calls)[0]
	if c.uid != want.uid || c.gid != want.gid {
		t.Errorf("chown to %d:%d, want %d:%d", c.uid, c.gid, want.uid, want.gid)
	}
	if filepath.Dir(c.name) != filepath.Dir(p) || c.name == p {
		t.Errorf("chown on %q, want the temp file next to %q", c.name, p)
	}
}

func TestEditAsRootChownFailureLeavesFile(t *testing.T) {
	fakeOwnerSeams(t, 0, os.ErrPermission)
	p := writeConfig(t, commented)
	code, _, errOut := runCmd(t, p, "server-remove", "example.org")
	if code == 0 || !strings.Contains(errOut, "permission denied") {
		t.Errorf("code %d, stderr %q; want the chown error", code, errOut)
	}
	if got := readFile(t, p); got != commented {
		t.Errorf("file changed:\n%s", got)
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("directory holds %d entries, want only the config file", len(entries))
	}
}

const carriedServers = `# Mail servers.
servers:
  # The old host, carried over.
  - domains: ["example.com", "example.org"] # both moved together
    imap: {host: "old.example.net", port: 993, tls: "tls"}
    smtp: {host: "old.example.net", port: 465, tls: "tls"}

  # The partner's own server.
  - domains:
      - example.com
    imap: {host: "partner.example.net", port: 993, tls: "tls"}
    smtp: {host: "partner.example.net", port: 465, tls: "tls"}
  - domains: ["*.example.com"]
    imap: {host: "sub.example.net", port: 993, tls: "tls"}
    smtp: {host: "sub.example.net", port: 465, tls: "tls"}

# Proxies.
trustProxy: ["172.16.0.0/12"]
`

func TestServerRemove(t *testing.T) {
	p := writeConfig(t, carriedServers)
	code, out, errOut := runCmd(t, p, "server-remove", "Example.COM")
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	want := "Removed example.com from servers[0] (imap old.example.net).\n" +
		"Removed servers[1] (imap partner.example.net): example.com was its only domain.\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	// The emptied entry goes with its comment; the rest of the file stays as it was.
	wantFile := `# Mail servers.
servers:
  # The old host, carried over.
  - domains: ["example.org"] # both moved together
    imap: {host: "old.example.net", port: 993, tls: "tls"}
    smtp: {host: "old.example.net", port: 465, tls: "tls"}
  - domains: ["*.example.com"]
    imap: {host: "sub.example.net", port: 993, tls: "tls"}
    smtp: {host: "sub.example.net", port: 465, tls: "tls"}

# Proxies.
trustProxy: ["172.16.0.0/12"]
`
	if got := readFile(t, p); got != wantFile {
		t.Errorf("file after edit:\n%s\nwant:\n%s", got, wantFile)
	}
	c := mustLoad(t, p)
	if s, ok := c.ServerFor("example.com"); ok {
		t.Errorf("example.com still routed to %+v", s.IMAP)
	}
	if s, ok := c.ServerFor("example.org"); !ok || s.IMAP.Host != "old.example.net" {
		t.Errorf("example.org = %+v, %v", s.IMAP, ok)
	}
}

func TestServerRemoveNotListed(t *testing.T) {
	p := writeConfig(t, carriedServers)
	// Only a listed entry is removed: a wildcard isn't taken apart for one of its domains.
	code, out, _ := runCmd(t, p, "server-remove", "sub.example.com")
	if code != 1 || out != "sub.example.com is not in any servers entry.\n" {
		t.Errorf("code %d, stdout %q", code, out)
	}
	if got := readFile(t, p); got != carriedServers {
		t.Errorf("the file changed:\n%s", got)
	}
	none := writeConfig(t, commented)
	if code, out, _ := runCmd(t, none, "server-remove", "example.net"); code != 1 || !strings.Contains(out, "not in any servers entry") {
		t.Errorf("code %d, stdout %q", code, out)
	}
	for _, args := range [][]string{{"server-remove"}, {"server-remove", "a.example", "b.example"}} {
		if code, _, _ := runCmd(t, p, args...); code != 2 {
			t.Errorf("%q: code %d, want 2", args, code)
		}
	}
	if code, _, errOut := runCmd(t, p, "server-remove", "alice@example.com"); code != 1 || !strings.Contains(errOut, "address") {
		t.Errorf("an address: code %d, stderr %q", code, errOut)
	}
}

func TestServerRemoveStillMatched(t *testing.T) {
	p := writeConfig(t, `servers:
  - domains: ["mail.example.com", "*.example.com"]
    imap: {host: "old.example.net", port: 993, tls: "tls"}
    smtp: {host: "old.example.net", port: 465, tls: "tls"}
`)
	code, out, _ := runCmd(t, p, "server-remove", "mail.example.com")
	want := "Removed mail.example.com from servers[0] (imap old.example.net).\n" +
		"mail.example.com still matches *.example.com in servers[0].\n"
	if code != 0 || out != want {
		t.Errorf("code %d, stdout %q, want %q", code, out, want)
	}
}

func TestServerRemoveLastEntry(t *testing.T) {
	p := writeConfig(t, `signin:
  allow: ["example.com"]
servers:
  - domains: ["example.com"]
    imap: {host: "old.example.net", port: 993, tls: "tls"}
    smtp: {host: "old.example.net", port: 465, tls: "tls"}
`)
	if code, _, errOut := runCmd(t, p, "server-remove", "example.com"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if got, want := readFile(t, p), "signin:\n  allow: [\"example.com\"]\nservers: []\n"; got != want {
		t.Errorf("file = %q, want %q", got, want)
	}
	if _, ok := mustLoad(t, p).ServerFor("example.com"); ok {
		t.Error("example.com still has a server")
	}
}
