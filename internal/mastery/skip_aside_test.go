package mastery

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// poseOn registers a short question on the path's first objective, as the
// tutor's mastery_quiz does, and puts it on the learner's card.
func poseOn(t *testing.T, store replaySemanticStore, kpID string) {
	t.Helper()
	outcome, err := QuizTool(store, ToolArgs{
		"knowledge_point_id": kpID, "question": "What is 2 + 2?", "expected_answer": "4",
		"_session_id": "s1", "_turn_id": "t1",
	}, scriptedSource())
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)
}

// A declined question takes its objective out of the learner's way: the next
// step is the following objective, and the tutor is told not to ask again on
// the skipped one at once. Nothing is marked, and nothing earned is touched.
func TestSkipSettingAsideLeavesTheObjectiveForLater(t *testing.T) {
	store := requirementStore(testKp("kp-mem", KnowledgeMemory), testKp("kp-con", KnowledgeConcept))
	poseOn(t, store, "kp-mem")

	outcome, err := SkipSettingAsideTool(store)
	require.NoError(t, err)
	payload := outcome.Metadata["mastery_skip_question"].(map[string]any)
	require.Equal(t, "skipped", payload["status"])
	require.Equal(t, true, payload["objective_deferred"])
	require.Equal(t, "kp-mem", payload["knowledge_point_id"])
	next := payload["next"].(map[string]any)
	require.Equal(t, "kp-con", next["knowledge_point_id"])
	require.Contains(t, payload["instruction"], "do not pose another question on it now")

	progress := store.store.progress
	require.Len(t, progress.DeferredObjectives, 1)
	require.Equal(t, SkippedNote, progress.DeferredObjectives["kp-mem"].Note)
	require.False(t, IsMastered(progress, progress.Modules[0].KnowledgePoints[0]),
		"declining a question earns nothing")

	// It comes back once nothing else is left.
	RecordQualitativeInMemory(progress, "kp-con", true, "in my words", nil, "s1", "t2", nil, 1)
	step := NextObjective(progress, 0, "")
	require.Equal(t, "kp-mem", step.KnowledgePointID)
	require.True(t, MapSummary(progress, 0)["modules"].([]any)[0].(map[string]any)["knowledge_points"].([]any)[0].(map[string]any)["deferred"].(bool))

	// And it is out of the way at once when nothing else is there: the
	// objective just set aside is still the one to continue with.
	alone := requirementStore(testKp("kp-mem", KnowledgeMemory))
	poseOn(t, alone, "kp-mem")
	outcome, err = SkipSettingAsideTool(alone)
	require.NoError(t, err)
	payload = outcome.Metadata["mastery_skip_question"].(map[string]any)
	require.Equal(t, true, payload["objective_deferred"])
	require.Equal(t, "kp-mem", payload["next"].(map[string]any)["knowledge_point_id"])
	require.Contains(t, payload["instruction"], "No other objective is left")
}

// A question declined on an objective already mastered was a review: the
// review is put off rather than the objective deferred, since there is
// nothing left on it to clear.
func TestSkippedReviewIsPutOff(t *testing.T) {
	store := requirementStore(testKp("kp-con", KnowledgeConcept))
	progress := store.store.progress
	RecordQualitativeInMemory(progress, "kp-con", true, "in my words", SchedulerForProgress(progress),
		"s1", "t0", nil, 1)
	// The review falls due now.
	state, _ := progress.RepetitionStates.Get("kp-con")
	state.NextReviewAt = store.store.now - 1
	progress.ReviewQueue = SchedulerForProgress(progress).BuildReviewQueue(progress, store.store.now)
	require.Equal(t, "review", NextObjective(progress, store.store.now, "").Action)

	poseOn(t, store, "kp-con")
	outcome, err := SkipSettingAsideTool(store)
	require.NoError(t, err)
	payload := outcome.Metadata["mastery_skip_question"].(map[string]any)
	require.Equal(t, true, payload["review_postponed"])
	require.NotContains(t, payload, "objective_deferred")
	require.Contains(t, payload["instruction"], "which is put off")
	require.Empty(t, progress.DeferredObjectives)
	require.True(t, IsMastered(progress, progress.Modules[0].KnowledgePoints[0]))
	require.Equal(t, "complete", NextObjective(progress, store.store.now, "").Action)
}

// Upstream's mastery_skip_question leaves the objective where it stood, under
// the same gate: the replay of its lifecycle runs it, and it is unchanged.
func TestSkipToolLeavesTheObjectiveWhereItStood(t *testing.T) {
	store := requirementStore(testKp("kp-mem", KnowledgeMemory), testKp("kp-con", KnowledgeConcept))
	poseOn(t, store, "kp-mem")

	outcome, err := SkipTool(store)
	require.NoError(t, err)
	payload := outcome.Metadata["mastery_skip_question"].(map[string]any)
	require.Equal(t, "skipped", payload["status"])
	require.Len(t, payload, 6)
	require.Equal(t, "kp-mem", payload["next"].(map[string]any)["knowledge_point_id"])
	require.Contains(t, payload["instruction"], "register a different question with mastery_quiz")
	require.Empty(t, store.store.progress.DeferredObjectives)
}
