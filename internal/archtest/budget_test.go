// Package archtest also holds the size and complexity budgets of plan 3.5
// (TEST-016). budget_test.go parses every .go file under internal/ and cmd/
// with go/parser, skipping testdata/ directories and generated files. The
// same walk counts the internal/app test-coupling metrics of
// coupling_test.go, held to budgets.json entries the same way.
//
// _test.go files are budgeted. A test file may have 800 lines, and the
// function, parameter, method and field budgets apply to test code as they
// do to production code. Only the per-package line total, and the package
// functions a type's operation count includes, count non-test files alone. A
// task that adds or grows test code past a budget therefore needs a
// budgets.json entry, written by re-running the ratchet at merge time.
//
// A measurement over its budget needs an entry in testdata/budgets.json and
// fails once it grows past that entry: split the code rather than raise the
// entry. An entry above its measurement fails too, so headroom freed by one
// change cannot be spent silently by the next: the change that shrinks the
// code lowers or removes the entry. Entries only go down. To lower them,
// rewrite the file with the measured values (sorted, indented) with
//
//	go test ./internal/archtest -run Budget -args -ratchet
//
// and review the diff: the ratchet logs every entry it adds, raises, lowers
// or removes.
package archtest

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var ratchetBudgets = flag.Bool("ratchet", false, "rewrite "+budgetsFile+" with the measured values")

// budgetsFile is relative to the package directory, where go test runs.
const budgetsFile = "testdata/budgets.json"

// Budgets from plan 3.5. The key prefix of each measurement is in brackets.
// packageLinesBudget is below plan 3.5's 4000: iteration 5 lowered it to
// about 20 lines over the largest package without a budgets.json entry
// (internal/cli, 3733 lines), so no package has room to grow unnoticed.
const (
	fileLinesBudget     = 400  // [file] lines of a non-test file
	testFileLinesBudget = 800  // [file] lines of a _test.go file
	funcLinesBudget     = 60   // [func] FuncDecl body, closing brace line minus opening brace line
	paramsBudget        = 5    // [params] parameters, receiver excluded; ctx counts
	typeMethodsBudget   = 25   // [type-methods] distinct method names per named type
	typeOpsBudget       = 60   // [type-ops] type-methods plus the non-test package functions whose first parameter is T or *T, per struct type
	typeFieldsBudget    = 15   // [type-fields] struct fields; an embedded field counts 1
	packageLinesBudget  = 3750 // [package-lines] non-test lines per directory
)

// budgetFile is the shape of testdata/budgets.json. Entries hold the allowed
// value of every measurement over its budget. Reasons explain permanent
// entries, such as data tables nobody will split.
type budgetFile struct {
	Entries map[string]int    `json:"entries"`
	Reasons map[string]string `json:"reasons"`
}

type measurement struct {
	value  int
	budget int
}

// measurements maps a budget key, such as "file:internal/app/shell.go" or
// "func:internal/chatservice.(*Service).run", to its measurement.
type measurements map[string]measurement

// keepLargest records value unless key already holds a larger one. Names
// that repeat in a package (init, files behind different build tags) share
// one key, held to the largest declaration.
func (m measurements) keepLargest(key string, value, budget int) {
	if value >= m[key].value {
		m[key] = measurement{value: value, budget: budget}
	}
}

func (m measurements) add(key string, value, budget int) {
	m[key] = measurement{value: m[key].value + value, budget: budget}
}

