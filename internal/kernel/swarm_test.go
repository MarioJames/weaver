package kernel

import (
	"strings"
	"testing"

	"github.com/MarioJames/weaver/internal/engine"
)

// Every candidate rated at or above the requirement competes on one
// weighted score — first-attempt acceptance and quota over median duration,
// discounted by running load — however the ratings compare. Picks take
// weighted round-robin turns on the scores, so packages spread in
// proportion to them.
func TestRoutingWeightedAcrossTiers(t *testing.T) {
	mid := func() *routeWorker { return candidate("mid", 6, 5, 1200, 1) }
	strong := func() *routeWorker { return candidate("strong", 8.5, 10, 60, 1) }

	rt := &routing{Workers: []*routeWorker{strong(), mid()}}
	w, _, note := rt.pick("", "", 6)
	if w == nil || w.ID != "strong" || !strings.Contains(note, "加权") {
		t.Fatalf("level 6 should go to the higher-scored stronger candidate: %v %s", w, note)
	}
	// A candidate rated below the requirement never qualifies, however
	// good its measured score is.
	if w, _, _ := rt.pick("", "", 6.5); w == nil || w.ID != "strong" {
		t.Fatalf("level 6.5 needs the stronger candidate: %v", w)
	}
	rt = &routing{Workers: []*routeWorker{candidate("fastlow", 7, 10, 60, 1), candidate("slowhigh", 7.5, 2, 900, 1)}}
	if w, _, _ := rt.pick("", "", 7.5); w == nil || w.ID != "slowhigh" {
		t.Fatalf("level 7.5 must exclude the faster under-rated candidate: %v", w)
	}

	// A full or unavailable candidate overflows to the next score instead of
	// queueing.
	full := strong()
	full.MaxParallel, full.Running = 2, 2
	rt = &routing{Workers: []*routeWorker{full, mid()}}
	if w, _, _ := rt.pick("", "", 6); w == nil || w.ID != "mid" {
		t.Fatalf("overflow past a full candidate: %v", w)
	}
	down := strong()
	down.Accounts[0].Ready, down.Accounts[0].Reason = false, "账号未就绪"
	rt = &routing{Workers: []*routeWorker{down, mid()}}
	if w, _, _ := rt.pick("", "", 6); w == nil || w.ID != "mid" {
		t.Fatalf("overflow past an unavailable candidate: %v", w)
	}

	// Measured scores in a 3:1 ratio across tiers, proximity-discounted to
	// 2.25:1 (slow is 0.5 above the requirement, fast is 1.0), split a
	// simultaneous batch 5:3: the load discount (running+1) presses the
	// score of candidates already picked in the batch, favouring the
	// emptier one.
	rt = &routing{Workers: []*routeWorker{candidate("slow", 6.5, 8, 900, 1), candidate("fast", 7, 8, 300, 1)}}
	counts := map[string]int{}
	for i := 0; i < 8; i++ {
		w, _, _ := rt.pick("", "", 6)
		counts[w.ID]++
	}
	if counts["fast"] != 5 || counts["slow"] != 3 {
		t.Fatalf("weighted spread across tiers: %v", counts)
	}
}

// Rating proximity is part of the score: with identical measured stats the
// candidate rated just above the requirement takes the larger share.
func TestRoutingProximityBonus(t *testing.T) {
	rt := &routing{Workers: []*routeWorker{candidate("far", 8.5, 8, 600, 1), candidate("near", 7, 8, 600, 1)}}
	counts := map[string]int{}
	for i := 0; i < 4; i++ {
		for _, w := range rt.Workers {
			w.Running = 0
		}
		w, _, _ := rt.pick("", "", 7)
		counts[w.ID]++
	}
	if counts["near"] != 3 || counts["far"] != 1 {
		t.Fatalf("proximity share = %v, want near 3, far 1", counts)
	}
}

