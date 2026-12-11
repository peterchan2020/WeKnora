package mastery

// Ports of deeptutor/learning/tests/test_guided_mastery_updates.py at DeepTutor
// commit a3bbcc70b (v1.7.5): what one graded answer does to mastery, one Go
// test per upstream test, named after it and in the upstream order.
//
// Upstream drives LearningService over a LearningStore in a temporary
// directory. This build has neither, so each test drives the engine function
// the service method wraps, over a stub store:
//
//	grade_and_record               -> ApplyGrade
//	record_qualitative(_in_memory) -> RecordQualitativeInMemory
//	record_qualitative_for_path    -> RecordQualitativeForPath
//	set/clear_pending_question     -> Set/ClearPendingQuestion
//	register_question              -> RegisterQuestion
//	grade_interaction              -> GradeInteraction
//
// The stub is the replay store the lifecycle fixture replays on — one revision
// per change, a unit of work that fails leaves nothing behind, an event log —
// with a save that keeps the path as JSON and a load that reads it back
// validated, which is what the upstream file store does with the aggregate
// and what this build's repository does too. Tests that patch the clock pass
// an explicit now instead; inputs and assertions are the upstream ones.

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"
)

// guidedNow is the clock of every test that does not move it.
const guidedNow = 1_700_000_000.0

// guidedPath is the path every upstream test starts from (_make_progress):
// one module holding one concept-type objective.
func guidedPath() *LearningProgress {
	progress := NewLearningProgress("book1", guidedNow)
	module := NewLearningModule("m1", "Module 1", 0)
	module.KnowledgePoints = []*KnowledgePoint{
		{ID: "kp1", Name: "KP1", Type: KnowledgeConcept, ModuleID: "m1"},
	}
	progress.Modules = []*LearningModule{module}
	progress.CurrentModuleID = "m1"
	progress.KnowledgeTypes["kp1"] = KnowledgeConcept
	return progress
}

// guidedStore stands in for the upstream LearningStore: the path in memory,
// what the last save kept, and the event log.
type guidedStore struct {
	*replayStore
	stored *LearningProgress
	// identity is how the path is named to a status read; the service builds
	// it from the path's row.
	identity StatusIdentity
}

func newGuidedStore() *guidedStore {
	return &guidedStore{replayStore: &replayStore{
		progress: guidedPath(),
		events:   []replayEvent{{Type: "path.created", Payload: map[string]any{}}},
		now:      guidedNow,
	}}
}

// savePath is LearningStore.save: the path is kept as a repository would
// keep it.
func (s *guidedStore) savePath(progress *LearningProgress) {
	s.stored = replayCopy(progress)
}

// loadPath is LearningStore.load: what was saved, read back validated.
func (s *guidedStore) loadPath(t *testing.T) *LearningProgress {
	t.Helper()
	require.NotNil(t, s.stored, "nothing was saved")
	return replayCopy(s.stored)
}

// hasEvent is whether the path's event log holds an event of that type.
func (s *guidedStore) hasEvent(eventType string) bool {
	for _, event := range s.events {
		if event.Type == eventType {
			return true
		}
	}
	return false
}

// guidedAnswer is one answer given for kp1 of m1, as every upstream call is.
type guidedAnswer struct {
	questionID     string
	userAnswer     string
	expectedAnswer string
}

// gradeAndRecord is LearningService.grade_and_record: the grade, then a save.
func gradeAndRecord(t *testing.T, store *guidedStore, answer guidedAnswer,
	scheduler *SpacedRepetitionScheduler,
) bool {
	t.Helper()
	correct, err := ApplyGrade(store.progress, GradeParams{
		QuestionID:       answer.questionID,
		KnowledgePointID: "kp1",
		ModuleID:         "m1",
		UserAnswer:       answer.userAnswer,
		ExpectedAnswer:   answer.expectedAnswer,
		QuestionType:     "short",
	}, scheduler, store.now)
	require.NoError(t, err)
	store.savePath(store.progress)
	return correct
}

