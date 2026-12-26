// tlsguard.go enforces safe crypto/tls.Config usage across top-level
// extensions/ using Go's AST parser and a shrink-only baseline ratchet. It
// is independent of the HTTP client, context, body and server guards.
//
// The guard keys every check on the import path "crypto/tls", never on field
// names alone, so same-shaped options such as websocket.AcceptOptions are not
// mistaken for TLS configuration.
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

const (
	// KindTLSInsecureSkipVerify classifies a crypto/tls.Config that disables
	// certificate verification.
	KindTLSInsecureSkipVerify FindingKind = "tls_config_insecure_skip_verify"
	// KindTLSWeakVersion classifies a crypto/tls.Config that pins a TLS 1.0
	// or TLS 1.1 minimum/maximum protocol version.
	KindTLSWeakVersion FindingKind = "tls_config_weak_protocol_version"
)

// TLSBaselineFilename is the shrink-only baseline for insecure TLS findings.
const TLSBaselineFilename = "insecure_tls_baseline.json"

const tlsBaselineDescription = "Shrink-only baseline of crypto/tls.Config settings in extensions/ non-test Go code that disable certificate verification (InsecureSkipVerify: true) or pin weak protocol versions (MinVersion/MaxVersion tls.VersionTLS10/tls.VersionTLS11 or 0x0301/0x0302). Counts may stay the same or decrease, never increase; files not listed allow 0. Verify peers with pinned RootCAs or VerifyPeerCertificate, and set MinVersion to tls.VersionTLS12 or newer."

// tlsVersionTLS10 and tlsVersionTLS11 are the numeric values of
// crypto/tls.VersionTLS10 and crypto/tls.VersionTLS11.
const (
	tlsVersionTLS10 = 0x0301
	tlsVersionTLS11 = 0x0302
)

// tlsImports records the local names bound to the "crypto/tls" package.
type tlsImports struct {
	aliases map[string]bool
	dot     bool
}

// tlsAnalyzer holds the mutable local state for one function declaration,
// function literal or package-level GenDecl. Each top-level declaration gets
// a fresh analyzer so variables never leak across functions.
type tlsAnalyzer struct {
	fset     *token.FileSet
	relPath  string
	imports  tlsImports
	findings []Finding
	scopes   []map[string]bool
}

// ScanTLSFile parses a single Go source buffer and returns every unsafe
// crypto/tls.Config setting.
func ScanTLSFile(relPath string, src []byte) ([]Finding, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, src, 0)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", relPath, err)
	}
	return scanTLSAST(fset, relPath, file), nil
}

// ScanTLSExtensionsDir walks extensions/ under repoRoot and returns findings
// for all non-test Go files, mirroring ScanExtensionsDir's traversal rules.
func ScanTLSExtensionsDir(repoRoot string) ([]Finding, int, error) {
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
		fileFindings, err := ScanTLSFile(rel, src)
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

// EvaluateTLSBaseline compares scanned findings against the baseline. Every
// over-baseline file is a blocking problem; a file that improved below its
// baseline is also blocking until the baseline is tightened so the allowance
// cannot silently become slack.
func EvaluateTLSBaseline(findings []Finding, baseline map[string]int) []string {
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
				"%s: found %d unsafe crypto/tls.Config setting(s), baseline allows %d (%s); verify peers with pinned RootCAs or VerifyPeerCertificate and use tls.VersionTLS12 or newer",
				file, got, limit, strings.Join(details, "; "),
			))
		case got < limit:
			problems = append(problems, fmt.Sprintf(
				"%s: improved below baseline (%d -> %d); tighten %s with UPDATE_TLSGUARD_BASELINE=1 go -C tools test ./httpguard",
				file, limit, got, TLSBaselineFilename,
			))
		}
	}
	return problems
}

