// copyguard.go enforces bounded io.Copy and io.CopyBuffer consumption of HTTP
// request/response bodies across top-level extensions/ using Go's AST parser
// and a shrink-only baseline ratchet. It is independent of httpguard.go,
// bodyguard.go, ctxguard.go, and serverguard.go.
package httpguard

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// KindUnboundedBodyCopy classifies an io.Copy or io.CopyBuffer call whose
// source is an unbound HTTP request/response Body.
const KindUnboundedBodyCopy FindingKind = "unbounded_http_body_copy"

// BodyCopyBaselineFilename is the shrink-only baseline for unbounded body
// copy findings.
const BodyCopyBaselineFilename = "unbounded_body_copy_baseline.json"

const bodyCopyBaselineDescription = "Shrink-only baseline of unbounded io.Copy/io.CopyBuffer calls on HTTP request/response bodies in extensions/ non-test Go code. Counts may stay the same or decrease, never increase; files not listed allow 0. Bound the source with io.CopyN, io.LimitReader, or http.MaxBytesReader before copying."

// copyFlow is the per-file source-order analyzer. It tracks direct *.Body
// selectors, local aliases of them, and bounded reassignment of Body fields.
// Any wrapper call other than the recognized bounded readers is treated as an
// opaque transform: only a direct Body selector or a local variable directly
// assigned from one is considered an unbounded source.
type copyFlow struct {
	fset    *token.FileSet
	relPath string

	ioAliases   map[string]bool
	httpAliases map[string]bool
	dotIO       bool
	dotHTTP     bool

	findings   []Finding
	scopes     []map[string]bodyOrigin
	fieldState map[string]bodyFieldState
}

// ScanBodyCopyFile parses a single Go source buffer and returns every
// unbounded HTTP body io.Copy/io.CopyBuffer finding.
func ScanBodyCopyFile(relPath string, src []byte) ([]Finding, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, src, 0)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", relPath, err)
	}
	return scanCopyAST(fset, relPath, file), nil
}

// ScanBodyCopyExtensionsDir walks extensions/ under repoRoot and returns
// findings for all non-test Go files, mirroring ScanBodyExtensionsDir's rules.
func ScanBodyCopyExtensionsDir(repoRoot string) ([]Finding, int, error) {
	extRoot := filepath.Join(repoRoot, "extensions")
	var findings []Finding
	checked := 0
	err := filepath.WalkDir(extRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		checked++
		fileFindings, err := ScanBodyCopyFile(rel, src)
		if err != nil {
			return err
		}
		findings = append(findings, fileFindings...)
		return nil
	})
	if err != nil {
		return nil, checked, err
	}
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].File != findings[j].File {
			return findings[i].File < findings[j].File
		}
		if findings[i].Line != findings[j].Line {
			return findings[i].Line < findings[j].Line
		}
		return findings[i].Kind < findings[j].Kind
	})
	return findings, checked, nil
}

// EvaluateBodyCopyBaseline compares scanned findings against the baseline.
// Every over-baseline file is a blocking problem; a file that improved below
// its baseline is also blocking until the baseline is tightened so the
// allowance cannot silently become slack.
func EvaluateBodyCopyBaseline(findings []Finding, baseline map[string]int) []string {
	actual := CountByFile(findings)
	byFile := make(map[string][]Finding)
	for _, f := range findings {
		byFile[f.File] = append(byFile[f.File], f)
	}

	seen := make(map[string]bool, len(actual)+len(baseline))
	var files []string
	for f := range actual {
		seen[f] = true
		files = append(files, f)
	}
	for f := range baseline {
		if !seen[f] {
			files = append(files, f)
		}
	}
	slices.Sort(files)

	var problems []string
	for _, file := range files {
		got := actual[file]
		limit := baseline[file]
		switch {
		case got > limit:
			var details []string
			for _, f := range byFile[file] {
				details = append(details, f.String())
			}
			problems = append(problems, fmt.Sprintf(
				"%s: found %d unbounded HTTP body copy call(s), baseline allows %d (%s); bound the source with io.CopyN, io.LimitReader, or http.MaxBytesReader",
				file, got, limit, strings.Join(details, "; "),
			))
		case got < limit:
			problems = append(problems, fmt.Sprintf(
				"%s: improved below baseline (%d -> %d); tighten %s with UPDATE_BODY_COPY_BASELINE=1 go -C tools test ./httpguard",
				file, limit, got, BodyCopyBaselineFilename,
			))
		}
	}
	return problems
}

func scanCopyAST(fset *token.FileSet, relPath string, file *ast.File) []Finding {
	// Import aliases are file-wide and read-only; each declaration gets its
	// own flow state so a Body reassignment in one function cannot leak into
	// another function in the same file.
	base := &copyFlow{
		fset:        fset,
		relPath:     relPath,
		ioAliases:   map[string]bool{},
		httpAliases: map[string]bool{},
	}
	base.collectImports(file)

	var findings []Finding
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body == nil {
				continue
			}
			flow := base.freshFlow()
			flow.walkFunctionBody(d.Body)
			findings = append(findings, flow.findings...)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				flow := base.freshFlow()
				for _, value := range vs.Values {
					flow.walk(value)
				}
				findings = append(findings, flow.findings...)
			}
		}
	}
	return findings
}

