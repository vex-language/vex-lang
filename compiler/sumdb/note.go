// Package sumdb is the checksum log: a public, append-only Merkle tree of
// the content hash of every package version, whose signed tree heads let
// clients prove that everyone sees the same hash for a version and that
// the log never rewrites its past.
//
// It holds the signed note format, the tree hashing and proofs, the
// client that `vex get` uses, and a small reference server. The design is
// in docs/design/checksum-log.md.
package sumdb

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The algorithm byte of an Ed25519 key.
const algEd25519 = 1

// The prefix of a signer key, which must stay secret.
const privatePrefix = "PRIVATE+KEY+"

// A key that checks the signatures of one log, parsed from its verifier
// key `name+hash+key`.
type Verifier struct {
	// The name of the log, such as `sum.example.org`.
	Name string
	hash uint32
	key  ed25519.PublicKey
}

// A key that signs the tree heads of one log, parsed from its signer key.
type Signer struct {
	// The name of the log.
	Name string
	hash uint32
	key  ed25519.PrivateKey
}

// Returns the 4-byte id of the key [key] of log [name], which signature
// lines carry so a client can tell which key made them.
func keyHash(name string, key []byte) uint32 {
	h := sha256.New()
	h.Write([]byte(name))
	h.Write([]byte("\n"))
	h.Write(key)
	return binary.BigEndian.Uint32(h.Sum(nil))
}

// Reports whether [name] can name a log: printable, without spaces or `+`.
func validName(name string) bool {
	if name == "" || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if r == '+' || unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// Returns a new key pair for log [name], read from the random source
// [rand]: the signer key, kept secret by whoever runs the log, and the
// verifier key, built into clients.
func GenerateKey(rand io.Reader, name string) (signer, verifier string, err error) {
	if !validName(name) {
		return "", "", fmt.Errorf("'%s' can't name a log: use no spaces or '+'", name)
	}
	pub, priv, err := ed25519.GenerateKey(rand)
	if err != nil {
		return "", "", err
	}
	pubKey := append([]byte{algEd25519}, pub...)
	privKey := append([]byte{algEd25519}, priv.Seed()...)
	h := keyHash(name, pubKey)
	signer = fmt.Sprintf("%s%s+%08x+%s", privatePrefix, name, h, base64.StdEncoding.EncodeToString(privKey))
	verifier = fmt.Sprintf("%s+%08x+%s", name, h, base64.StdEncoding.EncodeToString(pubKey))
	return signer, verifier, nil
}

// Splits a key `name+hash+key` into its parts.
func splitKey(s string) (name string, hash uint32, key []byte, err error) {
	name, rest, ok1 := strings.Cut(s, "+")
	hexHash, b64, ok2 := strings.Cut(rest, "+")
	h, err1 := strconv.ParseUint(hexHash, 16, 32)
	k, err2 := base64.StdEncoding.DecodeString(b64)
	if !ok1 || !ok2 || len(hexHash) != 8 || err1 != nil || err2 != nil || !validName(name) || len(k) == 0 {
		return "", 0, nil, errors.New("malformed key")
	}
	return name, uint32(h), k, nil
}

// Parses a verifier key `name+hash+key`.
func NewVerifier(vkey string) (*Verifier, error) {
	name, h, key, err := splitKey(vkey)
	if err != nil {
		return nil, fmt.Errorf("malformed verifier key %q", vkey)
	}
	if key[0] != algEd25519 || len(key) != 1+ed25519.PublicKeySize || keyHash(name, key) != h {
		return nil, fmt.Errorf("malformed verifier key %q", vkey)
	}
	return &Verifier{Name: name, hash: h, key: ed25519.PublicKey(key[1:])}, nil
}

// Parses a signer key `PRIVATE+KEY+name+hash+key`.
func NewSigner(skey string) (*Signer, error) {
	malformed := errors.New("malformed signer key")
	if !strings.HasPrefix(skey, privatePrefix) {
		return nil, malformed
	}
	name, h, key, err := splitKey(skey[len(privatePrefix):])
	if err != nil || key[0] != algEd25519 || len(key) != 1+ed25519.SeedSize {
		return nil, malformed
	}
	priv := ed25519.NewKeyFromSeed(key[1:])
	pub := append([]byte{algEd25519}, priv.Public().(ed25519.PublicKey)...)
	if keyHash(name, pub) != h {
		return nil, malformed
	}
	return &Signer{Name: name, hash: h, key: priv}, nil
}

// The dash that starts a signature line.
const sigPrefix = "— "

// Returns the signed note for [text], which must end with a newline and
// hold no blank line: the text, a blank line, and one signature line.
func (s *Signer) Sign(text string) ([]byte, error) {
	if !strings.HasSuffix(text, "\n") || strings.Contains(text, "\n\n") || !utf8.ValidString(text) {
		return nil, errors.New("a note's text must end with a newline and hold no blank line")
	}
	sig := make([]byte, 4, 4+ed25519.SignatureSize)
	binary.BigEndian.PutUint32(sig, s.hash)
	sig = append(sig, ed25519.Sign(s.key, []byte(text))...)
	return []byte(text + "\n" + sigPrefix + s.Name + " " + base64.StdEncoding.EncodeToString(sig) + "\n"), nil
}

// Checks the signed note [msg] and returns its text. It needs a valid
// signature by [v]; signatures by other keys are ignored, so a log can
// add cosigners later.
func (v *Verifier) Open(msg []byte) (string, error) {
	i := bytes.LastIndex(msg, []byte("\n\n"))
	if i < 0 || !utf8.Valid(msg) {
		return "", errors.New("malformed signed note")
	}
	text, sigs := string(msg[:i+1]), string(msg[i+2:])
	if strings.Contains(text, "\n\n") || !strings.HasSuffix(sigs, "\n") {
		return "", errors.New("malformed signed note")
	}
	signed := false
	for _, line := range strings.Split(strings.TrimSuffix(sigs, "\n"), "\n") {
		rest, ok := strings.CutPrefix(line, sigPrefix)
		name, b64, ok2 := strings.Cut(rest, " ")
		sig, err := base64.StdEncoding.DecodeString(b64)
		if !ok || !ok2 || err != nil || len(sig) < 5 {
			return "", errors.New("malformed signed note")
		}
		if name != v.Name || binary.BigEndian.Uint32(sig) != v.hash {
			continue
		}
		if !ed25519.Verify(v.key, []byte(text), sig[4:]) {
			return "", fmt.Errorf("invalid signature by %s", v.Name)
		}
		signed = true
	}
	if !signed {
		return "", fmt.Errorf("the note isn't signed by %s", v.Name)
	}
	return text, nil
}
