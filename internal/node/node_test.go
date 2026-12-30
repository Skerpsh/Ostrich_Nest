package node

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Skerpsh/Ostrich_Nest/internal/protocol"
	"github.com/Skerpsh/Ostrich_Nest/internal/store"
)

// fakeServer stands in for the main server: it checks every signature as
// the real one does and hands out one file.
type fakeServer struct {
	t       *testing.T
	key     ed25519.PrivateKey
	file    []byte
	hash    string
	mu      sync.Mutex
	nestKey ed25519.PublicKey
	stored  []string
	beats   int
	drop    []string
}

func (f *fakeServer) verify(r *http.Request, body []byte) string {
	parts := strings.SplitN(strings.TrimPrefix(r.Header.Get("Authorization"), "Nest "), ".", 3)
	if len(parts) != 3 {
		return ""
	}

	unix, _ := strconv.ParseInt(parts[1], 10, 64)
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])

	if !ed25519.Verify(f.nestKey, protocol.RequestMessage(r.Method, r.URL.RequestURI(), unix, body), sig) {
		f.t.Errorf("%s: bad signature", r.URL.Path)
	}

	return parts[0]
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()

	switch r.URL.Path {
	case "/api/blobs/key":
		json.NewEncoder(w).Encode(map[string]string{"alg": "Ed25519", "key": base64.StdEncoding.EncodeToString(f.key.Public().(ed25519.PublicKey))})
	case "/api/nests/register":
		var reg registration
		json.Unmarshal(body, &reg)
		raw, _ := base64.StdEncoding.DecodeString(reg.PublicKey)
		f.nestKey = raw

		if f.verify(r, body) != "new" {
			f.t.Error("register not signed as new")
		}

		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"nest_id": "0b9a3c1e-5d7f-4e2a-8c6b-9f1e2d3c4b5a", "protocol": 1})
	case "/api/nests/heartbeat":
		f.verify(r, body)
		var hb heartbeat
		json.Unmarshal(body, &hb)
		f.beats++
		f.stored = append(f.stored, hb.Stored...)

		answer := work{State: "active", IntervalS: 60, Drop: f.drop}

		if f.beats == 1 {
			answer.Fetch = []assignment{{SHA256: f.hash, Size: int64(len(f.file)), URL: "/api/blobs/the-id?e=1&s=x"}}
		}

		json.NewEncoder(w).Encode(answer)
	case "/api/blobs/the-id":
		w.Write(f.file)
	default:
		http.NotFound(w, r)
	}
}

func TestNest(t *testing.T) {
	file := []byte("an encrypted photo")
	sum := sha256.Sum256(file)
	fake := &fakeServer{t: t, key: ed25519.NewKeyFromSeed(make([]byte, 32)), file: file, hash: hex.EncodeToString(sum[:])}
	main := httptest.NewServer(fake)
	defer main.Close()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_, nestKey, _ := ed25519.GenerateKey(nil)
	n := New(Config{Server: main.URL, PublicURL: "https://nest.example", MaxDisk: 1 << 20, Version: "test", Interval: 50 * time.Millisecond},
		nestKey, st, log.New(io.Discard, "", 0))
	public := httptest.NewServer(n.Handler())
	defer public.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- n.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for !st.Has(fake.hash) || !fake.reported() {
		if time.Now().After(deadline) {
			t.Fatal("the file was not fetched and reported")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// The reachability check.
	resp, err := http.Get(public.URL + "/nest/v1/check?c=00112233445566778899aabbccddeeff")
	if err != nil {
		t.Fatal(err)
	}
	var check struct{ Signature string }
	json.NewDecoder(resp.Body).Decode(&check)
	resp.Body.Close()
	sig, _ := base64.RawURLEncoding.DecodeString(check.Signature)
	if !ed25519.Verify(nestKey.Public().(ed25519.PublicKey), protocol.CheckMessage("00112233445566778899aabbccddeeff"), sig) {
		t.Fatal("the check is not signed by the nest")
	}

	// Serving: only with a link the server signed.
	expires := time.Now().Add(time.Minute).Unix()
	link := func(key ed25519.PrivateKey, hash string) string {
		s := base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, protocol.LinkMessage(hash, expires)))
		return fmt.Sprintf("%s/b/%s?e=%d&s=%s", public.URL, hash, expires, s)
	}

	resp, err = http.Get(link(fake.key, fake.hash))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(got) != string(file) || resp.Header.Get("X-Content-SHA256") != fake.hash ||
		resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("served %d %q %v", resp.StatusCode, got, resp.Header)
	}

	_, other, _ := ed25519.GenerateKey(nil)
	for name, url := range map[string]string{
		"another key":  link(other, fake.hash),
		"another file": strings.Replace(link(fake.key, strings.Repeat("0", 64)), strings.Repeat("0", 64), fake.hash, 1),
		"no signature": public.URL + "/b/" + fake.hash,
	} {
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}

	if s := n.Status(); s.Downloads != 1 || s.ServedBytes != int64(len(file)) || s.State != "active" {
		t.Fatalf("status %+v", s)
	}

	// Told to drop it: it goes.
	fake.mu.Lock()
	fake.drop = []string{fake.hash}
	fake.mu.Unlock()

	for st.Has(fake.hash) {
		if time.Now().After(deadline) {
			t.Fatal("not dropped")
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func (f *fakeServer) reported() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.stored) > 0
}

func TestRateLimiter(t *testing.T) {
	l := newRateLimiter(100_000)
	start := time.Now()
	w := l.writer(context.Background(), io.Discard)

	// 100 kB of budget at once, then 100 kB more at 100 kB/s.
	w.Write(make([]byte, 200_000))

	if took := time.Since(start); took < 900*time.Millisecond || took > 2*time.Second {
		t.Fatalf("took %v", took)
	}
}
