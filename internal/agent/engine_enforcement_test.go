package agent

import (
	"context"
	"errors"
	"math"
	"testing"

	"manifold/internal/agent/memory/belief"

	"github.com/stretchr/testify/require"
)

type recordingPolicySink struct{ ids []string }

func (s *recordingPolicySink) UpsertPolicyForBelief(_ context.Context, b belief.Belief, _ belief.Promotion) error {
	s.ids = append(s.ids, b.ID)
	if b.ID == "soft" {
		return errors.New("unavailable")
	}
	return nil
}

func TestPolicyRequiresExplicitEnablementAndValidEvidence(t *testing.T) {
	t.Parallel()
	sink := new(recordingPolicySink)
	e := Engine{BeliefPolicySink: sink}
	items := []belief.Belief{
		{ID: "observation", Enforcement: belief.EnforcementSoftPolicy, Confidence: 1},
		{ID: "unspecified", Kind: belief.BeliefKindConstraint, Confidence: 1},
		{ID: "low", Kind: belief.BeliefKindConstraint, Enforcement: belief.EnforcementSoftPolicy, Confidence: .84},
		{ID: "unknown", Kind: belief.BeliefKindConstraint, Enforcement: belief.EnforcementSoftPolicy, Confidence: math.NaN()},
		{ID: "out-of-range", Kind: belief.BeliefKindConstraint, Enforcement: belief.EnforcementHardConstraint, Confidence: 1.01, EvidenceFor: 3},
		{ID: "few", Kind: belief.BeliefKindConstraint, Enforcement: belief.EnforcementHardConstraint, Confidence: 1, EvidenceFor: 2},
		{ID: "soft", Kind: belief.BeliefKindConstraint, Enforcement: belief.EnforcementSoftPolicy, Confidence: .85},
		{ID: "hard", Kind: belief.BeliefKindConstraint, Enforcement: belief.EnforcementHardConstraint, Confidence: .95, EvidenceFor: 3},
	}
	apply := func() { e.compileEnforceableBeliefs(t.Context(), items, belief.Promotion{}) }
	apply()
	require.Empty(t, sink.ids)
	e.BeliefEnforcementPolicy.AutoEnable = true
	e.DisableBeliefMemory = true
	apply()
	require.Empty(t, sink.ids)
	e.DisableBeliefMemory = false
	apply()
	require.Equal(t, []string{"soft", "hard"}, sink.ids)
	sink.ids = nil
	e.BeliefEnforcementPolicy = belief.EnforcementPolicy{AutoEnable: true, SoftPolicyThreshold: math.NaN(), HardConstraintThreshold: .99, HardConstraintMinEvidenceFor: 4}
	apply()
	require.Empty(t, sink.ids)
}
