package codegen

import (
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/parser"
	"github.com/vex-language/vex-lang/compiler/types"
)

func TestDebugInfo(t *testing.T) {
	src := "struct Cart {\n    items: [int]\n\n    fn add(item: int) {\n        let n = item\n        items.push(n)\n    }\n}\n\nfn main() {\n    var count = 0\n    let bump = fn() { count += 1 }\n    bump()\n    let cart = Cart(items: [])\n    cart.add(2)\n    let names: [string: int] = [:]\n    println(\"{count} {names}\")\n}\n"
	f := diag.NewFile("main.vx", src)
	tree, err := parser.Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	info, err := types.Check(f, tree)
	if err != nil {
		t.Fatal(err)
	}
	var dbg DebugInfo
	c := GenerateWith(info, "main.vx", Options{Traces: true, Debug: &dbg})
	vars := func(cname string) map[string]DebugVar {
		fn := dbg.Funcs[cname]
		if fn == nil {
			t.Fatalf("no function %s in %v", cname, dbg.Funcs)
		}
		out := map[string]DebugVar{}
		for _, v := range fn.Vars {
			out[v.Name] = v
		}
		return out
	}
	if name := dbg.Funcs["m4Cart_add"].Name; name != "Cart.add" {
		t.Errorf("name of m4Cart_add: %s", name)
	}
	add := vars("m4Cart_add")
	if v := add["item"]; v.Expr != "v_item" || !v.Param || v.Type != types.Int {
		t.Errorf("item: %+v", v)
	}
	if v := add["n"]; v.Expr != "v_n" || v.Param || v.Line != 5 {
		t.Errorf("n: %+v", v)
	}
	if v := add["self"]; v.Expr != "self" || !v.Param {
		t.Errorf("self: %+v", v)
	}
	main := vars("fn_main")
	if v := main["count"]; v.Expr != "(*v_count)" || v.Root != "v_count" || v.Line != 11 {
		t.Errorf("boxed count: %+v", v)
	}
	if fn := dbg.Funcs["lam0_1"]; fn == nil || fn.Name != "closure in main" || len(fn.Vars) != 1 || fn.Vars[0].Root != "_env" || !fn.Vars[0].Param {
		t.Errorf("closure: %+v", fn)
	}
	cart := main["cart"]
	fields := DebugFields(cart.Type, cart.Expr)
	if len(fields) != 1 || fields[0].Name != "items" || fields[0].Expr != "(v_cart)->f_items" {
		t.Errorf("fields of cart: %+v", fields)
	}
	if list, elem, ok := DebugList(fields[0].Type, fields[0].Expr); !ok || elem != types.Int || DebugElem(elem, list, 1) != "((int64_t*)((v_cart)->f_items)->data)[1]" {
		t.Errorf("items as a list: %s %v %v", list, elem, ok)
	}
	for _, kept := range []string{"(void *)repr_S4Cart,", "(void *)repr_M_str_int,", "(void *)vx_int_str,"} {
		if !strings.Contains(c, kept) {
			t.Errorf("the C doesn't keep %s", kept)
		}
	}
	if strings.Contains(GenerateWith(info, "main.vx", Options{Traces: true}), "vx_debug_keep") {
		t.Error("a build without debug information keeps the functions that show values")
	}
}
