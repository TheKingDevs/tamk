package usecase

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The normal log shows only the clean process: preparing,
// compiling code, optimizing, packaging, signing, ready. Internal
// tool names and jargon belong behind -V/--verbose (logger.Debug).
// This scan fails if a tool name leaks back into a normal-level log
// line, a progress label or a direct print. It deliberately does
// not scan error values or the missing-tools guidance: there the
// package names are the exact install command the user must run,
// which is the actionable cause, not backstage detail.
var bannedLogTerms = regexp.MustCompile(`(?i)\b(aapt2|apksigner|zipalign|kotlinc|bundletool|keytool|javac|r8|d8|dex|hmr|sdk)\b|android\.jar|r8\.json|aes-256`)

func TestNormalLogHasNoToolNames(t *testing.T) {
	roots := []string{"../../cmd", "../../internal", "../../pkg"}
	fset := token.NewFileSet()
	for _, root := range roots {
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") ||
				strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, parseErr := parser.ParseFile(fset, path, nil, 0)
			if parseErr != nil {
				return parseErr
			}
			ast.Inspect(file, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, _ := sel.X.(*ast.Ident)
				if pkg == nil {
					// Method calls on a spinner or the build use
					// case: their label is the first argument.
					switch sel.Sel.Name {
					case "DoneMsg", "FailMsg", "executeWithLoading":
						checkLogLiteral(t, fset, path, call, 0)
					}
					return true
				}
				switch {
				case pkg.Name == "logger" && sel.Sel.Name != "Debug":
					// Info, Step, Success, Warn, Error: the
					// message is the first argument. Debug is
					// the verbose-only detail and may name tools.
					checkLogLiteral(t, fset, path, call, 0)
				case pkg.Name == "progress" &&
					(sel.Sel.Name == "Run" || sel.Sel.Name == "RunBytes" || sel.Sel.Name == "Start"):
					checkLogLiteral(t, fset, path, call, 1)
				case pkg.Name == "fmt" && strings.HasPrefix(sel.Sel.Name, "Print"):
					checkLogLiteral(t, fset, path, call, 0)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("scan %s: %v", root, err)
		}
	}
}

// checkLogLiteral reports any banned term in the string literals of
// the call argument at index arg (concatenations included).
func checkLogLiteral(t *testing.T, fset *token.FileSet, path string, call *ast.CallExpr, arg int) {
	t.Helper()
	if arg >= len(call.Args) {
		return
	}
	ast.Inspect(call.Args[arg], func(node ast.Node) bool {
		lit, ok := node.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		if term := bannedLogTerms.FindString(value); term != "" {
			pos := fset.Position(lit.Pos())
			t.Errorf("%s:%d: normal log mentions %q: %q (tool detail belongs in logger.Debug, behind -V/--verbose)",
				path, pos.Line, term, value)
		}
		return true
	})
}
