package mastery

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// Ports of deeptutor/learning/tests/test_scheduler.py at DeepTutor commit
// a3bbcc70b (v1.7.5). Tests that read the wall clock pass an explicit now
// instead; assertions keep the upstream tolerances.

func newTestScheduler(t *testing.T) *SpacedRepetitionScheduler {
	t.Helper()
	return NewScheduler()
}

func evidenceAt(kpID string, ts, quality float64, result string) *LearningEvidence {
	event := NewLearningEvidence(kpID)
	event.Timestamp = ts
	event.AssessmentType = "quiz"
	event.Result = result
	event.Quality = &quality
	return event
}

func TestIntervalSequences(t *testing.T) {
	require.Equal(t, []float64{0, 1, 3, 7, 14, 30, 60}, DefaultIntervalSequences[KnowledgeMemory])
	require.Equal(t, []float64{3, 7, 14, 30}, DefaultIntervalSequences[KnowledgeConcept])
	require.Equal(t, []float64{3, 7, 14}, DefaultIntervalSequences[KnowledgeProcedure])
	require.Equal(t, []float64{14, 28}, DefaultIntervalSequences[KnowledgeDesign])
}

func TestMemoryInitial(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	state, err := scheduler.GetInitialState(KnowledgeMemory, now, scheduler.DesiredRetention())
	require.NoError(t, err)
	require.Equal(t, 0, state.IntervalIndex)
	require.Equal(t, 0, state.ConsecutiveCorrect)
	require.Equal(t, 0, state.ConsecutiveWrong)
	require.Equal(t, now, state.NextReviewAt)
}

func TestDesignInitial(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	state, err := scheduler.GetInitialState(KnowledgeDesign, now, scheduler.DesiredRetention())
	require.NoError(t, err)
	require.Equal(t, 0, state.IntervalIndex)
	require.Equal(t, now+14*86400, state.NextReviewAt)
}

func TestFirstCorrect(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	state, _ := scheduler.GetInitialState(KnowledgeMemory, now, scheduler.DesiredRetention())
	initialStability := state.Stability
	before := state.NextReviewAt
	state = scheduler.ScheduleNext(state, KnowledgeMemory, true, now)
	require.Equal(t, 1, state.ConsecutiveCorrect)
	require.Equal(t, 0, state.ConsecutiveWrong)
	require.Equal(t, 1, state.ReviewCount)
	require.Greater(t, state.Stability, initialStability)
	require.Greater(t, state.NextReviewAt, before)
	require.NotNil(t, state.LastReviewAt)
}

func TestSameSessionSuccessDoesNotExtendDueTime(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	state, _ := scheduler.GetInitialState(KnowledgeMemory, now, scheduler.DesiredRetention())
	state = scheduler.ScheduleNext(state, KnowledgeMemory, true, now)
	afterOne := state.Stability
	dueAfterOne := state.NextReviewAt
	state = scheduler.ScheduleNext(state, KnowledgeMemory, true, now+1)
	require.Equal(t, 1, state.ConsecutiveCorrect)
	require.Equal(t, afterOne, state.Stability)
	require.Equal(t, dueAfterOne, state.NextReviewAt)
	require.Equal(t, 2, state.ReviewCount)
	require.Equal(t, 0, state.LapseCount)
}

func TestSuccessAtDueTimeExtendsInterval(t *testing.T) {
	scheduler := newTestScheduler(t)
	start := 1_700_000_000.0
	state, _ := scheduler.GetInitialState(KnowledgeMemory, start, scheduler.DesiredRetention())
	scheduler.ScheduleReview(state, KnowledgeMemory,
		evidenceAt("kp1", start, 1.0, "correct"), start)
	firstStability := state.Stability
	due := state.NextReviewAt
	scheduler.ScheduleReview(state, KnowledgeMemory,
		evidenceAt("kp1", due, 1.0, "correct"), due)
	require.Greater(t, state.Stability, firstStability)
	require.Greater(t, state.NextReviewAt, due)
}

