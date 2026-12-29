package stats

import (
	"math"
	"testing"
)

func TestRequiredCleanRuns(t *testing.T) {
	tests := []struct {
		name      string
		reproRate float64
		maxMiss   float64
		want      int
		wantErr   bool
	}{
		{name: "50% repro, <2% miss", reproRate: 0.50, maxMiss: 0.02, want: 6},
		{name: "20% repro, <2% miss", reproRate: 0.20, maxMiss: 0.02, want: 18},
		{name: "100% repro", reproRate: 1.00, maxMiss: 0.02, want: 1},
		{name: "10% repro, <5% miss", reproRate: 0.10, maxMiss: 0.05, want: 29},
		{name: "exact boundary strictly less", reproRate: 0.50, maxMiss: 0.25, want: 3},
		{name: "invalid zero rate", reproRate: 0, maxMiss: 0.02, wantErr: true},
		{name: "invalid negative rate", reproRate: -0.1, maxMiss: 0.02, wantErr: true},
		{name: "invalid rate > 1", reproRate: 1.1, maxMiss: 0.02, wantErr: true},
		{name: "invalid zero miss", reproRate: 0.5, maxMiss: 0, wantErr: true},
		{name: "invalid miss == 1", reproRate: 0.5, maxMiss: 1, wantErr: true},
		{name: "NaN rate", reproRate: math.NaN(), maxMiss: 0.02, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RequiredCleanRuns(tc.reproRate, tc.maxMiss)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %d", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("RequiredCleanRuns(%.2f, %.2f) = %d, want %d", tc.reproRate, tc.maxMiss, got, tc.want)
			}
			if miss := MissProbability(tc.reproRate, got); miss >= tc.maxMiss {
				t.Fatalf("miss probability at k=%d is %f, want < %f", got, miss, tc.maxMiss)
			}
			if got > 1 {
				if prevMiss := MissProbability(tc.reproRate, got-1); prevMiss < tc.maxMiss {
					t.Fatalf("k=%d is not minimal: k=%d already gives miss %f < %f", got, got-1, prevMiss, tc.maxMiss)
				}
			}
		})
	}
}

func TestRequiredFailRuns(t *testing.T) {
	got, err := RequiredFailRuns(0, 0.02)
	if err != nil || got != 1 {
		t.Fatalf("fp=0: got (%d, %v), want (1, nil)", got, err)
	}

	// fp=0.05, beta=0.02 -> 0.05^1=0.05 >= 0.02, 0.05^2=0.0025 < 0.02 => 2
	got, err = RequiredFailRuns(0.05, 0.02)
	if err != nil || got != 2 {
		t.Fatalf("fp=0.05, beta=0.02: got (%d, %v), want (2, nil)", got, err)
	}

	// fp=0.20, beta=0.02 -> 3
	got, err = RequiredFailRuns(0.20, 0.02)
	if err != nil || got != 3 {
		t.Fatalf("fp=0.20, beta=0.02: got (%d, %v), want (3, nil)", got, err)
	}
}

func TestZeroFailureUpperBoundConsistency(t *testing.T) {
	// At 98% confidence (alpha=0.02), 6 clean runs pushes the upper bound below 0.50.
	if ub := ZeroFailureUpperBound(6, 0.98); ub >= 0.50 {
		t.Fatalf("ZeroFailureUpperBound(6, 0.98) = %f, want < 0.50", ub)
	}
	// At 98% confidence, 5 clean runs is NOT enough to rule out 0.50.
	if ub := ZeroFailureUpperBound(5, 0.98); ub < 0.50 {
		t.Fatalf("ZeroFailureUpperBound(5, 0.98) = %f, want >= 0.50", ub)
	}
	// At 98% confidence, 18 clean runs pushes the upper bound below 0.20.
	if ub := ZeroFailureUpperBound(18, 0.98); ub >= 0.20 {
		t.Fatalf("ZeroFailureUpperBound(18, 0.98) = %f, want < 0.20", ub)
	}
}

func TestWilsonInterval(t *testing.T) {
	low, high := WilsonInterval(0, 0, Z95)
	if low != 0 || high != 1 {
		t.Fatalf("total=0: got [%f, %f], want [0, 1]", low, high)
	}

	// 0/6 failures: lower bound is 0, upper bound is strictly inside (0, 1).
	low, high = WilsonInterval(0, 6, Z95)
	if low != 0 || high <= 0 || high >= 1 {
		t.Fatalf("0/6: got [%f, %f], want low=0 and 0 < high < 1", low, high)
	}

	// 50/100: symmetric around 0.50, roughly [0.404, 0.596].
	low, high = WilsonInterval(50, 100, Z95)
	if math.Abs((low+high)/2-0.5) > 1e-9 {
		t.Fatalf("50/100 not symmetric around 0.5: [%f, %f]", low, high)
	}
	if low < 0.39 || low > 0.42 || high < 0.58 || high > 0.61 {
		t.Fatalf("50/100 unexpected bounds: [%f, %f]", low, high)
	}

	// 10/10: upper bound clamped at 1, lower bound > 0.7.
	low, high = WilsonInterval(10, 10, Z95)
	if high != 1 || low <= 0.7 {
		t.Fatalf("10/10 unexpected bounds: [%f, %f]", low, high)
	}
}

