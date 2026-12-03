package codegen

import (
	"testing"

	"github.com/vex-language/vex-lang/compiler/types"
)

// Type ids come from canonical names alone, so they match across builds
// and reloads.
func TestTypeIDsAreStable(t *testing.T) {
	if got, want := typeID("main.Text"), "0x"+fnv("main.Text")+"ULL"; got != want {
		t.Errorf("typeID = %s, want %s", got, want)
	}
	if typeID("") != "0" {
		t.Errorf("an empty name has id %s, want 0", typeID(""))
	}
	l := &types.List{Elem: types.Int}
	if got := canonical(&types.Optional{Elem: l}); got != "[int]?" {
		t.Errorf("canonical = %q", got)
	}
	m := &types.Module{Path: "ui", Name: "ui", Index: 1}
	s := &types.Struct{Name: "ForEach<int, string>", Base: "ForEach", Module: m, Args: []types.Type{types.Int, types.String}}
	if got := canonical(s); got != "ui.ForEach<int, string>" {
		t.Errorf("canonical = %q", got)
	}
	if got := familyName(s); got != "ui.ForEach" {
		t.Errorf("familyName = %q", got)
	}
}

func fnv(s string) string {
	h := uint64(0xcbf29ce484222325)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 0x100000001b3
	}
	const digits = "0123456789abcdef"
	out := make([]byte, 16)
	for i := 15; i >= 0; i-- {
		out[i] = digits[h&15]
		h >>= 4
	}
	return string(out)
}
