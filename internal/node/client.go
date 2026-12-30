package node

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Skerpsh/Ostrich_Nest/internal/protocol"
)

// client talks to the main server: every request is signed with the
// nest's key (docs/protocol.md).
type client struct {
	server  string
	key     ed25519.PrivateKey
	idMu    sync.RWMutex
	idValue string
	join    string
	http    *http.Client
	version string
}

func (c *client) id() string {
	c.idMu.RLock()
	defer c.idMu.RUnlock()
	return c.idValue
}

func (c *client) setID(id string) {
	c.idMu.Lock()
	defer c.idMu.Unlock()
	c.idValue = id
}

// apiError is an answer of the server that is not a success.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("the server answered %d: %s", e.Status, e.Message)
	}

	return fmt.Sprintf("the server answered %d", e.Status)
}

func (c *client) post(ctx context.Context, path string, in, out any) error {
	body := []byte("{}")

	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.server+path, bytes.NewReader(body))
	if err != nil {
		return err
	}

	id := c.id()
	if id == "" {
		id = "new"
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", protocol.Authorization(c.key, id, http.MethodPost, path, time.Now().Unix(), body))
	req.Header.Set("User-Agent", "ostrich-nest/"+c.version)

	if c.join != "" {
		req.Header.Set("X-Nest-Join", c.join)
	}

	return c.do(req, out)
}

func (c *client) do(req *http.Request, out any) error {
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}

	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var answer struct {
			Error string `json:"error"`
		}

		_ = json.Unmarshal(data, &answer)

		return &apiError{Status: resp.StatusCode, Message: answer.Error}
	}

	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}

	return nil
}

type registration struct {
	PublicKey     string `json:"public_key"`
	URL           string `json:"url"`
	CapacityBytes int64  `json:"capacity_bytes"`
	Version       string `json:"version"`
}

// register tells the server where the nest is and how much it offers. A
// nest that registers again with the same key keeps its id.
func (c *client) register(ctx context.Context, publicURL string, capacity int64) error {
	var answer struct {
		NestID   string `json:"nest_id"`
		Protocol int    `json:"protocol"`
	}

	c.setID("")

	err := c.post(ctx, "/api/nests/register", registration{
		PublicKey:     base64.StdEncoding.EncodeToString(c.key.Public().(ed25519.PublicKey)),
		URL:           publicURL,
		CapacityBytes: capacity,
		Version:       c.version,
	}, &answer)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			return errors.New("this server does not take nests (Ostrich Nest is off there)")
		}

		return err
	}

	if answer.Protocol != protocol.Version {
		return fmt.Errorf("the server speaks protocol %d, this nest %d: update the nest", answer.Protocol, protocol.Version)
	}

	c.setID(answer.NestID)

	return nil
}

type heartbeat struct {
	CapacityBytes int64    `json:"capacity_bytes"`
	UsedBytes     int64    `json:"used_bytes"`
	ServedBytes   int64    `json:"served_bytes"`
	ServedCount   int64    `json:"served_count"`
	Inventory     []string `json:"inventory,omitempty"`
	Stored        []string `json:"stored,omitempty"`
	Failed        []string `json:"failed,omitempty"`
	Dropped       []string `json:"dropped,omitempty"`
	Stopping      bool     `json:"stopping,omitempty"`
}

type assignment struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	URL    string `json:"url"`
}

type work struct {
	State     string       `json:"state"`
	IntervalS int          `json:"interval_s"`
	Fetch     []assignment `json:"fetch"`
	Drop      []string     `json:"drop"`
}

func (c *client) heartbeat(ctx context.Context, beat heartbeat) (work, error) {
	var w work
	err := c.post(ctx, "/api/nests/heartbeat", beat, &w)
	return w, err
}

func (c *client) leave(ctx context.Context) error {
	return c.post(ctx, "/api/nests/leave", nil, nil)
}

// linkKey is the server's public key for links (GET /api/blobs/key).
func (c *client) linkKey(ctx context.Context) (ed25519.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.server+"/api/blobs/key", nil)
	if err != nil {
		return nil, err
	}

	var answer struct {
		Alg string `json:"alg"`
		Key string `json:"key"`
	}

	if err := c.do(req, &answer); err != nil {
		return nil, err
	}

	raw, err := base64.StdEncoding.DecodeString(answer.Key)
	if err != nil || answer.Alg != "Ed25519" || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("the server's link key is not an Ed25519 key")
	}

	return ed25519.PublicKey(raw), nil
}

// download opens a file the server gave the nest, through its link (a
// path under the server's address).
func (c *client) download(ctx context.Context, path string) (io.ReadCloser, error) {
	if !strings.HasPrefix(path, "/api/blobs/") {
		return nil, errors.New("not a download link of the server")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.server+path, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("User-Agent", "ostrich-nest/"+c.version)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, &apiError{Status: resp.StatusCode}
	}

	return resp.Body, nil
}
