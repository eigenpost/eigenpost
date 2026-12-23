package terminal

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/eigenpost/eigenpost/installer/server/answers"
)

// console asks someone at a terminal.
type console struct {
	in  *bufio.Reader
	out io.Writer
	// hidden reads a line without showing it.
	hidden func() (string, error)
}

// newConsole is nil when nobody is there to answer.
func newConsole() *console {
	in := int(os.Stdin.Fd())
	if !term.IsTerminal(in) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return nil
	}
	return &console{in: bufio.NewReader(os.Stdin), out: os.Stdout, hidden: func() (string, error) {
		// Interrupted, it would leave a terminal that shows nothing that is typed.
		shown, err := term.GetState(in)
		if err != nil {
			return "", err
		}
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		done := make(chan struct{})
		defer func() { signal.Stop(stop); close(done) }()
		go func() {
			select {
			case <-stop:
				if err := term.Restore(in, shown); err != nil {
					fmt.Fprintln(os.Stderr, "eigenpost:", err)
				}
				os.Exit(130)
			case <-done:
			}
		}()
		b, err := term.ReadPassword(in)
		return string(b), err
	}}
}

var errNobody = errors.New("nothing was answered; to go on: eigenpost setup")

func (c *console) line() (string, error) {
	s, err := c.in.ReadString('\n')
	if err != nil {
		fmt.Fprintln(c.out)
		return "", errNobody
	}
	return strings.TrimSpace(s), nil
}

// ask asks until there is an answer. Enter alone takes suggested, if there is one.
func (c *console) ask(question, suggested string) (string, error) {
	for {
		if suggested != "" {
			fmt.Fprintf(c.out, "%s [%s]: ", question, suggested)
		} else {
			fmt.Fprintf(c.out, "%s: ", question)
		}
		s, err := c.line()
		if err != nil {
			return "", err
		}
		if s == "" {
			s = suggested
		}
		if s != "" {
			return s, nil
		}
	}
}

// name is ask for a host or domain name.
func (c *console) name(question, suggested string) (string, error) {
	for {
		typed, err := c.ask(question, suggested)
		if err != nil {
			return "", err
		}
		if name, ok := answers.Name(typed); ok {
			return name, nil
		}
		fmt.Fprintln(c.out, "Not a valid name.")
	}
}

// optional is ask with nothing for an answer too.
func (c *console) optional(question string) (string, error) {
	fmt.Fprintf(c.out, "%s: ", question)
	return c.line()
}

// secret asks for what must not be seen.
func (c *console) secret(question string) (string, error) {
	for {
		fmt.Fprintf(c.out, "%s: ", question)
		s, err := c.hidden()
		fmt.Fprintln(c.out)
		if err != nil {
			return "", errNobody
		}
		if s != "" {
			return s, nil
		}
	}
}

type choice struct {
	value, label string
	// unavailable is why it can't be chosen.
	unavailable string
}

// choose asks for one of choices, the first that can be chosen suggested.
func (c *console) choose(question string, choices []choice) (string, error) {
	fmt.Fprintln(c.out, question)
	suggested := ""
	for i, o := range choices {
		if o.unavailable != "" {
			fmt.Fprintf(c.out, "  -  %s (%s)\n", o.label, o.unavailable)
			continue
		}
		if suggested == "" {
			suggested = strconv.Itoa(i + 1)
		}
		fmt.Fprintf(c.out, "  %d  %s\n", i+1, o.label)
	}
	for {
		s, err := c.ask("Number", suggested)
		if err != nil {
			return "", err
		}
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(choices) && choices[n-1].unavailable == "" {
			return choices[n-1].value, nil
		}
	}
}

// title starts a step.
func (c *console) title(s string) { fmt.Fprintf(c.out, "\n%s\n", s) }