func TestBudgets(t *testing.T) {
	t.Parallel()
	measured := measureModule(t)
	file, err := readBudgetFile(budgetsFile)
	if err != nil {
		t.Fatal(err)
	}
	failures, hints := compareBudgets(measured, file)
	if *ratchetBudgets {
		for _, change := range slices.Concat(failures, hints) {
			t.Log("ratchet: " + change)
		}
		if err := writeBudgetFile(budgetsFile, ratchetBudgetFile(measured, file)); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, hint := range hints {
		t.Error(hint + "; run go test ./internal/archtest -run Budget -args -ratchet")
	}
	for _, failure := range failures {
		t.Error(failure)
	}
}

type compareBudgetsCase struct {
	name     string
	measured measurements
	file     budgetFile
	failures []string
	hints    []string
}

var compareBudgetsCases = []compareBudgetsCase{
	{
		name:     "within the budget needs no entry",
		measured: measurements{"func:p.f": {60, 60}},
	},
	{
		name:     "over the budget without an entry fails",
		measured: measurements{"func:p.f": {61, 60}},
		failures: []string{"func:p.f is 61, over the budget of 60, and has no budgets.json entry: split it"},
	},
	{
		name:     "growth past the entry fails",
		measured: measurements{"file:a.go": {2913, 400}},
		file:     budgetFile{Entries: map[string]int{"file:a.go": 2912}},
		failures: []string{"file:a.go is 2913, over its budgets.json entry of 2912: split it; never raise an entry"},
	},
	{
		name:     "equal to the entry passes",
		measured: measurements{"file:a.go": {2912, 400}},
		file:     budgetFile{Entries: map[string]int{"file:a.go": 2912}},
	},
	{
		name:     "shrink gives a lower-entry hint",
		measured: measurements{"file:a.go": {2902, 400}},
		file:     budgetFile{Entries: map[string]int{"file:a.go": 2912}},
		hints:    []string{"lower budgets.json entry file:a.go from 2912 to 2902"},
	},
	{
		name:     "shrink within the budget gives a remove hint",
		measured: measurements{"file:a.go": {399, 400}},
		file:     budgetFile{Entries: map[string]int{"file:a.go": 2912}},
		hints:    []string{"remove budgets.json entry file:a.go: 399 is within the budget of 400"},
	},
	{
		name:  "entry nothing measures gives a remove hint",
		file:  budgetFile{Entries: map[string]int{"file:gone.go": 500}},
		hints: []string{"remove budgets.json entry file:gone.go: nothing measures it any more"},
	},
	{
		name:     "test coupling past its entry names the harness",
		measured: measurements{"test-coupling:internal/app.harness_model_reach": {524, 0}},
		file:     budgetFile{Entries: map[string]int{"test-coupling:internal/app.harness_model_reach": 523}},
		failures: []string{"test-coupling:internal/app.harness_model_reach is 524, over its budgets.json entry of 523: " +
			"drive the model through shellHarness (internal/app/harness_test.go) instead; never raise an entry"},
	},
	{
		name:     "reason without an entry fails",
		file:     budgetFile{Reasons: map[string]string{"file:gone.go": "data table"}},
		failures: []string{"budgets.json reason for file:gone.go has no entry: remove the reason"},
	},
}

func assertBudgetEngineMeasures(t *testing.T) {
	t.Helper()
	const src = `package demo

type wide struct {
	a, b int
	embedded
}

type box[T any] struct{ v T }

func (b *box[T]) get(x, y int, rest ...string) T {
	return b.v
}

func long() {
	_ = 1
	_ = 2
}

func fill(b *box[int], n int) {}

type name string

func (n name) String() string { return string(n) }
`
	const twin = "package demo\n\nfunc (b *box[T]) get(x, y int, rest ...string) T { return b.v }\n"
	const xtest = "package demo_test\n\nfunc TestDemo(t *testing.T) {\n}\n"
	const helper = "package demo\n\nfunc empty(b box[int]) {}\n"
	got := measureSources(t, map[string]string{
		"internal/demo/demo.go":       src,
		"internal/demo/demo_other.go": twin,
		"internal/demo/demo_test.go":  xtest,
		"internal/demo/box_test.go":   helper,
	})
	want := map[string]measurement{
		"file:internal/demo/demo.go":         {strings.Count(src, "\n"), fileLinesBudget},
		"file:internal/demo/demo_test.go":    {strings.Count(xtest, "\n"), testFileLinesBudget},
		"file:internal/demo/box_test.go":     {strings.Count(helper, "\n"), testFileLinesBudget},
		"package-lines:internal/demo":        {strings.Count(src+twin, "\n"), packageLinesBudget},
		"type-fields:internal/demo.wide":     {3, typeFieldsBudget},
		"type-fields:internal/demo.box":      {1, typeFieldsBudget},
		"type-methods:internal/demo.box":     {1, typeMethodsBudget},
		"type-ops:internal/demo.box":         {2, typeOpsBudget},
		"func:internal/demo.(*box).get":      {2, funcLinesBudget},
		"params:internal/demo.(*box).get":    {3, paramsBudget},
		"func:internal/demo.long":            {3, funcLinesBudget},
		"func:internal/demo_test.TestDemo":   {1, funcLinesBudget},
		"params:internal/demo_test.TestDemo": {1, paramsBudget},
	}
	for key, w := range want {
		if got[key] != w {
			t.Errorf("%s = %+v, want %+v", key, got[key], w)
		}
	}
	// name is not a struct, so its method is no type operation.
	if m, ok := got["type-ops:internal/demo.name"]; ok {
		t.Errorf("type-ops:internal/demo.name = %+v, want no measurement", m)
	}
}

// TestBudgetEngine runs the measurements and the ratchet on synthetic input,
// so a broken engine cannot pass silently against the real tree.
func TestBudgetEngine(t *testing.T) {
	t.Parallel()
	t.Run("measures lines, fields, methods, operations and params", func(t *testing.T) {
		t.Parallel()
		assertBudgetEngineMeasures(t)
	})
	t.Run("ratchet lists values over budget and keeps reasons of kept entries", func(t *testing.T) {
		t.Parallel()
		measured := measurements{"file:big.go": {500, 400}, "file:small.go": {10, 400}}
		old := budgetFile{
			Entries: map[string]int{"file:big.go": 600, "file:gone.go": 700},
			Reasons: map[string]string{"file:big.go": "data table", "file:gone.go": "data table"},
		}
		got := ratchetBudgetFile(measured, old)
		want := budgetFile{
			Entries: map[string]int{"file:big.go": 500},
			Reasons: map[string]string{"file:big.go": "data table"},
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("ratchet = %v, want %v", got, want)
		}
	})
	for _, tt := range compareBudgetsCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			failures, hints := compareBudgets(tt.measured, tt.file)
			if !slices.Equal(failures, tt.failures) {
				t.Errorf("failures:\n%q\nwant:\n%q", failures, tt.failures)
			}
			if !slices.Equal(hints, tt.hints) {
				t.Errorf("hints:\n%q\nwant:\n%q", hints, tt.hints)
			}
		})
	}
}