// Sequential dispatches that arrive with nothing running still split by
// score ratio: the round-robin credits persist across picks, so the weaker
// candidate keeps receiving its share instead of the stronger one taking
// every idle package until it happens to be loaded. Measured scores are
// 2.75:1 for ember, proximity (deepseek exactly at the requirement, ember
// half a step above) brings the effective ratio to 1.83:1.
func TestRoutingWeightedSequentialShare(t *testing.T) {
	rt := &routing{Workers: []*routeWorker{candidate("deepseek", 7, 8, 1100, 1), candidate("ember", 7.5, 8, 400, 1)}}
	counts := map[string]int{}
	for i := 0; i < 15; i++ {
		for _, w := range rt.Workers {
			w.Running = 0 // previous package finished before this dispatch
		}
		w, _, _ := rt.pick("", "", 7)
		counts[w.ID]++
	}
	if counts["ember"] != 10 || counts["deepseek"] != 5 {
		t.Fatalf("sequential share at a 1.83:1 effective ratio = %v, want ember 10, deepseek 5", counts)
	}
}

func (f *fixture) rate(id string, score float64) {
	f.t.Helper()
	if _, err := f.k.SetWorker(WorkerInput{ID: id, Intelligence: &score}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) current(id string) *Attempt {
	f.t.Helper()
	p, err := f.k.Package(id)
	if err != nil || p.Current == nil {
		f.t.Fatalf("package %s has no attempt: %v", id, err)
	}
	return p.Current
}

// An attempt that was not accepted moves the package one tier up, so rating a
// package low costs one retry at most.
func TestNextAttemptEscalatesPastTheCandidateThatWasNotAccepted(t *testing.T) {
	f := newFixture(t)
	f.rate("alpha", 6)
	f.rate("beta", 7.5)
	ids := f.submit(f.mission(), PackageInput{Intelligence: 6, Key: "x", Instruction: "x"})
	if a := f.current(ids["x"]); a.Worker != "alpha" {
		t.Fatalf("first attempt: %s", a.Worker)
	}
	f.succeed(ids["x"], 1, "done")
	if _, err := f.k.Verdict(ids["x"], "return", "漏了相邻情况"); err != nil {
		t.Fatal(err)
	}
	a := f.current(ids["x"])
	if a.N != 2 || a.Worker != "beta" || !strings.Contains(a.RouteNote, "升档") {
		t.Fatalf("returned package should escalate: %+v", a)
	}

	// Nothing is rated above beta: the package stays in its own pool rather than waiting forever.
	f.succeed(ids["x"], 2, "done")
	if _, err := f.k.Verdict(ids["x"], "return", "还是不对"); err != nil {
		t.Fatal(err)
	}
	if a := f.current(ids["x"]); a.N != 3 || a.Worker != "beta" || f.state(ids["x"]) != StateLaunch {
		t.Fatalf("no higher tier: %+v", a)
	}
}

func TestRetryAfterAFailureAvoidsTheFailedTier(t *testing.T) {
	f := newFixture(t)
	f.rate("alpha", 5)
	f.rate("beta", 6)
	ids := f.submit(f.mission(), PackageInput{Intelligence: 4.5, Key: "x", Instruction: "x"})
	id := attemptID(ids["x"], 1)
	f.k.Handed(id, engine.ModeCold, "unit")
	f.k.Finished(id, engine.Outcome{FailureKind: engine.FailVendor, FailureMessage: "Variant unavailable"})
	if f.state(ids["x"]) != StateFailed {
		t.Fatal(f.state(ids["x"]))
	}
	if _, err := f.k.Retry(ids["x"], ""); err != nil {
		t.Fatal(err)
	}
	if a := f.current(ids["x"]); a.N != 2 || a.Worker != "beta" {
		t.Fatalf("retry should leave the failed candidate: %+v", a)
	}
}

// A pinned package keeps its candidate on every attempt.
func TestPinnedPackageDoesNotEscalate(t *testing.T) {
	f := newFixture(t)
	f.rate("alpha", 6)
	f.rate("beta", 7.5)
	ids := f.submit(f.mission(), PackageInput{Intelligence: 6, Key: "x", Instruction: "x", Worker: "alpha"})
	f.succeed(ids["x"], 1, "done")
	if _, err := f.k.Verdict(ids["x"], "return", "再来"); err != nil {
		t.Fatal(err)
	}
	if a := f.current(ids["x"]); a.N != 2 || a.Worker != "alpha" {
		t.Fatalf("%+v", a)
	}
}

func plan(t *testing.T, f *fixture, mission string, packages ...PackageInput) *PlanResult {
	t.Helper()
	res, err := f.k.SubmitPlan("", PlanInput{Mission: mission, Packages: packages})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func advised(res *PlanResult, text string) bool {
	for _, a := range res.Advice {
		if strings.Contains(a, text) {
			return true
		}
	}
	return false
}

// The reply to a plan says how wide it really is, and says so when the shape
// cannot be faster than the owner doing the work.
func TestPlanReplyReportsShapeAndWeakPlans(t *testing.T) {
	f := newFixture(t)
	f.rate("beta", 9)
	level := func(key string, n float64, deps ...string) PackageInput {
		return PackageInput{Intelligence: n, Key: key, Instruction: "x", DependsOn: deps}
	}

	// Three packages with one prerequisite: only one starts.
	res := plan(t, f, f.mission(), level("base", 5), level("a", 5, "base"), level("b", 5, "base"))
	if res.Shape.Packages != 3 || res.Shape.Ready != 1 || res.Shape.Waves != 2 {
		t.Fatalf("%+v", res.Shape)
	}
	if !advised(res, "只有 1 个包能立即开工") {
		t.Fatalf("narrow plan not flagged: %v", res.Advice)
	}

	// A wide plan of well-specified packages needs no advice.
	res = plan(t, f, f.mission(), level("a", 5), level("b", 5), level("c", 5), level("d", 5, "a", "b", "c"))
	if res.Shape.Ready != 3 || res.Shape.Waves != 2 || len(res.Advice) != 0 {
		t.Fatalf("%+v %v", res.Shape, res.Advice)
	}

	// Too many packages left at 8 or above.
	res = plan(t, f, f.mission(), level("a", 8), level("b", 8.5), level("c", 5), level("d", 5))
	if res.Shape.High != 2 || !advised(res, "8 分以上") {
		t.Fatalf("%+v %v", res.Shape, res.Advice)
	}

	// A dependency on a package already accepted in the mission does not hold anything back.
	m := f.mission()
	first := plan(t, f, m, level("a", 5), level("b", 5), level("c", 5))
	if advised(first, "连续") {
		t.Fatal(first.Advice)
	}
	for _, p := range first.Packages {
		f.succeed(p.ID, 1, "ok")
		if _, err := f.k.Verdict(p.ID, "accept", ""); err != nil {
			t.Fatal(err)
		}
	}
	res = plan(t, f, m, level("d", 5, "a"), level("e", 5, "a"), level("g", 5, "b"))
	if res.Shape.Ready != 3 || res.Shape.Waves != 1 {
		t.Fatalf("%+v", res.Shape)
	}

	// A package added beside a running wave widens it.
	if add := plan(t, f, m, level("h", 5)); add.Shape.Parallel != 4 || len(add.Advice) != 0 {
		t.Fatalf("%+v %v", add.Shape, add.Advice)
	}

	// One single-package plan after another is serial work.
	m = f.mission()
	one := plan(t, f, m, level("h", 5))
	if !advised(one, "只有 1 个包能立即开工") || advised(one, "连续") {
		t.Fatalf("first single-package plan: %v", one.Advice)
	}
	f.succeed(one.Packages[0].ID, 1, "ok")
	if _, err := f.k.Verdict(one.Packages[0].ID, "accept", ""); err != nil {
		t.Fatal(err)
	}
	two := plan(t, f, m, level("i", 5))
	if !advised(two, "连续第 2 份单包计划") {
		t.Fatalf("chain of single-package plans not flagged: %v", two.Advice)
	}
}