func collectTLSImports(file *ast.File) tlsImports {
	imports := tlsImports{aliases: map[string]bool{}}
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || importPath != "crypto/tls" {
			continue
		}
		if spec.Name == nil {
			imports.aliases["tls"] = true
			continue
		}
		switch spec.Name.Name {
		case "_":
		case ".":
			imports.dot = true
		default:
			imports.aliases[spec.Name.Name] = true
		}
	}
	return imports
}

func scanTLSAST(fset *token.FileSet, relPath string, file *ast.File) []Finding {
	imports := collectTLSImports(file)
	if len(imports.aliases) == 0 && !imports.dot {
		return nil
	}

	var findings []Finding
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body == nil {
				continue
			}
			a := newTLSAnalyzer(fset, relPath, imports)
			a.registerFieldList(d.Recv)
			a.registerFieldList(d.Type.Params)
			a.registerFieldList(d.Type.Results)
			a.walk(d.Body)
			findings = append(findings, a.findings...)
		case *ast.GenDecl:
			if d.Tok != token.VAR && d.Tok != token.CONST {
				continue
			}
			// Each package-level declaration gets independent local state.
			a := newTLSAnalyzer(fset, relPath, imports)
			for _, spec := range d.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				a.registerValueSpec(vs)
				for _, value := range vs.Values {
					a.walk(value)
				}
			}
			findings = append(findings, a.findings...)
		}
	}
	return findings
}

func newTLSAnalyzer(fset *token.FileSet, relPath string, imports tlsImports) *tlsAnalyzer {
	return &tlsAnalyzer{
		fset:    fset,
		relPath: relPath,
		imports: imports,
		scopes:  []map[string]bool{map[string]bool{}},
	}
}

func (a *tlsAnalyzer) pushScope() {
	a.scopes = append(a.scopes, map[string]bool{})
}

func (a *tlsAnalyzer) popScope() {
	a.scopes = a.scopes[:len(a.scopes)-1]
}

func (a *tlsAnalyzer) lookup(name string) bool {
	for i := len(a.scopes) - 1; i >= 0; i-- {
		if isTLS, ok := a.scopes[i][name]; ok {
			return isTLS
		}
	}
	return false
}

func (a *tlsAnalyzer) define(name string, isTLS bool) {
	a.scopes[len(a.scopes)-1][name] = isTLS
}

func (a *tlsAnalyzer) assign(name string, isTLS bool) {
	for i := len(a.scopes) - 1; i >= 0; i-- {
		if _, ok := a.scopes[i][name]; ok {
			a.scopes[i][name] = isTLS
			return
		}
	}
	a.define(name, isTLS)
}

// registerFieldList binds named parameters and results whose type is
// crypto/tls.Config or *crypto/tls.Config.
func (a *tlsAnalyzer) registerFieldList(fields *ast.FieldList) {
	if fields == nil {
		return
	}
	for _, field := range fields.List {
		if !a.imports.isTLSConfigType(field.Type) {
			continue
		}
		for _, name := range field.Names {
			a.define(name.Name, true)
		}
	}
}

// registerValueSpec binds a local or package-level var whose declared type or
// initializer is a crypto/tls.Config.
func (a *tlsAnalyzer) registerValueSpec(vs *ast.ValueSpec) {
	declared := a.imports.isTLSConfigType(vs.Type)
	for i, name := range vs.Names {
		isTLS := declared
		if !isTLS && i < len(vs.Values) {
			isTLS = a.inferredTLSConfig(vs.Values[i])
		}
		a.define(name.Name, isTLS)
	}
}

// walk traverses a node in source order, keeping block scopes and assignment
// state. BlockStmt, AssignStmt and FuncLit are handled explicitly so nested
// functions get their own analyzer and do not share mutable state.
func (a *tlsAnalyzer) walk(n ast.Node) {
	if n == nil {
		return
	}
	ast.Inspect(n, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.BlockStmt:
			a.pushScope()
			for _, stmt := range x.List {
				a.walk(stmt)
			}
			a.popScope()
			return false
		case *ast.AssignStmt:
			a.handleAssign(x)
			return false
		case *ast.DeclStmt:
			a.handleDeclStmt(x)
			return false
		case *ast.CompositeLit:
			a.checkCompositeLiteral(x)
		case *ast.FuncLit:
			a.scanFuncLit(x)
			return false
		}
		return true
	})
}

