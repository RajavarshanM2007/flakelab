package ddmin

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"github.com/RajavarshanM2007/flakelab/internal/stats"
)

func makeTestIDs(n int) []string {
	ids := make([]string, n)
	for i := 0; i < n; i++ {
		ids[i] = fmt.Sprintf("test_%03d", i)
	}
	return ids
}

func containsInOrder(subset []string, targets ...string) bool {
	ti := 0
	for _, id := range subset {
		if id == targets[ti] {
			ti++
			if ti == len(targets) {
				return true
			}
		}
	}
	return false
}

func TestHashSubsetOrderAndBoundaries(t *testing.T) {
	if HashSubset([]string{"a", "b"}) == HashSubset([]string{"b", "a"}) {
		t.Fatal("expected different hashes for different orders")
	}
	if HashSubset([]string{"a,b", "c"}) == HashSubset([]string{"a", "b,c"}) {
		t.Fatal("expected length-prefixed hash to distinguish element boundaries")
	}
	if HashSubset([]string{"x", "y"}) != HashSubset([]string{"x", "y"}) {
		t.Fatal("expected deterministic hash for identical ordered slices")
	}
}

func TestSinglePolluterAmong200(t *testing.T) {
	tests := makeTestIDs(200)
	polluter := tests[137]

	seen := make(map[string]int)
	oracle := func(subset []string) (bool, int) {
		key := HashSubset(subset)
		seen[key]++
		if seen[key] > 1 {
			t.Fatalf("oracle called more than once for identical subset %s", key)
		}
		return containsInOrder(subset, polluter), 1
	}

	res, err := Minimize(tests, oracle, Config{})
	if err != nil {
		t.Fatalf("Minimize error: %v", err)
	}
	if !res.Reproduced || !res.Minimal || res.UsedDDMin || res.BudgetExhausted {
		t.Fatalf("unexpected result flags: %+v", res)
	}
	if !reflect.DeepEqual(res.Polluters, []string{polluter}) {
		t.Fatalf("Polluters = %v, want [%s]", res.Polluters, polluter)
	}
	// Bisecting 200 items should take at most 1 + 2*ceil(log2(200)) = 17 calls.
	if res.Evaluations > 17 {
		t.Fatalf("too many evaluations for bisection: got %d, want <= 17", res.Evaluations)
	}
	if res.TotalTrials != res.Evaluations {
		t.Fatalf("TotalTrials = %d, want %d", res.TotalTrials, res.Evaluations)
	}
}

func TestTwoPolluterPair(t *testing.T) {
	tests := makeTestIDs(200)
	p1, p2 := tests[23], tests[168]

	seen := make(map[string]int)
	oracle := func(subset []string) (bool, int) {
		key := HashSubset(subset)
		seen[key]++
		if seen[key] > 1 {
			t.Fatalf("oracle called more than once for identical subset %s", key)
		}
		// Order-dependent pair: p1 must run before p2 to trigger the failure.
		return containsInOrder(subset, p1, p2), 1
	}

	res, err := Minimize(tests, oracle, Config{})
	if err != nil {
		t.Fatalf("Minimize error: %v", err)
	}
	if !res.Reproduced || !res.Minimal || !res.UsedDDMin || res.BudgetExhausted {
		t.Fatalf("unexpected result flags: %+v", res)
	}
	want := []string{p1, p2}
	if !reflect.DeepEqual(res.Polluters, want) {
		t.Fatalf("Polluters = %v, want %v", res.Polluters, want)
	}
	// Falling back from bisect to ddmin(n=2) should reuse cached halves.
	if res.CacheHits == 0 {
		t.Fatalf("expected cache hits when falling back from bisect to ddmin, got 0")
	}
}

func TestTwoPolluterPairSameInitialHalf(t *testing.T) {
	tests := makeTestIDs(64)
	p1, p2 := tests[5], tests[25]

	oracle := func(subset []string) (bool, int) {
		return containsInOrder(subset, p1, p2), 1
	}

	res, err := Minimize(tests, oracle, Config{})
	if err != nil {
		t.Fatalf("Minimize error: %v", err)
	}
	if !res.Reproduced || !res.Minimal || !res.UsedDDMin {
		t.Fatalf("unexpected result flags: %+v", res)
	}
	want := []string{p1, p2}
	if !reflect.DeepEqual(res.Polluters, want) {
		t.Fatalf("Polluters = %v, want %v", res.Polluters, want)
	}
}

