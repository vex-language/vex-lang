package modules

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"sync"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Returns the C library of `vex:sqlite`: its glue, which includes SQLite's
// amalgamation, kept compressed in the standard library and unpacked only
// when the build cache has no object for the build.
var sqliteLibrary = sync.OnceValue(func() cc.Library {
	glue, _ := fs.ReadFile(stdFS, "std/sqlite/glue.c")
	packed, _ := fs.ReadFile(stdFS, "std/sqlite/sqlite3.c.gz")
	h := sha256.New()
	h.Write(glue)
	h.Write(packed)
	return cc.Library{
		Name:    "sqlite",
		Version: hex.EncodeToString(h.Sum(nil)),
		Sources: func() ([]cc.File, error) {
			r, err := gzip.NewReader(bytes.NewReader(packed))
			if err != nil {
				return nil, fmt.Errorf("unpacking SQLite: %w", err)
			}
			text, err := io.ReadAll(r)
			if err != nil {
				return nil, fmt.Errorf("unpacking SQLite: %w", err)
			}
			return []cc.File{{Name: "glue.c", Text: glue}, {Name: "sqlite3.c", Text: text}}, nil
		},
	}
})

// Adds SQLite, which `vex:sqlite` builds on, to [opts].
func addSqlite(opts *cc.Options) {
	opts.Libraries = append(opts.Libraries, sqliteLibrary())
}
