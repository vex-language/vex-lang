package bind

import "testing"

func TestParseCType(t *testing.T) {
	tests := []struct{ in, want string }{
		{"int", "int"},
		{"unsigned", "unsigned int"},
		{"long int", "long"},
		{"unsigned long long", "unsigned long long"},
		{"const char *", "const char *"},
		{"char *const", "char *"},
		{"const char *_Nonnull", "const char *"},
		{"struct point", "struct point"},
		{"const struct point *", "const struct point *"},
		{"t_db **", "t_db **"},
		{"uint8_t[4]", "uint8_t[4]"},
		{"int[2][3]", "int[2][3]"},
		{"int[]", "int[]"},
		{"int (*)(void *, long long)", "int (*)(void *, long long)"},
		{"void (*)(void)", "void (*)(void)"},
		{"int (const char *, ...)", "int (const char *, ...)"},
		{"int ()", "int (void)"},
		{"struct (unnamed struct at a.h:3:9)", "struct (unnamed)"},
		{"_Atomic(int)", "_Atomic(int)"},
		{"void (^)(int)", "void (^)(int)"},
	}
	for _, tt := range tests {
		if got := parseCType(tt.in).String(); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.in, got, tt.want)
		}
	}
	if p := parseCType("int (*)[3]"); p.kind != cPointer || p.elem.kind != cArray || p.elem.n != 3 {
		t.Errorf("pointer to array: %v", p)
	}
	if a := parseCType("int[2][3]"); a.n != 2 || a.elem.n != 3 {
		t.Errorf("nested arrays: %d %d", a.n, a.elem.n)
	}
	if c := parseCType("const char *"); !c.elem.isConst {
		t.Error("const char * lost its const")
	}
}

func TestCaseNames(t *testing.T) {
	tests := []struct{ in, want []string }{
		{[]string{"MODE_READ", "MODE_READ_WRITE"}, []string{"read", "readWrite"}},
		{[]string{"COLOR_RED", "COLOR_GREEN"}, []string{"red", "green"}},
		{[]string{"KIND_IF", "KIND_FOR"}, []string{"if_", "for_"}},
		{[]string{"D_2D", "D_3D"}, []string{"d2d", "d3d"}},
		{[]string{"ONLY_ONE"}, []string{"onlyOne"}},
		{[]string{"kFirstValue", "kSecond"}, []string{"kFirstValue", "kSecond"}},
	}
	for _, tt := range tests {
		got := caseNames(tt.in)
		if len(got) != len(tt.want) {
			t.Fatalf("%v: %v", tt.in, got)
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("%v: got %v, want %v", tt.in, got, tt.want)
				break
			}
		}
	}
	if got := upperCamel("sqlite3_stmt"); got != "Sqlite3Stmt" {
		t.Errorf("upperCamel: %s", got)
	}
}
