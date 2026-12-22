package mastery

// The answer key of a posed question, as the texts that state it: what a
// tutor's words are read against before the learner has answered.

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A choice's key is given away by its body, not by the letter it sits behind;
// every number of a key is given away by its being stated as a result; and a
// bare letter is no key at all.
func TestAnswerKeysAreTheTextsThatStateThem(t *testing.T) {
	question := &PendingQuestion{
		QuestionID: "q-1", QuestionType: "choice",
		ExpectedAnswer: "C",
		Options: []*PendingOption{
			{Label: "A", Body: "COMMIT"}, {Label: "B", Body: "Nothing"},
			{Label: "C", Body: "ROLLBACK the whole transaction"},
		},
		AcceptedAnswers: []string{"ROLLBACK", "B: rollback everything"},
	}
	keys := QuestionAnswerKeys(question)
	require.ElementsMatch(t, []string{
		"ROLLBACK the whole transaction", "ROLLBACK", "B: rollback everything",
	}, keys, "the letter is left out; the body and the accepted answers are kept")

	// The model's own spelling of the same question, read off its call.
	keys = PosedAnswerKeys(ToolArgs{
		"expected_answer": "ROLLBACK the whole transaction",
		"options": []any{
			map[string]any{"label": "A", "body": "COMMIT"},
			map[string]any{"label": "B", "body": "ROLLBACK the whole transaction"},
		},
	})
	require.Equal(t, []string{"ROLLBACK the whole transaction"}, keys)

	// Each balance of the dialogue is a key of its own.
	keys = PosedAnswerKeys(ToolArgs{"question_type": "short", "expected_answer": "A has 500 and B has 300"})
	require.Equal(t, []string{"A has 500 and B has 300", "500", "300"}, keys)

	// A single digit is on every page as something else.
	require.Empty(t, QuestionAnswerKeys(repairQuestion()), "a one-digit key holds nothing back")
	twoDigit := repairQuestion()
	twoDigit.ExpectedAnswer = "42"
	require.Equal(t, []string{"42"}, QuestionAnswerKeys(twoDigit))
	require.Empty(t, QuestionAnswerKeys(nil))
	require.Empty(t, PosedAnswerKeys(ToolArgs{}), "a call that carries no key holds nothing back")
}

// The key of the question the path holds open is held while the question
// awaits an answer, and let go once it has one — the tutor may then discuss
// what the learner wrote.
func TestPendingAnswerKeysLastUntilTheQuestionIsAnswered(t *testing.T) {
	question := &PendingQuestion{
		QuestionID: "q-1", KnowledgePointID: "kp-1", ModuleID: "m-1",
		Prompt: "Which statement undoes a whole transaction?", QuestionType: "short",
		ExpectedAnswer: "ROLLBACK", CreatedAt: 1_800_000_000.0,
	}
	store := noticeStore()
	posed := RegisterParams{PendingAction: PendingRetain, SessionID: "s-1", TurnID: "t-1"}
	var keys []string
	require.NoError(t, store.Mutate(func(tx InteractionTx) error {
		if _, _, err := RegisterQuestion(tx, question, posed); err != nil {
			return err
		}
		if _, err := MarkQuestionAwaiting(tx, "", "s-1", "t-1"); err != nil {
			return err
		}
		keys = PendingAnswerKeys(tx)
		return nil
	}))
	require.Equal(t, []string{"ROLLBACK"}, keys)

	require.NoError(t, store.Mutate(func(tx InteractionTx) error {
		if _, err := RecordQuestionAnswer(tx, "ROLLBACK", "", "s-1", "t-2"); err != nil {
			return err
		}
		keys = PendingAnswerKeys(tx)
		return nil
	}))
	require.Empty(t, keys, "an answered question's key is the learner's to hear discussed")

	// A path with nothing open holds nothing back.
	store = noticeStore()
	require.NoError(t, store.Mutate(func(tx InteractionTx) error {
		keys = PendingAnswerKeys(tx)
		return nil
	}))
	require.Empty(t, keys)
}

// A key is stated where it is written in full, or as its number stated as a
// result — the readings the tutor's text goes through.
func TestTheKeysTextsAreReadByTheAnswerGuard(t *testing.T) {
	keys := PosedAnswerKeys(ToolArgs{
		"expected_answer": "A has 500 and B has 300", "question_type": "short",
	})
	require.True(t, StatesAnswer("A ends with 500, and B is left with 300.", keys))
	require.True(t, StatesAnswer("B is left with 300.", keys), "whichever of its numbers")
	require.False(t, StatesAnswer("The transfer moved 200 between accounts with 800 in all.", keys))
}
