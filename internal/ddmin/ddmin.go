// Package ddmin implements order-preserving delta debugging with a
// single-polluter bisection fast path, ordered subset caching, and an
// evaluation budget.
package ddmin

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
)

// Oracle executes the victim test after running subset in the given order.
// It reports whether the failure reproduced and how many trials were executed.
type Oracle func(subset []string) (failed bool, trials int)

// Config controls minimization behavior.
type Config struct {
	// Budget is the maximum number of uncached oracle evaluations allowed.
	// 0 means unlimited. Negative values return an error.
	Budget int
}

// Result describes the outcome of a minimization run.
type Result struct {
	// Polluters is the smallest confirmed failing subset in original order.
	Polluters []string
	// Reproduced is true if at least one subset (including the full input)
	// reproduced the failure.
	Reproduced bool
	// Minimal is true if minimization finished to 1-minimality without
	// hitting the evaluation budget.
	Minimal bool
	// UsedDDMin is true if bisection did not isolate a single polluter and
	// fell back to full ddmin.
	UsedDDMin bool
	// BudgetExhausted is true if Budget prevented further oracle evaluations.
	BudgetExhausted bool
	// Evaluations is the count of uncached oracle calls performed.
	Evaluations int
	// CacheHits is the count of subset evaluations served from cache.
	CacheHits int
	// TotalTrials is the sum of trials returned by uncached oracle calls.
	TotalTrials int
}

type cacheEntry struct {
	failed bool
	trials int
}

// Minimizer holds the ordered subset cache across evaluations.
type Minimizer struct {
	cache map[string]cacheEntry
}

// NewMinimizer returns a Minimizer with an empty ordered-subset cache.
func NewMinimizer() *Minimizer {
	return &Minimizer{
		cache: make(map[string]cacheEntry),
	}
}

// HashSubset computes a collision-resistant SHA-256 hex digest over an ordered
// slice of test IDs using length-prefixed encoding so order and element
// boundaries are both preserved.
func HashSubset(subset []string) string {
	h := sha256.New()
	var lenBuf [8]byte
	for _, id := range subset {
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(id)))
		h.Write(lenBuf[:])
		h.Write([]byte(id))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Minimize runs single-polluter bisection first, falling back to full ddmin
// if neither half reproduces, and returns the smallest confirmed polluter set.
func Minimize(tests []string, oracle Oracle, cfg Config) (Result, error) {
	return NewMinimizer().Minimize(tests, oracle, cfg)
}

// Minimize runs minimization using m's cache. Cache hits do not invoke oracle
// and do not consume cfg.Budget.
func (m *Minimizer) Minimize(tests []string, oracle Oracle, cfg Config) (Result, error) {
	if oracle == nil {
		return Result{}, errors.New("ddmin: oracle must not be nil")
	}
	if cfg.Budget < 0 {
		return Result{}, errors.New("ddmin: budget must be >= 0")
	}
	if len(tests) == 0 {
		return Result{}, nil
	}

	var res Result
	eval := func(subset []string) (failed bool, ok bool) {
		key := HashSubset(subset)
		if entry, hit := m.cache[key]; hit {
			res.CacheHits++
			return entry.failed, true
		}
		if cfg.Budget > 0 && res.Evaluations >= cfg.Budget {
			res.BudgetExhausted = true
			return false, false
		}
		arg := cloneSlice(subset)
		failed, trials := oracle(arg)
		m.cache[key] = cacheEntry{failed: failed, trials: trials}
		res.Evaluations++
		res.TotalTrials += trials
		return failed, true
	}

	updateBest := func(subset []string) {
		if !res.Reproduced || len(subset) < len(res.Polluters) {
			res.Polluters = cloneSlice(subset)
			res.Reproduced = true
		}
	}

	// Confirm that the full ordered list reproduces the failure first.
	cur := cloneSlice(tests)
	failed, ok := eval(cur)
	if !ok {
		return res, nil
	}
	if !failed {
		return res, nil
	}
	updateBest(cur)

	if len(cur) == 1 {
		res.Minimal = true
		return res, nil
	}

	// Phase 1: Bisect first to isolate a single polluter in O(log n) calls.
	for len(cur) > 1 {
		mid := len(cur) / 2
		left := cur[:mid]
		right := cur[mid:]

		leftFailed, ok := eval(left)
		if !ok {
			return res, nil
		}
		if leftFailed {
			cur = left
			updateBest(cur)
			continue
		}

		rightFailed, ok := eval(right)
		if !ok {
			return res, nil
		}
		if rightFailed {
			cur = right
			updateBest(cur)
			continue
		}

		// Neither half reproduced on its own; fall back to full ddmin so we can
		// find interacting polluter sets (e.g., a 2-polluter pair).
		res.UsedDDMin = true
		break
	}

	if len(cur) == 1 {
		res.Minimal = true
		return res, nil
	}

	// Phase 2: Full Zeller ddmin over cur (left & right halves are already cached).
	n := 2
	for len(cur) >= 2 {
		if n > len(cur) {
			n = len(cur)
		}
		chunks := splitChunks(cur, n)
		reduced := false

		// Try individual chunks first.
		for _, chunk := range chunks {
			chunkFailed, ok := eval(chunk)
			if !ok {
				return res, nil
			}
			if chunkFailed {
				cur = chunk
				updateBest(cur)
				n = 2
				reduced = true
				break
			}
		}
		if reduced {
			continue
		}

		// Try complements (cur \ chunk), preserving original test order.
		for i := range chunks {
			comp := complement(cur, chunks, i)
			if len(comp) == 0 {
				continue
			}
			compFailed, ok := eval(comp)
			if !ok {
				return res, nil
			}
			if compFailed {
				cur = comp
				updateBest(cur)
				if n > 2 {
					n--
				} else {
					n = 2
				}
				reduced = true
				break
			}
		}
		if reduced {
			continue
		}

		if n >= len(cur) {
			res.Minimal = true
			return res, nil
		}
		n *= 2
		if n > len(cur) {
			n = len(cur)
		}
	}

	res.Minimal = true
	return res, nil
}

// splitChunks partitions s into n contiguous, balanced non-empty slices.
func splitChunks(s []string, n int) [][]string {
	if n <= 0 || len(s) == 0 {
		return nil
	}
	if n > len(s) {
		n = len(s)
	}
	chunks := make([][]string, 0, n)
	base := len(s) / n
	rem := len(s) % n
	start := 0
	for i := 0; i < n; i++ {
		size := base
		if i < rem {
			size++
		}
		chunks = append(chunks, s[start:start+size])
		start += size
	}
	return chunks
}

// complement returns a new slice containing all elements of cur except chunks[skip].
func complement(cur []string, chunks [][]string, skip int) []string {
	comp := make([]string, 0, len(cur)-len(chunks[skip]))
	for i, chunk := range chunks {
		if i == skip {
			continue
		}
		comp = append(comp, chunk...)
	}
	return comp
}

func cloneSlice(s []string) []string {
	out := make([]string, len(s))
	copy(out, s)
	return out
}