// freshFlow returns a flow that shares the file-wide import aliases but
// starts with empty assignment state and scopes.
func (f *copyFlow) freshFlow() *copyFlow {
	return &copyFlow{
		fset:        f.fset,
		relPath:     f.relPath,
		ioAliases:   f.ioAliases,
		httpAliases: f.httpAliases,
		dotIO:       f.dotIO,
		dotHTTP:     f.dotHTTP,
		fieldState:  map[string]bodyFieldState{},
		scopes:      []map[string]bodyOrigin{map[string]bodyOrigin{}},
	}
}

func (f *copyFlow) collectImports(file *ast.File) {
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		alias := ""
		if spec.Name != nil {
			alias = spec.Name.Name
		}
		switch importPath {
		case "io":
			f.addAlias(alias, "io", &f.dotIO, f.ioAliases)
		case "net/http":
			f.addAlias(alias, "http", &f.dotHTTP, f.httpAliases)
		}
	}
}

func (f *copyFlow) addAlias(explicit, def string, dot *bool, aliases map[string]bool) {
	switch explicit {
	case ".":
		*dot = true
	case "_", "":
		if explicit == "" {
			aliases[def] = true
		}
	default:
		aliases[explicit] = true
	}
}

func (f *copyFlow) pushScope() {
	f.scopes = append(f.scopes, map[string]bodyOrigin{})
}

func (f *copyFlow) popScope() {
	f.scopes = f.scopes[:len(f.scopes)-1]
}

func (f *copyFlow) lookup(name string) (bodyOrigin, bool) {
	for i := len(f.scopes) - 1; i >= 0; i-- {
		if origin, ok := f.scopes[i][name]; ok {
			return origin, true
		}
	}
	return bodyOrigin{}, false
}

func (f *copyFlow) define(name string, origin bodyOrigin) {
	f.scopes[len(f.scopes)-1][name] = origin
}

func (f *copyFlow) assign(name string, origin bodyOrigin) {
	for i := len(f.scopes) - 1; i >= 0; i-- {
		if _, ok := f.scopes[i][name]; ok {
			f.scopes[i][name] = origin
			return
		}
	}
	f.scopes[len(f.scopes)-1][name] = origin
}

// walkFunctionBody scans the root block of a function or function literal.
// Reassignments made by its top-level statements stay visible to later
// top-level statements in the same function.
func (f *copyFlow) walkFunctionBody(body *ast.BlockStmt) {
	f.pushScope()
	for _, stmt := range body.List {
		f.walk(stmt)
	}
	f.popScope()
}

// walk traverses a node in source order, keeping block scopes and assignment
// state. It owns BlockStmt, AssignStmt, CaseClause, CommClause and FuncLit so
// traversal order stays predictable. Field-state mutations inside a nested
// block are discarded when that block exits, so they never leak into sibling
// branches or outer statements.
func (f *copyFlow) walk(n ast.Node) {
	ast.Inspect(n, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.BlockStmt:
			f.walkNestedBlock(x.List)
			return false
		case *ast.CaseClause:
			for _, expr := range x.List {
				f.walk(expr)
			}
			f.walkNestedBlock(x.Body)
			return false
		case *ast.CommClause:
			if x.Comm != nil {
				f.walk(x.Comm)
			}
			f.walkNestedBlock(x.Body)
			return false
		case *ast.AssignStmt:
			f.handleAssign(x)
			return false
		case *ast.CallExpr:
			f.checkCopy(x)
		case *ast.FuncLit:
			f.scanFuncLit(x)
			return false
		}
		return true
	})
}

// walkNestedBlock scans a nested statement list (if/else/for/switch case
// bodies) with a private copy of the body-field state. Assignments inside
// never leak to sibling branches or outer statements.
func (f *copyFlow) walkNestedBlock(stmts []ast.Stmt) {
	savedState := f.fieldState
	f.fieldState = cloneFieldState(savedState)
	f.pushScope()
	for _, stmt := range stmts {
		f.walk(stmt)
	}
	f.popScope()
	f.fieldState = savedState
}

func cloneFieldState(in map[string]bodyFieldState) map[string]bodyFieldState {
	out := make(map[string]bodyFieldState, len(in))
	for key, state := range in {
		out[key] = state
	}
	return out
}

