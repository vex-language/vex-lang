package modules

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// The zlib headers without include guards, which the glue's single
// translation unit includes more than once.
var zlibUnguarded = []string{"inffast.h", "inflate.h", "inftrees.h"}

// Returns the C library of `vex:compress`: its glue, which includes
// zlib's sources, compiled as one file. The sources are kept compressed
// in the standard library and unpacked only when the build cache has no
// object for the build.
var compressLibrary = sync.OnceValue(func() cc.Library {
	glue, _ := fs.ReadFile(stdFS, "std/compress/glue.c")
	h := sha256.New()
	h.Write(glue)
	type packedFile struct {
		name string
		data []byte
	}
	var packed []packedFile
	entries, _ := fs.ReadDir(stdFS, "std/compress/zlib")
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".gz")
		if !ok {
			continue
		}
		data, _ := fs.ReadFile(stdFS, "std/compress/zlib/"+e.Name())
		h.Write([]byte(name))
		h.Write(data)
		packed = append(packed, packedFile{name, data})
	}
	return cc.Library{
		Name:    "compress",
		Version: hex.EncodeToString(h.Sum(nil)),
		Sources: func() ([]cc.File, error) {
			files := []cc.File{{Name: "glue.c", Text: glue}}
			for _, p := range packed {
				r, err := gzip.NewReader(bytes.NewReader(p.data))
				if err != nil {
					return nil, fmt.Errorf("unpacking zlib's %s: %w", p.name, err)
				}
				text, err := io.ReadAll(r)
				if err != nil {
					return nil, fmt.Errorf("unpacking zlib's %s: %w", p.name, err)
				}
				if slices.Contains(zlibUnguarded, p.name) {
					guard := fmt.Sprintf("VXZ_GUARD_%s", strings.TrimSuffix(p.name, ".h"))
					text = fmt.Appendf(nil, "#ifndef %s\n#define %s\n%s#endif\n", guard, guard, text)
				}
				files = append(files, cc.File{Name: p.name, Text: text})
			}
			return files, nil
		},
	}
})

// Adds zlib, which `vex:compress` builds on, to [opts].
func addCompress(opts *cc.Options) {
	opts.Libraries = append(opts.Libraries, compressLibrary())
}