func TestWrongShortensStabilityAndInterval(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	state, _ := scheduler.GetInitialState(KnowledgeMemory, now, scheduler.DesiredRetention())
	state = scheduler.ScheduleNext(state, KnowledgeMemory, true, now)
	afterSuccess := state.Stability
	dueAfterSuccess := state.NextReviewAt - *state.LastReviewAt
	state = scheduler.ScheduleNext(state, KnowledgeMemory, false, now+1)
	require.Equal(t, 1, state.ConsecutiveWrong)
	require.Equal(t, 0, state.ConsecutiveCorrect)
	require.Equal(t, 1, state.LapseCount)
	require.Less(t, state.Stability, afterSuccess)
	require.Less(t, state.NextReviewAt-*state.LastReviewAt, dueAfterSuccess)
}

func TestTwoConsecutiveWrongResets(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	state, _ := scheduler.GetInitialState(KnowledgeMemory, now, scheduler.DesiredRetention())
	state = scheduler.ScheduleNext(state, KnowledgeMemory, true, now)
	state = scheduler.ScheduleNext(state, KnowledgeMemory, false, now+1)
	state = scheduler.ScheduleNext(state, KnowledgeMemory, false, now+2)
	require.Equal(t, 0, state.ConsecutiveWrong)
	require.Equal(t, 2, state.LapseCount)
}

func TestCantGoBelowZero(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	state, _ := scheduler.GetInitialState(KnowledgeMemory, now, scheduler.DesiredRetention())
	state = scheduler.ScheduleNext(state, KnowledgeMemory, false, now+1)
	require.Equal(t, 0, state.IntervalIndex)
	require.Greater(t, state.Stability, 0.0)
	require.Greater(t, state.NextReviewAt, now-1)
}

func TestCantExceedSequence(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	state, _ := scheduler.GetInitialState(KnowledgeMemory, now, scheduler.DesiredRetention())
	state.IntervalIndex = 6 // max for MEMORY
	state.Stability = 0.0
	scheduler.Hydrate(state, KnowledgeMemory)
	state = scheduler.ScheduleNext(state, KnowledgeMemory, true, now+1)
	require.Equal(t, 6, state.IntervalIndex)
}

func TestDesignFirstCorrect(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	state, _ := scheduler.GetInitialState(KnowledgeDesign, now, scheduler.DesiredRetention())
	state = scheduler.ScheduleNext(state, KnowledgeDesign, true, now+1)
	require.Equal(t, 1, state.IntervalIndex)
}

func TestConceptSequence(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	state, _ := scheduler.GetInitialState(KnowledgeConcept, now, scheduler.DesiredRetention())
	state = scheduler.ScheduleNext(state, KnowledgeConcept, true, now+1)
	require.Equal(t, 1, state.IntervalIndex)
}

func TestGetDueTasksReturnsDueOnly(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	progress := NewLearningProgress("b1", now)
	progress.ReviewQueue = []*ReviewTask{{
		ID: "r1", KnowledgePointID: "kp1", KnowledgeType: KnowledgeMemory,
		DueAt: now - 10, Priority: 1, State: &RepetitionState{NextReviewAt: now - 10},
	}}
	require.Len(t, scheduler.GetDueTasks(progress, now, 5), 1)
}

func TestGetDueTasksSkipsFuture(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	progress := NewLearningProgress("b1", now)
	progress.ReviewQueue = []*ReviewTask{{
		ID: "r1", KnowledgePointID: "kp1", KnowledgeType: KnowledgeMemory,
		DueAt: now + 86400, Priority: 1, State: &RepetitionState{NextReviewAt: now + 86400},
	}}
	require.Empty(t, scheduler.GetDueTasks(progress, now, 5))
}

func TestGetDueTasksSortedByPriority(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	progress := NewLearningProgress("b1", now)
	progress.ReviewQueue = []*ReviewTask{
		{
			ID: "r_low", KnowledgePointID: "kp_low", KnowledgeType: KnowledgeMemory,
			DueAt: now - 10, Priority: 5, State: &RepetitionState{NextReviewAt: now - 10},
		},
		{
			ID: "r_high", KnowledgePointID: "kp_high", KnowledgeType: KnowledgeMemory,
			DueAt: now - 10, Priority: 1, State: &RepetitionState{NextReviewAt: now - 10},
		},
	}
	due := scheduler.GetDueTasks(progress, now, 5)
	require.Len(t, due, 2)
	require.Equal(t, "r_high", due[0].ID)
	require.Equal(t, "r_low", due[1].ID)
}