// handleDeclStmt registers local var declarations (including typed ones) and
// walks their initializers in the current block scope.
func (a *tlsAnalyzer) handleDeclStmt(stmt *ast.DeclStmt) {
	gen, ok := stmt.Decl.(*ast.GenDecl)
	if !ok {
		return
	}
	for _, spec := range gen.Specs {
		vs, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}
		a.registerValueSpec(vs)
		for _, value := range vs.Values {
			a.walk(value)
		}
	}
}

func (a *tlsAnalyzer) handleAssign(stmt *ast.AssignStmt) {
	// Calls and literals on the RHS are evaluated before the names are bound.
	for _, rhs := range stmt.Rhs {
		a.walk(rhs)
	}
	for _, lhs := range stmt.Lhs {
		a.walk(lhs)
	}

	for i, lhs := range stmt.Lhs {
		rhs := ast.Expr(nil)
		if i < len(stmt.Rhs) {
			rhs = stmt.Rhs[i]
		}
		switch left := lhs.(type) {
		case *ast.Ident:
			isTLS := a.inferredTLSConfig(rhs)
			if stmt.Tok == token.DEFINE {
				a.define(left.Name, isTLS)
			} else {
				a.assign(left.Name, isTLS)
			}
		case *ast.SelectorExpr:
			a.checkFieldAssignment(left, rhs)
		}
	}
}

// scanFuncLit analyzes a function literal with fresh local state. The parent
// analyzer never shares its scope stack or findings with the closure.
func (a *tlsAnalyzer) scanFuncLit(lit *ast.FuncLit) {
	if lit.Type == nil || lit.Body == nil {
		return
	}
	child := newTLSAnalyzer(a.fset, a.relPath, a.imports)
	child.registerFieldList(lit.Type.Params)
	child.registerFieldList(lit.Type.Results)
	child.walk(lit.Body)
	a.findings = append(a.findings, child.findings...)
}

func (a *tlsAnalyzer) addFinding(line int, kind FindingKind, detail string) {
	a.findings = append(a.findings, Finding{
		File:   a.relPath,
		Line:   line,
		Kind:   kind,
		Detail: detail,
	})
}

func (a *tlsAnalyzer) checkCompositeLiteral(lit *ast.CompositeLit) {
	if !a.imports.isTLSConfigType(lit.Type) {
		return
	}
	line := a.fset.Position(lit.Pos()).Line
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			// Positional fields cannot be mapped safely to tls.Config fields;
			// real code always uses keyed literals.
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			continue
		}
		switch key.Name {
		case "InsecureSkipVerify":
			if isTrueBool(kv.Value) {
				a.addFinding(line, KindTLSInsecureSkipVerify,
					"crypto/tls.Config literal sets InsecureSkipVerify: true; verify peers with pinned RootCAs or VerifyPeerCertificate instead")
			}
		case "MinVersion", "MaxVersion":
			if label, weak := a.imports.weakTLSVersion(kv.Value); weak {
				a.addFinding(line, KindTLSWeakVersion, fmt.Sprintf(
					"crypto/tls.Config literal sets %s to %s; use tls.VersionTLS12 or newer",
					key.Name, label))
			}
		}
	}
}

