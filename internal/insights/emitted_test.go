package insights

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The alert types the user may turn off (Kinds) are the rule names, plus a
// hand-kept map (raises) for rules that raise other names. Running every rule
// over a fixture would only see the names the fixture happens to trigger, so
// this test reads the package's source instead: every place an Insight gets
// its Rule (a node or about call, an Insight literal) must name it with a
// string the test can follow (a literal, a variable assigned literals, a
// parameter its callers fill with literals, or the result of a function
// literal passed in). A form it cannot follow fails the test, so a new rule
// is either checked or brings the test up to date; it is never skipped.
func TestEveryRaisedRuleIsAKind(t *testing.T) {
	src := parseInsights(t)
	emitted := map[string]string{} // name → where
	for _, site := range src.sites() {
		names, err := src.resolve(site.expr, site.fn, 0)
		if err != nil {
			t.Errorf("%s: %v", src.fset.Position(site.expr.Pos()), err)
			continue
		}
		for _, n := range names {
			emitted[n] = src.fset.Position(site.expr.Pos()).String()
		}
	}
	if len(emitted) < 40 {
		t.Fatalf("found only %d rule names: the test no longer sees the rules (%v)", len(emitted), emitted)
	}
	for name, at := range emitted {
		if !IsKind(name) {
			t.Errorf("%s raises %q, which is not in Kinds(): add it to raises in kinds.go", at, name)
		}
	}
	for _, k := range Kinds() {
		if _, ok := emitted[k]; !ok {
			t.Errorf("Kinds() lists %q, which no rule raises: fix raises in kinds.go", k)
		}
	}
}

type insightsSource struct {
	fset  *token.FileSet
	files []*ast.File
	funcs map[string]*ast.FuncDecl
}

// site is an expression that gives an Insight its Rule, in its function.
type site struct {
	expr ast.Expr
	fn   *ast.FuncDecl
}

// forwarders build an Insight from a rule they are given: the argument at
// that position is where the name comes from.
var forwarders = map[string]int{"node": 0, "about": 1}

func parseInsights(t *testing.T) *insightsSource {
	t.Helper()
	fset := token.NewFileSet()
	//nolint:staticcheck // ParseDir is enough for one package of plain files
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	s := &insightsSource{fset: fset, funcs: map[string]*ast.FuncDecl{}}
	for _, p := range pkgs {
		for _, f := range p.Files {
			s.files = append(s.files, f)
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil {
					s.funcs[fd.Name.Name] = fd
				}
			}
		}
	}
	return s
}

// sites are the places an Insight gets its Rule, outside the forwarders
// themselves (their Rule is their parameter: their callers are sites).
func (s *insightsSource) sites() []site {
	var out []site
	for _, f := range s.files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			_, forwarder := forwarders[fd.Name.Name]
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					if id, ok := x.Fun.(*ast.Ident); ok {
						if i, ok := forwarders[id.Name]; ok && i < len(x.Args) {
							out = append(out, site{x.Args[i], fd})
						}
					}
				case *ast.CompositeLit:
					if forwarder {
						return true
					}
					for _, lit := range insightLits(x) {
						out = append(out, site{ruleField(lit), fd})
					}
				}
				return true
			})
		}
	}
	return out
}

// insightLits are the Insight literals of a composite literal: itself, or
// the elements of an []Insight.
func insightLits(x *ast.CompositeLit) []*ast.CompositeLit {
	if id, ok := x.Type.(*ast.Ident); ok && id.Name == "Insight" {
		return []*ast.CompositeLit{x}
	}
	arr, ok := x.Type.(*ast.ArrayType)
	if !ok {
		return nil
	}
	if id, ok := arr.Elt.(*ast.Ident); !ok || id.Name != "Insight" {
		return nil
	}
	var out []*ast.CompositeLit
	for _, e := range x.Elts {
		if lit, ok := e.(*ast.CompositeLit); ok && lit.Type == nil {
			out = append(out, lit)
		}
	}
	return out
}

// ruleField is the Rule of an Insight literal (a Bad expression when it has
// none or is positional, which resolve refuses).
func ruleField(lit *ast.CompositeLit) ast.Expr {
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			return &ast.BadExpr{From: lit.Pos(), To: lit.End()}
		}
		if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Rule" {
			return kv.Value
		}
	}
	return &ast.BadExpr{From: lit.Pos(), To: lit.End()}
}

// resolve answers the rule names an expression in fn can hold.
func (s *insightsSource) resolve(e ast.Expr, fn *ast.FuncDecl, depth int) ([]string, error) {
	if depth > 5 {
		return nil, fmt.Errorf("the rule name passes through too many hands")
	}
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			break
		}
		v, err := strconv.Unquote(x.Value)
		if err != nil {
			return nil, err
		}
		return []string{v}, nil
	case *ast.Ident:
		if i := paramIndex(fn, x.Name); i >= 0 {
			return s.fromCallers(fn, i, depth)
		}
		return s.fromAssignments(x.Name, fn, depth)
	}
	return nil, fmt.Errorf("cannot tell which rule name %T gives: use a literal, or teach this test the new form", e)
}

// fromCallers: the names every call of fn passes as its i-th argument.
func (s *insightsSource) fromCallers(fn *ast.FuncDecl, i, depth int) ([]string, error) {
	var out []string
	var errs []string
	calls := 0
	s.eachCall(fn.Name.Name, func(call *ast.CallExpr, caller *ast.FuncDecl) {
		calls++
		if i >= len(call.Args) {
			errs = append(errs, "a call with too few arguments")
			return
		}
		names, err := s.resolve(call.Args[i], caller, depth+1)
		if err != nil {
			errs = append(errs, err.Error())
		}
		out = append(out, names...)
	})
	if len(errs) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	if calls == 0 {
		return nil, fmt.Errorf("%s is never called: cannot tell its rule names", fn.Name.Name)
	}
	return out, nil
}