func TestGetDueTasksRespectsMaxTasks(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	progress := NewLearningProgress("b1", now)
	for i := range 8 {
		progress.ReviewQueue = append(progress.ReviewQueue, &ReviewTask{
			ID: "r" + itoa(i), KnowledgePointID: "kp" + itoa(i), KnowledgeType: KnowledgeMemory,
			DueAt: now - 10, Priority: i, State: &RepetitionState{NextReviewAt: now - 10},
		})
	}
	require.Len(t, scheduler.GetDueTasks(progress, now, 3), 3)
}

func TestErrorRecordsGetPriorityOne(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	progress := NewLearningProgress("b1", now)
	progress.RepetitionStates.Set("kp1", &RepetitionState{NextReviewAt: now})
	progress.KnowledgeTypes["kp1"] = KnowledgeMemory
	progress.ErrorRecords = []*ErrorRecord{{
		ID: "e1", QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		ErrorType: ErrorApplication, Status: "active", RetryHistory: []*RetryAttempt{},
	}}
	tasks := scheduler.BuildReviewQueue(progress, now)
	require.Len(t, tasks, 1)
	require.Equal(t, 1, tasks[0].Priority)
}

func TestNonErrorKpUsesTypePriority(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	progress := NewLearningProgress("b1", now)
	progress.RepetitionStates.Set("kp_design", &RepetitionState{NextReviewAt: now})
	progress.KnowledgeTypes["kp_design"] = KnowledgeDesign
	tasks := scheduler.BuildReviewQueue(progress, now)
	require.Len(t, tasks, 1)
	// DESIGN has the lowest urgency -> largest priority number, never 1.
	require.Equal(t, 5, tasks[0].Priority)
	require.Equal(t, KnowledgeDesign, tasks[0].KnowledgeType)
}

func TestGraduatedErrorDoesNotPromotePriority(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	progress := NewLearningProgress("b1", now)
	progress.RepetitionStates.Set("kp1", &RepetitionState{NextReviewAt: now})
	progress.KnowledgeTypes["kp1"] = KnowledgeConcept
	// Only active/retrying error records boost priority to 1.
	progress.ErrorRecords = []*ErrorRecord{{
		ID: "e1", QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		ErrorType: ErrorApplication, Status: "graduated", RetryHistory: []*RetryAttempt{},
	}}
	tasks := scheduler.BuildReviewQueue(progress, now)
	require.Len(t, tasks, 1)
	require.Equal(t, 3, tasks[0].Priority) // CONCEPT type priority, not 1
}

func TestRetryingErrorPromotesPriority(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	progress := NewLearningProgress("b1", now)
	progress.RepetitionStates.Set("kp1", &RepetitionState{NextReviewAt: now})
	progress.KnowledgeTypes["kp1"] = KnowledgeConcept
	progress.ErrorRecords = []*ErrorRecord{{
		ID: "e1", QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		ErrorType: ErrorApplication, Status: "retrying", RetryHistory: []*RetryAttempt{},
	}}
	tasks := scheduler.BuildReviewQueue(progress, now)
	require.Equal(t, 1, tasks[0].Priority)
}

func TestDefaultsMissingTypeToMemory(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	progress := NewLearningProgress("b1", now)
	progress.RepetitionStates.Set("kp1", &RepetitionState{NextReviewAt: now})
	// No entry in knowledge_types -> defaults to MEMORY (priority 2).
	tasks := scheduler.BuildReviewQueue(progress, now)
	require.Len(t, tasks, 1)
	require.Equal(t, KnowledgeMemory, tasks[0].KnowledgeType)
	require.Equal(t, 2, tasks[0].Priority)
	require.NotEmpty(t, tasks[0].Reason)
	require.GreaterOrEqual(t, tasks[0].ForgettingRisk, 0.0)
	require.LessOrEqual(t, tasks[0].ForgettingRisk, 1.0)
}

