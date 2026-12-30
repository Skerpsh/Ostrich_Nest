// Package protocol is what a nest and the Ostrich main server sign and
// check, byte for byte as the server does (Ostrich_Messenger,
// apps/server/src/nests.ts). See docs/protocol.md.
package protocol

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Version is the protocol version this nest speaks.
const Version = 1

const (
	signedRequest = "ostrich/v1 nest request"
	signedCheck   = "ostrich/v1 nest check"
	signedLink    = "ostrich/v1 nest link"

	// LinkTTL is how long the server makes links last; a link that claims
	// to last much longer is refused, as the server does.
	LinkTTL = 5 * time.Minute
)

var (
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
	signature = regexp.MustCompile(`^[A-Za-z0-9_-]{86}$`)
	challenge = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// IsHash reports whether s is a hex SHA-256, as files are named.
func IsHash(s string) bool { return sha256Hex.MatchString(s) }

// IsChallenge reports whether s is a challenge the server could have sent.
func IsChallenge(s string) bool { return challenge.MatchString(s) }

// RequestMessage is what a nest signs for a request to the server: its
// method, path with query, time and the SHA-256 of its body.
func RequestMessage(method, path string, unix int64, body []byte) []byte {
	sum := sha256.Sum256(body)
	return fmt.Appendf(nil, "%s\x00%s\x00%s\x00%d\x00%s", signedRequest, strings.ToUpper(method), path, unix, hex.EncodeToString(sum[:]))
}

// Authorization is the header a signed request carries; id is "new"
// before the nest is registered.
func Authorization(key ed25519.PrivateKey, id, method, path string, unix int64, body []byte) string {
	sig := ed25519.Sign(key, RequestMessage(method, path, unix, body))
	return fmt.Sprintf("Nest %s.%d.%s", id, unix, base64.RawURLEncoding.EncodeToString(sig))
}

// CheckMessage is what a nest signs to show the server that it answers at
// its address.
func CheckMessage(challenge string) []byte {
	return []byte(signedCheck + "\x00" + challenge)
}

// SignCheck answers the server's reachability check.
func SignCheck(key ed25519.PrivateKey, challenge string) string {
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, CheckMessage(challenge)))
}

// LinkMessage is what the server signs for a link to a file on a nest.
func LinkMessage(hash string, expires int64) []byte {
	return []byte(signedLink + "\x00" + hash + "\x00" + strconv.FormatInt(expires, 10))
}

// CheckLink reports whether a link to the file `hash` is the server's and
// has not expired at `now`.
func CheckLink(serverKey ed25519.PublicKey, hash, expires, sig string, now time.Time) bool {
	e, err := strconv.ParseInt(expires, 10, 64)
	if err != nil || !IsHash(hash) || !signature.MatchString(sig) || len(serverKey) != ed25519.PublicKeySize {
		return false
	}

	unix := now.Unix()

	if e < unix || e > unix+int64(2*LinkTTL/time.Second) {
		return false
	}

	raw, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return false
	}

	return ed25519.Verify(serverKey, LinkMessage(hash, e), raw)
}