// fromAssignments: the names a local variable of fn is given.
func (s *insightsSource) fromAssignments(name string, fn *ast.FuncDecl, depth int) ([]string, error) {
	var out []string
	var errs []string
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for li, l := range as.Lhs {
			if id, ok := l.(*ast.Ident); !ok || id.Name != name {
				continue
			}
			found = true
			switch {
			case len(as.Rhs) == len(as.Lhs):
				names, err := s.resolve(as.Rhs[li], fn, depth+1)
				if err != nil {
					errs = append(errs, err.Error())
				}
				out = append(out, names...)
			case len(as.Rhs) == 1:
				names, err := s.fromCallResult(as.Rhs[0], li, fn, depth)
				if err != nil {
					errs = append(errs, err.Error())
				}
				out = append(out, names...)
			default:
				errs = append(errs, "an assignment this test cannot follow")
			}
		}
		return true
	})
	if !found {
		return nil, fmt.Errorf("%s gets no value this test can follow (only := and = are read)", name)
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return out, nil
}

// fromCallResult: the names the li-th result of a call can be, when the
// function called is a parameter of fn (its callers pass function literals)
// or a function of the package.
func (s *insightsSource) fromCallResult(e ast.Expr, li int, fn *ast.FuncDecl, depth int) ([]string, error) {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("an assignment from %T this test cannot follow", e)
	}
	id, ok := call.Fun.(*ast.Ident)
	if !ok {
		return nil, fmt.Errorf("a call this test cannot follow")
	}
	var bodies []ast.Node
	if pi := paramIndex(fn, id.Name); pi >= 0 {
		var errs []string
		s.eachCall(fn.Name.Name, func(c *ast.CallExpr, _ *ast.FuncDecl) {
			if pi >= len(c.Args) {
				errs = append(errs, "a call with too few arguments")
				return
			}
			lit, ok := c.Args[pi].(*ast.FuncLit)
			if !ok {
				errs = append(errs, fmt.Sprintf("%s is given something other than a function literal", id.Name))
				return
			}
			bodies = append(bodies, lit.Body)
		})
		if len(errs) > 0 {
			return nil, fmt.Errorf("%s", strings.Join(errs, "; "))
		}
	} else if f := s.funcs[id.Name]; f != nil {
		bodies = append(bodies, f.Body)
	} else {
		return nil, fmt.Errorf("a call to %s this test cannot follow", id.Name)
	}
	var out []string
	var errs []string
	for _, b := range bodies {
		ast.Inspect(b, func(n ast.Node) bool {
			if _, nested := n.(*ast.FuncLit); nested && n != b {
				return false
			}
			ret, ok := n.(*ast.ReturnStmt)
			if !ok || li >= len(ret.Results) {
				return true
			}
			names, err := s.resolve(ret.Results[li], fn, depth+1)
			if err != nil {
				errs = append(errs, err.Error())
			}
			for _, v := range names {
				if v != "" { // "": nothing found
					out = append(out, v)
				}
			}
			return true
		})
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return out, nil
}

// eachCall calls visit with every call of the package's function name.
func (s *insightsSource) eachCall(name string, visit func(*ast.CallExpr, *ast.FuncDecl)) {
	for _, f := range s.files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if id, ok := c.Fun.(*ast.Ident); ok && id.Name == name {
						visit(c, fd)
					}
				}
				return true
			})
		}
	}
}

// paramIndex is the position of the parameter called name (-1: none).
func paramIndex(fn *ast.FuncDecl, name string) int {
	i := 0
	for _, field := range fn.Type.Params.List {
		for _, n := range field.Names {
			if n.Name == name {
				return i
			}
			i++
		}
		if len(field.Names) == 0 {
			i++
		}
	}
	return -1
}

// The test above must catch a rule name missing from Kinds: run it over a
// made-up source.
func TestEveryRaisedRuleIsAKindCatchesANewName(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "fake.go", `package insights
func fake(in Input, idx index) []Insight {
	rule := "weak_wifi"
	if true { rule = "brand_new_rule" }
	return []Insight{node(rule, Warning, nil, "", nil), {Key: "k", Rule: "loop"}}
}
func viaCheck() []Insight { return dnsRule(Input{}, func() (string, string) { return "dns_new", "" }) }
func dnsRule(in Input, check func() (string, string)) []Insight {
	r, _ := check()
	return []Insight{about(nil, r, Warning, "", nil)}
}
func opaque(x []string) Insight { return Insight{Rule: x[0]} }
`, 0)
	if err != nil {
		t.Fatal(err)
	}
	s := &insightsSource{fset: fset, files: []*ast.File{f}, funcs: map[string]*ast.FuncDecl{}}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			s.funcs[fd.Name.Name] = fd
		}
	}
	var names, errs []string
	for _, st := range s.sites() {
		got, err := s.resolve(st.expr, st.fn, 0)
		if err != nil {
			errs = append(errs, st.fn.Name.Name)
		}
		names = append(names, got...)
	}
	sort.Strings(names)
	if !slices.Equal(names, []string{"brand_new_rule", "dns_new", "loop", "weak_wifi"}) {
		t.Fatalf("names: %v", names)
	}
	if !slices.Equal(errs, []string{"opaque"}) {
		t.Fatalf("an expression it cannot follow must fail: %v", errs)
	}
}