func (a *tlsAnalyzer) checkFieldAssignment(sel *ast.SelectorExpr, rhs ast.Expr) {
	field := sel.Sel.Name
	if field != "InsecureSkipVerify" && field != "MinVersion" && field != "MaxVersion" {
		return
	}
	receiver := sel.X
	if paren, ok := receiver.(*ast.ParenExpr); ok {
		receiver = paren.X
	}
	ident, ok := receiver.(*ast.Ident)
	if !ok || !a.lookup(ident.Name) {
		return
	}
	line := a.fset.Position(sel.Pos()).Line
	switch field {
	case "InsecureSkipVerify":
		if isTrueBool(rhs) {
			a.addFinding(line, KindTLSInsecureSkipVerify, fmt.Sprintf(
				"crypto/tls.Config field assignment %s.%s = true; verify peers with pinned RootCAs or VerifyPeerCertificate instead",
				ident.Name, field))
		}
	case "MinVersion", "MaxVersion":
		if label, weak := a.imports.weakTLSVersion(rhs); weak {
			a.addFinding(line, KindTLSWeakVersion, fmt.Sprintf(
				"crypto/tls.Config field assignment %s.%s = %s; use tls.VersionTLS12 or newer",
				ident.Name, field, label))
		}
	}
}

// inferredTLSConfig reports whether an expression constructs or aliases a
// value whose static type is crypto/tls.Config or *crypto/tls.Config.
func (a *tlsAnalyzer) inferredTLSConfig(expr ast.Expr) bool {
	switch e := expr.(type) {
	case nil:
		return false
	case *ast.ParenExpr:
		return a.inferredTLSConfig(e.X)
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			return a.inferredTLSConfig(e.X)
		}
	case *ast.CompositeLit:
		return a.imports.isTLSConfigType(e.Type)
	case *ast.CallExpr:
		if fun, ok := e.Fun.(*ast.Ident); ok && fun.Name == "new" && len(e.Args) == 1 {
			return a.imports.isTLSConfigType(e.Args[0])
		}
	case *ast.Ident:
		return a.lookup(e.Name)
	}
	return false
}

// isTLSConfigType reports whether a type expression names crypto/tls.Config
// under the file's import aliases (including a pointer or parenthesized form).
func (im tlsImports) isTLSConfigType(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.ParenExpr:
		return im.isTLSConfigType(t.X)
	case *ast.StarExpr:
		return im.isTLSConfigType(t.X)
	case *ast.SelectorExpr:
		pkg, ok := t.X.(*ast.Ident)
		return ok && pkg.Obj == nil && im.aliases[pkg.Name] && t.Sel.Name == "Config"
	case *ast.Ident:
		return im.dot && t.Obj == nil && t.Name == "Config"
	}
	return false
}

// weakTLSVersion recognizes tls.VersionTLS10/TLS11 under any import alias,
// their dot-imported names, and the raw protocol literals 0x0301/0x0302.
func (im tlsImports) weakTLSVersion(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return im.weakTLSVersion(e.X)
	case *ast.SelectorExpr:
		if name, ok := im.tlsVersionSelector(e); ok {
			return "tls." + name, true
		}
	case *ast.Ident:
		if im.dot && e.Obj == nil && isWeakVersionName(e.Name) {
			return e.Name, true
		}
	case *ast.BasicLit:
		if e.Kind == token.INT {
			if value, err := strconv.ParseInt(e.Value, 0, 64); err == nil {
				switch value {
				case tlsVersionTLS10:
					return "0x0301 (TLS 1.0)", true
				case tlsVersionTLS11:
					return "0x0302 (TLS 1.1)", true
				}
			}
		}
	}
	return "", false
}

func (im tlsImports) tlsVersionSelector(e *ast.SelectorExpr) (string, bool) {
	if !isWeakVersionName(e.Sel.Name) {
		return "", false
	}
	pkg, ok := e.X.(*ast.Ident)
	if !ok || pkg.Obj != nil || !im.aliases[pkg.Name] {
		return "", false
	}
	return e.Sel.Name, true
}

func isWeakVersionName(name string) bool {
	return name == "VersionTLS10" || name == "VersionTLS11"
}

func isTrueBool(expr ast.Expr) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == "true" && ident.Obj == nil
}