func TestReviewExplainsLatestLinkedAssessmentSource(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	progress := NewLearningProgress("b1", now)
	progress.KnowledgeTypes["kp1"] = KnowledgeConcept
	state, err := scheduler.GetInitialState(KnowledgeConcept, now, scheduler.DesiredRetention())
	require.NoError(t, err)
	progress.RepetitionStates.Set("kp1", state)

	olderBook := NewLearningEvidence("kp1")
	olderBook.EvidenceID = "older-book-attempt"
	olderBook.Timestamp = now - 86400
	olderBook.Source = "book"
	olderBook.Result = "incorrect"
	readingAttempt := NewLearningEvidence("kp1")
	readingAttempt.EvidenceID = "reading-attempt-42"
	readingAttempt.Timestamp = now - 2*86400
	readingAttempt.Source = "immersive_reading"
	readingAttempt.Result = "correct"
	progress.LearningEvidence = []*LearningEvidence{olderBook, readingAttempt}

	tasks := scheduler.BuildReviewQueue(progress, now)
	require.Len(t, tasks, 1)
	require.Equal(t, "immersive_reading", tasks[0].EvidenceSource)
	require.Equal(t, "reading-attempt-42", tasks[0].EvidenceID)
	require.Contains(t, tasks[0].Reason, "latest Reading assessment: correct")
	require.NotContains(t, tasks[0].Reason, "reading-attempt-42")
}

func TestQualityDifferentiatesCorrectUpdates(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	easy, _ := scheduler.GetInitialState(KnowledgeMemory, now, scheduler.DesiredRetention())
	hard, _ := scheduler.GetInitialState(KnowledgeMemory, now, scheduler.DesiredRetention())
	scheduler.ScheduleReview(easy, KnowledgeMemory, evidenceAt("kp1", now, 1.0, "correct"), now)
	scheduler.ScheduleReview(hard, KnowledgeMemory, evidenceAt("kp1", now, 0.6, "correct"), now)
	require.Greater(t, easy.Stability, hard.Stability)
	require.Greater(t, easy.NextReviewAt, hard.NextReviewAt)
}

func TestDelayedSuccessGrowsStabilityMoreThanImmediateRepetition(t *testing.T) {
	scheduler := newTestScheduler(t)
	start := 1_700_000_000.0
	immediate, _ := scheduler.GetInitialState(KnowledgeConcept, start, scheduler.DesiredRetention())
	delayed, _ := scheduler.GetInitialState(KnowledgeConcept, start, scheduler.DesiredRetention())
	first := evidenceAt("kp1", start, 1.0, "correct")
	scheduler.ScheduleReview(immediate, KnowledgeConcept, first, start)
	scheduler.ScheduleReview(delayed, KnowledgeConcept, first, start)
	scheduler.ScheduleReview(immediate, KnowledgeConcept,
		evidenceAt("kp1", start+60, 1.0, "correct"), start+60)
	scheduler.ScheduleReview(delayed, KnowledgeConcept,
		evidenceAt("kp1", start+7*86400, 1.0, "correct"), start+7*86400)
	require.Greater(t, delayed.Stability, immediate.Stability)
	require.Less(t, delayed.Difficulty, immediate.Difficulty)
}

func TestSixOneMinuteReviewsDoNotTurnIntoALongInterval(t *testing.T) {
	scheduler := newTestScheduler(t)
	start := 1_700_000_000.0
	state, _ := scheduler.GetInitialState(KnowledgeConcept, start, scheduler.DesiredRetention())
	scheduler.ScheduleReview(state, KnowledgeConcept,
		evidenceAt("kp1", start, 1.0, "correct"), start)
	firstStability := state.Stability
	firstDue := state.NextReviewAt
	for index := 1; index < 6; index++ {
		scheduler.ScheduleReview(state, KnowledgeConcept,
			evidenceAt("kp1", start+float64(index)*60, 1.0, "correct"),
			start+float64(index)*60)
	}
	require.Equal(t, firstStability, state.Stability)
	require.Equal(t, firstDue, state.NextReviewAt)
	require.Equal(t, 6, state.ReviewCount)
}

func TestLiveTransitionEqualsReplayWithPathRetentionAndMixedAssessments(t *testing.T) {
	scheduler := newTestScheduler(t)
	start := 1_700_000_000.0
	qualitativeQuality := 0.9
	qualitative := NewLearningEvidence("kp1")
	qualitative.Timestamp = start
	qualitative.AssessmentType = "qualitative"
	qualitative.Result = "correct"
	qualitative.Quality = &qualitativeQuality
	events := []*LearningEvidence{
		qualitative,
		evidenceAt("kp1", start+60, 1.0, "correct"), // not yet due
		evidenceAt("kp1", start+86400, 0.0, "incorrect"),
		evidenceAt("kp1", start+86460, 1.0, "correct"),
		evidenceAt("kp1", start+8*86400, 1.0, "correct"),
	}
	live, _ := scheduler.GetInitialState(KnowledgeConcept, start, 0.82)
	for _, event := range events {
		scheduler.ScheduleReview(live, KnowledgeConcept, event, event.Timestamp)
	}
	replayed, err := scheduler.Replay(KnowledgeConcept, events, ReplayOptions{DesiredRetention: ptrFloat64(0.82)})
	require.NoError(t, err)
	require.Equal(t, live, replayed)
}

