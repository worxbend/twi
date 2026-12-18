package archtest

import (
	"go/ast"
	"path"
	"slices"
	"strings"
	"testing"
)

// The test-coupling budgets count how often internal/app tests reach past
// shellHarness (internal/app/harness_test.go) into the shell model (T-006,
// TEST-002, TEST-5). Each metric is a syntactic count over the package's
// _test.go files except harness_test.go, so comments and strings never count,
// and each key is "test-coupling:internal/app.<metric>" with a budget of 0:
// every reach needs a budgets.json entry, and entries only go down, through
// the same -ratchet as the size budgets.
const (
	couplingDir     = "internal/app"
	couplingHarness = "harness_test.go"
	couplingPrefix  = "test-coupling:" + couplingDir + "."
	couplingAdvice  = "drive the model through shellHarness (" + couplingDir + "/" + couplingHarness + ") instead"
)

// couplingMetrics are the measured counts:
//   - updated_shellmodel_casts: x.(shellModel), a tea.Model cast back by
//     hand; mustShell in the harness is the one cast.
//   - active_channel_state_calls: calls of activeChannelState, which read
//     channelState fields directly.
//   - harness_model_reach: x.m, a test reaching past the harness into its
//     shellModel, whatever the harness variable is called.
//   - harness_channel_reach: x.channel(...) calls, a test holding a
//     channelState to read or write its fields.
//   - harness_literals: shellHarness{...} literals, a harness built by hand
//     instead of by newHarness and its siblings.
//   - direct_model_constructions: calls of couplingConstructors, a shellModel
//     built by hand instead of through shellHarness.
var couplingMetrics = []string{
	"updated_shellmodel_casts", "active_channel_state_calls", "harness_model_reach",
	"harness_channel_reach", "harness_literals", "direct_model_constructions",
}

var couplingConstructors = []string{
	"newMockModel", "newMockModelWithClock", "newLiveModelWithClock", "newLiveModelWithClockAndOptions",
}

// measureCoupling adds the coupling counts of one file of the module. Every
// metric is recorded, at 0 too, once the package has a counted file.
func (c *collector) measureCoupling(rel string, file *ast.File) {
	if path.Dir(rel) != couplingDir || !strings.HasSuffix(rel, "_test.go") || path.Base(rel) == couplingHarness {
		return
	}
	counts := couplingCounts(file)
	for _, metric := range couplingMetrics {
		c.measured.add(couplingPrefix+metric, counts[metric], 0)
	}
}

func couplingCounts(file *ast.File) map[string]int {
	counts := map[string]int{}
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.TypeAssertExpr:
			if isIdent(node.Type, "shellModel") {
				counts["updated_shellmodel_casts"]++
			}
		case *ast.SelectorExpr:
			if node.Sel.Name == "m" {
				counts["harness_model_reach"]++
			}
		case *ast.CompositeLit:
			if isIdent(node.Type, "shellHarness") {
				counts["harness_literals"]++
			}
		case *ast.CallExpr:
			countCouplingCall(counts, node.Fun)
		}
		return true
	})
	return counts
}

func countCouplingCall(counts map[string]int, fun ast.Expr) {
	switch fun := ast.Unparen(fun).(type) {
	case *ast.Ident:
		switch {
		case fun.Name == "activeChannelState":
			counts["active_channel_state_calls"]++
		case slices.Contains(couplingConstructors, fun.Name):
			counts["direct_model_constructions"]++
		}
	case *ast.SelectorExpr:
		switch fun.Sel.Name {
		case "activeChannelState":
			counts["active_channel_state_calls"]++
		case "channel":
			counts["harness_channel_reach"]++
		}
	}
}

func isIdent(expr ast.Expr, name string) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == name
}

// budgetAdvice is what a failure over a budget tells the author to do.
func budgetAdvice(key string) string {
	if strings.HasPrefix(key, couplingPrefix) {
		return couplingAdvice
	}
	return "split it"
}

// TestCouplingMeasurements runs the coupling counts on synthetic files, so a
// broken matcher cannot pass silently against the real tests.
func TestCouplingMeasurements(t *testing.T) {
	t.Parallel()
	const reaching = `package app

func TestReach(t *testing.T) {
	h := newHarness(t, newMockModel("alpha"))
	other := &shellHarness{t: t, m: newLiveModelWithClock("beta", cfg, nil, nil)}
	_ = h.m.focus // h.m in a comment does not count, nor does "h.m" in a string
	_ = other.m
	_ = h.channel("alpha").draft
	_ = h.m.activeChannelState()
	_ = activeChannelState(h.m)
	_, _ = model.(shellModel)
	_ = shellHarness{}
	_ = h.mu
}
`
	const harness = "package app\n\nfunc newHarness() *shellHarness { return &shellHarness{m: newMockModel(\"a\")} }\n"
	got := measureSources(t, map[string]string{
		"internal/app/reach_test.go":       reaching,
		"internal/app/harness_test.go":     harness,
		"internal/app/model.go":            "package app\n\nfunc f() { _ = x.m }\n",
		"internal/app/widget/view_test.go": "package widget\n\nfunc g() { _ = h.m }\n",
	})
	want := map[string]int{
		"updated_shellmodel_casts": 1, "active_channel_state_calls": 2, "harness_model_reach": 4,
		"harness_channel_reach": 1, "harness_literals": 2, "direct_model_constructions": 2,
	}
	for _, metric := range couplingMetrics {
		if m := got[couplingPrefix+metric]; m.value != want[metric] || m.budget != 0 {
			t.Errorf("%s = %+v, want value %d and budget 0", metric, m, want[metric])
		}
	}
	for key := range got {
		if strings.HasPrefix(key, "test-coupling:") && !strings.HasPrefix(key, couplingPrefix) {
			t.Errorf("%s: only %s tests are counted", key, couplingDir)
		}
	}
}
