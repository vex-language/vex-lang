package sumdb

import (
	"errors"
	"strings"
	"unicode"
)

// Returns the record the log keeps for version [version] of the package
// [key]: one line with the key, the version and the content hash.
func FormatRecord(key, version, hash string) (string, error) {
	for _, f := range []string{key, version, hash} {
		if !validField(f) {
			return "", errors.New("a record's key, version and hash must be printable and hold no spaces")
		}
	}
	return key + " " + version + " " + hash + "\n", nil
}

// Splits a record written by [FormatRecord].
func parseRecord(rec string) (key, version, hash string, err error) {
	fields := strings.Split(strings.TrimSuffix(rec, "\n"), " ")
	if !strings.HasSuffix(rec, "\n") || len(fields) != 3 {
		return "", "", "", errors.New("malformed record")
	}
	for _, f := range fields {
		if !validField(f) {
			return "", "", "", errors.New("malformed record")
		}
	}
	return fields[0], fields[1], fields[2], nil
}

func validField(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
