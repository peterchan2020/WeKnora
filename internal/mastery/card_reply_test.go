package mastery

// A reply sent from a card, written on its question where the question is
// read (see card_reply.go).

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func transferChoice() *PendingQuestion {
	return &PendingQuestion{
		QuestionID: "q-tx", KnowledgePointID: "kp-1", ModuleID: "m-1",
		Prompt: "A transfer from A to B fails halfway. How does each end?", QuestionType: "choice",
		ExpectedAnswer: "B",
		Options:        []*PendingOption{{Label: "A", Body: "COMMIT"}, {Label: "B", Body: "ROLLBACK the whole transaction"}},
		CreatedAt:      1_800_000_000.0,
	}
}

// poseForReply poses question and leaves it awaiting an answer, on a store
// the card's reply can be written to.
func poseForReply(t *testing.T, question *PendingQuestion) replaySemanticStore {
	t.Helper()
	store := noticeStore()
	posed := RegisterParams{PendingAction: PendingRetain, SessionID: "s-1", TurnID: "t-1"}
	require.NoError(t, store.Mutate(func(tx InteractionTx) error {
		if _, _, err := RegisterQuestion(tx, question, posed); err != nil {
			return err
		}
		_, err := MarkQuestionAwaiting(tx, "", "s-1", "t-1")
		return err
	}))
	return store
}

// replyOf writes the card's reply on the store and reports the rejection it
// was refused for, "" when it was written.
func replyOf(t *testing.T, store replaySemanticStore, questionID, text, label string) string {
	t.Helper()
	reason := ""
	require.NoError(t, store.Mutate(func(tx InteractionTx) error {
		reason = AsCardReplyRejection(CommitCardReply(tx, questionID, text, label, "s-1", "t-2"))
		return nil
	}))
	return reason
}

func answerOf(t *testing.T, store replaySemanticStore, questionID string) *Interaction {
	t.Helper()
	var stored *Interaction
	require.NoError(t, store.Mutate(func(tx InteractionTx) error {
		stored = tx.GetInteraction(questionID)
		return nil
	}))
	return stored
}

// The confirmed option is the answer; the words beside it are not read as a
// pick. Words that name no single option are refused for the learner to
// confirm one, and nothing is written.
func TestCommitCardReplyTakesTheConfirmedOption(t *testing.T) {
	store := poseForReply(t, transferChoice())
	const words = "A 账户最后是 600 元，B 账户是 150 元。"

	require.Equal(t, RejectionChoiceConfirmationRequired, replyOf(t, store, "q-tx", words, ""),
		"the letters A and B in the words are accounts, not options")
	require.Empty(t, answerOf(t, store, "q-tx").UserAnswer)

	require.Empty(t, replyOf(t, store, "q-tx", words, "b"), "the option is read as the card spells it")
	require.Equal(t, "B", answerOf(t, store, "q-tx").UserAnswer)
	require.Equal(t, InteractionAnswered, answerOf(t, store, "q-tx").Status)

	// An option the question does not offer is no answer.
	store = poseForReply(t, transferChoice())
	require.Equal(t, RejectionInvalidChoice, replyOf(t, store, "q-tx", "B", "Z"))
	require.Equal(t, InteractionAwaitingInput, answerOf(t, store, "q-tx").Status)
}

// A card that sends the letter alone is answered as it always was: an
// explicit letter, or an option's full text, is the pick.
func TestCommitCardReplyTakesTheLetterAlone(t *testing.T) {
	for _, picked := range []string{"B", "b.", "ROLLBACK the whole transaction"} {
		store := poseForReply(t, transferChoice())
		require.Empty(t, replyOf(t, store, "q-tx", picked, ""), picked)
		require.Equal(t, InteractionAnswered, answerOf(t, store, "q-tx").Status, picked)
	}
}

// A reply to a question the path does not hold — a card of a route the
// conversation has left — is stale, and nothing is written anywhere.
func TestCommitCardReplyRefusesAQuestionThePathLacks(t *testing.T) {
	store := poseForReply(t, transferChoice())
	require.Equal(t, RejectionStaleCard, replyOf(t, store, "q-elsewhere", "B", "B"))
	require.Equal(t, InteractionAwaitingInput, answerOf(t, store, "q-tx").Status,
		"the open question is not written on in its place")
}

// A question with no options takes the words, whatever option the card sent.
func TestCommitCardReplyTakesTheWordsWhereThereAreNoOptions(t *testing.T) {
	store := poseForReply(t, &PendingQuestion{
		QuestionID: "q-sum", KnowledgePointID: "kp-1", ModuleID: "m-1",
		Prompt: "What is 2 + 2?", QuestionType: "short", ExpectedAnswer: "4", CreatedAt: 1_800_000_000.0,
	})
	require.Empty(t, replyOf(t, store, "q-sum", "4", "B"))
	require.Equal(t, "4", answerOf(t, store, "q-sum").UserAnswer)
}