func ptrFloat64(v float64) *float64 { return &v }

func TestReplayFromLegacyStartingStateIsNonMutating(t *testing.T) {
	scheduler := newTestScheduler(t)
	baseline := &RepetitionState{
		IntervalIndex: 2, NextReviewAt: 1_700_000_000.0, DesiredRetention: 0.85,
	}
	event := evidenceAt("kp1", 1_700_000_000.0+86400, 1.0, "correct")
	live := baseline.Clone()
	scheduler.ScheduleReview(live, KnowledgeMemory, event, event.Timestamp)
	replayed, err := scheduler.Replay(KnowledgeMemory, []*LearningEvidence{event},
		ReplayOptions{InitialState: baseline})
	require.NoError(t, err)
	require.Equal(t, live, replayed)
	require.Equal(t, 0.0, baseline.Stability)
	empty, err := scheduler.Replay(KnowledgeMemory, nil, ReplayOptions{InitialState: baseline})
	require.NoError(t, err)
	require.Equal(t, baseline, empty)
}

func TestChangingRetentionRescalesExistingDueWithoutNewReview(t *testing.T) {
	scheduler := newTestScheduler(t)
	start := 1_700_000_000.0
	progress := NewLearningProgress("b1", start)
	progress.KnowledgeTypes["kp1"] = KnowledgeConcept
	state, err := scheduler.GetInitialState(KnowledgeConcept, start, scheduler.DesiredRetention())
	require.NoError(t, err)
	scheduler.ScheduleReview(state, KnowledgeConcept,
		evidenceAt("kp1", start, 1.0, "correct"), start)
	progress.RepetitionStates.Set("kp1", state)
	oldDue := state.NextReviewAt
	reviewCount := state.ReviewCount
	require.NoError(t, scheduler.SetDesiredRetention(progress, 0.97, start))
	highTargetDue := state.NextReviewAt
	require.Less(t, highTargetDue, oldDue)
	require.NoError(t, scheduler.SetDesiredRetention(progress, 0.7, start))
	require.Greater(t, state.NextReviewAt, oldDue)
	require.Equal(t, reviewCount, state.ReviewCount)
	require.Equal(t, 0.7, progress.DesiredRetention)
	require.Equal(t, 0.7, state.DesiredRetention)
	require.Len(t, progress.ReviewQueue, 1)
	require.Equal(t, state.NextReviewAt, progress.ReviewQueue[0].DueAt)
}

func TestReplayMatchesLiveAfterRetentionChange(t *testing.T) {
	scheduler := newTestScheduler(t)
	start := 1_700_000_000.0
	events := []*LearningEvidence{
		evidenceAt("kp1", start, 1.0, "correct"),
		evidenceAt("kp1", start+7*86400, 1.0, "correct"),
	}
	progress := NewLearningProgress("changed-target", start)
	progress.KnowledgeTypes["kp1"] = KnowledgeConcept
	live, _ := scheduler.GetInitialState(KnowledgeConcept, start, scheduler.DesiredRetention())
	for _, event := range events {
		scheduler.ScheduleReview(live, KnowledgeConcept, event, event.Timestamp)
	}
	progress.RepetitionStates.Set("kp1", live)
	stabilityBefore := live.Stability

	require.NoError(t, scheduler.SetDesiredRetention(progress, 0.97, events[len(events)-1].Timestamp))
	replayed, err := scheduler.Replay(KnowledgeConcept, events, ReplayOptions{DesiredRetention: ptrFloat64(0.97)})
	require.NoError(t, err)
	require.Equal(t, stabilityBefore, live.Stability)
	require.Equal(t, live, replayed)
}

