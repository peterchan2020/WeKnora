package mastery

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// ebbinghausCurve is the scheduler of a path that binds no strategy.
func ebbinghausCurve() *SpacedRepetitionScheduler {
	return SchedulerForProgress(NewLearningProgress("b1", 0))
}

// A path that binds no strategy is reviewed by Ebbinghaus's curve: a day after
// it was first got right, then two, four, seven, fifteen and thirty days after
// each review that came due and went right — whatever knowledge type the
// objective is, whatever recall target the path carries. Each round is passed
// by its own review, and the last round passed, nothing schedules the
// objective again until a wrong answer starts the curve over.
func TestEbbinghausCurveIsTheScheduleOfAPathWithNoStrategy(t *testing.T) {
	start := 1_700_000_000.0
	for _, kt := range []KnowledgeType{KnowledgeMemory, KnowledgeConcept, KnowledgeProcedure, KnowledgeDesign} {
		scheduler := ebbinghausCurve()
		require.Equal(t, EbbinghausRounds, scheduler.IntervalSequences()[kt], kt)
		// A recall target above the default scales nothing: the curve's
		// points stand as written.
		state, err := scheduler.GetInitialState(kt, start, 0.95)
		require.NoError(t, err)
		require.Equal(t, start+86400, state.NextReviewAt, kt)

		// The answer that first got the objective right: reviewed in a day.
		scheduler.ScheduleReview(state, kt, evidenceAt("kp", start, 1.0, "correct"), start)
		require.Equal(t, 0, state.IntervalIndex, kt)
		require.Equal(t, start+86400, state.NextReviewAt, kt)

		// Each review that comes due and goes right is one round on.
		for round, days := range EbbinghausRounds[1:] {
			at := state.NextReviewAt + 600
			scheduler.ScheduleReview(state, kt, evidenceAt("kp", at, 1.0, "correct"), at)
			require.Equal(t, round+1, state.IntervalIndex, kt)
			require.Equal(t, at+days*86400, state.NextReviewAt, kt)
		}

		// A review that goes wrong before the last round starts the curve
		// over at its first round.
		lost := state.NextReviewAt + 3600
		scheduler.ScheduleReview(state, kt, evidenceAt("kp", lost, 0.0, "incorrect"), lost)
		require.Equal(t, 0, state.IntervalIndex, kt)
		require.Equal(t, lost+86400, state.NextReviewAt, kt)
		scheduler.ScheduleReview(state, kt, evidenceAt("kp", state.NextReviewAt, 1.0, "correct"), state.NextReviewAt)
		require.Equal(t, 1, state.IntervalIndex, kt)

		// Reviewed right through the last round: the curve is run through,
		// and the objective is no task — as it stays once stored and read.
		for range EbbinghausRounds {
			scheduler.ScheduleReview(state, kt, evidenceAt("kp", state.NextReviewAt, 1.0, "correct"), state.NextReviewAt)
		}
		require.Equal(t, len(EbbinghausRounds), state.IntervalIndex, kt)
		progress := NewLearningProgress("b1", start)
		progress.KnowledgeTypes["kp"] = kt
		progress.RepetitionStates.Set("kp", state)
		require.Empty(t, scheduler.BuildReviewQueue(progress, state.NextReviewAt), kt)
		require.Contains(t, scheduler.ReviewReason(state, progress, "kp", state.NextReviewAt, nil),
			"nothing more is scheduled")
		stored := &RepetitionState{}
		require.NoError(t, json.Unmarshal([]byte(stateJSON(t, state)), stored))
		progress.RepetitionStates.Set("kp", stored)
		require.Empty(t, scheduler.BuildReviewQueue(progress, state.NextReviewAt), kt)
		_, ok := NextReviewPoint(&ReviewTask{KnowledgeType: kt, State: stored}, scheduler, 0)
		require.False(t, ok, kt)

		// Another right answer leaves it there; a wrong one puts it back on
		// the first round.
		again := state.NextReviewAt + 7*86400
		scheduler.ScheduleReview(stored, kt, evidenceAt("kp", again, 1.0, "correct"), again)
		require.Equal(t, len(EbbinghausRounds), stored.IntervalIndex, kt)
		scheduler.ScheduleReview(stored, kt, evidenceAt("kp", again+86400, 0.0, "incorrect"), again+86400)
		require.Equal(t, 0, stored.IntervalIndex, kt)
		progress.RepetitionStates.Set("kp", stored)
		require.Len(t, scheduler.BuildReviewQueue(progress, again+86400), 1, kt)
	}
}