// measureSources measures in-memory files keyed by module-relative path.
func measureSources(t *testing.T, sources map[string]string) measurements {
	t.Helper()
	c := newCollector()
	for _, rel := range sortedKeys(sources) {
		file, err := parser.ParseFile(c.fset, rel, sources[rel], parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		c.measureFile(rel, file)
	}
	return c.finish()
}

// measureModule measures the real tree. Every file and directory is read in
// this process, so go test's cache keys on them and a cached pass never
// hides growth.
func measureModule(t *testing.T) measurements {
	t.Helper()
	root, err := moduleRoot()
	if err != nil {
		t.Fatal(err)
	}
	c := newCollector()
	if err := c.measureTree(root); err != nil {
		t.Fatal(err)
	}
	measured := c.finish()
	if len(measured) == 0 {
		t.Fatal("no Go files measured; the budgets would pass vacuously")
	}
	return measured
}

func compareBudgets(measured measurements, file budgetFile) (failures, hints []string) {
	for _, key := range sortedKeys(measured) {
		m := measured[key]
		entry, listed := file.Entries[key]
		switch {
		case m.value <= m.budget:
		case !listed:
			failures = append(failures, fmt.Sprintf("%s is %d, over the budget of %d, and has no "+
				"budgets.json entry: %s", key, m.value, m.budget, budgetAdvice(key)))
		case m.value > entry:
			failures = append(failures, fmt.Sprintf("%s is %d, over its budgets.json entry of %d: "+
				"%s; never raise an entry", key, m.value, entry, budgetAdvice(key)))
		}
	}
	for _, key := range sortedKeys(file.Entries) {
		if hint := shrinkHint(key, file.Entries[key], measured); hint != "" {
			hints = append(hints, hint)
		}
	}
	for _, key := range sortedKeys(file.Reasons) {
		if _, listed := file.Entries[key]; !listed {
			failures = append(failures, fmt.Sprintf("budgets.json reason for %s has no entry: remove the reason", key))
		}
	}
	return failures, hints
}

func shrinkHint(key string, entry int, measured measurements) string {
	m, ok := measured[key]
	switch {
	case !ok:
		return fmt.Sprintf("remove budgets.json entry %s: nothing measures it any more", key)
	case m.value <= m.budget:
		return fmt.Sprintf("remove budgets.json entry %s: %d is within the budget of %d", key, m.value, m.budget)
	case m.value < entry:
		return fmt.Sprintf("lower budgets.json entry %s from %d to %d", key, entry, m.value)
	}
	return ""
}

// ratchetBudgetFile holds every measurement over its budget at its measured
// value, and keeps the reasons of entries that remain.
func ratchetBudgetFile(measured measurements, old budgetFile) budgetFile {
	next := budgetFile{Entries: map[string]int{}, Reasons: map[string]string{}}
	for key, m := range measured {
		if m.value > m.budget {
			next.Entries[key] = m.value
		}
	}
	for key, reason := range old.Reasons {
		if _, listed := next.Entries[key]; listed {
			next.Reasons[key] = reason
		}
	}
	return next
}

func readBudgetFile(name string) (budgetFile, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return budgetFile{}, err
	}
	var file budgetFile
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return budgetFile{}, fmt.Errorf("decode %s: %w", name, err)
	}
	return file, nil
}