// A question kept before interactions were has no record but the pending one,
// and is answered by the same rule: the option the learner confirmed is the
// answer, words that name none are sent back, and a path holding nothing by
// the id has nowhere to write.
func TestCommitCardReplyAnswersARecordKeptBeforeInteractionsTheSameWay(t *testing.T) {
	store := noticeStore()
	store.store.progress.PendingQuestion = transferChoice()
	const words = "A 账户最后是 600 元，B 账户是 150 元。"

	require.Equal(t, RejectionChoiceConfirmationRequired, replyOf(t, store, "q-tx", words, ""))
	require.Nil(t, answerOf(t, store, "q-tx"), "nothing is written of words that name no option")

	require.Empty(t, replyOf(t, store, "q-tx", words, "b"))
	require.Equal(t, "B", answerOf(t, store, "q-tx").UserAnswer)
	require.Equal(t, InteractionAnswered, answerOf(t, store, "q-tx").Status)

	require.Equal(t, RejectionStaleCard, replyOf(t, noticeStore(), "q-tx", "B", "B"))
}

// gradeOnce rules on the answer a card committed, as the engine does when the
// turn the reply opened begins.
func gradeOnce(t *testing.T, store replaySemanticStore, questionID, label string) map[string]any {
	t.Helper()
	outcome, err := GradeToolWithReasoning(context.Background(), store, ToolArgs{
		"question_id": questionID, "answer": label, "_session_id": "s-1", "_turn_id": "t-2",
	}, func(context.Context, []JudgeItem) (map[string]*Verdict, error) {
		t.Fatalf("the exact grader settles a choice; no judge is asked")
		return nil, nil
	}, nil)
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)
	return outcome.Metadata["mastery_grade"].(map[string]any)
}

// A card answered again after its question was graded — a second tab, a
// double tap, a retry after a timeout — is not graded a second time: nothing
// is written on the question, the ruling replays the one it already has, and
// the one result, the one evidence row and the one review stand as they were,
// however many times it is sent.
func TestCommitCardReplyLeavesAGradedQuestionAsItWas(t *testing.T) {
	store := poseForReply(t, transferChoice())
	require.Empty(t, replyOf(t, store, "q-tx", "", "B"))
	first := gradeOnce(t, store, "q-tx", "B")
	require.Equal(t, false, first["replayed"])

	progress := store.store.progress
	attempts, evidence := len(progress.QuizAttempts), len(progress.LearningEvidence)
	require.Equal(t, 1, attempts)
	require.Equal(t, 1, evidence)
	review := progress.ReviewQueue

	// The same answer again, from the card of another tab: nothing is
	// written, and the ruling is the one it already had.
	require.Empty(t, replyOf(t, store, "q-tx", "", "B"))
	again := gradeOnce(t, store, "q-tx", "B")
	require.Equal(t, true, again["replayed"])
	require.Equal(t, first["result"], again["result"], "the stored result is the one returned")
	// Another answer to the same card writes nothing either: a completed
	// question is left as it is, for the ruling to read as the stale card it is.
	require.Empty(t, replyOf(t, store, "q-tx", "", "A"))
	require.Equal(t, "B", answerOf(t, store, "q-tx").UserAnswer, "the earlier answer is the one kept")
	require.Equal(t, InteractionGraded, answerOf(t, store, "q-tx").Status)

	require.Equal(t, attempts, len(progress.QuizAttempts), "one valid result per question")
	require.Equal(t, evidence, len(progress.LearningEvidence), "the review count moves once")
	require.Equal(t, review, progress.ReviewQueue)
}

// A ruling that was not final still waits for the learner's own revised
// answer: that reply is written, as it always was.
func TestCommitCardReplyRevisesAQuestionWhoseRulingWasNotFinal(t *testing.T) {
	store := poseForReply(t, transferChoice())
	require.Empty(t, replyOf(t, store, "q-tx", "", "B"))
	require.NoError(t, store.Mutate(func(tx InteractionTx) error {
		interaction := tx.GetInteraction("q-tx")
		interaction.Status = InteractionAnswered
		interaction.Result = map[string]any{"final": false, "result": "ungraded"}
		return tx.PutInteraction(interaction)
	}))

	require.Empty(t, replyOf(t, store, "q-tx", "", "A"))
	require.Equal(t, "A", answerOf(t, store, "q-tx").UserAnswer)
}