// recordQualitative is LearningService.record_qualitative: the outcome on the
// path in memory, then a save.
func recordQualitative(t *testing.T, store *guidedStore, passed bool, evidence string,
	scheduler *SpacedRepetitionScheduler,
) {
	t.Helper()
	recordQualitativeInMemory(t, store.progress, passed, evidence, scheduler, store.now)
	store.savePath(store.progress)
}

// recordQualitativeInMemory is the upstream static method of that name.
func recordQualitativeInMemory(t *testing.T, progress *LearningProgress, passed bool,
	evidence string, scheduler *SpacedRepetitionScheduler, now float64,
) {
	t.Helper()
	applied, err := RecordQualitativeInMemory(progress, "kp1", passed, evidence,
		scheduler, "", "", nil, now)
	require.NoError(t, err)
	require.True(t, applied)
}

// recordQualitativeForPath is LearningService.record_qualitative_for_path for
// kp1 in session-1: one unit of work over the store, which keeps what it
// commits.
func recordQualitativeForPath(t *testing.T, store *guidedStore, now float64, passed bool,
	evidence, turnID string, scheduler *SpacedRepetitionScheduler,
) {
	t.Helper()
	store.now = now
	require.NoError(t, store.mutate(func(tx InteractionTx) error {
		return RecordQualitativeForPath(tx, QualitativeParams{
			KnowledgePointID: "kp1",
			Passed:           passed,
			Evidence:         evidence,
			Scheduler:        scheduler,
			SessionID:        "session-1",
			TurnID:           turnID,
		})
	}))
	store.savePath(store.progress)
}

// guidedState is kp1's repetition state as it stands.
func guidedState(progress *LearningProgress) *RepetitionState {
	state, _ := progress.RepetitionStates.Get("kp1")
	return state
}

func guidedLastEvidence(progress *LearningProgress) *LearningEvidence {
	return progress.LearningEvidence[len(progress.LearningEvidence)-1]
}

func guidedEvidenceQualities(progress *LearningProgress) []float64 {
	qualities := make([]float64, 0, len(progress.LearningEvidence))
	for _, event := range progress.LearningEvidence {
		qualities = append(qualities, *event.Quality)
	}
	return qualities
}

func guidedEvidenceTurnIDs(evidence []*LearningEvidence) []string {
	turnIDs := make([]string, 0, len(evidence))
	for _, event := range evidence {
		turnIDs = append(turnIDs, event.TurnID)
	}
	return turnIDs
}

func guidedQueuePointIDs(queue []*ReviewTask) []string {
	ids := make([]string, 0, len(queue))
	for _, task := range queue {
		ids = append(ids, task.KnowledgePointID)
	}
	return ids
}