// writeBudgetFile writes sorted keys (encoding/json sorts map keys) with a
// fixed indent, so two ratchet runs on one tree produce identical bytes.
func writeBudgetFile(name string, file budgetFile) error {
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(name, append(data, '\n'), 0o644)
}

// collector accumulates measurements across files. Method and operation
// counts need every file of a package first, so they are added by finish.
type collector struct {
	fset     *token.FileSet
	measured measurements
	methods  map[string]map[string]bool // type-methods key -> distinct method names
	funcs    map[string]map[string]bool // "scope.T" -> non-test package functions whose first parameter is T or *T
	structs  map[string]bool            // "scope.T" of every struct type declaration
}

func newCollector() *collector {
	return &collector{
		fset: token.NewFileSet(), measured: measurements{}, methods: map[string]map[string]bool{},
		funcs: map[string]map[string]bool{}, structs: map[string]bool{},
	}
}

func (c *collector) measureTree(root string) error {
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return skipTestdata(entry, err)
			}
			if !strings.HasSuffix(name, ".go") {
				return nil
			}
			return c.parseFile(root, name)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *collector) parseFile(root, name string) error {
	rel, err := filepath.Rel(root, name)
	if err != nil {
		return err
	}
	file, err := parser.ParseFile(c.fset, name, nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	if !ast.IsGenerated(file) {
		c.measureFile(filepath.ToSlash(rel), file)
	}
	return nil
}

func (c *collector) measureFile(rel string, file *ast.File) {
	lines := c.fset.File(file.Pos()).LineCount()
	scope := path.Dir(rel)
	if strings.HasSuffix(rel, "_test.go") {
		c.measured.keepLargest("file:"+rel, lines, testFileLinesBudget)
	} else {
		c.measured.keepLargest("file:"+rel, lines, fileLinesBudget)
		c.measured.add("package-lines:"+scope, lines, packageLinesBudget)
	}
	if strings.HasSuffix(file.Name.Name, "_test") {
		scope += "_test" // an external test package has its own namespace
	}
	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			c.measureFunc(scope, decl)
			if !strings.HasSuffix(rel, "_test.go") {
				c.addOperand(scope, decl)
			}
		case *ast.GenDecl:
			c.measureStructs(scope, decl)
		}
	}
	c.measureCoupling(rel, file)
}

