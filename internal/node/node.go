// Package node is a running nest: it registers with the main server, sends
// heartbeats, fetches the files it is given, drops the ones it is told to,
// and serves them to the apps through links the server signed.
package node

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Skerpsh/Ostrich_Nest/internal/store"
)

// Config is what the operator sets (cmd/ostrich-nest).
type Config struct {
	// The main server, e.g. https://ostrich-messenger.online.
	Server string
	// Where the apps reach this nest: https://host[:port], no path.
	PublicURL string
	// Most bytes of files to keep.
	MaxDisk int64
	// Most bytes per second to serve, all downloads together (0: no limit).
	MaxRate int64
	// Most downloads served at once.
	MaxConcurrent int
	// The invitation, if the server takes only nests it invited.
	JoinToken string
	Version   string
	// Lets the heartbeat come sooner than the server asks (tests).
	Interval time.Duration
}

// Node is a running nest.
type Node struct {
	cfg    Config
	store  *store.Store
	client *client
	log    *log.Logger

	serverKey atomic.Pointer[ed25519.PublicKey]
	limiter   *rateLimiter
	slots     chan struct{}

	mu          sync.Mutex
	stored      []string
	failed      []string
	dropped     []string
	servedBytes int64
	servedCount int64
	fetching    map[string]bool
	status      Status

	wake chan struct{}
}

// Status is what the status page shows.
type Status struct {
	NestID        string    `json:"nest_id"`
	State         string    `json:"state"`
	LastHeartbeat time.Time `json:"last_heartbeat"`
	LastError     string    `json:"last_error,omitempty"`
	Files         int64     `json:"files"`
	Bytes         int64     `json:"bytes"`
	MaxDisk       int64     `json:"max_disk"`
	Downloads     int64     `json:"downloads"`
	ServedBytes   int64     `json:"served_bytes"`
	Fetching      int       `json:"fetching"`
	Server        string    `json:"server"`
	PublicURL     string    `json:"public_url"`
	Version       string    `json:"version"`
}

// New makes a nest from its key, its store and the operator's settings.
func New(cfg Config, key ed25519.PrivateKey, st *store.Store, logger *log.Logger) *Node {
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 64
	}

	return &Node{
		cfg:   cfg,
		store: st,
		log:   logger,
		client: &client{
			server:  cfg.Server,
			key:     key,
			join:    cfg.JoinToken,
			http:    &http.Client{},
			version: cfg.Version,
		},
		limiter:  newRateLimiter(cfg.MaxRate),
		slots:    make(chan struct{}, cfg.MaxConcurrent),
		fetching: map[string]bool{},
		wake:     make(chan struct{}, 1),
		status:   Status{State: "starting", Server: cfg.Server, PublicURL: cfg.PublicURL, MaxDisk: cfg.MaxDisk, Version: cfg.Version},
	}
}

// Status returns what the nest is doing.
func (n *Node) Status() Status {
	st, _ := n.store.Stats()

	n.mu.Lock()
	defer n.mu.Unlock()

	s := n.status
	s.NestID = n.client.id()
	s.Files, s.Bytes, s.Downloads = st.Files, st.Bytes, st.Served
	s.Fetching = len(n.fetching)

	return s
}

func (n *Node) setError(err error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if err == nil {
		n.status.LastError = ""
	} else {
		n.status.LastError = err.Error()
	}
}

// Run registers the nest and works until ctx ends; then it tells the
// server it is stopping. The HTTP server (Handler) must already be
// listening: the server checks it before giving any work.
func (n *Node) Run(ctx context.Context) error {
	if err := n.refreshKey(ctx); err != nil {
		return fmt.Errorf("getting the server's key: %w", err)
	}

	if err := n.client.register(ctx, n.cfg.PublicURL, n.cfg.MaxDisk); err != nil {
		return fmt.Errorf("registering: %w", err)
	}

	n.log.Printf("registered as nest %s at %s", n.client.id(), n.cfg.PublicURL)

	go n.keyLoop(ctx)

	first := true
	interval := time.Minute

	for {
		w, err := n.beat(ctx, first, false)

		switch {
		case err == nil:
			first = false
			n.setError(nil)
			n.apply(ctx, w)

			if w.IntervalS > 0 {
				interval = time.Duration(w.IntervalS) * time.Second
			}
		case ctx.Err() != nil:
		default:
			n.setError(err)
			n.log.Printf("heartbeat: %v", err)

			// Known to the server no more (it left, or was removed):
			// register again.
			var apiErr *apiError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
				if err := n.client.register(ctx, n.cfg.PublicURL, n.cfg.MaxDisk); err == nil {
					first = true
				}
			}
		}

		if n.cfg.Interval > 0 && n.cfg.Interval < interval {
			interval = n.cfg.Interval
		}

		select {
		case <-ctx.Done():
			stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if _, err := n.beat(stop, false, true); err != nil {
				n.log.Printf("telling the server we stop: %v", err)
			}

			return nil
		case <-time.After(interval):
		case <-n.wake:
		}
	}
}

