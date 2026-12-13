package agent

// The lesson a sent-back round taught is read with the question it was sent
// back for (see kept_lesson.go). A replay on a real route showed what a tutor
// does when it is told to ask: it answers with the call and one line over it —
// "Before we move on, one quick check on the unit idea:" — and the lesson it
// had written, 1,400 characters of it, stayed in the steps. The learner was
// asked cold, on an objective the route says is taught first.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// waitingOpening is a route whose next step is to teach an objective a
// question waits for.
func waitingOpening() *types.MasteryTurnOpening {
	return &types.MasteryTurnOpening{
		NextAction: "teach", NextObjective: "kp-running-total", NextGate: "quantitative",
		TeachFirst: map[string]string{"kp-running-total": mastery.TeachUntouched},
	}
}

// The question comes on the lesson: the learner reads the lesson the sent-back
// round wrote, then the line the tutor put over its question.
func TestTheLessonASentBackRoundTaughtStandsOverTheQuestion(t *testing.T) {
	const leadIn = "Before we move on, one quick check:"
	model, engine, trace, posed := openingTutorEngine(t, waitingOpening(), modelRound(lessonAndCheck),
		modelRound(leadIn, quizCall("quiz-1", "kp-running-total")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2)
	require.Equal(t, 1, *posed)

	answer := lessonAndCheck + "\n\n" + leadIn
	require.Equal(t, answer, state.FinalAnswer)
	require.Equal(t, answer, trace.answer())
	// The round that replaced the lesson was held while it was written: nothing
	// of it reached the learner before the lesson could stand over it.
	require.Equal(t, []string{lessonAndCheck}, trace.retractedText())
	// The lesson is the answer now: left on its step, it would be said again in
	// later turns and show again as a step on reload.
	require.Len(t, state.RoundSteps, 2)
	require.Empty(t, state.RoundSteps[0].Thought)
	require.Empty(t, state.RoundSteps[0].Progress)
}

// A tutor that teaches again in the round that asks says the lesson itself:
// that lesson stands alone, and the one before it stays the record of a step.
func TestARewriteThatTeachesInItsOwnWordsStandsAlone(t *testing.T) {
	const again = lessonOnTotal + " Now the same step, in another situation:"
	_, engine, trace, _ := openingTutorEngine(t, waitingOpening(), modelRound(lessonAndCheck),
		modelRound(again, quizCall("quiz-1", "kp-running-total")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
	require.NoError(t, err)
	require.Equal(t, again, state.FinalAnswer)
	require.Equal(t, again, trace.answer(), "said once")
	require.Equal(t, lessonAndCheck, state.RoundSteps[0].Progress)
}

// A question posted with no words of its own is asked on the lesson, not on
// nothing.
func TestAQuestionPostedWithNoWordsGetsTheLessonOverIt(t *testing.T) {
	_, engine, trace, posed := openingTutorEngine(t, waitingOpening(), modelRound(lessonAndCheck),
		quizRound("kp-running-total"))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
	require.NoError(t, err)
	require.Equal(t, 1, *posed)
	require.Equal(t, lessonAndCheck, state.FinalAnswer)
	require.Equal(t, lessonAndCheck, trace.answer())
	require.Equal(t, 1, trace.closed(), "one answer stream, closed once")
}

// A lesson the learner could not have read as an answer is not kept to stand
// over one: one written in another language than theirs.
func TestALessonInAnotherLanguageThanTheLearnersIsNotKept(t *testing.T) {
	const said = "亏损之后，先从流水账上把亏掉的减掉，再把后面加进来的算进去：先算 20 − 8，" +
		"姨妈带来的 5 个还不在这个数里。等每一次变化都记进去了，再开始比较。"
	const leadIn = "One quick check on this step:"
	opening := waitingOpening()
	opening.LearnerLanguage = "en"
	_, engine, trace, _ := openingTutorEngine(t, opening, modelRound(said),
		modelRound(leadIn, quizCall("quiz-1", "kp-running-total")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
	require.NoError(t, err)
	require.Equal(t, leadIn, state.FinalAnswer)
	require.Equal(t, leadIn, trace.answer())
}

// …or one that states an answer they have yet to earn.
func TestALessonThatStatesAnAnswerIsNotKept(t *testing.T) {
	const said = lessonOnTotal + " So after the loss the running total is 20, and the rest starts from there."
	const leadIn = "One quick check on this step:"
	opening := waitingOpening()
	opening.HiddenAnswers = []string{"20"}
	model, engine, trace, _ := openingTutorEngine(t, opening, modelRound(said),
		modelRound(leadIn, quizCall("quiz-1", "kp-running-total")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
	require.NoError(t, err)
	require.Contains(t, model.opts[1].RuntimeNotice, `"type":"answer_stated"`, "sent back for the answer first")
	require.Equal(t, leadIn, state.FinalAnswer)
	require.Equal(t, leadIn, trace.answer())
}

// Urged twice, and still no card. On a real problem the tutor came back with
// the blank of its worked example put in words — "That last step is yours to
// fill in: 3000 − 600 =?" — the learner answered in words, and the answer could
// not be graded. The second sending is the turn's last round (see roundSentBack),
// and it is sent for the question too: the lesson stands over that line, so it
// is the lesson that is read for whether the objective was taught. A tutor that
// comes back with the blank once more is not sent back again, and the learner is
// told where the question is.
func TestALessonKeptOverAReplyThatPosesNoCardSaysWhereTheQuestionIs(t *testing.T) {
	const lesson = lessonOnTotal + " That last step is yours to fill in."
	const blank = "That last step is yours to fill in: 20 − 8 =?"
	model, engine, trace, posed := openingTutorEngine(t, waitingOpening(), modelRound(lesson), modelRound(blank),
		modelRound(blank))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 3, "urged twice")
	require.Contains(t, model.opts[2].RuntimeNotice, "this is the last round of the turn")
	require.Zero(t, *posed)
	answer := lesson + "\n\n" + blank + "\n\n" + mastery.QuestionPendingNotice("en")
	require.Equal(t, answer, state.FinalAnswer)
	require.Equal(t, answer, trace.answer(), "shown once, lesson and line and notice")
}

// …and one that makes the call on the last round posts the question under the
// lesson it kept: the blank is answered on a card, where it can be graded.
func TestAQuestionUrgedAgainIsPostedUnderTheKeptLesson(t *testing.T) {
	const lesson = lessonOnTotal + " That last step is yours to fill in."
	const blank = "That last step is yours to fill in: 20 − 8 =?"
	const leadIn = "The last step, on the card:"
	model, engine, trace, posed := openingTutorEngine(t, waitingOpening(), modelRound(lesson), modelRound(blank),
		modelRound(leadIn, quizCall("quiz-1", "kp-running-total")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 3)
	require.Equal(t, 1, *posed)
	answer := lesson + "\n\n" + leadIn
	require.Equal(t, answer, state.FinalAnswer)
	require.Equal(t, answer, trace.answer())
}
