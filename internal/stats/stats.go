// Package stats implements confidence-interval and asymmetric stopping-rule
// math for a noisy binary failure-reproduction oracle.
//
// In order-dependent flaky test debugging, a false negative (discarding a
// subset that actually contains a polluter because it happened to pass) is
// much more costly than a false positive (keeping a subset a bit longer).
// StopRule therefore requires strictly more clean runs to discard a subset
// than failing runs to keep it.
package stats

import (
	"errors"
	"fmt"
	"math"
)

const (
	// DefaultReproRate is the default assumed minimum failure reproduction
	// probability of a true polluter subset.
	DefaultReproRate = 0.50

	// DefaultMaxMissProb is the default upper bound on the probability of
	// discarding a subset that truly reproduces at DefaultReproRate.
	DefaultMaxMissProb = 0.02

	// DefaultMaxFalseKeepProb is the default upper bound on the probability of
	// keeping a non-reproducing subset when FalsePositiveRate > 0.
	DefaultMaxFalseKeepProb = 0.02

	// Z95 is the two-sided 95% standard normal critical value.
	Z95 = 1.959963984540054

	// Z98 is the two-sided 98% standard normal critical value.
	Z98 = 2.3263478740408408

	// Z99 is the two-sided 99% standard normal critical value.
	Z99 = 2.5758293035489004
)

// Decision is the stopping-rule verdict after observing oracle trials.
type Decision int

const (
	// DecisionContinue indicates more trials are needed before deciding.
	DecisionContinue Decision = iota
	// DecisionKeep indicates the subset reproduced reliably enough to keep.
	DecisionKeep
	// DecisionDiscard indicates enough clean runs occurred to discard the subset.
	DecisionDiscard
	// DecisionInconclusive indicates MaxTrials was reached without a clear verdict.
	DecisionInconclusive
)

func (d Decision) String() string {
	switch d {
	case DecisionContinue:
		return "continue"
	case DecisionKeep:
		return "keep"
	case DecisionDiscard:
		return "discard"
	case DecisionInconclusive:
		return "inconclusive"
	default:
		return fmt.Sprintf("Decision(%d)", int(d))
	}
}

// Config configures the asymmetric stopping rule for a noisy binary oracle.
type Config struct {
	// ReproRate is the assumed minimum probability p in (0, 1] that a true
	// polluter subset fails on a single trial.
	ReproRate float64

	// MaxMissProb is the upper bound alpha in (0, 1) on the probability of
	// falsely discarding a subset whose true reproduction rate is >= ReproRate.
	MaxMissProb float64

	// FalsePositiveRate is the assumed probability in [0, 1) of a spurious
	// failure on a clean (non-polluting) subset. When 0, a single failure
	// immediately confirms the subset.
	FalsePositiveRate float64

	// MaxFalseKeepProb is the upper bound beta in (0, 1) on the probability of
	// falsely keeping a clean subset when FalsePositiveRate > 0.
	MaxFalseKeepProb float64

	// MaxTrials is an optional hard cap on trials per subset evaluation.
	// When 0, the stop rule uses MinCleanToDiscard when FalsePositiveRate == 0,
	// or a bounded fallback when FalsePositiveRate > 0.
	MaxTrials int
}

// DefaultConfig returns a Config with p=0.50, <2% miss chance, and no false positives.
func DefaultConfig() Config {
	return Config{
		ReproRate:         DefaultReproRate,
		MaxMissProb:       DefaultMaxMissProb,
		FalsePositiveRate: 0,
		MaxFalseKeepProb:  DefaultMaxFalseKeepProb,
	}
}

// Validate checks that all Config fields are within valid mathematical bounds.
func (c Config) Validate() error {
	if math.IsNaN(c.ReproRate) || c.ReproRate <= 0 || c.ReproRate > 1 {
		return errors.New("stats: ReproRate must be in (0, 1]")
	}
	if math.IsNaN(c.MaxMissProb) || c.MaxMissProb <= 0 || c.MaxMissProb >= 1 {
		return errors.New("stats: MaxMissProb must be in (0, 1)")
	}
	if math.IsNaN(c.FalsePositiveRate) || c.FalsePositiveRate < 0 || c.FalsePositiveRate >= 1 {
		return errors.New("stats: FalsePositiveRate must be in [0, 1)")
	}
	if c.FalsePositiveRate > 0 {
		if math.IsNaN(c.MaxFalseKeepProb) || c.MaxFalseKeepProb <= 0 || c.MaxFalseKeepProb >= 1 {
			return errors.New("stats: MaxFalseKeepProb must be in (0, 1) when FalsePositiveRate > 0")
		}
		if c.FalsePositiveRate >= c.ReproRate {
			return errors.New("stats: FalsePositiveRate must be strictly less than ReproRate")
		}
	}
	if c.MaxTrials < 0 {
		return errors.New("stats: MaxTrials must be >= 0")
	}
	return nil
}

