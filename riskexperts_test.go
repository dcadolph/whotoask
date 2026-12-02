package main

import (
	"go/ast"
	"go/types"
	"os"
	"path/filepath"
	"testing"
)

// riskPackage is the import path of the package that declares TopicRisk.
const riskPackage = "github.com/dcadolph/whotoask/internal/resolve"

// expertsReaders are the files allowed to read TopicRisk.Experts, the list in
// share order the arithmetic reads. A view lists TopicRisk.People and
// TopicRisk.Declared instead. internal/report/risk.go reads it until the brief
// moves to the people lists.
func expertsReaders(rel string) bool {
	if dir, _ := filepath.Split(rel); dir == "internal/resolve/" {
		return true
	}
	return rel == "internal/report/risk.go" || rel == "cmd/assess.go"
}

// TestOnlyArithmeticReadsRiskExperts fails when a file outside the arithmetic
// reads TopicRisk.Experts. Its order and its cut are by share, so a view that
// prints it ranks people however it then sorts them.
func TestOnlyArithmeticReadsRiskExperts(t *testing.T) {
	t.Parallel()
	root, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	fset, pkgs := loadModule(t)
	found := 0
	for _, p := range pkgs {
		for _, f := range p.files {
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok || !isTopicRiskExperts(p.info, sel) {
					return true
				}
				found++
				pos := fset.Position(sel.Sel.Pos())
				rel, err := filepath.Rel(root, pos.Filename)
				if err != nil {
					t.Fatalf("relative path of %s: %v", pos.Filename, err)
				}
				rel = filepath.ToSlash(rel)
				if !expertsReaders(rel) {
					t.Errorf("%s:%d reads TopicRisk.Experts, the list in share order; "+
						"list TopicRisk.People and TopicRisk.Declared instead", rel, pos.Line)
				}
				return true
			})
		}
	}
	if found == 0 {
		t.Fatal("the scan found no read of TopicRisk.Experts anywhere: the loader is broken")
	}
}

// isTopicRiskExperts reports whether sel selects the Experts field of
// resolve.TopicRisk, through a value or a pointer.
func isTopicRiskExperts(info *types.Info, sel *ast.SelectorExpr) bool {
	field, ok := info.Uses[sel.Sel].(*types.Var)
	if !ok || !field.IsField() || field.Name() != "Experts" {
		return false
	}
	t := info.TypeOf(sel.X)
	if t == nil {
		return false
	}
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := t.(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	return obj.Name() == "TopicRisk" && obj.Pkg() != nil && obj.Pkg().Path() == riskPackage
}