func (c *collector) measureFunc(scope string, decl *ast.FuncDecl) {
	key := scope + "." + decl.Name.Name
	if decl.Recv != nil {
		typ, printed := receiver(decl.Recv.List[0].Type)
		c.addMethod("type-methods:"+scope+"."+typ, decl.Name.Name)
		key = scope + "." + printed + "." + decl.Name.Name
	}
	if decl.Body != nil {
		lines := c.fset.Position(decl.Body.Rbrace).Line - c.fset.Position(decl.Body.Lbrace).Line
		c.measured.keepLargest("func:"+key, lines, funcLinesBudget)
	}
	c.measured.keepLargest("params:"+key, decl.Type.Params.NumFields(), paramsBudget)
}

func (c *collector) measureStructs(scope string, decl *ast.GenDecl) {
	if decl.Tok != token.TYPE {
		return
	}
	for _, spec := range decl.Specs {
		typeSpec := spec.(*ast.TypeSpec) // go/ast: every spec of a type GenDecl is a TypeSpec
		if structType, ok := typeSpec.Type.(*ast.StructType); ok {
			c.structs[scope+"."+typeSpec.Name.Name] = true
			c.measured.keepLargest("type-fields:"+scope+"."+typeSpec.Name.Name,
				structType.Fields.NumFields(), typeFieldsBudget)
		}
	}
}

// addMethod counts names, not declarations, so a method defined once per
// build tag counts once.
func (c *collector) addMethod(key, name string) {
	if c.methods[key] == nil {
		c.methods[key] = map[string]bool{}
	}
	c.methods[key][name] = true
}

// addOperand counts a package function whose first parameter is T or *T as
// an operation of T, the same as a method (ADR 0011 C6): moving a method to
// a function that takes the type does not take it off the type.
func (c *collector) addOperand(scope string, decl *ast.FuncDecl) {
	if decl.Recv != nil || decl.Type.Params.NumFields() == 0 {
		return
	}
	typ, _ := receiver(decl.Type.Params.List[0].Type)
	key := scope + "." + typ
	if c.funcs[key] == nil {
		c.funcs[key] = map[string]bool{}
	}
	c.funcs[key][decl.Name.Name] = true
}

// finish adds the counts that need every file: methods per type, and the
// operations of each struct type declared in the package.
func (c *collector) finish() measurements {
	for key, names := range c.methods {
		c.measured.keepLargest(key, len(names), typeMethodsBudget)
	}
	for typ := range c.structs {
		ops := len(c.methods["type-methods:"+typ]) + len(c.funcs[typ])
		if ops > 0 {
			c.measured.keepLargest("type-ops:"+typ, ops, typeOpsBudget)
		}
	}
	return c.measured
}

// receiver returns the receiver's base type name and how keys print it: "T"
// for a value receiver, "(*T)" for a pointer one. Type parameters are
// dropped, so (*box[T]).get keys as (*box).get.
func receiver(expr ast.Expr) (typ, printed string) {
	expr = ast.Unparen(expr)
	star, pointer := expr.(*ast.StarExpr)
	if pointer {
		expr = ast.Unparen(star.X)
	}
	switch generic := expr.(type) {
	case *ast.IndexExpr:
		expr = generic.X
	case *ast.IndexListExpr:
		expr = generic.X
	}
	typ = types.ExprString(expr)
	if pointer {
		return typ, "(*" + typ + ")"
	}
	return typ, typ
}
