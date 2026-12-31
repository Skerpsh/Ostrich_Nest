package protocol

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// testdata/nests.json is a copy of Ostrich_Messenger's
// shared/test-vectors/nests.json, made by the server's own code: these
// tests show that a nest signs and checks exactly what the server does.
type vectors struct {
	ServerSeed           string `json:"server_seed"`
	ServerPublicKey      string `json:"server_public_key"`
	SHA256               string `json:"sha256"`
	Expires              int64  `json:"expires"`
	LinkMessageHex       string `json:"link_message_hex"`
	LinkSignature        string `json:"link_signature"`
	NestSeed             string `json:"nest_seed"`
	NestPublicKey        string `json:"nest_public_key"`
	NestID               string `json:"nest_id"`
	RequestMethod        string `json:"request_method"`
	RequestPath          string `json:"request_path"`
	RequestTime          int64  `json:"request_time"`
	RequestBody          string `json:"request_body"`
	RequestMessageHex    string `json:"request_message_hex"`
	RequestAuthorization string `json:"request_authorization"`
	CheckChallenge       string `json:"check_challenge"`
	CheckSignature       string `json:"check_signature"`
}

func load(t *testing.T) vectors {
	t.Helper()

	data, err := os.ReadFile("testdata/nests.json")
	if err != nil {
		t.Fatal(err)
	}

	var v vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}

	return v
}

func key(t *testing.T, seed string) ed25519.PrivateKey {
	t.Helper()

	raw, err := base64.StdEncoding.DecodeString(seed)
	if err != nil {
		t.Fatal(err)
	}

	return ed25519.NewKeyFromSeed(raw)
}

func TestVectors(t *testing.T) {
	v := load(t)
	server := key(t, v.ServerSeed)
	nest := key(t, v.NestSeed)

	if got := base64.StdEncoding.EncodeToString(server.Public().(ed25519.PublicKey)); got != v.ServerPublicKey {
		t.Fatalf("server public key %s", got)
	}

	if got := base64.StdEncoding.EncodeToString(nest.Public().(ed25519.PublicKey)); got != v.NestPublicKey {
		t.Fatalf("nest public key %s", got)
	}

	if got := hex.EncodeToString(LinkMessage(v.SHA256, v.Expires)); got != v.LinkMessageHex {
		t.Fatalf("link message %s", got)
	}

	if got := hex.EncodeToString(RequestMessage(v.RequestMethod, v.RequestPath, v.RequestTime, []byte(v.RequestBody))); got != v.RequestMessageHex {
		t.Fatalf("request message %s", got)
	}

	if got := Authorization(nest, v.NestID, v.RequestMethod, v.RequestPath, v.RequestTime, []byte(v.RequestBody)); got != v.RequestAuthorization {
		t.Fatalf("authorization %s", got)
	}

	if got := SignCheck(nest, v.CheckChallenge); got != v.CheckSignature {
		t.Fatalf("check %s", got)
	}

	at := time.Unix(v.Expires-60, 0)
	serverKey := server.Public().(ed25519.PublicKey)
	e := "1798675200"

	if !CheckLink(serverKey, v.SHA256, e, v.LinkSignature, at) {
		t.Fatal("the server's link was refused")
	}
}

func TestCheckLinkRefuses(t *testing.T) {
	v := load(t)
	serverKey := key(t, v.ServerSeed).Public().(ed25519.PublicKey)
	other := ed25519.NewKeyFromSeed(make([]byte, 32)).Public().(ed25519.PublicKey)
	at := time.Unix(v.Expires-60, 0)
	e := "1798675200"
	otherHash := "0000000000000000000000000000000000000000000000000000000000000000"

	cases := map[string]bool{
		"another file":  CheckLink(serverKey, otherHash, e, v.LinkSignature, at),
		"later":         CheckLink(serverKey, v.SHA256, "1798675201", v.LinkSignature, at),
		"another key":   CheckLink(other, v.SHA256, e, v.LinkSignature, at),
		"expired":       CheckLink(serverKey, v.SHA256, e, v.LinkSignature, time.Unix(v.Expires+1, 0)),
		"too long":      CheckLink(serverKey, v.SHA256, e, v.LinkSignature, time.Unix(v.Expires-3600, 0)),
		"no signature":  CheckLink(serverKey, v.SHA256, e, "", at),
		"not a number":  CheckLink(serverKey, v.SHA256, "soon", v.LinkSignature, at),
		"uppercase hex": CheckLink(serverKey, "F35CF5B361B0EAF7B0C02E75808E260E3F379C4745ABE45552BA768E85687749", e, v.LinkSignature, at),
	}

	for name, ok := range cases {
		if ok {
			t.Errorf("%s: accepted", name)
		}
	}
}
