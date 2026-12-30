// Command ostrich-nest runs an Ostrich Nest: a volunteer node that keeps
// copies of encrypted files of the Ostrich network and serves them to the
// apps. See README.md and docs/protocol.md.
//
//	ostrich-nest run    [flags]   join the network and serve (the default)
//	ostrich-nest leave  [flags]   leave the network for good and delete the files
//	ostrich-nest version
//
// Every flag can also be set in the environment: --max-disk is
// NEST_MAX_DISK, and so on.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"github.com/Skerpsh/Ostrich_Nest/internal/node"
	"github.com/Skerpsh/Ostrich_Nest/internal/store"
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

const defaultServer = "https://ostrich-messenger.online"

type options struct {
	server, publicURL, dataDir, listen, status   string
	maxDisk, maxRate                             string
	tlsCert, tlsKey, acmeDomain, acmeEmail, join string
	maxConcurrent                                int
	interval                                     time.Duration
}

func main() {
	logger := log.New(os.Stderr, "", log.LstdFlags)
	args := os.Args[1:]
	command := "run"

	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}

	if command == "version" {
		fmt.Println("ostrich-nest", version)
		return
	}

	if command != "run" && command != "leave" {
		fmt.Fprintf(os.Stderr, "unknown command %q: use run, leave or version\n", command)
		os.Exit(2)
	}

	opts, err := parseFlags(command, args)
	if err != nil {
		os.Exit(2)
	}

	if err := start(command, opts, logger); err != nil {
		logger.Fatal(err)
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}

	return fallback
}

func parseFlags(command string, args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("ostrich-nest "+command, flag.ContinueOnError)

	fs.StringVar(&o.server, "server", env("NEST_SERVER", defaultServer), "the Ostrich main server")
	fs.StringVar(&o.publicURL, "public-url", env("NEST_PUBLIC_URL", ""), "where the apps reach this nest, e.g. https://nest.example.org (required)")
	fs.StringVar(&o.dataDir, "data", env("NEST_DATA", "data"), "where the nest keeps its key, index and files")
	fs.StringVar(&o.listen, "listen", env("NEST_LISTEN", ""), "address to serve on (default :443 with --acme-domain or a certificate, else :8080 behind a reverse proxy)")
	fs.StringVar(&o.status, "status", env("NEST_STATUS", "127.0.0.1:8090"), "address of the status page for you (empty: none)")
	fs.StringVar(&o.maxDisk, "max-disk", env("NEST_MAX_DISK", "10GB"), "most disk space for files, e.g. 50GB")
	fs.StringVar(&o.maxRate, "max-rate", env("NEST_MAX_RATE", "0"), "most upload bandwidth per second, e.g. 5MB (0: no limit)")
	fs.IntVar(&o.maxConcurrent, "max-downloads", 64, "most downloads served at once")
	fs.StringVar(&o.tlsCert, "tls-cert", env("NEST_TLS_CERT", ""), "TLS certificate file (with --tls-key)")
	fs.StringVar(&o.tlsKey, "tls-key", env("NEST_TLS_KEY", ""), "TLS key file")
	fs.StringVar(&o.acmeDomain, "acme-domain", env("NEST_ACME_DOMAIN", ""), "get a certificate for this domain from Let's Encrypt (needs port 443)")
	fs.StringVar(&o.acmeEmail, "acme-email", env("NEST_ACME_EMAIL", ""), "email for Let's Encrypt notices (optional)")
	fs.StringVar(&o.join, "join-token", env("NEST_JOIN_TOKEN", ""), "invitation, if the server takes only nests it invited")
	fs.DurationVar(&o.interval, "heartbeat", 0, "check in sooner than the server asks (for tests)")

	if err := fs.Parse(args); err != nil {
		return o, err
	}

	return o, nil
}

func parseSize(s string) (int64, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	units := []struct {
		suffix string
		mult   int64
	}{{"TB", 1e12}, {"GB", 1e9}, {"MB", 1e6}, {"KB", 1e3}, {"B", 1}}

	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			n, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, u.suffix)), 64)
			if err != nil || n < 0 {
				return 0, fmt.Errorf("not a size: %q", s)
			}

			return int64(n * float64(u.mult)), nil
		}
	}

	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("not a size: %q", s)
	}

	return n, nil
}

