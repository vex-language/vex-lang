package modules

import (
	"bytes"
	"testing"
	"testing/fstest"
)

func TestCompressCOptions(t *testing.T) {
	for _, mod := range []string{"compress", "http"} {
		src := "import \"vex:" + mod + "\"\nfn main() {}\n"
		prog, err := LoadFS(fstest.MapFS{"app.vx": {Data: []byte(src)}}, "app.vx", "app.vx", false)
		if err != nil {
			t.Fatal(err)
		}
		opts := prog.CCOptions().Merged()
		if len(opts.Libraries) != 1 || opts.Libraries[0].Name != "compress" {
			t.Fatalf("vex:%s: libraries %v", mod, opts.Libraries)
		}
		files, err := opts.Libraries[0].Sources()
		if err != nil {
			t.Fatal(err)
		}
		names := map[string][]byte{}
		for _, f := range files {
			names[f.Name] = f.Text
		}
		if files[0].Name != "glue.c" || !bytes.Contains(files[0].Text, []byte(`#include "inflate.c"`)) {
			t.Errorf("vex:%s: the first source is %q", mod, files[0].Name)
		}
		for _, name := range []string{"inflate.c", "deflate.c", "zlib.h", "inflate.h"} {
			if names[name] == nil {
				t.Errorf("vex:%s: no %s among the sources", mod, name)
			}
		}
		if !bytes.HasPrefix(names["inflate.h"], []byte("#ifndef VXZ_GUARD_inflate\n")) {
			t.Errorf("vex:%s: inflate.h has no include guard", mod)
		}
	}
}
