// Package preinstall is the part of the browser setup before anything is installed: what runs, the names,
// their DNS records, and the install itself, which the root service on the server does. It has no database
// and keeps nothing: the setup that goes on at the admin app's address has.
package preinstall

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/brand"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/publicaddr"
	"github.com/eigenpost/eigenpost/core/server/web"
	"github.com/eigenpost/eigenpost/installer/server/setup"
)

const (
	// Data is the folder of the code and the certificate in the container.
	Data = "/data"
	// Socket is the root service's.
	Socket = "/run/eigenpost/eigenpost.sock"
	// ReadyPath answers 200 once the page can be opened, 503 until then and 500 when it never will.
	ReadyPath = "/ready"
	// PlainPort and TLSPort are where it listens in the container.
	PlainPort, TLSPort = "8080", "8443"
)

func answerReady(w http.ResponseWriter, state func() (bool, error)) {
	ready, err := state()
	switch {
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	case !ready:
		http.Error(w, "getting a certificate", http.StatusServiceUnavailable)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

// Run serves the page until it is told to stop. args are the root service's:
//
//	--address IP     one of the server's own addresses; again for more
//	--https          HTTPS at the first address; plain HTTP otherwise, for the server itself only
//	--ports-taken    another web server has ports 80 and 443
//	--acme URL       the certificate authority's directory
//	--extra-ca FILE  more certificate authorities to trust
func Run(args []string, logger *slog.Logger) error {
	flags := flag.NewFlagSet("preinstall", flag.ContinueOnError)
	var addresses []netip.Addr
	flags.Func("address", "", func(v string) error {
		ip, err := netip.ParseAddr(v)
		addresses = append(addresses, ip)
		return err
	})
	https := flags.Bool("https", false, "")
	portsTaken := flags.Bool("ports-taken", false, "")
	directory := flags.String("acme", "https://acme-v02.api.letsencrypt.org/directory", "")
	extraCA := flags.String("extra-ca", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if len(addresses) == 0 {
		return errors.New("no --address")
	}
	client, err := httpClient(*extraCA)
	if err != nil {
		return err
	}
	code, err := setup.KeepCode(Data)
	if err != nil {
		return fmt.Errorf("the setup code: %w", err)
	}
	pages, err := web.Handler(os.Getenv("EIGENPOST_WEB_DIR"))
	if err != nil {
		return fmt.Errorf("the pages: %w", err)
	}
	p := &page{
		code: code, addresses: addresses, portsTaken: *portsTaken, secure: *https,
		private: !publicaddr.Public(addresses[0]),
		limiter: auth.NewLimiter(config.Limit{Attempts: config.DefaultLimitAttempts, Window: config.DefaultLimitWindow}),
		service: newService(Socket), dns: providers{client}, logger: logger,
		session: rand.Text(),
	}
	mux := http.NewServeMux()
	p.routes(mux)
	// Eigenpost's own colours and the browser's language, as every other page of it has them.
	mux.Handle("GET /brand.js", brand.Handler(brand.NewStore(&config.Config{}), ""))
	mux.Handle("/", pages)
	handler := web.SecurityHeaders(mux)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	plain := &http.Server{Addr: ":" + PlainPort, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	servers := []*http.Server{plain}
	failed := make(chan error, 2)
	if *https {
		cert := &certificate{ip: addresses[0], dir: Data, directory: *directory, client: client}
		plain.Handler = http.HandlerFunc(cert.plain)
		secure := &http.Server{
			Addr: ":" + TLSPort, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute,
			TLSConfig: &tls.Config{GetCertificate: cert.forClient, MinVersion: tls.VersionTLS12},
			// Handshakes that fail are anyone's on the internet, every minute.
			ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelDebug),
		}
		servers = append(servers, secure)
		go func() { failed <- secure.ListenAndServeTLS("", "") }()
		go func() {
			ordering, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			cert.get(ordering)
			if _, err := cert.state(); err != nil {
				logger.Error("no certificate for the page", "error", err)
			}
		}()
	} else {
		mux.HandleFunc("GET "+ReadyPath, func(w http.ResponseWriter, _ *http.Request) {
			answerReady(w, func() (bool, error) { return true, nil })
		})
		plain.Handler = handler
	}
	go func() { failed <- plain.ListenAndServe() }()
	logger.Info("setup's first pages are open", "https", *https)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	closing, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var errs []error
	for _, s := range servers {
		errs = append(errs, s.Shutdown(closing))
	}
	return errors.Join(errs...)
}

func httpClient(extraCA string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if extraCA != "" {
		roots, err := x509.SystemCertPool()
		if err != nil {
			return nil, err
		}
		b, err := os.ReadFile(extraCA)
		if err != nil {
			return nil, err
		}
		if !roots.AppendCertsFromPEM(b) {
			return nil, fmt.Errorf("%s holds no certificate", extraCA)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: transport, Timeout: 30 * time.Second}, nil
}

// newService is an HTTP client of the root service, which listens on a socket.
func newService(socket string) *http.Client {
	return &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}}
}
