package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Skerpsh/Ostrich_Nest/internal/protocol"
)

// Handler is what the nest serves to the internet:
//
//	GET /b/<sha256>?e=<expires>&s=<signature>   a file, with a link the server signed
//	GET /nest/v1/check?c=<challenge>            the server's reachability check
//
// It keeps no log of who downloads what: no addresses, no times.
func (n *Node) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/b/{hash}", n.serveBlob)
	mux.HandleFunc("GET /nest/v1/check", n.serveCheck)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, "This is an Ostrich Nest: it serves encrypted files to the Ostrich apps.\n")
	})

	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func (n *Node) serveCheck(w http.ResponseWriter, r *http.Request) {
	challenge := r.URL.Query().Get("c")

	if !protocol.IsChallenge(challenge) {
		http.Error(w, "bad challenge", http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{
		"nest_id":   n.client.id(),
		"protocol":  protocol.Version,
		"signature": protocol.SignCheck(n.client.key, challenge),
	})
}

func (n *Node) serveBlob(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	// The web app downloads with fetch() from its own origin; nothing here
	// depends on cookies or who asks.
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "X-Content-SHA256, Content-Length")

	switch r.Method {
	case http.MethodOptions:
		h.Set("Access-Control-Allow-Methods", "GET, HEAD")
		h.Set("Access-Control-Allow-Headers", "X-Ostrich-Client")
		h.Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet, http.MethodHead:
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	hash := r.PathValue("hash")
	q := r.URL.Query()
	key := n.serverKey.Load()

	if key == nil || !protocol.CheckLink(*key, hash, q.Get("e"), q.Get("s"), time.Now()) {
		http.Error(w, "This download link is not valid or has expired", http.StatusForbidden)
		return
	}

	select {
	case n.slots <- struct{}{}:
		defer func() { <-n.slots }()
	default:
		h.Set("Retry-After", "5")
		http.Error(w, "Busy, try another copy", http.StatusServiceUnavailable)
		return
	}

	f, size, err := n.store.Open(hash)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "Not here", http.StatusNotFound)
		} else {
			http.Error(w, "Cannot read the file", http.StatusInternalServerError)
		}

		return
	}

	defer f.Close()

	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-SHA256", hash)

	if r.Method == http.MethodHead {
		return
	}

	sent, _ := io.Copy(n.limiter.writer(r.Context(), w), f)
	n.countServed(sent)

	if sent == size {
		n.store.Served(hash)
	}
}

// StatusHandler is the operator's status page; serve it only where the
// operator alone can reach it (127.0.0.1 by default).
func (n *Node) StatusHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(n.Status())
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		statusPage.Execute(w, n.Status())
	})

	return securityHeaders(mux)
}

var statusPage = template.Must(template.New("status").Funcs(template.FuncMap{
	"size": formatSize,
	"ago": func(t time.Time) string {
		if t.IsZero() {
			return "never"
		}

		return time.Since(t).Round(time.Second).String() + " ago"
	},
	"title": func(s string) string {
		if s == "" {
			return s
		}

		return strings.ToUpper(s[:1]) + s[1:]
	},
}).Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta http-equiv="refresh" content="10">
<title>Ostrich Nest</title>
<style>
body{font:15px/1.5 system-ui,sans-serif;max-width:40rem;margin:2rem auto;padding:0 1rem;color:#1f2328}
h1{font-size:1.4rem}table{border-collapse:collapse;width:100%}td{padding:.35rem .5rem;border-bottom:1px solid #d0d7de}
td:first-child{color:#59636e;width:45%}.active{color:#1a7f37}.unreachable,.err{color:#cf222e}
@media(prefers-color-scheme:dark){body{background:#0d1117;color:#e6edf3}td{border-color:#30363d}td:first-child{color:#9198a1}}
</style></head><body>
<h1>🪺 Ostrich Nest</h1>
<table>
<tr><td>State</td><td class="{{.State}}">{{title .State}}</td></tr>
<tr><td>Nest id</td><td>{{.NestID}}</td></tr>
<tr><td>Public address</td><td>{{.PublicURL}}</td></tr>
<tr><td>Main server</td><td>{{.Server}}</td></tr>
<tr><td>Last check-in</td><td>{{ago .LastHeartbeat}}</td></tr>
<tr><td>Files stored</td><td>{{.Files}} ({{size .Bytes}} of {{size .MaxDisk}})</td></tr>
<tr><td>Fetching now</td><td>{{.Fetching}}</td></tr>
<tr><td>Downloads served</td><td>{{.Downloads}}</td></tr>
<tr><td>Served since start</td><td>{{size .ServedBytes}}</td></tr>
<tr><td>Version</td><td>{{.Version}}</td></tr>
{{if .LastError}}<tr><td>Last error</td><td class="err">{{.LastError}}</td></tr>{{end}}
</table>
<p>States: <b>checking</b> (registered, the main server has not reached it yet), <b>active</b> (serving),
<b>unreachable</b> (the main server cannot reach the public address), <b>paused</b> (stopping).</p>
</body></html>
`))

func formatSize(b int64) string {
	const unit = 1000
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}

	div, exp := int64(unit), 0
	for v := b / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "kMGTPE"[exp])
}

// rateLimiter shares one rate (bytes per second) between all downloads.
type rateLimiter struct {
	rate   int64
	mu     sync.Mutex
	tokens float64
	last   time.Time
}

func newRateLimiter(rate int64) *rateLimiter {
	return &rateLimiter{rate: rate, tokens: float64(rate), last: time.Now()}
}

// wait blocks until n bytes may be sent.
func (l *rateLimiter) wait(ctx context.Context, n int) error {
	l.mu.Lock()
	now := time.Now()
	l.tokens = min(float64(l.rate), l.tokens+now.Sub(l.last).Seconds()*float64(l.rate))
	l.last = now
	l.tokens -= float64(n)
	debt := l.tokens
	l.mu.Unlock()

	if debt >= 0 {
		return nil
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(-debt / float64(l.rate) * float64(time.Second))):
		return nil
	}
}

type limitedWriter struct {
	ctx context.Context
	l   *rateLimiter
	w   io.Writer
}

func (lw limitedWriter) Write(p []byte) (int, error) {
	written := 0

	for len(p) > 0 {
		chunk := min(len(p), 32*1024)

		if err := lw.l.wait(lw.ctx, chunk); err != nil {
			return written, err
		}

		n, err := lw.w.Write(p[:chunk])
		written += n

		if err != nil {
			return written, err
		}

		p = p[chunk:]
	}

	return written, nil
}

func (l *rateLimiter) writer(ctx context.Context, w io.Writer) io.Writer {
	if l.rate <= 0 {
		return w
	}

	return limitedWriter{ctx: ctx, l: l, w: w}
}