// What is practised inside the lesson passes no round and brings no review
// nearer: answered rightly again minutes later, the round is due when it was;
// practised again hours later, before the round fell due — an objective still
// being learnt, or a retrieval tried early — the round stands, counted again
// from that answer.
func TestPracticeInsideTheLessonPassesNoRound(t *testing.T) {
	start := 1_700_000_000.0
	scheduler := ebbinghausCurve()
	state, err := scheduler.GetInitialState(KnowledgeMemory, start, scheduler.DesiredRetention())
	require.NoError(t, err)
	scheduler.ScheduleReview(state, KnowledgeMemory, evidenceAt("kp", start, 1.0, "correct"), start)
	due := state.NextReviewAt

	scheduler.ScheduleReview(state, KnowledgeMemory, evidenceAt("kp", start+600, 1.0, "correct"), start+600)
	require.Equal(t, 0, state.IntervalIndex)
	require.Equal(t, due, state.NextReviewAt)

	practised := start + 10*3600
	scheduler.ScheduleReview(state, KnowledgeMemory, evidenceAt("kp", practised, 1.0, "correct"), practised)
	require.Equal(t, 0, state.IntervalIndex)
	require.Equal(t, practised+86400, state.NextReviewAt)

	// Only the review that came due passes the round.
	reviewed := state.NextReviewAt + 60
	scheduler.ScheduleReview(state, KnowledgeMemory, evidenceAt("kp", reviewed, 1.0, "correct"), reviewed)
	require.Equal(t, 1, state.IntervalIndex)
	require.Equal(t, reviewed+2*86400, state.NextReviewAt)
}

// Changing the recall target of a path on the curve moves no review.
func TestTheCurveIgnoresTheRecallTarget(t *testing.T) {
	start := 1_700_000_000.0
	scheduler := ebbinghausCurve()
	progress := NewLearningProgress("b1", start)
	progress.KnowledgeTypes["kp"] = KnowledgeConcept
	state, err := scheduler.GetInitialState(KnowledgeConcept, start, progress.DesiredRetention)
	require.NoError(t, err)
	scheduler.ScheduleReview(state, KnowledgeConcept, evidenceAt("kp", start, 1.0, "correct"), start)
	scheduler.ScheduleReview(state, KnowledgeConcept, evidenceAt("kp", state.NextReviewAt, 1.0, "correct"), state.NextReviewAt)
	due := state.NextReviewAt
	progress.RepetitionStates.Set("kp", state)

	require.NoError(t, scheduler.SetDesiredRetention(progress, 0.97, start+2*86400))
	stored, _ := progress.RepetitionStates.Get("kp")
	require.Equal(t, due, stored.NextReviewAt)
	require.Equal(t, 1, stored.IntervalIndex)
}

// A state replayed from its evidence under the curve is the state the live
// reviews made.
func TestEbbinghausReplayMatchesLive(t *testing.T) {
	start := 1_700_000_000.0
	scheduler := ebbinghausCurve()
	live, err := scheduler.GetInitialState(KnowledgeProcedure, start, scheduler.DesiredRetention())
	require.NoError(t, err)
	evidence := []*LearningEvidence{}
	at := start
	for index, quality := range []float64{1, 1, 0, 1, 1, 1, 1, 1, 1} {
		if index > 0 {
			at = live.NextReviewAt + 100*float64(index)
		}
		event := evidenceAt("kp", at, quality, "correct")
		if quality == 0 {
			event.Result = "incorrect"
		}
		evidence = append(evidence, event)
		scheduler.ScheduleReview(live, KnowledgeProcedure, event, at)
	}
	target := scheduler.DesiredRetention()
	replayed, err := scheduler.Replay(KnowledgeProcedure, evidence, ReplayOptions{DesiredRetention: &target})
	require.NoError(t, err)
	require.Equal(t, stateJSON(t, live), stateJSON(t, replayed))
	require.Equal(t, len(EbbinghausRounds), replayed.IntervalIndex)
}

// The next point of a review's curve — where a learner who has not come back
// for it is reminded again — is the round after the one it is on, counted from
// where that round was scheduled; the points already gone by are skipped, and
// past the last round, or scheduled from no anchor, there is none.
func TestNextReviewPointIsTheRoundAfterTheLastReminder(t *testing.T) {
	start := 1_700_000_000.0
	scheduler := ebbinghausCurve()
	state, err := scheduler.GetInitialState(KnowledgeMemory, start, scheduler.DesiredRetention())
	require.NoError(t, err)
	scheduler.ScheduleReview(state, KnowledgeMemory, evidenceAt("kp", start, 1.0, "correct"), start)
	scheduler.ScheduleReview(state, KnowledgeMemory, evidenceAt("kp", state.NextReviewAt, 1.0, "correct"), state.NextReviewAt)
	task := &ReviewTask{KnowledgeType: KnowledgeMemory, State: state, DueAt: state.NextReviewAt}
	// On the second round, due two days after the review that passed the first.
	require.Equal(t, start+3*86400, task.DueAt)

	at, ok := NextReviewPoint(task, scheduler, task.DueAt)
	require.True(t, ok)
	require.Equal(t, start+5*86400, at)
	// Reminded of again only days later: the first point still to come.
	at, ok = NextReviewPoint(task, scheduler, start+5*86400+3600)
	require.True(t, ok)
	require.Equal(t, start+8*86400, at)
	at, ok = NextReviewPoint(task, scheduler, start+29*86400)
	require.True(t, ok)
	require.Equal(t, start+31*86400, at)

	// The last round: nothing after it; no anchor of its own: no curve.
	task.State.IntervalIndex = len(EbbinghausRounds) - 1
	_, ok = NextReviewPoint(task, scheduler, 0)
	require.False(t, ok)
	task.State.IntervalIndex = 1
	task.State.LastScheduledAt = nil
	_, ok = NextReviewPoint(task, scheduler, 0)
	require.False(t, ok)
	_, ok = NextReviewPoint(&ReviewTask{KnowledgeType: KnowledgeMemory}, scheduler, 0)
	require.False(t, ok)
}