// RequiredCleanRuns returns the smallest integer k >= 1 such that a subset with
// reproduction probability reproRate has strictly less than maxMissProb chance
// of producing k consecutive clean (passing) runs:
//
//	(1 - reproRate)^k < maxMissProb
//
// Examples (maxMissProb = 0.02):
//   - reproRate = 0.50 -> 6  (0.5^6 = 0.015625 < 0.02)
//   - reproRate = 0.20 -> 18 (0.8^18 = 0.018014 < 0.02)
func RequiredCleanRuns(reproRate, maxMissProb float64) (int, error) {
	if math.IsNaN(reproRate) || reproRate <= 0 || reproRate > 1 {
		return 0, errors.New("stats: reproRate must be in (0, 1]")
	}
	if math.IsNaN(maxMissProb) || maxMissProb <= 0 || maxMissProb >= 1 {
		return 0, errors.New("stats: maxMissProb must be in (0, 1)")
	}
	if reproRate == 1 {
		return 1, nil
	}

	missPerRun := 1 - reproRate
	k := int(math.Ceil(math.Log(maxMissProb) / math.Log(missPerRun)))
	if k < 1 {
		k = 1
	}
	// Correct for floating-point rounding near exact boundaries.
	for k > 1 && math.Pow(missPerRun, float64(k-1)) < maxMissProb {
		k--
	}
	for math.Pow(missPerRun, float64(k)) >= maxMissProb {
		k++
	}
	return k, nil
}

// RequiredFailRuns returns the smallest integer m >= 1 such that a clean subset
// with spurious failure rate falsePositiveRate has strictly less than
// maxFalseKeepProb chance of producing m failures:
//
//	falsePositiveRate^m < maxFalseKeepProb
//
// When falsePositiveRate == 0, a single failure suffices (returns 1).
func RequiredFailRuns(falsePositiveRate, maxFalseKeepProb float64) (int, error) {
	if math.IsNaN(falsePositiveRate) || falsePositiveRate < 0 || falsePositiveRate >= 1 {
		return 0, errors.New("stats: falsePositiveRate must be in [0, 1)")
	}
	if falsePositiveRate == 0 {
		return 1, nil
	}
	if math.IsNaN(maxFalseKeepProb) || maxFalseKeepProb <= 0 || maxFalseKeepProb >= 1 {
		return 0, errors.New("stats: maxFalseKeepProb must be in (0, 1)")
	}

	m := int(math.Ceil(math.Log(maxFalseKeepProb) / math.Log(falsePositiveRate)))
	if m < 1 {
		m = 1
	}
	for m > 1 && math.Pow(falsePositiveRate, float64(m-1)) < maxFalseKeepProb {
		m--
	}
	for math.Pow(falsePositiveRate, float64(m)) >= maxFalseKeepProb {
		m++
	}
	return m, nil
}

// MissProbability returns (1 - reproRate)^cleanRuns, the probability that a
// subset with reproduction probability reproRate produces cleanRuns consecutive
// clean runs without failing once.
func MissProbability(reproRate float64, cleanRuns int) float64 {
	if cleanRuns <= 0 {
		return 1
	}
	if reproRate >= 1 {
		return 0
	}
	if reproRate <= 0 {
		return 1
	}
	return math.Pow(1-reproRate, float64(cleanRuns))
}

// ZeroFailureUpperBound returns the exact one-sided upper confidence bound on
// a failure probability p after observing total clean runs (0 failures) at the
// given confidence level in (0, 1):
//
//	p_upper = 1 - (1 - confidence)^(1/total)
func ZeroFailureUpperBound(total int, confidence float64) float64 {
	if total <= 0 || confidence <= 0 || confidence >= 1 {
		return 1
	}
	return 1 - math.Pow(1-confidence, 1/float64(total))
}