func TestNoisyProbabilistic50PercentPolluter(t *testing.T) {
	tests := makeTestIDs(100)
	polluter := tests[61]

	// Use the stats stop rule (p=0.50, <2% miss chance => 6 clean runs to discard)
	// across a deterministic RNG seed to verify end-to-end stability.
	rule, err := stats.NewStopRule(stats.Config{
		ReproRate:   0.50,
		MaxMissProb: 0.02,
	})
	if err != nil {
		t.Fatalf("NewStopRule error: %v", err)
	}

	rng := rand.New(rand.NewSource(42))
	seen := make(map[string]int)
	oracle := func(subset []string) (bool, int) {
		key := HashSubset(subset)
		seen[key]++
		if seen[key] > 1 {
			t.Fatalf("oracle called more than once for identical subset %s", key)
		}
		hasPolluter := containsInOrder(subset, polluter)
		out := rule.Run(func() bool {
			return hasPolluter && rng.Float64() < 0.50
		})
		return out.Failed, out.Trials
	}

	res, err := Minimize(tests, oracle, Config{})
	if err != nil {
		t.Fatalf("Minimize error: %v", err)
	}
	if !res.Reproduced || !res.Minimal || res.BudgetExhausted {
		t.Fatalf("unexpected result flags: %+v", res)
	}
	if !reflect.DeepEqual(res.Polluters, []string{polluter}) {
		t.Fatalf("Polluters = %v, want [%s]", res.Polluters, polluter)
	}
	if res.TotalTrials <= res.Evaluations {
		t.Fatalf("expected multiple noisy trials per evaluation: evals=%d trials=%d", res.Evaluations, res.TotalTrials)
	}
}

func TestBudgetExhaustion(t *testing.T) {
	tests := makeTestIDs(200)
	polluter := tests[175]

	calls := 0
	oracle := func(subset []string) (bool, int) {
		calls++
		return containsInOrder(subset, polluter), 1
	}

	const budget = 5
	res, err := Minimize(tests, oracle, Config{Budget: budget})
	if err != nil {
		t.Fatalf("Minimize error: %v", err)
	}
	if !res.BudgetExhausted {
		t.Fatalf("expected BudgetExhausted=true, got %+v", res)
	}
	if res.Minimal {
		t.Fatalf("expected Minimal=false when budget exhausted, got %+v", res)
	}
	if !res.Reproduced {
		t.Fatalf("expected Reproduced=true, got %+v", res)
	}
	if res.Evaluations != budget || calls != budget {
		t.Fatalf("budget mismatch: res.Evaluations=%d oracle calls=%d want=%d", res.Evaluations, calls, budget)
	}
	if len(res.Polluters) >= len(tests) {
		t.Fatalf("expected budget-limited search to shrink below %d tests, got %d", len(tests), len(res.Polluters))
	}
	if !containsInOrder(res.Polluters, polluter) {
		t.Fatalf("returned set does not contain polluter %s", polluter)
	}
}

func TestCacheReuseAcrossMinimizerCalls(t *testing.T) {
	tests := []string{"a", "b", "c", "d"}
	m := NewMinimizer()

	calls := 0
	oracle := func(subset []string) (bool, int) {
		calls++
		return containsInOrder(subset, "c"), 1
	}

	res1, err := m.Minimize(tests, oracle, Config{})
	if err != nil {
		t.Fatalf("first Minimize error: %v", err)
	}
	firstCalls := calls

	// Second call with the same Minimizer should serve every lookup from cache.
	res2, err := m.Minimize(tests, oracle, Config{Budget: 1})
	if err != nil {
		t.Fatalf("second Minimize error: %v", err)
	}
	if calls != firstCalls {
		t.Fatalf("expected 0 new oracle calls on cached rerun, got %d", calls-firstCalls)
	}
	if res2.Evaluations != 0 || res2.CacheHits == 0 {
		t.Fatalf("expected cache hits and 0 evaluations, got %+v", res2)
	}
	if !reflect.DeepEqual(res1.Polluters, res2.Polluters) {
		t.Fatalf("Polluters mismatch: %v vs %v", res1.Polluters, res2.Polluters)
	}
}

func TestNonReproducingAndEdgeCases(t *testing.T) {
	tests := makeTestIDs(10)
	res, err := Minimize(tests, func(subset []string) (bool, int) {
		return false, 1
	}, Config{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Reproduced || len(res.Polluters) != 0 || res.Evaluations != 1 {
		t.Fatalf("unexpected non-reproducing result: %+v", res)
	}

	// Empty input.
	res, err = Minimize(nil, func(subset []string) (bool, int) {
		t.Fatal("oracle should not be called on empty input")
		return false, 0
	}, Config{})
	if err != nil || res.Reproduced || len(res.Polluters) != 0 {
		t.Fatalf("unexpected empty input result: (%+v, %v)", res, err)
	}

	// Invalid config.
	if _, err := Minimize(tests, func([]string) (bool, int) { return false, 0 }, Config{Budget: -1}); err == nil {
		t.Fatal("expected error for negative budget")
	}
	if _, err := Minimize(tests, nil, Config{}); err == nil {
		t.Fatal("expected error for nil oracle")
	}
}
