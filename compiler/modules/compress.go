package modules

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"slices"
	"sync"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// The zlib headers without include guards, which the glue's single
// translation unit includes more than once.
var zlibUnguarded = []string{"inffast.h", "inflate.h", "inftrees.h"}

// Returns the C library of `vex:compress`: its glue, which includes
// zlib's sources, compiled as one file.
var compressLibrary = sync.OnceValue(func() cc.Library {
	glue, _ := fs.ReadFile(stdFS, "std/compress/glue.c")
	files := []cc.File{{Name: "glue.c", Text: glue}}
	h := sha256.New()
	h.Write(glue)
	entries, _ := fs.ReadDir(stdFS, "std/compress/zlib")
	for _, e := range entries {
		text, _ := fs.ReadFile(stdFS, "std/compress/zlib/"+e.Name())
		h.Write([]byte(e.Name()))
		h.Write(text)
		if slices.Contains(zlibUnguarded, e.Name()) {
			guard := fmt.Sprintf("VXZ_GUARD_%s", e.Name()[:len(e.Name())-2])
			text = fmt.Appendf(nil, "#ifndef %s\n#define %s\n%s#endif\n", guard, guard, text)
		}
		files = append(files, cc.File{Name: e.Name(), Text: text})
	}
	return cc.Library{
		Name:    "compress",
		Version: hex.EncodeToString(h.Sum(nil)),
		Sources: func() ([]cc.File, error) { return files, nil },
	}
})

// Adds zlib, which `vex:compress` builds on, to [opts].
func addCompress(opts *cc.Options) {
	opts.Libraries = append(opts.Libraries, compressLibrary())
}