// WilsonInterval computes the Wilson score confidence interval [low, high] for
// a binomial proportion given successes out of total trials and normal critical
// value z (for example Z95 for a 95% two-sided interval).
func WilsonInterval(successes, total int, z float64) (low, high float64) {
	if total <= 0 || z <= 0 {
		return 0, 1
	}
	if successes < 0 {
		successes = 0
	}
	if successes > total {
		successes = total
	}

	n := float64(total)
	p := float64(successes) / n
	z2 := z * z

	denom := 1 + z2/n
	center := (p + z2/(2*n)) / denom
	half := (z * math.Sqrt((p*(1-p)+z2/(4*n))/n)) / denom

	low = center - half
	high = center + half
	if successes == 0 || low < 0 {
		low = 0
	}
	if successes == total || high > 1 {
		high = 1
	}
	return low, high
}

// StopRule applies an asymmetric sequential stopping rule to repeated trials
// of a binary oracle.
type StopRule struct {
	Config            Config
	MinCleanToDiscard int
	MinFailToKeep     int
}

// NewStopRule validates cfg and computes the asymmetric keep/discard thresholds.
func NewStopRule(cfg Config) (*StopRule, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	minClean, err := RequiredCleanRuns(cfg.ReproRate, cfg.MaxMissProb)
	if err != nil {
		return nil, err
	}
	minFail, err := RequiredFailRuns(cfg.FalsePositiveRate, cfg.MaxFalseKeepProb)
	if err != nil {
		return nil, err
	}
	return &StopRule{
		Config:            cfg,
		MinCleanToDiscard: minClean,
		MinFailToKeep:     minFail,
	}, nil
}

// Evaluate returns the stopping decision given observed failure and clean counts.
func (r *StopRule) Evaluate(failures, cleans int) Decision {
	if failures >= r.MinFailToKeep {
		return DecisionKeep
	}
	total := failures + cleans
	if failures == 0 && cleans >= r.MinCleanToDiscard {
		return DecisionDiscard
	}
	if r.Config.MaxTrials > 0 && total >= r.Config.MaxTrials {
		return DecisionInconclusive
	}
	// When false positives are possible and we saw at least one failure (but
	// fewer than MinFailToKeep), discard if the 95% Wilson upper bound has
	// dropped strictly below ReproRate after at least MinCleanToDiscard cleans.
	if r.MinFailToKeep > 1 && failures > 0 && cleans >= r.MinCleanToDiscard {
		_, high := WilsonInterval(failures, total, Z95)
		if high < r.Config.ReproRate {
			return DecisionDiscard
		}
	}
	return DecisionContinue
}

// Outcome summarizes repeated trials executed under a StopRule.
type Outcome struct {
	Failed   bool
	Trials   int
	Failures int
	Cleans   int
	Decision Decision
	CILow    float64
	CIHigh   float64
}

// Run executes trial repeatedly until the StopRule reaches a decision.
// Each call to trial should return true if the failure reproduced and false
// for a clean run.
func (r *StopRule) Run(trial func() bool) Outcome {
	maxTrials := r.Config.MaxTrials
	if maxTrials == 0 {
		if r.MinFailToKeep == 1 {
			maxTrials = r.MinCleanToDiscard
		} else {
			// Prevent unbounded loops under mixed noisy outcomes.
			maxTrials = (r.MinCleanToDiscard + r.MinFailToKeep) * 4
		}
	}

	failures, cleans := 0, 0
	decision := DecisionContinue
	for trials := 0; trials < maxTrials; {
		if trial() {
			failures++
		} else {
			cleans++
		}
		trials++
		decision = r.Evaluate(failures, cleans)
		if decision != DecisionContinue {
			break
		}
	}

	if decision == DecisionContinue {
		decision = DecisionInconclusive
	}
	total := failures + cleans
	low, high := WilsonInterval(failures, total, Z95)
	return Outcome{
		Failed:   decision == DecisionKeep,
		Trials:   total,
		Failures: failures,
		Cleans:   cleans,
		Decision: decision,
		CILow:    low,
		CIHigh:   high,
	}
}
