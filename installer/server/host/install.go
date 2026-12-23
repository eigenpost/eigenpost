package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/eigenpost/eigenpost/core/server/hostservice"
	"github.com/eigenpost/eigenpost/core/server/publicaddr"
	"github.com/eigenpost/eigenpost/installer/server/answers"
)

const (
	// pageContainer shows setup's first pages, until the install takes ports 80 and 443 over. engine.sh knows
	// it by EIGENPOST_SETUP_PAGE.
	pageContainer = "eigenpost-setup"
	// tunnelPort is where the page is on this server alone, for an SSH tunnel.
	tunnelPort = "8093"
	// containerUser is the user Eigenpost's containers run as.
	containerUser = 65532
)

// pageDir is the page's own folder: its code and its certificate.
func (h *Host) pageDir() string { return filepath.Join(h.State, "setup") }

// pageNote is how to reach the page, as the operator was told.
func (h *Host) pageNote() string { return filepath.Join(h.State, "setup-page") }

// PageNote is how to reach setup's first pages, "" when they aren't open.
func (h *Host) PageNote() (string, error) {
	b, err := os.ReadFile(h.pageNote())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

// Listening reports whether the root service answers. It is given a moment, as it was only just started.
func Listening() bool {
	for range 25 {
		if c, err := net.Dial("unix", hostservice.Socket); err == nil {
			return c.Close() == nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

// OpenPage opens setup's first pages in the browser and answers how to reach them. The caller holds the lock.
func (h *Host) OpenPage(ctx context.Context, out io.Writer) (string, error) {
	engine, err := containerEngine()
	if err != nil {
		return "", err
	}
	addresses, err := OwnAddresses()
	if err != nil {
		return "", err
	}
	image := os.Getenv("EIGENPOST_INSTALLER_IMAGE")
	if image == "" {
		version, err := BundleVersion(h.Current())
		if err != nil {
			return "", err
		}
		image = "ghcr.io/eigenpost/installer:" + version
	}
	if exec.Command(engine, "image", "inspect", image).Run() != nil {
		fmt.Fprintln(out, "Downloading setup…")
		if b, err := exec.CommandContext(ctx, engine, "pull", "-q", image).CombinedOutput(); err != nil {
			return "", fmt.Errorf("could not download %s: %s", image, strings.TrimSpace(string(b)))
		}
	}
	if err := os.MkdirAll(h.pageDir(), 0o700); err != nil {
		return "", err
	}
	if err := os.Chown(h.pageDir(), containerUser, containerUser); err != nil {
		return "", err
	}
	// An earlier try's, on a server where nothing is installed.
	if err := os.Remove(h.operationFile()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := h.closePage(engine); err != nil {
		return "", err
	}
	taken := portsTaken()
	why := ""
	switch {
	case taken:
		why = "Another web server uses port 80 or 443 here"
	case !publicaddr.Public(addresses[0]):
		why = "This server's own address, " + addresses[0].String() + ", is a private one"
	default:
		fmt.Fprintf(out, "Getting a certificate for %s…\n", addresses[0])
		if why, err = h.runPage(ctx, engine, image, addresses, false, false); err != nil {
			return "", err
		}
	}
	if why != "" {
		// Never plain HTTP over the network: a tunnel brings the page to the operator's own computer.
		problem, err := h.runPage(ctx, engine, image, addresses, true, taken)
		if err != nil {
			return "", err
		}
		if problem != "" {
			return "", errors.New(problem)
		}
	}
	code, err := os.ReadFile(filepath.Join(h.pageDir(), "setup-code"))
	if err != nil {
		return "", err
	}
	path := "/setup?code=" + strings.TrimSpace(string(code))
	note := "Set up Eigenpost in your browser:\n\n  https://" + hostPart(addresses[0]) + path + "\n"
	if why != "" {
		note = fmt.Sprintf(`%s, so setup opens through SSH. On your own computer, run:

  ssh -L %s:127.0.0.1:%s root@%s

Leave it running and open:

  http://localhost:%s%s
`, why, tunnelPort, tunnelPort, addresses[0], tunnelPort, path)
	}
	return note, os.WriteFile(h.pageNote(), []byte(note), 0o600)
}

func hostPart(ip netip.Addr) string {
	if ip.Is6() {
		return "[" + ip.String() + "]"
	}
	return ip.String()
}

// runPage starts the page's container and waits until it can be opened. why says what keeps it from HTTPS.
func (h *Host) runPage(ctx context.Context, engine, image string, addresses []netip.Addr, tunnel, taken bool) (why string, err error) {
	args := []string{
		"run", "-d", "--name", pageContainer, "--restart", "unless-stopped",
		"--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"-v", h.pageDir() + ":/data", "-v", filepath.Dir(hostservice.Socket) + ":" + filepath.Dir(hostservice.Socket),
	}
	plainPort := "80"
	if tunnel {
		plainPort = tunnelPort
		args = append(args, "-p", "127.0.0.1:"+tunnelPort+":8080")
	} else {
		args = append(args, "-p", "80:8080", "-p", "443:8443")
	}
	command := []string{image, "preinstall"}
	for _, ip := range addresses {
		command = append(command, "--address", ip.String())
	}
	if !tunnel {
		command = append(command, "--https")
	}
	if taken {
		command = append(command, "--ports-taken")
	}
	// For tests, as the engine's own.
	if directory := os.Getenv("EIGENPOST_ACME_DIRECTORY"); directory != "" {
		command = append(command, "--acme", directory)
	}
	if ca := os.Getenv("EIGENPOST_EXTRA_CA"); ca != "" {
		args = append(args, "-v", ca+":/extra-ca.pem:ro")
		command = append(command, "--extra-ca", "/extra-ca.pem")
	}
	if b, err := exec.CommandContext(ctx, engine, append(args, command...)...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("could not start setup: %s", strings.TrimSpace(string(b)))
	}
	why = "Setup didn't start"
	waiting, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for waiting.Err() == nil {
		status, said, err := ask(waiting, "http://127.0.0.1:"+plainPort+"/ready")
		switch {
		case err == nil && status == http.StatusOK:
			return "", nil
		case err == nil && status == http.StatusInternalServerError:
			return "No certificate could be had for " + addresses[0].String() + " (" + said + ")", h.closePage(engine)
		case err == nil:
			why = "No certificate came for " + addresses[0].String()
		}
		time.Sleep(500 * time.Millisecond)
	}
	return why, errors.Join(ctx.Err(), h.closePage(engine))
}

func ask(ctx context.Context, url string) (status int, said string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1000))
	return res.StatusCode, strings.TrimSpace(string(b)), err
}

// closePage takes the page's container away, if there is one.
func (h *Host) closePage(engine string) error {
	if b, err := exec.Command(engine, "rm", "-f", pageContainer).CombinedOutput(); err != nil && !strings.Contains(strings.ToLower(string(b)), "no such container") {
		return fmt.Errorf("could not close setup's page: %s", strings.TrimSpace(string(b)))
	}
	return nil
}

// ForgetPage removes the page and all it kept, once there is an install or setup goes on in the terminal.
func (h *Host) ForgetPage() error {
	engine, err := containerEngine()
	if err != nil {
		return err
	}
	return errors.Join(h.closePage(engine), os.RemoveAll(h.pageDir()), os.RemoveAll(h.pageNote()))
}

// OwnAddresses are the machine's, the one the internet knows it by first. As in engine.sh: the source
// addresses of the default routes.
func OwnAddresses() ([]netip.Addr, error) {
	var out []netip.Addr
	// Documentation addresses are never contacted; they only pick a route.
	for network, target := range map[string]string{"udp4": "192.0.2.1:9", "udp6": "[2001:db8::1]:9"} {
		c, err := net.Dial(network, target)
		if err != nil {
			continue // no route: the machine has no address of that family
		}
		if a, ok := c.LocalAddr().(*net.UDPAddr); ok {
			ip := a.AddrPort().Addr().Unmap().WithZone("")
			if ip.Is4() {
				out = append([]netip.Addr{ip}, out...)
			} else if publicaddr.Public(ip) {
				out = append(out, ip)
			}
		}
		c.Close()
	}
	if len(out) == 0 {
		return nil, errors.New("this server has no address on the internet; set Eigenpost up with: eigenpost setup")
	}
	return out, nil
}

// OtherWebServer reports whether a web server that isn't setup's own page has port 80 or 443. Ask it only of a
// server without an install, whose services have them too.
func (h *Host) OtherWebServer() (bool, error) {
	engine, err := containerEngine()
	if err != nil {
		return false, err
	}
	// It has both, unless it is open for a tunnel only.
	if b, err := exec.Command(engine, "port", pageContainer, "8443").Output(); err == nil && len(b) > 0 {
		return false, nil
	}
	return portsTaken(), nil
}

// portsTaken reports whether something already listens on port 80 or 443.
func portsTaken() bool {
	for _, port := range []string{":80", ":443"} {
		l, err := net.Listen("tcp", port)
		if err != nil {
			return true
		}
		l.Close()
	}
	return false
}

// ErrInstalled means there is an install, and answers from the browser are for a new one only.
var ErrInstalled = errors.New("Eigenpost is installed already; to change it on the server: eigenpost setup")

// Installable is an error unless a may be installed: on a server without an install, or again with the same
// names after an install from the browser failed.
func (h *Host) Installable(a answers.Answers) error {
	installed, err := h.Installed()
	if err != nil || !installed {
		return err
	}
	op, err := h.LastOperation()
	if err != nil {
		return err
	}
	if op == nil || op.Kind != "install" || op.State != Failed {
		return ErrInstalled
	}
	for name, want := range map[string]string{
		"EIGENPOST_DOMAIN": a.Domain, "EIGENPOST_MAIL_HOST": a.MailHost,
		"EIGENPOST_WEBMAIL_HOST": a.WebmailHost,
	} {
		if kept, err := h.Setting(name); err != nil {
			return err
		} else if kept != want {
			return ErrInstalled
		}
	}
	// One of several, where more were added.
	hosts, err := h.Setting("EIGENPOST_ADMIN_HOSTS")
	if err != nil {
		return err
	}
	if !slices.Contains(strings.Split(hosts, ","), a.AdminHost) {
		return ErrInstalled
	}
	return nil
}

// Answers are those the install in Dir was made with, the DNS provider left out, and the admin app's host when
// it was taken off.
func (h *Host) Answers() (answers.Answers, error) {
	var a answers.Answers
	hosts := ""
	for name, value := range map[string]*string{
		"EIGENPOST_DOMAIN": &a.Domain, "EIGENPOST_MAIL_HOST": &a.MailHost, "EIGENPOST_WEBMAIL_HOST": &a.WebmailHost,
		"EIGENPOST_ADMIN_HOSTS": &hosts, "EIGENPOST_PUBLIC_IP": &a.PublicIP,
	} {
		var err error
		if *value, err = h.Setting(name); err != nil {
			return a, err
		}
	}
	profiles, err := h.Setting("COMPOSE_PROFILES")
	if err != nil {
		return a, err
	}
	if profiles == "" || slices.Contains(strings.Split(profiles, ","), "admin") {
		a.AdminHost, _, _ = strings.Cut(hosts, ",")
	}
	a.Kind = answers.KindMail
	if a.WebmailHost != "" {
		a.Kind = answers.KindWebmail
	}
	return a, nil
}

// Install installs Eigenpost as a says, which has been checked, with more of the engine's options after its
// own. The caller holds the lock.
func (h *Host) Install(a answers.Answers, out io.Writer, more ...string) error {
	version, err := BundleVersion(h.Current())
	if err != nil {
		return err
	}
	return h.operate(Operation{Kind: "install", To: version}, func(step func(string)) error {
		options, env := a.Engine()
		options = append(options, more...)
		// The code the browser has opens the setup that goes on at the admin app's address. Without the page
		// setup makes its own.
		code, err := os.ReadFile(filepath.Join(h.pageDir(), "setup-code"))
		if err == nil {
			env = append(env, "EIGENPOST_SETUP_PAGE="+pageContainer, "EIGENPOST_SETUP_CODE="+strings.TrimSpace(string(code)))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		installed, err := h.Installed()
		if err != nil {
			return err
		}
		// One that failed keeps what it had: its own services may have the ports by now.
		if a.Kind == answers.KindWebmail && !installed {
			if taken, err := h.OtherWebServer(); err != nil {
				return err
			} else if taken {
				options = append(options, "--own-proxy")
			}
		}
		if err := h.engineWith(h.Current(), out, step, env, options...); err != nil {
			return err
		}
		return errors.Join(h.KeepDir(), h.ForgetPage())
	})
}
