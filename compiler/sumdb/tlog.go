package sumdb

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
)

// A SHA-256 hash in the Merkle tree.
type Hash [sha256.Size]byte

// Returns the hash in base64, as tree heads write it.
func (h Hash) String() string { return base64.StdEncoding.EncodeToString(h[:]) }

// Returns the hash of the leaf holding record [data], as RFC 6962 defines
// it, with a zero byte in front so a leaf can't pass for an inner node.
func RecordHash(data []byte) Hash {
	h := sha256.New()
	h.Write([]byte{0})
	h.Write(data)
	var out Hash
	h.Sum(out[:0])
	return out
}

// Returns the hash of the inner node over [left] and [right].
func NodeHash(left, right Hash) Hash {
	var buf [1 + 2*sha256.Size]byte
	buf[0] = 1
	copy(buf[1:], left[:])
	copy(buf[1+sha256.Size:], right[:])
	return sha256.Sum256(buf[:])
}

// Returns the largest power of two below [n], which must be at least 2.
func split(n int64) int64 {
	return 1 << (63 - bits.LeadingZeros64(uint64(n-1)))
}

// Returns the root hash of the tree over [leaves], the hashes of its
// records in order.
func TreeHash(leaves []Hash) Hash {
	switch len(leaves) {
	case 0:
		return sha256.Sum256(nil)
	case 1:
		return leaves[0]
	}
	k := split(int64(len(leaves)))
	return NodeHash(TreeHash(leaves[:k]), TreeHash(leaves[k:]))
}

// Returns the hashes that prove record [index] is in the tree over
// [leaves], from the leaf up.
func InclusionProof(leaves []Hash, index int64) ([]Hash, error) {
	if index < 0 || index >= int64(len(leaves)) {
		return nil, fmt.Errorf("record %d isn't in a tree of %d", index, len(leaves))
	}
	var path func(m int64, d []Hash) []Hash
	path = func(m int64, d []Hash) []Hash {
		if len(d) <= 1 {
			return nil
		}
		k := split(int64(len(d)))
		if m < k {
			return append(path(m, d[:k]), TreeHash(d[k:]))
		}
		return append(path(m-k, d[k:]), TreeHash(d[:k]))
	}
	return path(index, leaves), nil
}

// Returns the hashes that prove the tree over the first [old] of
// [leaves] is the start of the tree over all of them.
func ConsistencyProof(leaves []Hash, old int64) ([]Hash, error) {
	n := int64(len(leaves))
	if old < 0 || old > n {
		return nil, fmt.Errorf("a tree of %d can't follow one of %d", n, old)
	}
	if old == 0 || old == n {
		return nil, nil
	}
	var sub func(m int64, d []Hash, whole bool) []Hash
	sub = func(m int64, d []Hash, whole bool) []Hash {
		if m == int64(len(d)) {
			if whole {
				return nil
			}
			return []Hash{TreeHash(d)}
		}
		k := split(int64(len(d)))
		if m <= k {
			return append(sub(m, d[:k], whole), TreeHash(d[k:]))
		}
		return append(sub(m-k, d[k:], false), TreeHash(d[:k]))
	}
	return sub(old, leaves, true), nil
}

var errProof = errors.New("invalid proof")

// Checks that [proof] shows the record with leaf hash [leaf] at [index]
// in the tree of [size] records with root [root].
func CheckInclusion(proof []Hash, size, index int64, leaf, root Hash) error {
	if index < 0 || index >= size {
		return errProof
	}
	fn, sn := index, size-1
	r := leaf
	for _, p := range proof {
		if sn == 0 {
			return errProof
		}
		if fn&1 == 1 || fn == sn {
			r = NodeHash(p, r)
			for fn&1 == 0 && fn != 0 {
				fn >>= 1
				sn >>= 1
			}
		} else {
			r = NodeHash(r, p)
		}
		fn >>= 1
		sn >>= 1
	}
	if sn != 0 || r != root {
		return errProof
	}
	return nil
}

// Checks that [proof] shows the tree of [oldSize] records with root
// [oldRoot] is the start of the tree of [newSize] with root [newRoot].
func CheckConsistency(proof []Hash, oldSize int64, oldRoot Hash, newSize int64, newRoot Hash) error {
	switch {
	case oldSize < 0 || oldSize > newSize:
		return errProof
	case oldSize == newSize:
		if len(proof) != 0 || oldRoot != newRoot {
			return errProof
		}
		return nil
	case oldSize == 0:
		if len(proof) != 0 {
			return errProof
		}
		return nil
	case len(proof) == 0:
		return errProof
	}
	if oldSize&(oldSize-1) == 0 {
		proof = append([]Hash{oldRoot}, proof...)
	}
	fn, sn := oldSize-1, newSize-1
	for fn&1 == 1 {
		fn >>= 1
		sn >>= 1
	}
	fr, sr := proof[0], proof[0]
	for _, c := range proof[1:] {
		if sn == 0 {
			return errProof
		}
		if fn&1 == 1 || fn == sn {
			fr = NodeHash(c, fr)
			sr = NodeHash(c, sr)
			for fn&1 == 0 && fn != 0 {
				fn >>= 1
				sn >>= 1
			}
		} else {
			sr = NodeHash(sr, c)
		}
		fn >>= 1
		sn >>= 1
	}
	if sn != 0 || fr != oldRoot || sr != newRoot {
		return errProof
	}
	return nil
}

// The state of the log at one moment: how many records it holds and the
// root hash over them.
type Tree struct {
	// The name of the log that signed it.
	Origin string
	Size   int64
	Root   Hash
}

// Returns the text of a tree head, which the log signs as a note:
// its name, the number of records and the root hash, one per line.
func (t Tree) Text() string {
	return fmt.Sprintf("%s\n%d\n%s\n", t.Origin, t.Size, t.Root)
}

// Parses the text of a tree head.
func ParseTree(text string) (Tree, error) {
	lines := strings.Split(text, "\n")
	if len(lines) != 4 || lines[3] != "" {
		return Tree{}, errors.New("malformed tree head")
	}
	size, err := strconv.ParseInt(lines[1], 10, 64)
	root, err2 := base64.StdEncoding.DecodeString(lines[2])
	if err != nil || size < 0 || lines[1] != strconv.FormatInt(size, 10) || err2 != nil || len(root) != len(Hash{}) {
		return Tree{}, errors.New("malformed tree head")
	}
	t := Tree{Origin: lines[0], Size: size}
	copy(t.Root[:], root)
	return t, nil
}

// Returns the hashes of a proof, one base64 hash per line, as the log
// serves them.
func formatProof(p []Hash) string {
	var b strings.Builder
	for _, h := range p {
		b.WriteString(h.String())
		b.WriteByte('\n')
	}
	return b.String()
}

// Parses a proof written by [formatProof].
func parseProof(text string) ([]Hash, error) {
	var out []Hash
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if line == "" {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(line)
		if err != nil || len(b) != len(Hash{}) {
			return nil, errors.New("malformed proof")
		}
		var h Hash
		copy(h[:], b)
		out = append(out, h)
	}
	if len(out) > 64 {
		return nil, errors.New("malformed proof")
	}
	return out, nil
}