func TestLateEvidenceAfterTargetChangeReplaysInAppendOrder(t *testing.T) {
	scheduler := newTestScheduler(t)
	start := 1_700_000_000.0
	events := []*LearningEvidence{
		evidenceAt("kp1", start, 1.0, "correct"),
		evidenceAt("kp1", start+7*86400, 0.0, "incorrect"),
	}
	progress := NewLearningProgress("late-evidence", start)
	progress.KnowledgeTypes["kp1"] = KnowledgeConcept
	live, _ := scheduler.GetInitialState(KnowledgeConcept, start, scheduler.DesiredRetention())
	for _, event := range events {
		scheduler.ScheduleReview(live, KnowledgeConcept, event, event.Timestamp)
	}
	progress.RepetitionStates.Set("kp1", live)
	require.NoError(t, scheduler.SetDesiredRetention(progress, 0.97, events[1].Timestamp))
	dueAfterFailure := live.NextReviewAt

	late := evidenceAt("kp1", start+86400, 1.0, "correct")
	events = append(events, late)
	scheduler.ScheduleReview(live, KnowledgeConcept, late, late.Timestamp)
	require.Equal(t, start+7*86400, *live.LastReviewAt)
	require.Equal(t, dueAfterFailure, live.NextReviewAt)
	replayed, err := scheduler.Replay(KnowledgeConcept, events, ReplayOptions{DesiredRetention: ptrFloat64(0.97)})
	require.NoError(t, err)
	require.Equal(t, live, replayed)
}

func TestInvalidRetentionIsRejected(t *testing.T) {
	scheduler := newTestScheduler(t)
	for _, invalid := range []float64{0.5, 1.0, math.NaN(), math.Inf(1)} {
		_, err := scheduler.GetInitialState(KnowledgeMemory, 0, invalid)
		require.Error(t, err, "invalid %.v must be rejected", invalid)
	}
}

func TestReplayMatchesStepwiseUpdates(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	events := []*LearningEvidence{
		evidenceAt("kp1", now, 1.0, "correct"),
		evidenceAt("kp1", now+86400, 0.0, "incorrect"),
		evidenceAt("kp1", now+2*86400, 1.0, "correct"),
	}
	replayed, err := scheduler.Replay(KnowledgeConcept, events, ReplayOptions{})
	require.NoError(t, err)
	stepwise, err := scheduler.GetInitialState(KnowledgeConcept, events[0].Timestamp,
		scheduler.DesiredRetention())
	require.NoError(t, err)
	for _, event := range events {
		scheduler.ScheduleReview(stepwise, KnowledgeConcept, event, event.Timestamp)
	}
	require.InEpsilon(t, stepwise.Stability, replayed.Stability, 1e-9)
	require.InEpsilon(t, stepwise.NextReviewAt, replayed.NextReviewAt, 1e-9)
	require.Equal(t, 1, replayed.LapseCount)
	require.Equal(t, 1, stepwise.LapseCount)
	require.Equal(t, 3, replayed.ReviewCount)
}

func TestHydratesLegacyIntervalIndexWithoutChangingDue(t *testing.T) {
	scheduler := newTestScheduler(t)
	due := 1_700_000_000.0 + 3*86400
	state := &RepetitionState{IntervalIndex: 2, ConsecutiveCorrect: 1, NextReviewAt: due}
	require.Equal(t, 0.0, state.Stability)
	scheduler.Hydrate(state, KnowledgeMemory)
	expected := DefaultIntervalSequences[KnowledgeMemory][2] / -math.Log(0.9)
	require.InEpsilon(t, expected, state.Stability, 1e-9)
	require.Equal(t, due, state.NextReviewAt)
	require.Greater(t, state.Difficulty, 0.0)
}

