package service

// A choice answered on its card. What the dialogue showed: the learner wrote
// the two right balances and the reason for them, the tutor agreed, and the
// card said the answer could not be submitted — the words named the letters
// A and B, which the options happened to carry. A choice is now answered by
// the option the learner confirms; the words are their reason; and words that
// name no single option send the reply back to the card to be confirmed.

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// transferQuestion is the choice the dialogue's second exercise was posed as.
var transferQuestion = &mastery.PendingQuestion{
	QuestionID: "q-tx", KnowledgePointID: "kp_mem", ModuleID: "m1",
	Prompt:       "A transfer from account A to B fails halfway. How does each account end?",
	QuestionType: "choice", ExpectedAnswer: "B",
	Options: []*mastery.PendingOption{
		{Label: "A", Body: "COMMIT"},
		{Label: "B", Body: "ROLLBACK the whole transaction"},
	},
	Explanation: "Nothing of a failed transfer is kept.",
}

const ownWords = "A 账户最后是 600 元，B 账户是 150 元：转账失败后整个事务回滚，两边都回到转账前。" +
	"先扣 A 的 200，再加到 B，中途失败所以两步都撤销。"

// rejectedDetail is the rejection a ruling published on a card.
func rejectedDetail(t *testing.T, opening *types.MasteryTurnOpening) map[string]any {
	t.Helper()
	call := theRuling(t, opening)
	require.Equal(t, "mastery_grade", call.Name)
	require.False(t, call.Result.Success)
	detail, ok := call.Result.Data["mastery_answer_rejected"].(map[string]any)
	require.True(t, ok)
	return detail
}

// attempts is how many attempts the objective holds.
func attempts(t *testing.T, f *judgeFixture) int {
	t.Helper()
	progress, err := f.service.LoadState(f.ctx, 7, f.path().ID)
	require.NoError(t, err)
	return len(progress.QuizAttempts)
}

// Words that name two of the letters the options carry are no pick: the reply
// is sent back to the card to be confirmed, nothing is graded, no attempt is
// counted, and the question waits as it did.
func TestMasteryCardAnswerInOwnWordsIsSentBackForConfirmation(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	f.pose(transferQuestion)

	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1",
		&types.MasteryCardAnswer{QuestionID: "q-tx", Text: ownWords}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	detail := rejectedDetail(t, opening)
	require.Equal(t, mastery.RejectionChoiceConfirmationRequired, detail["reason"])
	require.Equal(t, mastery.RejectionMessage(mastery.RejectionChoiceConfirmationRequired), detail["message"])
	require.Equal(t, mastery.RejectionSeed(mastery.RejectionChoiceConfirmationRequired), opening.Seed)
	require.Contains(t, opening.Seed, "do not state or hint at the correct option")
	require.True(t, opening.FromCard)
	require.Equal(t, 0, attempts(t, f), "an unconfirmed reply is no attempt")
	kept := storedInteraction(t, f, "q-tx")
	require.Equal(t, mastery.InteractionAwaitingInput, kept.Status, "the question waits as it did")
	require.Empty(t, kept.UserAnswer, "and the words are not read as a pick")
	require.Contains(t, opening.Snapshot, `"question_id":"q-tx"`)
}

// The option the learner confirms is the answer, graded once; the words they
// wrote are the tutor's to read, never the gate's. The same reply again is
// that verdict, and a second click adds nothing.
func TestMasteryCardAnswerConfirmedChoiceIsGradedOnce(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	f.pose(transferQuestion)
	answer := &types.MasteryCardAnswer{
		QuestionID: "q-tx", Text: "B", ChoiceLabel: "b", Rationale: "  " + ownWords + "  ",
		PathID: f.path().ID,
	}

	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1", answer, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	call := theRuling(t, opening)
	require.True(t, call.Result.Success)
	require.Equal(t, map[string]any{"question_id": "q-tx", "answer": "B"}, call.Args, "the confirmed label is what is graded")
	grade, ok := call.Result.Data["mastery_grade"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, grade["is_correct"])
	require.Equal(t, 0.5, grade["mastery"], "a first right answer is half the gate")
	result := grade["result"].(map[string]any)
	require.Equal(t, "B", result["learner_answer"])
	require.Equal(t, "ROLLBACK the whole transaction", result["learner_body"], "the card shows what B says")
	require.Equal(t, true, result["final"])
	require.Equal(t, 1, attempts(t, f))
	// The tutor is told the ruling, and the reason the learner gave with it.
	require.Contains(t, opening.Seed, mastery.GradeSeed(grade))
	require.Contains(t, opening.Seed, mastery.RationaleSeed(ownWords))
	require.Equal(t, mastery.InteractionGraded, storedInteraction(t, f, "q-tx").Status)

	// Sent again — a second tab, a retry — it is the same verdict, and still
	// one attempt.
	repeat, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-2", answer, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.True(t, theRuling(t, repeat).Result.Success)
	require.Equal(t, grade["result"], theRuling(t, repeat).Result.Data["mastery_grade"].(map[string]any)["result"])
	require.Equal(t, 1, attempts(t, f))
}

