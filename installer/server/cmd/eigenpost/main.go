// Command eigenpost looks after Eigenpost on a server: it sets it up, upgrades it, goes back from an upgrade
// and says how it is. install.sh puts it there; every upgrade brings its own.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/eigenpost/eigenpost/installer/server/host"
)

const usage = `Usage: eigenpost <command>

  status             what runs, and whether there is a newer version
  setup [options]    set Eigenpost up, or add a host or site to it; eigenpost setup --help lists the options
  upgrade            go to the newest version; a failed upgrade undoes itself
  rollback           go back to how the server was before the last upgrade
  add admin          bring the admin app back
  remove admin       take the admin app off this server; its settings stay

Options:
  --yes              don't ask (upgrade, rollback)
  --dir FOLDER       the install's folder (default /opt/eigenpost, or the one used last)
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		// The engine script has said what was wrong itself.
		var engine *exec.ExitError
		if errors.As(err, &engine) {
			os.Exit(engine.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "eigenpost:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || slices.Contains([]string{"help", "-h", "--help"}, args[0]) {
		fmt.Print(usage)
		return nil
	}
	command, args := args[0], args[1:]
	dir, args, err := takeDir(args)
	if err != nil {
		return err
	}
	if command == "setup" && slices.ContainsFunc(args, func(a string) bool { return a == "-h" || a == "--help" }) {
		h, err := host.New(dir)
		if err != nil {
			return err
		}
		return h.Attached("--help")
	}
	if os.Geteuid() != 0 {
		return errors.New("run this as root")
	}
	h, err := host.New(dir)
	if err != nil {
		return err
	}
	if err := h.Supported(); err != nil {
		return err
	}
	switch command {
	case "status":
		if err := none(args); err != nil {
			return err
		}
		return status(h)
	case "setup":
		return setup(h, args)
	case "upgrade":
		yes, err := flag(args, "--yes")
		if err != nil {
			return err
		}
		return upgrade(h, yes)
	case "rollback":
		yes, err := flag(args, "--yes")
		if err != nil {
			return err
		}
		return rollback(h, yes)
	case "add", "remove":
		if !slices.Equal(args, []string{"admin"}) {
			return fmt.Errorf("%s takes admin", command)
		}
		if err := h.SameVersion(); err != nil {
			return err
		}
		return change(h, "--"+command, "admin")
	case "serve":
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer stop()
		return host.Serve(ctx, h, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	case "install":
		// install.sh's: this program is still in the bundle it came in.
		return install(h, args)
	default:
		return fmt.Errorf("no command %s; eigenpost help lists them", command)
	}
}

// takeDir takes --dir out of args.
func takeDir(args []string) (dir string, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		if args[i] != "--dir" {
			rest = append(rest, args[i])
			continue
		}
		i++
		if i == len(args) || args[i] == "" {
			return "", nil, errors.New("--dir needs a folder")
		}
		if dir, err = filepath.Abs(args[i]); err != nil {
			return "", nil, err
		}
	}
	return dir, rest, nil
}

func none(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unknown option %s", args[0])
	}
	return nil
}

// flag reports whether args is the one flag name; anything else in it is an error.
func flag(args []string, name string) (bool, error) {
	if len(args) == 1 && args[0] == name {
		return true, nil
	}
	return false, none(args)
}

func status(h *host.Host) error {
	installed, err := h.Installed()
	if err != nil {
		return err
	}
	if !installed {
		return notInstalled(h)
	}
	version, err := h.Version()
	if err != nil {
		return err
	}
	if version == "" {
		version = "(images of your own)"
	}
	fmt.Printf("Eigenpost %s in %s\n", version, h.Dir)
	var major *host.MajorError
	r, err := h.Upgradable(context.Background())
	switch {
	case err == nil:
		fmt.Printf("Version %s is out: eigenpost upgrade\n", r.Version)
	case errors.Is(err, host.ErrNewest):
		fmt.Println("This is the newest version.")
	case errors.As(err, &major):
		fmt.Println(major)
	default:
		fmt.Println("Newest version unknown:", err)
	}
	op, err := h.LastOperation()
	if err != nil {
		return err
	}
	if op != nil && op.State == host.Running {
		fmt.Printf("Running now: %s (%s)\n", op.Kind, op.Step)
	} else if op != nil && op.State == host.Failed {
		fmt.Printf("The last %s, %s, failed: %s\n", op.Kind, op.Started.Format("2006-01-02 15:04 UTC"), op.Error)
	}
	link, err := h.SetupLink()
	if err != nil {
		return err
	}
	if link != "" {
		fmt.Println("Set up:", link)
	}
	services, err := h.Services()
	if err != nil {
		return err
	}
	fmt.Println()
	table := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	slices.SortFunc(services, func(a, b host.Service) int { return strings.Compare(a.Name, b.Name) })
	for _, s := range services {
		fmt.Fprintf(table, "%s\t%s\n", s.Name, s.State)
	}
	return table.Flush()
}

func notInstalled(h *host.Host) error {
	fmt.Printf("Eigenpost isn't set up in %s.\n", h.Dir)
	op, err := h.LastOperation()
	if err != nil {
		return err
	}
	if op != nil && op.State == host.Failed {
		fmt.Printf("The last %s failed: %s\n", op.Kind, op.Error)
	}
	note, err := h.PageNote()
	if err != nil {
		return err
	}
	if note != "" {
		fmt.Printf("\n%s\nOr here: eigenpost setup\n", note)
		return nil
	}
	fmt.Println("To set it up: eigenpost setup")
	return nil
}

// open opens setup in the browser, or asks here where there is no service to do what the browser says.
func open(h *host.Host) error {
	if !host.Listening() {
		fmt.Println("The eigenpost service isn't running, so setup asks here.")
		return setup(h, nil)
	}
	release, err := h.Lock()
	if err != nil {
		return err
	}
	defer release()
	note, err := h.OpenPage(context.Background(), os.Stdout)
	if err != nil {
		return fmt.Errorf("%w\nTo set Eigenpost up here instead: eigenpost setup", err)
	}
	fmt.Printf("\n%s\nThe link is for one setup. To answer here instead: eigenpost setup\n", note)
	return nil
}

func setup(h *host.Host, args []string) error {
	installed, err := h.Installed()
	if err != nil {
		return err
	}
	// It has the ports an install needs.
	if err := h.ForgetPage(); err != nil {
		return err
	}
	if installed {
		if err := h.SameVersion(); err != nil {
			return err
		}
	}
	return change(h, args...)
}

// change runs the engine script on the operator's terminal, with nothing else at work on the install.
func change(h *host.Host, args ...string) error {
	release, err := h.Lock()
	if err != nil {
		return err
	}
	defer release()
	if err := h.Attached(args...); err != nil {
		return err
	}
	return h.KeepDir()
}

func upgrade(h *host.Host, yes bool) error {
	release, err := h.Lock()
	if err != nil {
		return err
	}
	defer release()
	r, err := h.Upgradable(context.Background())
	var major *host.MajorError
	switch {
	case errors.Is(err, host.ErrNewest):
		fmt.Println("This is the newest version.")
		return nil
	case errors.As(err, &major):
		fmt.Println(major)
		if err := agree(yes, "upgrade"); err != nil {
			return err
		}
		r = major.Release
	case err != nil:
		return err
	}
	if err := h.Upgrade(context.Background(), r, os.Stdout); err != nil {
		return err
	}
	if err := h.KeepDir(); err != nil {
		return err
	}
	return h.StartService()
}

// agree is an error unless yes was given or is typed now.
func agree(yes bool, to string) error {
	if yes {
		return nil
	}
	fmt.Printf("Type yes to %s: ", to)
	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if strings.TrimSpace(answer) != "yes" {
		return errors.New("nothing was changed")
	}
	return nil
}

func rollback(h *host.Host, yes bool) error {
	release, err := h.Lock()
	if err != nil {
		return err
	}
	defer release()
	fmt.Println("This puts the server back as it was before the last upgrade: versions, settings, database and mail.")
	fmt.Println("Mail and changes since then won't be on it; they are kept beside it.")
	if err := agree(yes, "go back"); err != nil {
		return err
	}
	if err := h.Rollback(os.Stdout); err != nil {
		return err
	}
	return h.StartService()
}

// install makes the bundle this program came in the server's and opens its setup: in the browser, or here
// when options answer it beforehand. An install that is there
// is left as it is; one whose command is gone gets it back.
func install(h *host.Host, args []string) error {
	installed, err := h.Installed()
	if err != nil {
		return err
	}
	if installed {
		if _, err := os.Stat(h.Bin); err == nil {
			fmt.Printf("Eigenpost is in %s already. To go on with its setup: eigenpost setup. To upgrade it: eigenpost upgrade\n", h.Dir)
			return nil
		}
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	if program, err = filepath.EvalSymlinks(program); err != nil {
		return err
	}
	if err := h.Activate(filepath.Dir(filepath.Dir(program))); err != nil {
		return err
	}
	// The service works in the same folder.
	if err := h.KeepDir(); err != nil {
		return err
	}
	if err := h.StartService(); err != nil {
		return err
	}
	if installed {
		return status(h)
	}
	if len(args) == 0 {
		return open(h)
	}
	return setup(h, args)
}