func (f *copyFlow) handleAssign(stmt *ast.AssignStmt) {
	// Calls in RHS are evaluated against the pre-assignment state.
	for _, rhs := range stmt.Rhs {
		f.walk(rhs)
	}
	for _, lhs := range stmt.Lhs {
		f.walk(lhs)
	}

	for i, lhs := range stmt.Lhs {
		var rhs ast.Expr
		if i < len(stmt.Rhs) {
			rhs = stmt.Rhs[i]
		}
		switch left := lhs.(type) {
		case *ast.Ident:
			origin := f.originOf(rhs)
			if stmt.Tok == token.DEFINE {
				f.define(left.Name, origin)
			} else {
				f.assign(left.Name, origin)
			}
		case *ast.SelectorExpr:
			if left.Sel.Name == "Body" {
				f.setBodyField(left, rhs)
			}
		}
	}
}

func (f *copyFlow) setBodyField(sel *ast.SelectorExpr, rhs ast.Expr) {
	rhs = stripParens(rhs)
	key := selectorKey(sel)
	switch {
	case rhs == nil:
		f.fieldState[key] = bodyFieldReplaced
	case f.isBoundedWrapper(rhs):
		f.fieldState[key] = bodyFieldBounded
	case isBodySelector(rhs):
		f.fieldState[key] = bodyFieldUnbounded
	default:
		// Assigned a different reader (bytes.NewReader, os.Open, ...): no
		// longer the HTTP body, so copies through it are not flagged.
		f.fieldState[key] = bodyFieldReplaced
	}
}

func (f *copyFlow) originOf(expr ast.Expr) bodyOrigin {
	expr = stripParens(expr)
	if sel, ok := expr.(*ast.SelectorExpr); ok && sel.Sel.Name == "Body" {
		return bodyOrigin{kind: bodyOriginBody, bodyKey: selectorKey(sel)}
	}
	if call, ok := expr.(*ast.CallExpr); ok && f.isBoundedWrapper(call) {
		return bodyOrigin{kind: bodyOriginBounded}
	}
	return bodyOrigin{kind: bodyOriginOther}
}

func (f *copyFlow) checkCopy(call *ast.CallExpr) {
	name := f.copyCallName(call.Fun)
	if name == "" || len(call.Args) < 2 {
		return
	}
	// io.Copy(dst, src) and io.CopyBuffer(dst, src, buf) take the source as
	// the second argument.
	src := stripParens(call.Args[1])
	line := f.fset.Position(call.Pos()).Line

	if sel, ok := src.(*ast.SelectorExpr); ok && sel.Sel.Name == "Body" {
		key := selectorKey(sel)
		switch f.fieldState[key] {
		case bodyFieldBounded, bodyFieldReplaced:
			return
		}
		f.addFinding(line, "io."+name+" on "+key+" without a size limit; use io.CopyN, io.LimitReader, or http.MaxBytesReader")
		return
	}

	if ident, ok := src.(*ast.Ident); ok {
		origin, found := f.lookup(ident.Name)
		if !found || origin.kind != bodyOriginBody {
			return
		}
		// The alias captures the reader value; field reassignment on the
		// receiver does not retroactively bound that value.
		f.addFinding(line, "io."+name+" on alias "+ident.Name+" of "+origin.bodyKey+" without a size limit")
	}
}

func (f *copyFlow) addFinding(line int, detail string) {
	f.findings = append(f.findings, Finding{
		File:   f.relPath,
		Line:   line,
		Kind:   KindUnboundedBodyCopy,
		Detail: detail,
	})
}

// copyCallName returns "Copy" or "CopyBuffer" for a recognized io package
// call. It matches those two names exactly so io.CopyN is never flagged.
func (f *copyFlow) copyCallName(fun ast.Expr) string {
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		switch {
		case f.isPkgSelector(fn, f.ioAliases, "Copy"):
			return "Copy"
		case f.isPkgSelector(fn, f.ioAliases, "CopyBuffer"):
			return "CopyBuffer"
		}
	case *ast.Ident:
		if f.dotIO && fn.Obj == nil && (fn.Name == "Copy" || fn.Name == "CopyBuffer") {
			return fn.Name
		}
	}
	return ""
}

func (f *copyFlow) isBoundedWrapper(expr ast.Expr) bool {
	call, ok := stripParens(expr).(*ast.CallExpr)
	if !ok {
		return false
	}
	switch fun := call.Fun.(type) {
	case *ast.SelectorExpr:
		return f.isPkgSelector(fun, f.ioAliases, "LimitReader") ||
			f.isPkgSelector(fun, f.httpAliases, "MaxBytesReader")
	case *ast.Ident:
		if fun.Obj != nil {
			return false
		}
		return (f.dotIO && fun.Name == "LimitReader") ||
			(f.dotHTTP && fun.Name == "MaxBytesReader")
	}
	return false
}

func (f *copyFlow) isPkgSelector(sel *ast.SelectorExpr, aliases map[string]bool, name string) bool {
	ident, ok := sel.X.(*ast.Ident)
	return ok && ident.Obj == nil && aliases[ident.Name] && sel.Sel.Name == name
}

func (f *copyFlow) scanFuncLit(lit *ast.FuncLit) {
	child := f.freshFlow()
	child.walkFunctionBody(lit.Body)
	f.findings = append(f.findings, child.findings...)
}