// guidedRequireDumpApprox is live == pytest.approx(replayed) over the two states'
// dumps: the same fields, equal but for floats, which may differ by pytest's
// default relative tolerance.
func guidedRequireDumpApprox(t *testing.T, live, replayed *RepetitionState) {
	t.Helper()
	got, want := guidedStateDump(t, live), guidedStateDump(t, replayed)
	keys := make([]string, 0, len(want))
	for key := range want {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	require.Len(t, got, len(want))
	for _, key := range keys {
		expected, isNumber := want[key].(json.Number)
		if !isNumber {
			require.Equal(t, want[key], got[key], key)
			continue
		}
		actual, ok := got[key].(json.Number)
		require.True(t, ok, key)
		expectedValue, err := expected.Float64()
		require.NoError(t, err)
		actualValue, err := actual.Float64()
		require.NoError(t, err)
		// pytest.approx: within the relative tolerance of the larger
		// magnitude, or of the absolute one — so a field that is zero on one
		// side is held to the absolute tolerance, not refused.
		tolerance := math.Max(1e-6*math.Max(math.Abs(expectedValue), math.Abs(actualValue)), 1e-12)
		require.LessOrEqual(t, math.Abs(expectedValue-actualValue), tolerance, key)
	}
}

func guidedStateDump(t *testing.T, state *RepetitionState) map[string]any {
	t.Helper()
	data, err := json.Marshal(state)
	require.NoError(t, err)
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	dump := map[string]any{}
	require.NoError(t, decoder.Decode(&dump))
	return dump
}

// ── compute_mastery policy: low-confidence cap ─────────────────────────────

func TestComputeMasterySingleCorrectIsCappedAtHalf(t *testing.T) {
	// A single lucky answer cannot "master" a point: 1 attempt caps at 0.5.
	require.Equal(t, 0.5, ComputeMastery([]float64{1}))
}

func TestComputeMasteryCapProgression(t *testing.T) {
	// Cap relaxes as evidence accumulates: 1 -> 0.5, 2 -> 0.8, 3+ -> up to 1.0.
	require.Equal(t, 0.5, ComputeMastery([]float64{1}))
	require.Equal(t, 0.8, ComputeMastery([]float64{1, 1}))
	require.InDelta(t, 1.0, ComputeMastery([]float64{1, 1, 1}), 1e-6)
}

func TestComputeMasteryEmptyIsZero(t *testing.T) {
	require.Equal(t, 0.0, ComputeMastery(nil))
}

func TestComputeMasteryPartialCorrectnessScales(t *testing.T) {
	// More correct answers within the recency window yield a higher score
	// (below the cap, where attempt count no longer clamps the result).
	oneOfFive := ComputeMastery([]float64{1, 0, 0, 0, 0})
	twoOfFive := ComputeMastery([]float64{1, 1, 0, 0, 0})
	threeOfFive := ComputeMastery([]float64{1, 1, 1, 0, 0})
	require.Less(t, oneOfFive, twoOfFive)
	require.Less(t, twoOfFive, threeOfFive)
}

func TestComputeMasteryWeighsRecentAttemptsMoreHeavily(t *testing.T) {
	// Regression test for #618: recency weighting must actually distinguish
	// a recovering history from a declining one, even with the same correct
	// count. A miss-then-two-hits history should score higher than a
	// two-hits-then-miss history.
	recovering := ComputeMastery([]float64{0, 1, 1})
	declining := ComputeMastery([]float64{1, 1, 0})
	require.Greater(t, recovering, declining)
	require.InDelta(t, 0.696, recovering, 1e-3)
	require.InDelta(t, 0.643, declining, 1e-3)
}

// ── grade_and_record: the unified post-answer pipeline ────────────────────

func TestGradeAndRecordCorrectUpdatesCappedMasteryAndPersists(t *testing.T) {
	store := newGuidedStore()
	store.savePath(store.progress)

	correct := gradeAndRecord(t, store, guidedAnswer{"q1", "paris", "paris"}, nil)

	require.True(t, correct)
	// Single correct attempt -> capped at 0.5, NOT 1.0.
	require.Equal(t, 0.5, store.progress.MasteryLevels["kp1"])
	require.Len(t, store.progress.QuizAttempts, 1)
	require.True(t, store.progress.QuizAttempts[0].IsCorrect)

	loaded := store.loadPath(t)
	require.Len(t, loaded.QuizAttempts, 1)
	require.Equal(t, 0.5, loaded.MasteryLevels["kp1"])
}

func TestGradeAndRecordFailClosedWithoutExpectedAnswer(t *testing.T) {
	// Fail-closed: with no stored expected answer the attempt is recorded
	// wrong, never right — even when the user answer matches an empty string.
	store := newGuidedStore()

	correct := gradeAndRecord(t, store, guidedAnswer{"q1", "", ""}, nil)

	require.False(t, correct)
	require.False(t, store.progress.QuizAttempts[0].IsCorrect)
	// Wrong answer creates an active error record.
	require.Len(t, store.progress.ErrorRecords, 1)
	require.Equal(t, "active", store.progress.ErrorRecords[0].Status)
}

func TestGradeAndRecordAdvancesSrStateAndBuildsQueue(t *testing.T) {
	// When a scheduler is supplied, a graded answer advances the spaced-
	// repetition state and rebuilds the review queue.
	store := newGuidedStore()
	scheduler := NewScheduler()

	gradeAndRecord(t, store, guidedAnswer{"q1", "paris", "paris"}, scheduler)

	state, scheduled := store.progress.RepetitionStates.Get("kp1")
	require.True(t, scheduled)
	// A correct answer advanced the interval index past the initial 0.
	require.GreaterOrEqual(t, state.IntervalIndex, 1)
	require.Greater(t, state.Stability, 0.0)
	require.Equal(t, 1, state.ReviewCount)
	require.Len(t, store.progress.ReviewQueue, 1)
	require.Equal(t, "kp1", store.progress.ReviewQueue[0].KnowledgePointID)
	require.Len(t, store.progress.LearningEvidence, 1)
	require.Equal(t, "correct", store.progress.LearningEvidence[0].Result)
	require.Equal(t, 1.0, *store.progress.LearningEvidence[0].Quality)
}

func TestGradeAndRecordNoSchedulerSkipsSrState(t *testing.T) {
	// Without a scheduler, mastery still updates but no SR state/queue is built.
	store := newGuidedStore()

	gradeAndRecord(t, store, guidedAnswer{"q1", "paris", "paris"}, nil)

	require.Equal(t, 0.5, store.progress.MasteryLevels["kp1"])
	require.Equal(t, 0, store.progress.RepetitionStates.Len())
	require.Empty(t, store.progress.ReviewQueue)
	require.Len(t, store.progress.LearningEvidence, 1)
	require.Equal(t, "quiz", store.progress.LearningEvidence[0].AssessmentType)
}

func TestGradeAndRecordBlankWrongIsMetacognitive(t *testing.T) {
	// A blank wrong answer is classified metacognitive at record time.
	store := newGuidedStore()

	gradeAndRecord(t, store, guidedAnswer{"q1", "   ", "paris"}, nil)

	attempt := store.progress.QuizAttempts[0]
	require.False(t, attempt.IsCorrect)
	require.NotNil(t, attempt.ErrorType)
	require.Equal(t, ErrorMetacognitive, *attempt.ErrorType)
}

// ── error-record graduation across attempts ────────────────────────────────

func TestErrorRecordGraduatesOnLaterCorrectAnswer(t *testing.T) {
	// A wrong answer opens an active error record; a later correct answer for
	// the same question + KP graduates it, and mastery climbs out of the cap.
	store := newGuidedStore()

	// First attempt wrong.
	gradeAndRecord(t, store, guidedAnswer{"q1", "london", "paris"}, nil)
	require.Len(t, store.progress.ErrorRecords, 1)
	require.Equal(t, "active", store.progress.ErrorRecords[0].Status)

	// Two correct attempts on the same question + KP.
	for range 2 {
		gradeAndRecord(t, store, guidedAnswer{"q1", "paris", "paris"}, nil)
	}

	// The error record graduated on the first correct answer.
	require.Equal(t, "graduated", store.progress.ErrorRecords[0].Status)
	// 3 attempts total (1 wrong + 2 right) lifts mastery above the 1-attempt cap.
	require.Len(t, store.progress.QuizAttempts, 3)
	require.Greater(t, store.progress.MasteryLevels["kp1"], 0.5)
}

// ── pending-question lifecycle + qualitative recording (loop-driven path) ──

func TestPendingQuestionSetAndClearRoundTrip(t *testing.T) {
	store := newGuidedStore()
	question := &PendingQuestion{
		QuestionID:       "q1",
		KnowledgePointID: "kp1",
		ModuleID:         "m1",
		Prompt:           "Capital of France?",
		QuestionType:     "short",
		ExpectedAnswer:   "paris",
	}

	SetPendingQuestion(store.progress, question, store.now)
	store.savePath(store.progress)
	require.Equal(t, "paris", store.loadPath(t).PendingQuestion.ExpectedAnswer)

	ClearPendingQuestion(store.progress, store.now)
	store.savePath(store.progress)
	require.Nil(t, store.progress.PendingQuestion)
	require.Nil(t, store.loadPath(t).PendingQuestion)
}

func TestRecordQualitativePassAndFailDriveDisplayMastery(t *testing.T) {
	store := newGuidedStore()
	progress := store.progress

	recordQualitative(t, store, true, "clear explanation", nil)
	require.True(t, progress.QualitativeMastery["kp1"])
	require.Equal(t, 1.0, progress.MasteryLevels["kp1"])
	require.Equal(t, "clear explanation", progress.FeynmanExplanations["kp1"])
	require.Equal(t, "correct", guidedLastEvidence(progress).Result)
	require.Equal(t, 1.0, *guidedLastEvidence(progress).Quality)

	recordQualitative(t, store, false, "", nil)
	require.False(t, progress.QualitativeMastery["kp1"])
	require.LessOrEqual(t, progress.MasteryLevels["kp1"], 0.4)
	require.Equal(t, "partial", guidedLastEvidence(progress).Result)
	require.Equal(t, 0.2, *guidedLastEvidence(progress).Quality)
}

func TestRecordQualitativeStartsAtFirstReviewInterval(t *testing.T) {
	for _, knowledgeType := range []KnowledgeType{KnowledgeConcept, KnowledgeDesign} {
		t.Run(string(knowledgeType), func(t *testing.T) {
			store := newGuidedStore()
			scheduler := NewScheduler()
			store.progress.KnowledgeTypes["kp1"] = knowledgeType
			now := guidedNow

			recordQualitative(t, store, true, "", scheduler)

			state := guidedState(store.progress)
			require.Equal(t, 1, state.ReviewCount)
			require.NotNil(t, state.LastReviewAt)
			require.Equal(t, now, *state.LastReviewAt)
			require.Greater(t, state.NextReviewAt, now)
			require.Greater(t, state.Stability, 0.0)
			require.Equal(t, []string{"kp1"}, guidedQueuePointIDs(store.progress.ReviewQueue))
			require.Equal(t, state.NextReviewAt, store.progress.ReviewQueue[0].DueAt)
			require.Equal(t, "qualitative", guidedLastEvidence(store.progress).AssessmentType)
		})
	}
}

func TestRecordQualitativeUpdatesExistingReviewState(t *testing.T) {
	store := newGuidedStore()
	scheduler := NewScheduler()
	moment := []float64{guidedNow}
	record := func(passed bool) {
		store.now = moment[0]
		recordQualitative(t, store, passed, "", scheduler)
	}

	record(true)
	firstDue := guidedState(store.progress).NextReviewAt
	firstStability := guidedState(store.progress).Stability
	record(true)
	immediate := guidedState(store.progress)
	require.Equal(t, 2, immediate.ReviewCount)
	require.Equal(t, firstStability, immediate.Stability)
	require.Equal(t, firstDue, immediate.NextReviewAt)
	immediateStability := immediate.Stability

	moment[0] = immediate.NextReviewAt
	record(true)
	afterSuccess := guidedState(store.progress)
	successStability := afterSuccess.Stability
	successDue := afterSuccess.NextReviewAt
	require.Greater(t, successStability, immediateStability)
	require.Greater(t, successDue, firstDue)
	require.Equal(t, 3, afterSuccess.ReviewCount)

	moment[0] = successDue
	record(false)
	afterFail := guidedState(store.progress)
	require.Less(t, afterFail.Stability, successStability)
	require.Equal(t, 1, afterFail.LapseCount)
	successInterval := successDue - firstDue
	failInterval := afterFail.NextReviewAt - moment[0]
	require.Less(t, failInterval, successInterval)
}

func TestRecordQualitativeInitialFailureSchedulesRepairReview(t *testing.T) {
	store := newGuidedStore()
	scheduler := NewScheduler()

	recordQualitative(t, store, false, "", scheduler)

	state := guidedState(store.progress)
	require.Equal(t, 1, state.ReviewCount)
	require.Equal(t, 1, state.LapseCount)
	require.Equal(t, []string{"kp1"}, guidedQueuePointIDs(store.progress.ReviewQueue))
	require.Len(t, store.progress.LearningEvidence, 1)
	require.Equal(t, "partial", store.progress.LearningEvidence[0].Result)
}

func TestQualitativeLiveStateMatchesEvidenceReplay(t *testing.T) {
	store := newGuidedStore()
	scheduler := NewScheduler()
	moment := []float64{guidedNow}

	recordQualitativeInMemory(t, store.progress, false, "partial", scheduler, moment[0])
	moment[0] += 3 * 86400
	recordQualitativeInMemory(t, store.progress, true, "clear", scheduler, moment[0])

	replayed, err := scheduler.Replay(KnowledgeConcept, store.progress.LearningEvidence,
		ReplayOptions{})
	require.NoError(t, err)
	guidedRequireDumpApprox(t, guidedState(store.progress), replayed)
}

func TestRecordQualitativeMultiTurnRepairDoesNotCompoundLapses(t *testing.T) {
	// Regression test for #1781 through LearningService.record_qualitative_in_memory.
	store := newGuidedStore()
	scheduler := NewScheduler()
	moment := []float64{guidedNow}

	// Turn 1: initial incomplete explanation
	recordQualitativeInMemory(t, store.progress, false, "incomplete concept", scheduler, moment[0])
	state := guidedState(store.progress)
	require.Equal(t, 1, state.LapseCount)
	require.Equal(t, 1, state.ReviewCount)
	stabilityAfterFail := state.Stability
	dueAfterFail := state.NextReviewAt

	// Turn 2: 3 minutes later, formative clarification still incomplete
	moment[0] += 3 * 60
	recordQualitativeInMemory(t, store.progress, false, "partial clarification", scheduler, moment[0])
	state = guidedState(store.progress)
	require.Equal(t, 1, state.LapseCount)
	require.Equal(t, 2, state.ReviewCount)
	require.Equal(t, stabilityAfterFail, state.Stability)
	require.Equal(t, dueAfterFail, state.NextReviewAt)

	// Turn 3: 7 minutes from start, completed explanation
	moment[0] += 4 * 60
	recordQualitativeInMemory(t, store.progress, true, "complete explanation", scheduler, moment[0])
	state = guidedState(store.progress)
	require.True(t, store.progress.QualitativeMastery["kp1"])
	require.Equal(t, 1.0, store.progress.MasteryLevels["kp1"])
	require.Equal(t, 1, state.LapseCount)
	require.Equal(t, 3, state.ReviewCount)
	require.Equal(t, stabilityAfterFail, state.Stability)
	require.Equal(t, dueAfterFail, state.NextReviewAt)
	require.Equal(t, 1.0, state.Retrievability)

	// Ensure replay produces the exact same state
	replayed, err := scheduler.Replay(KnowledgeConcept, store.progress.LearningEvidence,
		ReplayOptions{})
	require.NoError(t, err)
	guidedRequireDumpApprox(t, state, replayed)
}

func TestQualitativeRepairPersistsDistinctTurnsAndDeduplicatesRetries(t *testing.T) {
	store := newGuidedStore()
	scheduler := NewScheduler()
	store.savePath(store.progress)
	start := guidedNow
	var firstDue, stabilityAfterFailure float64

	for _, step := range []struct {
		offset float64
		turnID string
		passed bool
	}{
		{0, "turn-1", false},
		{4 * 60, "turn-2", false},
		{8 * 60, "turn-3", true},
	} {
		recordQualitativeForPath(t, store, start+step.offset, step.passed,
			"assessment "+step.turnID, step.turnID, scheduler)
		if step.turnID == "turn-1" {
			firstDue = guidedState(store.progress).NextReviewAt
			stabilityAfterFailure = guidedState(store.progress).Stability
		}
	}

	state := guidedState(store.progress)
	repairStability := state.Stability
	require.True(t, store.progress.QualitativeMastery["kp1"])
	require.Equal(t, []string{"turn-1", "turn-2", "turn-3"},
		guidedEvidenceTurnIDs(store.progress.LearningEvidence))
	require.Equal(t, 3, state.ReviewCount)
	require.Equal(t, 1, state.LapseCount)
	require.True(t, state.ScheduledAfterFailure)
	require.Equal(t, firstDue, state.NextReviewAt)
	require.Equal(t, stabilityAfterFailure, repairStability)

	recordQualitativeForPath(t, store, start+8*60+60, false, "retried turn", "turn-2", scheduler)
	require.Len(t, store.progress.LearningEvidence, 3)
	require.True(t, store.progress.QualitativeMastery["kp1"])
	require.Equal(t, 1, state.LapseCount)
	require.Equal(t, firstDue, state.NextReviewAt)
	require.Equal(t, repairStability, state.Stability)

	recordQualitativeForPath(t, store, firstDue+60, false, "delayed retrieval", "turn-4", scheduler)
	state = guidedState(store.progress)
	require.Equal(t, 2, state.LapseCount)
	require.Less(t, state.Stability, repairStability)
	require.Equal(t, []string{"turn-1", "turn-2", "turn-3", "turn-4"},
		guidedEvidenceTurnIDs(store.progress.LearningEvidence))
	persisted := store.loadPath(t)
	require.Equal(t, []string{"turn-1", "turn-2", "turn-3", "turn-4"},
		guidedEvidenceTurnIDs(persisted.LearningEvidence))
	replayed, err := scheduler.Replay(KnowledgeConcept, persisted.LearningEvidence,
		ReplayOptions{})
	require.NoError(t, err)
	guidedRequireDumpApprox(t, guidedState(persisted), replayed)
}

func TestGradeAndRecordRetryCorrectUsesWeakerQuality(t *testing.T) {
	store := newGuidedStore()

	gradeAndRecord(t, store, guidedAnswer{"q1", "london", "paris"}, nil)
	gradeAndRecord(t, store, guidedAnswer{"q1", "paris", "paris"}, nil)

	require.Equal(t, []float64{0.0, 0.6}, guidedEvidenceQualities(store.progress))
	require.Equal(t, 2, store.progress.LearningEvidence[1].AttemptCount)
}

func TestGradeInteractionPersistsEvidenceAndEmitsEvent(t *testing.T) {
	store := newGuidedStore()
	store.savePath(store.progress)
	question := &PendingQuestion{
		QuestionID:       "q1",
		KnowledgePointID: "kp1",
		ModuleID:         "m1",
		Prompt:           "Capital of France?",
		QuestionType:     "short",
		ExpectedAnswer:   "paris",
	}
	require.NoError(t, store.mutate(func(tx InteractionTx) error {
		_, _, err := RegisterQuestion(tx, question, RegisterParams{
			SessionID: "sess-1", TurnID: "turn-1",
		})
		return err
	}))

	var replayed bool
	require.NoError(t, store.mutate(func(tx InteractionTx) error {
		var err error
		_, replayed, err = GradeInteraction(tx, GradeInteractionParams{
			Answer:     "paris",
			QuestionID: "q1",
			Scheduler:  NewScheduler(),
			SessionID:  "sess-1",
			TurnID:     "turn-1",
		})
		return err
	}))

	require.False(t, replayed)
	require.Equal(t, "sess-1", guidedLastEvidence(store.progress).SessionID)
	require.Equal(t, "turn-1", guidedLastEvidence(store.progress).TurnID)
	require.Equal(t, 1.0, *guidedLastEvidence(store.progress).Quality)
	require.True(t, store.hasEvent("evidence.recorded"))
}

func TestGraduatedRetryDoesNotWeakenLaterIndependentReview(t *testing.T) {
	for _, reviewQuestion := range []string{"q1", "q2"} {
		t.Run(reviewQuestion, func(t *testing.T) {
			store := newGuidedStore()
			for _, answer := range []guidedAnswer{
				{"q1", "london", "paris"},
				{"q1", "paris", "paris"},
				{reviewQuestion, "paris", "paris"},
			} {
				gradeAndRecord(t, store, answer, nil)
			}
			require.Equal(t, "graduated", store.progress.ErrorRecords[0].Status)
			require.Equal(t, []float64{0.0, 0.6, 1.0}, guidedEvidenceQualities(store.progress))
			restored := store.loadPath(t)
			require.Equal(t, 1.0, *guidedLastEvidence(restored).Quality)
		})
	}
}

func TestActiveErrorOnAnotherQuestionDoesNotWeakenCorrectAnswer(t *testing.T) {
	store := newGuidedStore()
	for _, answer := range []guidedAnswer{
		{"q1", "london", "paris"},
		{"q1", "london", "paris"},
		{"q2", "paris", "paris"},
	} {
		gradeAndRecord(t, store, answer, nil)
	}
	require.Equal(t, "retrying", store.progress.ErrorRecords[0].Status)
	require.Equal(t, []float64{0.0, 0.0, 1.0}, guidedEvidenceQualities(store.progress))
}