func TestStopRuleAsymmetryAndDecisions(t *testing.T) {
	rule, err := NewStopRule(DefaultConfig())
	if err != nil {
		t.Fatalf("NewStopRule failed: %v", err)
	}
	if rule.MinFailToKeep != 1 {
		t.Fatalf("MinFailToKeep = %d, want 1", rule.MinFailToKeep)
	}
	if rule.MinCleanToDiscard != 6 {
		t.Fatalf("MinCleanToDiscard = %d, want 6", rule.MinCleanToDiscard)
	}
	if rule.MinCleanToDiscard <= rule.MinFailToKeep {
		t.Fatalf("expected asymmetric rule (clean %d > fail %d)", rule.MinCleanToDiscard, rule.MinFailToKeep)
	}

	// 1 failure immediately keeps.
	if d := rule.Evaluate(1, 0); d != DecisionKeep {
		t.Fatalf("Evaluate(1,0) = %v, want keep", d)
	}
	// 5 clean runs still continues.
	if d := rule.Evaluate(0, 5); d != DecisionContinue {
		t.Fatalf("Evaluate(0,5) = %v, want continue", d)
	}
	// 6 clean runs discards.
	if d := rule.Evaluate(0, 6); d != DecisionDiscard {
		t.Fatalf("Evaluate(0,6) = %v, want discard", d)
	}

	// 20% repro rate requires 18 clean runs to discard.
	rule20, err := NewStopRule(Config{
		ReproRate:   0.20,
		MaxMissProb: 0.02,
	})
	if err != nil {
		t.Fatalf("NewStopRule(0.20) failed: %v", err)
	}
	if rule20.MinCleanToDiscard != 18 {
		t.Fatalf("MinCleanToDiscard(0.20) = %d, want 18", rule20.MinCleanToDiscard)
	}
}

func TestStopRuleRun(t *testing.T) {
	rule, err := NewStopRule(DefaultConfig())
	if err != nil {
		t.Fatalf("NewStopRule failed: %v", err)
	}

	// Fails on 3rd trial -> keeps after exactly 3 trials.
	calls := 0
	out := rule.Run(func() bool {
		calls++
		return calls == 3
	})
	if !out.Failed || out.Decision != DecisionKeep || out.Trials != 3 || out.Failures != 1 || out.Cleans != 2 {
		t.Fatalf("unexpected keep outcome: %+v", out)
	}

	// Always clean -> discards after exactly 6 trials.
	out = rule.Run(func() bool { return false })
	if out.Failed || out.Decision != DecisionDiscard || out.Trials != 6 || out.Failures != 0 || out.Cleans != 6 {
		t.Fatalf("unexpected discard outcome: %+v", out)
	}
	if out.CILow != 0 || out.CIHigh >= 1 {
		t.Fatalf("unexpected CI for 0/6: [%f, %f]", out.CILow, out.CIHigh)
	}
}

func TestStopRuleWithFalsePositives(t *testing.T) {
	rule, err := NewStopRule(Config{
		ReproRate:         0.50,
		MaxMissProb:       0.02,
		FalsePositiveRate: 0.05,
		MaxFalseKeepProb:  0.02,
	})
	if err != nil {
		t.Fatalf("NewStopRule with fp failed: %v", err)
	}
	// Still requires strictly more clean runs to discard (6) than failures to keep (2).
	if rule.MinFailToKeep != 2 || rule.MinCleanToDiscard != 6 {
		t.Fatalf("got fail=%d clean=%d, want fail=2 clean=6", rule.MinFailToKeep, rule.MinCleanToDiscard)
	}
	if d := rule.Evaluate(1, 0); d != DecisionContinue {
		t.Fatalf("1 failure with fpRate=0.05 should continue, got %v", d)
	}
	if d := rule.Evaluate(2, 0); d != DecisionKeep {
		t.Fatalf("2 failures with fpRate=0.05 should keep, got %v", d)
	}

	// Single spurious failure followed by many cleans eventually discards via Wilson bound.
	calls := 0
	out := rule.Run(func() bool {
		calls++
		return calls == 1
	})
	if out.Failed || out.Decision != DecisionDiscard {
		t.Fatalf("expected discard after 1 spurious failure and cleans, got %+v", out)
	}
}

func TestStopRuleMaxTrialsInconclusive(t *testing.T) {
	rule, err := NewStopRule(Config{
		ReproRate:   0.20,
		MaxMissProb: 0.02,
		MaxTrials:   4,
	})
	if err != nil {
		t.Fatalf("NewStopRule failed: %v", err)
	}
	out := rule.Run(func() bool { return false })
	if out.Decision != DecisionInconclusive || out.Failed || out.Trials != 4 {
		t.Fatalf("expected inconclusive after 4 trials, got %+v", out)
	}
}