// loadKey reads the nest's Ed25519 key, or makes one the first time. The
// key is the nest's identity: keep it with its files.
func loadKey(dir string) (ed25519.PrivateKey, error) {
	path := filepath.Join(dir, "nest.key")

	if seed, err := os.ReadFile(path); err == nil {
		if len(seed) != ed25519.SeedSize {
			return nil, fmt.Errorf("%s is not a nest key", path)
		}

		return ed25519.NewKeyFromSeed(seed), nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}

	if err := os.WriteFile(path, seed, 0o600); err != nil {
		return nil, err
	}

	return ed25519.NewKeyFromSeed(seed), nil
}

func checkURL(name, value string, needHTTPS bool) (string, error) {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("--%s must be an address like https://host", name)
	}

	if needHTTPS && u.Scheme != "https" {
		fmt.Fprintf(os.Stderr, "warning: --%s is not https: the apps will not use this nest\n", name)
	}

	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("--%s must have no path", name)
	}

	return u.Scheme + "://" + u.Host, nil
}

func start(command string, o options, logger *log.Logger) error {
	server, err := checkURL("server", o.server, false)
	if err != nil {
		return err
	}

	if o.publicURL == "" && o.acmeDomain != "" {
		o.publicURL = "https://" + o.acmeDomain
	}

	if o.publicURL == "" {
		return errors.New("--public-url is required: where the apps reach this nest, e.g. https://nest.example.org")
	}

	public, err := checkURL("public-url", o.publicURL, true)
	if err != nil {
		return err
	}

	maxDisk, err := parseSize(o.maxDisk)
	if err != nil {
		return fmt.Errorf("--max-disk: %w", err)
	}

	maxRate, err := parseSize(o.maxRate)
	if err != nil {
		return fmt.Errorf("--max-rate: %w", err)
	}

	if err := os.MkdirAll(o.dataDir, 0o700); err != nil {
		return err
	}

	key, err := loadKey(o.dataDir)
	if err != nil {
		return err
	}

	st, err := store.Open(o.dataDir)
	if err != nil {
		return err
	}

	defer st.Close()

	n := node.New(node.Config{
		Server:        server,
		PublicURL:     public,
		MaxDisk:       maxDisk,
		MaxRate:       maxRate,
		MaxConcurrent: o.maxConcurrent,
		JoinToken:     o.join,
		Version:       version,
		Interval:      o.interval,
	}, key, st, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if command == "leave" {
		if err := n.Leave(ctx); err != nil {
			return fmt.Errorf("leaving: %w", err)
		}

		if err := st.Wipe(); err != nil {
			return err
		}

		logger.Printf("left the network; the files are deleted (the key stays in %s)", o.dataDir)

		return nil
	}

	srv, ln, err := listen(o, logger)
	if err != nil {
		return err
	}

	srv.Handler = n.Handler()
	srv.ReadHeaderTimeout = 10 * time.Second
	srv.IdleTimeout = 2 * time.Minute
	// No log of requests, and none of TLS handshakes from strangers.
	srv.ErrorLog = log.New(discard{}, "", 0)

	go func() {
		var err error
		if srv.TLSConfig != nil {
			err = srv.ServeTLS(ln, "", "")
		} else {
			err = srv.Serve(ln)
		}

		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Printf("serving: %v", err)
			stop()
		}
	}()

	logger.Printf("serving on %s as %s", ln.Addr(), public)

	if o.status != "" {
		statusSrv := &http.Server{Addr: o.status, Handler: n.StatusHandler(), ReadHeaderTimeout: 10 * time.Second}

		go func() {
			if err := statusSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Printf("status page: %v", err)
			}
		}()

		defer statusSrv.Close()
		logger.Printf("status page: http://%s/", o.status)
	}

	runErr := n.Run(ctx)

	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)

	return runErr
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// listen opens the public port: plain HTTP (behind a reverse proxy), with
// the operator's certificate, or with one from Let's Encrypt.
func listen(o options, logger *log.Logger) (*http.Server, net.Listener, error) {
	srv := &http.Server{}
	addr := o.listen

	switch {
	case o.acmeDomain != "":
		m := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(o.acmeDomain),
			Cache:      autocert.DirCache(filepath.Join(o.dataDir, "acme")),
			Email:      o.acmeEmail,
		}
		srv.TLSConfig = m.TLSConfig()
		addr = orDefault(addr, ":443")
	case o.tlsCert != "" || o.tlsKey != "":
		cert, err := tls.LoadX509KeyPair(o.tlsCert, o.tlsKey)
		if err != nil {
			return nil, nil, fmt.Errorf("loading the certificate: %w", err)
		}

		srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		addr = orDefault(addr, ":443")
	default:
		addr = orDefault(addr, ":8080")
		logger.Printf("no certificate given: serving plain HTTP, for a reverse proxy that adds TLS")
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}

	return srv, ln, nil
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}

	return v
}
