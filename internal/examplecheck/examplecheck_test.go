package examplecheck

import (
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// unassertedExamples returns "file:Name" for every Example function in
// the *_test.go files of dir that has neither an // Output: directive nor
// a comment saying why no output is asserted.
func unassertedExamples(t testing.TB, dirs []string) []string {
	t.Helper()
	var out []string
	for _, dir := range dirs {
		fset := token.NewFileSet()
		matches, _ := filepath.Glob(filepath.Join(dir, "*_test.go"))
		for _, path := range matches {
			f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			for _, ex := range doc.Examples(f) {
				if ex.Output != "" || ex.EmptyOutput {
					continue
				}
				if explainsNoOutput(f, fset, ex.Name) {
					continue
				}
				out = append(out, filepath.ToSlash(path)+":Example"+ex.Name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// explainsNoOutput reports whether the example's doc comment or body
// comments mention that no output is asserted.
func explainsNoOutput(f *ast.File, fset *token.FileSet, name string) bool {
	fn := "Example" + name
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Name.Name != fn {
			continue
		}
		var text strings.Builder
		if fd.Doc != nil {
			text.WriteString(fd.Doc.Text())
		}
		for _, cg := range f.Comments {
			if cg.Pos() >= fd.Pos() && cg.End() <= fd.End() {
				text.WriteString(cg.Text())
			}
		}
		s := strings.ToLower(text.String())
		// Any comment that talks about the output counts as the stated reason
		// (the accepted form is ExampleRequestStore in internal/store).
		return strings.Contains(s, "output")
	}
	return false
}

func packageDirs(t testing.TB) []string {
	t.Helper()
	root := filepath.Join("..", "..")
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return dirs
}

// TestEveryExampleAssertsOrExplains fails when an Example function has
// neither an // Output: (or // Unordered output:) directive nor a comment
// stating why its output is not asserted. Without one of them `go test`
// only compiles the example and never runs it.
func TestEveryExampleAssertsOrExplains(t *testing.T) {
	bad := unassertedExamples(t, packageDirs(t))
	for _, b := range bad {
		t.Errorf("%s has no // Output: directive and no comment explaining why output is not asserted", b)
	}
}
