package dream

import (
	"math"
	"strconv"
	"strings"

	"github.com/b92c/bbstack/internal/storage"
)

const (
	DecayLambda          = 0.015 // Half-life ~46 days
	AgentAppliedMaxBoost = 10.0  // Hard cap to prevent self-reinforcing hallucination loops
)

// ComputeDecayedScore applies exponential decay (0 when pinned) and clamps to [0, 100].
func ComputeDecayedScore(prevScore float64, daysSinceAccess float64, pinned bool, delta float64) float64 {
	decayed := prevScore
	if !pinned && daysSinceAccess > 0 {
		decayed = prevScore * math.Exp(-DecayLambda*daysSinceAccess)
	}
	next := decayed + delta
	if next < 0 {
		return 0
	}
	if next > 100 {
		return 100
	}
	return next
}

// ApplyAgentEvidenceWeight caps cumulative unverified agent_applied boosts at +10.0.
func ApplyAgentEvidenceWeight(currentAgentBoost float64, requestedWeight float64) (applied float64, newTotal float64) {
	if requestedWeight <= 0 {
		return requestedWeight, currentAgentBoost
	}
	remaining := AgentAppliedMaxBoost - currentAgentBoost
	if remaining <= 0 {
		return 0, currentAgentBoost
	}
	if requestedWeight > remaining {
		return remaining, AgentAppliedMaxBoost
	}
	return requestedWeight, currentAgentBoost + requestedWeight
}

// ComputeConfidence derives [0, 1] confidence from distinct sessions and distinct days.
func ComputeConfidence(distinctSessions, distinctDays int, negativeEvidence int) float64 {
	if distinctSessions <= 0 {
		return 0.4
	}
	base := 0.35 + 0.15*float64(distinctSessions) + 0.10*float64(distinctDays)
	penalty := 0.15 * float64(negativeEvidence)
	c := base - penalty
	if c < 0.1 {
		return 0.1
	}
	if c > 1.0 {
		return 1.0
	}
	return c
}

// EvaluateStateTransition computes the next lifecycle status of a learning.
func EvaluateStateTransition(l storage.Learning, distinctSessions, distinctDays int) string {
	switch l.Status {
	case "rejected", "superseded", "promoted":
		return l.Status
	}
	if !l.Pinned && l.Score < 20.0 {
		return "deprecated"
	}
	if l.Status == "needs_revalidation" {
		return "needs_revalidation"
	}
	if l.Score >= 85.0 && l.Confidence >= 0.75 && distinctSessions >= 3 && distinctDays >= 2 && l.NegativeEvidence == 0 {
		return "promotion_pending"
	}
	if l.Score >= 70.0 && l.PositiveEvidence >= 1 {
		return "verified"
	}
	return "active"
}

// HasMajorVersionDrift compares learning dep_constraints against current repo dependencies.
func HasMajorVersionDrift(constraints, currentDeps map[string]string) bool {
	for dep, expected := range constraints {
		cur, ok := currentDeps[dep]
		if !ok {
			continue
		}
		expMaj := extractMajor(expected)
		curMaj := extractMajor(cur)
		if expMaj != "" && curMaj != "" && expMaj != curMaj {
			return true
		}
	}
	return false
}

func extractMajor(ver string) string {
	v := strings.TrimSpace(ver)
	v = strings.TrimLeft(v, "^~>=<vV ")
	parts := strings.SplitN(v, ".", 2)
	if len(parts) == 0 {
		return ""
	}
	if _, err := strconv.Atoi(parts[0]); err != nil {
		return ""
	}
	return parts[0]
}