func TestQueueOrdersByForgettingRiskThenOverdue(t *testing.T) {
	scheduler := newTestScheduler(t)
	now := 1_700_000_000.0
	progress := NewLearningProgress("b1", now)
	progress.KnowledgeTypes["kp_risk"] = KnowledgeMemory
	progress.KnowledgeTypes["kp_safe"] = KnowledgeMemory
	risky, _ := scheduler.GetInitialState(KnowledgeMemory, now-10*86400, scheduler.DesiredRetention())
	risky.LastReviewAt = ptrFloat64(now - 10*86400)
	risky.NextReviewAt = now - 5*86400
	risky.Stability = 2.0
	risky.LapseCount = 2
	safe, _ := scheduler.GetInitialState(KnowledgeMemory, now, scheduler.DesiredRetention())
	safe.LastReviewAt = ptrFloat64(now)
	safe.NextReviewAt = now - 10
	safe.Stability = 30.0
	progress.RepetitionStates.Set("kp_risk", risky)
	progress.RepetitionStates.Set("kp_safe", safe)
	tasks := scheduler.BuildReviewQueue(progress, now)
	require.Len(t, tasks, 2)
	require.Equal(t, "kp_risk", tasks[0].KnowledgePointID)
	require.Equal(t, "kp_safe", tasks[1].KnowledgePointID)
	require.Greater(t, tasks[0].ForgettingRisk, tasks[1].ForgettingRisk)
	require.Contains(t, tasks[0].Reason, "retrievability")
}

// stateJSON serializes a state for JSON-level comparison, mirroring the
// upstream model_dump comparisons.
func stateJSON(t *testing.T, state *RepetitionState) string {
	t.Helper()
	data, err := json.Marshal(state)
	require.NoError(t, err)
	return string(data)
}

func TestQualitativeRepairFollowupsDoNotCompoundLapsesOrStabilityLoss(t *testing.T) {
	scheduler := newTestScheduler(t)
	start := 1_700_000_000.0
	// Start with an already-due concept objective matching the issue:
	// stability 2.0 days, difficulty 0.4, desired retention 0.7,
	// retrievability 0.7.
	lastReview := start - (-2.0*math.Log(0.7))*86400
	state := &RepetitionState{
		IntervalIndex: 0, ConsecutiveCorrect: 0, ConsecutiveWrong: 0,
		NextReviewAt: start, Difficulty: 0.4, Stability: 2.0, Retrievability: 0.7,
		DesiredRetention: 0.7, ReviewCount: 1, LapseCount: 0,
		LastReviewAt: &lastReview, LastScheduledAt: ptrFloat64(start),
		ScheduledAfterFailure: false,
	}
	require.InEpsilon(t, 0.7, scheduler.Retrievability(state, start), 1e-9)

	// +0 min: first partial explanation -> records lapse and reschedules
	ev1 := NewLearningEvidence("kp1")
	ev1.Timestamp = start
	ev1.Quality = ptrFloat64(0.2)
	ev1.Result = "partial"
	ev1.AssessmentType = "qualitative"
	scheduler.ScheduleReview(state, KnowledgeConcept, ev1, start)
	require.Equal(t, 1, state.LapseCount)
	require.Equal(t, 2, state.ReviewCount)
	require.InEpsilon(t, 0.6585, state.Stability, 1e-3)
	require.True(t, state.ScheduledAfterFailure)
	initialDue := state.NextReviewAt
	require.InEpsilon(t, 169.107, (initialDue-start)/60, 1e-3)

	// +4 min: second partial explanation during repair -> must NOT compound
	// lapse or stability.
	ev2 := NewLearningEvidence("kp1")
	ev2.Timestamp = start + 4*60
	ev2.Quality = ptrFloat64(0.2)
	ev2.Result = "partial"
	ev2.AssessmentType = "qualitative"
	scheduler.ScheduleReview(state, KnowledgeConcept, ev2, ev2.Timestamp)
	require.Equal(t, 1, state.LapseCount)
	require.Equal(t, 3, state.ReviewCount)
	require.InEpsilon(t, 0.6585, state.Stability, 1e-3)
	require.Equal(t, initialDue, state.NextReviewAt)
	require.InEpsilon(t, 0.2, state.Retrievability, 1e-9)

	// +8 min: completed explanation -> same-session success refreshes recall
	// without inflating the interval.
	ev3 := NewLearningEvidence("kp1")
	ev3.Timestamp = start + 8*60
	ev3.Quality = ptrFloat64(1.0)
	ev3.Result = "correct"
	ev3.AssessmentType = "qualitative"
	scheduler.ScheduleReview(state, KnowledgeConcept, ev3, ev3.Timestamp)
	require.Equal(t, 1, state.LapseCount)
	require.Equal(t, 4, state.ReviewCount)
	require.InEpsilon(t, 0.6585, state.Stability, 1e-3)
	require.Equal(t, initialDue, state.NextReviewAt)
	require.Equal(t, 1.0, state.Retrievability)
	require.Equal(t, 0, state.ConsecutiveWrong)
}

