package gui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoParameterReusedByDefine keeps a := from taking a parameter of
// its function for a new variable: Go gives the parameter the value
// instead, as long as one other name on the left is new. That is how a
// click on a choice of a knob's value once changed the other value:
// "i, end := w.segments(…)" in a function given i, the value it draws.
// A context narrowed by context.WithCancel(ctx) is the one wanted case.
func TestNoParameterReusedByDefine(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fs := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fs, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			var typ *ast.FuncType
			var body *ast.BlockStmt
			switch fn := n.(type) {
			case *ast.FuncDecl:
				typ, body = fn.Type, fn.Body
			case *ast.FuncLit:
				typ, body = fn.Type, fn.Body
			default:
				return true
			}
			if body == nil || typ.Params == nil {
				return true
			}
			params := map[string]bool{}
			for _, field := range typ.Params.List {
				for _, id := range field.Names {
					params[id.Name] = id.Name != "_" && id.Name != "ctx"
				}
			}
			// Only the statements of the body itself: a := in a block
			// within makes a new variable, as it looks.
			for _, st := range body.List {
				as, ok := st.(*ast.AssignStmt)
				if !ok || as.Tok != token.DEFINE {
					continue
				}
				for _, l := range as.Lhs {
					if id, ok := l.(*ast.Ident); ok && params[id.Name] {
						t.Errorf("%s: := gives the parameter %s a new value; write = to mean it, or another name", fs.Position(id.Pos()), id.Name)
					}
				}
			}
			return true
		})
	}
}