// Leave tells the server the nest leaves for good, so its files are given
// to other nests.
func (n *Node) Leave(ctx context.Context) error {
	if err := n.client.register(ctx, n.cfg.PublicURL, n.cfg.MaxDisk); err != nil {
		return err
	}

	return n.client.leave(ctx)
}

// beat sends a heartbeat with what happened since the last one; what it
// reports is kept for the next one if it fails.
func (n *Node) beat(ctx context.Context, full, stopping bool) (work, error) {
	st, err := n.store.Stats()
	if err != nil {
		return work{}, err
	}

	n.mu.Lock()
	hb := heartbeat{
		CapacityBytes: n.cfg.MaxDisk,
		UsedBytes:     st.Bytes,
		ServedBytes:   n.servedBytes,
		ServedCount:   n.servedCount,
		Stored:        n.stored,
		Failed:        n.failed,
		Dropped:       n.dropped,
		Stopping:      stopping,
	}
	n.mu.Unlock()

	if full {
		if hb.Inventory, err = n.store.List(); err != nil {
			return work{}, err
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	w, err := n.client.heartbeat(ctx, hb)
	if err != nil {
		return w, err
	}

	n.mu.Lock()
	n.servedBytes -= hb.ServedBytes
	n.servedCount -= hb.ServedCount
	n.stored = n.stored[len(hb.Stored):]
	n.failed = n.failed[len(hb.Failed):]
	n.dropped = n.dropped[len(hb.Dropped):]
	n.status.State = w.State
	n.status.LastHeartbeat = time.Now()
	n.mu.Unlock()

	return w, nil
}

// apply drops what the server says to drop and starts fetching what it
// gives.
func (n *Node) apply(ctx context.Context, w work) {
	for _, hash := range w.Drop {
		if err := n.store.Delete(hash); err != nil {
			n.log.Printf("dropping %s: %v", hash, err)
			continue
		}

		n.mu.Lock()
		n.dropped = append(n.dropped, hash)
		n.mu.Unlock()
	}

	var todo []assignment

	n.mu.Lock()
	for _, a := range w.Fetch {
		if !n.fetching[a.SHA256] {
			n.fetching[a.SHA256] = true
			todo = append(todo, a)
		}
	}
	n.mu.Unlock()

	if len(todo) > 0 {
		go n.fetchAll(ctx, todo)
	}
}

// fetchAll fetches files two at a time, then reports them at once.
func (n *Node) fetchAll(ctx context.Context, todo []assignment) {
	var wg sync.WaitGroup
	queue := make(chan assignment)

	for range 2 {
		wg.Go(func() {
			for a := range queue {
				err := n.fetch(ctx, a)

				n.mu.Lock()
				delete(n.fetching, a.SHA256)

				if err == nil {
					n.stored = append(n.stored, a.SHA256)
				} else if ctx.Err() == nil {
					n.log.Printf("fetching %s: %v", a.SHA256, err)
					n.failed = append(n.failed, a.SHA256)
				}
				n.mu.Unlock()
			}
		})
	}

	for _, a := range todo {
		queue <- a
	}

	close(queue)
	wg.Wait()

	select {
	case n.wake <- struct{}{}:
	default:
	}
}

func (n *Node) fetch(ctx context.Context, a assignment) error {
	if n.store.Has(a.SHA256) {
		return nil
	}

	st, err := n.store.Stats()
	if err != nil {
		return err
	}

	if st.Bytes+a.Size > n.cfg.MaxDisk {
		return errors.New("no room left")
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	body, err := n.client.download(ctx, a.URL)
	if err != nil {
		return err
	}

	defer body.Close()

	return n.store.Put(a.SHA256, a.Size, body)
}

func (n *Node) refreshKey(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	key, err := n.client.linkKey(ctx)
	if err != nil {
		return err
	}

	n.serverKey.Store(&key)

	return nil
}

// keyLoop fetches the server's link key again every hour, in case it
// changes.
func (n *Node) keyLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
			if err := n.refreshKey(ctx); err != nil {
				n.log.Printf("getting the server's key: %v", err)
			}
		}
	}
}

func (n *Node) countServed(bytes int64) {
	n.mu.Lock()
	n.servedBytes += bytes
	n.servedCount++
	n.status.ServedBytes += bytes
	n.mu.Unlock()
}