func TestQualitativeRepairReplaysConsistently(t *testing.T) {
	scheduler := newTestScheduler(t)
	start := 1_700_000_000.0
	mk := func(ts, quality float64, result string) *LearningEvidence {
		event := NewLearningEvidence("kp1")
		event.Timestamp = ts
		event.Quality = ptrFloat64(quality)
		event.Result = result
		event.AssessmentType = "qualitative"
		return event
	}
	events := []*LearningEvidence{
		mk(start, 0.2, "partial"),
		mk(start+3*60, 0.2, "partial"),
		mk(start+7*60, 1.0, "correct"),
	}
	live, _ := scheduler.GetInitialState(KnowledgeConcept, start, 0.7)
	for _, event := range events {
		scheduler.ScheduleReview(live, KnowledgeConcept, event, event.Timestamp)
	}
	replayed, err := scheduler.Replay(KnowledgeConcept, events, ReplayOptions{DesiredRetention: ptrFloat64(0.7)})
	require.NoError(t, err)
	require.InEpsilon(t, live.Stability, replayed.Stability, 1e-9)
	require.Equal(t, 1, replayed.LapseCount)
	require.Equal(t, 1, live.LapseCount)
	require.Equal(t, 3, replayed.ReviewCount)
	require.Equal(t, 3, live.ReviewCount)
	require.InEpsilon(t, live.NextReviewAt, replayed.NextReviewAt, 1e-9)
	require.Equal(t, live.ScheduledAfterFailure, replayed.ScheduledAfterFailure)
	require.JSONEq(t, stateJSON(t, live), stateJSON(t, replayed))
}

func TestDelayedRetrievalAfterQualitativeRepairSucceedsOrFailsIndependently(t *testing.T) {
	scheduler := newTestScheduler(t)
	start := 1_700_000_000.0
	state, err := scheduler.GetInitialState(KnowledgeConcept, start, 0.7)
	require.NoError(t, err)
	ev1 := NewLearningEvidence("kp1")
	ev1.Timestamp = start
	ev1.Quality = ptrFloat64(0.2)
	ev1.Result = "partial"
	ev1.AssessmentType = "qualitative"
	scheduler.ScheduleReview(state, KnowledgeConcept, ev1, start)
	ev2 := NewLearningEvidence("kp1")
	ev2.Timestamp = start + 4*60
	ev2.Quality = ptrFloat64(0.2)
	ev2.Result = "partial"
	ev2.AssessmentType = "qualitative"
	scheduler.ScheduleReview(state, KnowledgeConcept, ev2, ev2.Timestamp)
	ev3 := NewLearningEvidence("kp1")
	ev3.Timestamp = start + 8*60
	ev3.Quality = ptrFloat64(1.0)
	ev3.Result = "correct"
	ev3.AssessmentType = "qualitative"
	scheduler.ScheduleReview(state, KnowledgeConcept, ev3, ev3.Timestamp)
	require.Equal(t, 1, state.LapseCount)
	postRepairStability := state.Stability
	dueTime := state.NextReviewAt

	mk := func(ts, quality float64, result string) *LearningEvidence {
		event := NewLearningEvidence("kp1")
		event.Timestamp = ts
		event.Quality = ptrFloat64(quality)
		event.Result = result
		event.AssessmentType = "qualitative"
		return event
	}

	// Test A: Successful delayed retrieval at due time.
	successState := state.Clone()
	evSuccess := mk(dueTime+60, 1.0, "correct")
	scheduler.ScheduleReview(successState, KnowledgeConcept, evSuccess, evSuccess.Timestamp)
	require.Equal(t, 1, successState.LapseCount)
	require.Greater(t, successState.Stability, postRepairStability)
	require.False(t, successState.ScheduledAfterFailure)
	require.Greater(t, successState.NextReviewAt, dueTime+60)

	// Test B: Independent failure at due time counts as a genuine new lapse.
	failState := state.Clone()
	evFail := mk(dueTime+60, 0.2, "partial")
	scheduler.ScheduleReview(failState, KnowledgeConcept, evFail, evFail.Timestamp)
	require.Equal(t, 2, failState.LapseCount)
	require.Less(t, failState.Stability, postRepairStability)
	require.True(t, failState.ScheduledAfterFailure)
}
