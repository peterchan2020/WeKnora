package mastery

// How the objective the tutor works on next is taught and checked: by its
// kind of knowledge, and by where the learner stands on it.

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// nextStep is the next objective of a route holding kp, or of progress when
// it is given.
func nextStep(kp *KnowledgePoint, progress *LearningProgress) *NextStep {
	if progress == nil {
		progress = policyProgress(kp)
	}
	return NextObjective(progress, 0, "")
}

// A step is taught as a worked example whose last move is the learner's, a
// concept as the learner's way beside the right one, a fact as a short
// statement and a recall, a piece of work as the learner's own account of it.
func TestTheNextObjectiveSaysHowItIsTaught(t *testing.T) {
	cases := []struct {
		kind     KnowledgeType
		way      string
		teach    string
		ask      string
		assessed bool
	}{
		{KnowledgeProcedure, WayFadedExample, "the last is left blank", "one question on this step alone", false},
		{KnowledgeConcept, WayContrast, "beside the way the learner went", "explain the idea back in their own words", true},
		{KnowledgeMemory, WayRecall, "State the fact or term in one sentence", "one short recall question", false},
		{KnowledgeDesign, WayExplain, "what the piece of work has to meet", "lay out how they would meet it", true},
		{KnowledgeType("weird"), WayPractice, "one example that is not the learner's own problem", "one question on it", false},
	}
	for _, c := range cases {
		step := nextStep(testKp("kp", c.kind), nil)
		require.Equal(t, "probe", step.Action, string(c.kind))
		require.NotNil(t, step.Method, string(c.kind))
		require.Equal(t, c.way, step.Method.Way, string(c.kind))
		require.Contains(t, step.Method.Teach, c.teach, string(c.kind))
		require.True(t, strings.HasPrefix(step.Method.Ask, "Ask first"), string(c.kind),
			"an untouched objective is asked before it is taught: %q", step.Method.Ask)
		require.Contains(t, step.Method.Ask, c.ask, string(c.kind))
		require.Equal(t, c.assessed, strings.Contains(step.Method.Ask, "mastery_assess"), string(c.kind))
		shown := step.ToDict()["method"].(map[string]any)
		require.Equal(t, c.way, shown["way"], "the tutor's status carries it")
		require.Equal(t, step.Method.Teach, shown["teach"])
		require.Equal(t, step.Method.Ask, shown["ask"])
	}
	require.Nil(t, TeachingMethod(nil, nil), "no objective, no method")
}

// What the learner's own attempt got wrong comes first; an objective that only
// asks to be taught is not asked about; one due again is asked before it is
// taught; and on a problem whose answer the learner has yet to produce, the
// last step is left to them.
func TestTheMethodFollowsWhereTheLearnerStands(t *testing.T) {
	step := nextStep(testKp("kp", KnowledgeProcedure), nil)
	require.False(t, strings.HasPrefix(step.Method.Teach, "Start from what the learner got wrong"))
	require.NotContains(t, step.Method.Teach, "final result")

	flawed := policyProgress(testKp("kp", KnowledgeProcedure))
	flawed.Modules[0].KnowledgePoints[0].Evidence = EvidenceFlawed
	flawed.Modules[0].KnowledgePoints[0].LearnerError = "added the loose cans to one box"
	step = nextStep(nil, flawed)
	require.True(t, strings.HasPrefix(step.Method.Teach,
		"Start from what the learner got wrong on this step (learner_error). Show this step as a worked example"),
		"the lesson opens on what went wrong: %q", step.Method.Teach)

	taught := nextStep(requireKp("kp", KnowledgeProcedure, RequirementFamiliar), nil)
	require.Equal(t, "teach", taught.Action)
	require.Equal(t, "Nothing: being taught is all this objective asks. Go on to the next one.", taught.Method.Ask)
	require.Contains(t, taught.Method.Teach, "worked example", "the lesson is still by kind of knowledge")

	store := requirementStore(testKp("kp", KnowledgeConcept))
	progress := store.store.progress
	RecordQualitativeInMemory(progress, "kp", true, "in my words", SchedulerForProgress(progress), "s1", "t0", nil, 1)
	state, _ := progress.RepetitionStates.Get("kp")
	state.NextReviewAt = store.store.now - 1
	progress.ReviewQueue = SchedulerForProgress(progress).BuildReviewQueue(progress, store.store.now)
	review := NextObjective(progress, store.store.now, "")
	require.Equal(t, "review", review.Action)
	require.True(t, strings.HasPrefix(review.Method.Teach,
		"Due again from an earlier sitting, so the question comes first: have the learner explain the idea back"),
		review.Method.Teach)
	require.Contains(t, review.Method.Teach, "Explain only if the answer slips.")

	// The answer of the problem the route was cut from is the learner's to
	// find, until they have it.
	unsolved := policyProgress(testKp("kp", KnowledgeProcedure))
	unsolved.WorkedAnswers = []string{"18 cans"}
	step = nextStep(nil, unsolved)
	require.True(t, strings.HasSuffix(step.Method.Teach,
		"The final result of their problem stays with the learner: teach up to the step before the last."),
		step.Method.Teach)
	unsolved.AnswerEarned = true
	require.NotContains(t, nextStep(nil, unsolved).Method.Teach, "final result")
}