// A confirmed option the question does not offer is no answer; neither is a
// card of a route the conversation has left. Nothing is graded, and the card
// is told which of the two it is.
func TestMasteryCardAnswerRejectsWhatTheQuestionCannotTake(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	f.pose(transferQuestion)

	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1",
		&types.MasteryCardAnswer{QuestionID: "q-tx", ChoiceLabel: "Z"}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Equal(t, mastery.RejectionInvalidChoice, rejectedDetail(t, opening)["reason"])
	require.Equal(t, mastery.InteractionAwaitingInput, storedInteraction(t, f, "q-tx").Status)
	require.Equal(t, 0, attempts(t, f))

	opening, err = f.service.OpenTurn(f.ctx, 7, "s1", "turn-2",
		&types.MasteryCardAnswer{QuestionID: "q-tx", Text: "B", ChoiceLabel: "B", PathID: "path-other"},
		nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Equal(t, mastery.RejectionStaleCard, rejectedDetail(t, opening)["reason"])
	require.Equal(t, mastery.StaleCardSeed, opening.Seed)
	require.Equal(t, mastery.InteractionAwaitingInput, storedInteraction(t, f, "q-tx").Status)
	require.Equal(t, 0, attempts(t, f))
}

// A card that knows only the letter — an older client, or a learner who
// tapped an option and wrote nothing — is answered as it always was: an
// explicit letter or an option's full text is the pick.
func TestMasteryCardAnswerWithTheLetterAloneStillGrades(t *testing.T) {
	for _, picked := range []string{"B", "ROLLBACK the whole transaction"} {
		f := newJudgeFixture(t)
		f.bind("s1")
		f.pose(transferQuestion)
		opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1",
			&types.MasteryCardAnswer{QuestionID: "q-tx", Text: picked}, nil, types.MasteryModels{}, nil)
		require.NoError(t, err)
		call := theRuling(t, opening)
		require.True(t, call.Result.Success, picked)
		require.Equal(t, true, call.Result.Data["mastery_grade"].(map[string]any)["is_correct"], picked)
		require.Equal(t, 1, attempts(t, f))
		// Nothing was said of a reason, so nothing of one reaches the tutor.
		require.NotContains(t, opening.Seed, "in their own words")
	}

	// A question asked over the card names an option and is still no pick.
	f := newJudgeFixture(t)
	f.bind("s1")
	f.pose(transferQuestion)
	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1",
		&types.MasteryCardAnswer{QuestionID: "q-tx", Text: "为什么 A 不对？COMMIT 难道不是也可能吗"},
		nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Equal(t, mastery.RejectionChoiceConfirmationRequired, rejectedDetail(t, opening)["reason"])
	require.Equal(t, 0, attempts(t, f))
}

// A question with no options takes the words as they are, whatever option
// field the card sent beside them.
func TestMasteryCardAnswerOnAQuestionWithoutOptionsTakesTheWords(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	f.pose(&mastery.PendingQuestion{
		QuestionID: "q-sum", KnowledgePointID: "kp_mem", ModuleID: "m1",
		Prompt: "What is 2 + 2?", QuestionType: "short", ExpectedAnswer: "4",
	})
	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1",
		&types.MasteryCardAnswer{QuestionID: "q-sum", Text: "4", ChoiceLabel: "B"}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	call := theRuling(t, opening)
	require.True(t, call.Result.Success)
	require.Equal(t, true, call.Result.Data["mastery_grade"].(map[string]any)["is_correct"])
}

// The card a question travels on names the route it was posed on, so the
// answer sent from it can be checked against the route the conversation is on
// by then.
func TestMasteryServicePosesACardThatNamesItsRoute(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	outcome, err := f.service.Pose(f.ctx, 7, f.path().ID, mastery.ToolArgs{
		"knowledge_point_id": "kp_mem", "question": "Which statement undoes a whole transaction?",
		"question_type": "choice", "expected_answer": "ROLLBACK the whole transaction",
		"options": []any{map[string]any{"label": "A", "body": "COMMIT"},
			map[string]any{"label": "B", "body": "ROLLBACK the whole transaction"}},
	})
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)
	card, ok := outcome.Metadata[mastery.QuestionCardKey].(map[string]any)
	require.True(t, ok)
	require.Equal(t, f.path().ID, card["path_id"])
	require.NotContains(t, card, "expected_answer", "and still nothing of the key")
}
