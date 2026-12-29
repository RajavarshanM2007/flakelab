// Package report formats flakelab verdicts for terminal output, JSON, and
// GitHub-flavored Markdown (PR comments).
//
// Language intentionally frames results as reproducible evidence with
// confidence bounds rather than deterministic proof.
package report

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RajavarshanM2007/flakelab/internal/battery"
)

// Format identifies the desired report output format.
type Format string

const (
	FormatTerminal Format = "terminal"
	FormatJSON     Format = "json"
	FormatMarkdown Format = "markdown"
)

// Render formats res using the requested output format.
func Render(res battery.Result, format Format) (string, error) {
	switch format {
	case FormatJSON:
		return JSON(res)
	case FormatMarkdown:
		return Markdown(res), nil
	case FormatTerminal, "":
		return Terminal(res), nil
	default:
		return "", fmt.Errorf("report: unknown format %q", format)
	}
}

// ReplayID returns the primary experiment ID suitable for `flakelab replay <id>`.
// It prefers the last recorded experiment (typically the confirming/minimal run
// or final isolation trial) and falls back to RunID when no experiments exist.
func ReplayID(res battery.Result) string {
	if len(res.ExperimentIDs) > 0 {
		return res.ExperimentIDs[len(res.ExperimentIDs)-1]
	}
	return res.RunID
}

// EvidenceLabel describes the verdict strength without claiming certainty.
func EvidenceLabel(res battery.Result) string {
	if res.Trials == 0 {
		return "no trial evidence recorded"
	}
	return fmt.Sprintf(
		"reproducible evidence with confidence bounds (%.0f%% failure rate, 95%% CI [%.0f%%, %.0f%%] across %d/%d trials)",
		res.ReproRate*100, res.CILow*100, res.CIHigh*100, res.Failures, res.Trials,
	)
}

// Terminal renders a concise, human-readable summary for CLI output.
func Terminal(res battery.Result) string {
	var b strings.Builder
	replayID := ReplayID(res)

	fmt.Fprintf(&b, "flakelab verdict: %s\n", res.Verdict)
	fmt.Fprintf(&b, "  victim:   %s\n", res.VictimNodeID)
	fmt.Fprintf(&b, "  evidence: %s\n", EvidenceLabel(res))
	if res.Reason != "" {
		fmt.Fprintf(&b, "  detail:   %s\n", res.Reason)
	}
	if len(res.GuiltyFiles) > 0 {
		fmt.Fprintf(&b, "  files:    %s\n", strings.Join(res.GuiltyFiles, ", "))
	}
	if len(res.Polluters) > 0 {
		fmt.Fprintf(&b, "  polluters (%d):\n", len(res.Polluters))
		for _, p := range res.Polluters {
			fmt.Fprintf(&b, "    - %s\n", p)
		}
	}
	if res.UsedDDMin {
		fmt.Fprintf(&b, "  search:   bisect fell back to full ddmin (multi-polluter interaction)\n")
	}
	if res.BudgetExhausted {
		fmt.Fprintf(&b, "  warning:  evaluation budget exhausted; returned smallest confirmed subset\n")
	}
	if len(res.Stages) > 0 {
		fmt.Fprintf(&b, "  stages:\n")
		for _, st := range res.Stages {
			fmt.Fprintf(&b, "    - %-14s %d/%d failed (%.0f%%, 95%% CI [%.0f%%, %.0f%%]) [%s]\n",
				st.Stage, st.Failures, st.Trials, st.ReproRate*100, st.CILow*100, st.CIHigh*100, st.Sandbox)
		}
	}
	if replayID != "" {
		fmt.Fprintf(&b, "  replay:   flakelab replay %s\n", replayID)
	}
	return b.String()
}

// Markdown renders a PR-comment-friendly Markdown summary.
func Markdown(res battery.Result) string {
	var b strings.Builder
	replayID := ReplayID(res)

	fmt.Fprintf(&b, "### flakelab diagnosis: `%s`\n\n", res.Verdict)
	fmt.Fprintf(&b, "- **Victim:** `%s`\n", res.VictimNodeID)
	fmt.Fprintf(&b, "- **Evidence:** %s\n", EvidenceLabel(res))
	if res.Reason != "" {
		fmt.Fprintf(&b, "- **Detail:** %s\n", res.Reason)
	}
	if len(res.GuiltyFiles) > 0 {
		fmt.Fprintf(&b, "- **Guilty file(s):** %s\n", joinBackticked(res.GuiltyFiles))
	}
	if len(res.Polluters) > 0 {
		fmt.Fprintf(&b, "- **Minimal confirmed polluter set:** %s\n", joinBackticked(res.Polluters))
	}
	if res.UsedDDMin {
		b.WriteString("- **Search:** Bisection did not isolate a single test; fell back to full ddmin.\n")
	}
	if res.BudgetExhausted {
		b.WriteString("- **Budget:** Evaluation budget was exhausted; showing the smallest confirmed subset.\n")
	}

	if len(res.Stages) > 0 {
		b.WriteString("\n| Stage | Sandbox | Failures | Rate | 95% Wilson CI |\n")
		b.WriteString("| --- | --- | --- | --- | --- |\n")
		for _, st := range res.Stages {
			fmt.Fprintf(&b, "| `%s` | `%s` | %d/%d | %.0f%% | [%.0f%%, %.0f%%] |\n",
				st.Stage, st.Sandbox, st.Failures, st.Trials, st.ReproRate*100, st.CILow*100, st.CIHigh*100)
		}
	}

	if replayID != "" {
		fmt.Fprintf(&b, "\n**Replay:**\n```sh\nflakelab replay %s\n```\n", replayID)
	}
	return b.String()
}

type jsonEnvelope struct {
	battery.Result
	Evidence      string `json:"evidence"`
	ReplayID      string `json:"replay_id,omitempty"`
	ReplayCommand string `json:"replay_command,omitempty"`
}

// JSON renders res as pretty-printed JSON including evidence wording and replay command.
func JSON(res battery.Result) (string, error) {
	replayID := ReplayID(res)
	replayCmd := ""
	if replayID != "" {
		replayCmd = "flakelab replay " + replayID
	}
	env := jsonEnvelope{
		Result:        res,
		Evidence:      EvidenceLabel(res),
		ReplayID:      replayID,
		ReplayCommand: replayCmd,
	}
	data, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return "", fmt.Errorf("report: marshal json: %w", err)
	}
	return string(data) + "\n", nil
}

func joinBackticked(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = "`" + item + "`"
	}
	return strings.Join(quoted, ", ")
}
