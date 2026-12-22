package mastery

// What a route cut from a problem keeps of its answer, and what a tutor's
// reply is left with when it gives the answer away.

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// analysed is what a design learned of a problem and of the learner's try.
func analysed(answer, attempt string) *OutlineAnalysis {
	return &OutlineAnalysis{WorkedAnswer: answer, LearnerAttempt: attempt}
}

// heldAnswers is what a turn on the path opens with, as the answers to hold
// back from the learner.
func heldAnswers(t *testing.T, store replaySemanticStore) []string {
	t.Helper()
	var answers []string
	require.NoError(t, store.Mutate(func(tx InteractionTx) error {
		answers = UnearnedAnswers(tx)
		return nil
	}))
	return answers
}

const cansProblem = "Nadia has 4 boxes of 3 cans and 6 loose ones. How many cans does she have?\n" +
	"I tried: 4 + 3 = 7, then 7 + 6 = 13."

// A route holds its problem's answer back until the learner has it themselves:
// the solution they brought was right, their message already says it, or a
// question keyed to the answer was answered right.
func TestARouteHoldsBackTheAnswerUntilTheLearnerHasIt(t *testing.T) {
	missed := NewLearningProgress("path-1", 0)
	KeepWorkedAnswers(missed, cansProblem, analysed("18 cans", AttemptWrong))
	require.Equal(t, []string{"18 cans"}, missed.WorkedAnswers)
	require.Equal(t, AttemptWrong, missed.LearnerAttempt)
	require.False(t, missed.AnswerEarned, "a wrong try earns nothing")

	store := requirementStore(testKp("kp", KnowledgeProcedure))
	KeepWorkedAnswers(store.store.progress, cansProblem, analysed("18 cans", AttemptWrong))
	require.Equal(t, []string{"18 cans"}, heldAnswers(t, store))

	// A question keyed to the answer, answered right: the learner has it.
	const asked = "00000000000000000000000000000001"
	posed, err := QuizTool(store, ToolArgs{
		"knowledge_point_id": "kp", "question": "How many cans does Nadia have in all?", "expected_answer": "18",
		"_session_id": "s1", "_turn_id": "t1",
	}, scriptedSource())
	require.NoError(t, err)
	require.True(t, posed.Success, posed.Content)
	require.Equal(t, asked, posed.Metadata["mastery_quiz"].(map[string]any)["question_id"])
	graded, err := GradeTool(context.Background(), store, ToolArgs{
		"question_id": asked, "answer": "18 cans", "_session_id": "s1", "_turn_id": "t2",
	}, noticeJudge(VerdictCorrect))
	require.NoError(t, err)
	require.True(t, graded.Success, graded.Content)
	require.Empty(t, heldAnswers(t, store), "the key says 18, the answer 18 cans: the same result")

	// A right answer about something else releases nothing.
	store = requirementStore(testKp("kp", KnowledgeProcedure))
	KeepWorkedAnswers(store.store.progress, cansProblem, analysed("18 cans", AttemptWrong))
	posed, err = QuizTool(store, ToolArgs{
		"knowledge_point_id": "kp", "question": "How many cans does each box hold?", "expected_answer": "3",
		"_session_id": "s1", "_turn_id": "t1",
	}, scriptedSource())
	require.NoError(t, err)
	require.True(t, posed.Success, posed.Content)
	graded, err = GradeTool(context.Background(), store, ToolArgs{
		"question_id": asked, "answer": "3", "_session_id": "s1", "_turn_id": "t2",
	}, noticeJudge(VerdictCorrect))
	require.NoError(t, err)
	require.True(t, graded.Success, graded.Content)
	require.Equal(t, []string{"18 cans"}, heldAnswers(t, store), "a step answered right is not the result")

	// The solution the learner brought was right: nothing is held back.
	solved := NewLearningProgress("path-1", 0)
	KeepWorkedAnswers(solved, cansProblem, analysed("18 cans", AttemptCorrect))
	require.True(t, solved.AnswerEarned)

	// Nor is what their own message already says.
	said := NewLearningProgress("path-1", 0)
	KeepWorkedAnswers(said, "…So she has 18 cans in all.\nMy goal is to solve these on my own.",
		analysed("18 cans", AttemptWrong))
	require.True(t, said.AnswerEarned, "nothing they wrote can be held back from them")

	// A route designed with no analysis keeps what it had; an answer that says
	// nothing is kept as none.
	plain := NewLearningProgress("path-1", 0)
	KeepWorkedAnswers(plain, cansProblem, nil)
	require.Empty(t, plain.WorkedAnswers)
	require.Empty(t, plain.LearnerAttempt)
	odd := NewLearningProgress("path-1", 0)
	KeepWorkedAnswers(odd, cansProblem, analysed(" $$$ ", AttemptWrong))
	require.Empty(t, odd.WorkedAnswers)
	require.Empty(t, heldAnswers(t, requirementStore(testKp("kp", KnowledgeProcedure))))
}

// The sentences that state the answer come out of a reply, and a quoted line
// that states it with them; the rest stands as it was.
func TestWithoutAnswerTakesTheAnswerOutOfAReply(t *testing.T) {
	answers := []string{"18 cans"}
	reply := "You added where you should multiply: 4 × 3 = 12.\n\n" +
		"So she has **18 cans** in all — that is the answer.\n\n" +
		"Try one like it:\n- A crate holds 5 boxes of 4 cans.\n- How many cans is that?\n\n" +
		"> The reference solution says: 4 × 3 + 6 = 18 cans.\n\n" +
		"Tell me what you get."

	require.Equal(t,
		"You added where you should multiply: 4 × 3 = 12.\n\n"+
			"Try one like it:\n- A crate holds 5 boxes of 4 cans.\n- How many cans is that?\n\n"+
			"Tell me what you get.",
		WithoutAnswer(reply, answers))
	require.Equal(t, reply, WithoutAnswer(reply, []string{"30 cans"}), "a reply that states none of it stands")
	require.Empty(t, WithoutAnswer("The answer is 18 cans.", answers), "the answer is all it said")

	// A number alone is an answer where a result is stated, and is not one on
	// the way to something else.
	require.Equal(t, "You wrote 12 for the boxes; that part is right.",
		WithoutAnswer("You wrote 12 for the boxes; that part is right. The total is 18.", []string{"18"}))
	require.Empty(t, WithoutAnswer("The answer is $18.", []string{"18"}), "a currency sign is no disguise")
}

// An answer that carries a unit is given away by its number alone where that
// is stated as a result — "= 540" says "540 eggs" — and not where the number
// is used on the way. The learner's own message is read more strictly
// (AnswerStated): a number their wrong solution passes through on the way to
// another result does not set the answer free.
func TestAnAnswerWithAUnitIsGivenAwayByItsNumber(t *testing.T) {
	eggs := []string{"540 eggs"}
	require.Equal(t, "这一步你自己来。",
		WithoutAnswer("按 36 个/盘算，$15 \\times 36 = 540$。这一步你自己来。", eggs),
		"what a replay showed: the answer as a bare number, in Chinese")
	require.Equal(t, "The trays come to 15. This last step is yours.",
		WithoutAnswer("The trays come to 15. The total is 540. This last step is yours.", eggs))
	require.Equal(t, "Each tray takes 36, and there are 15 trays: the product is yours to find.",
		WithoutAnswer("Each tray takes 36, and there are 15 trays: the product is yours to find.", eggs),
		"a number on the way is not the answer")

	const attempt = "8 + 7 = 15, then 15 × 30 = 450."
	require.True(t, StatesAnswer(attempt, []string{"15 trays"}), "read as what the tutor wrote, 15 is a result")
	require.False(t, AnswerStated(attempt, "15 trays"), "read as the learner's own message, it passes through")
}

// An option is given away by a paraphrase of it. What the dialogues showed was
// the correct option said again beside its card with a word changed, which
// reading it in full caught none of. Most of an answer — or of one clause of
// it long enough to say something on its own — read in a sentence gives it
// away; a sentence that only names what the lesson is about shares too little
// of it to count.
func TestAnOptionIsGivenAwayByAParaphraseOfIt(t *testing.T) {
	key := QuestionAnswerKeys(&PendingQuestion{
		QuestionType: "choice", ExpectedAnswer: "C",
		Options: []*PendingOption{
			{Label: "A", Body: "不必发任何语句，第二条报错时 MySQL 已自动回滚整个事务"},
			{Label: "B", Body: "COMMIT，因为扣款那条已经成功，应当把这笔改动保存下来"},
			{Label: "C", Body: "ROLLBACK，撤销 START TRANSACTION 之后的全部改动，让 X、Y 都回到转账前"},
			{Label: "D", Body: "先 SAVEPOINT，再单独提交扣款那一步"},
		},
	})
	require.Contains(t, key, "ROLLBACK，撤销 START TRANSACTION 之后的全部改动，让 X、Y 都回到转账前")

	const preamble = "第一步那条 UPDATE 虽然成功，此刻仍是未提交的暂存改动；而 ROLLBACK 撤销的是 START TRANSACTION 之后的全部改动。最后一步发什么，你来拍板。"
	require.Equal(t, "第一步那条 UPDATE 虽然成功，此刻仍是未提交的暂存改动； 最后一步发什么，你来拍板。",
		strings.Join(strings.Fields(WithoutAnswer(preamble, key)), " "),
		"what a real tutor wrote over the card")

	// The lesson goes on naming what it is about; a sentence that carries most
	// of the option does not, whatever else it names.
	const lesson = "ROLLBACK 和 COMMIT 都作用于这一整批改动，而不是任何单条语句。"
	require.Equal(t, lesson, WithoutAnswer(lesson, key))
	const other = "COMMIT 会把扣款那一步永久写入：X 的 200 元白扣，Y 却一分没多。"
	require.Equal(t, other, WithoutAnswer(other, key), "what it says of a wrong option is not the answer")

	// One clause of an answer, said again nearly as it is written.
	const answer = "The trays come to 15; the eggs to 540 in all, by 36 to a tray"
	require.Equal(t, "This last step is yours.", WithoutAnswer("The eggs come to 540 in all, by 36 to a tray. This last step is yours.", []string{answer}))
	require.Equal(t, "Each tray takes 36, and there are 15 trays.",
		WithoutAnswer("Each tray takes 36, and there are 15 trays.", []string{answer}), "the numbers on the way name no result")
}

// A question the learner already has on their card is not put on a second
// card: the call that would only show it again poses nothing and shows
// nothing. A question posed in another conversation is put on the card here.
func TestAQuestionAlreadyOnTheCardIsNotShownTwice(t *testing.T) {
	store := requirementStore(testKp("kp", KnowledgeProcedure))
	drawn := 0
	source := ToolSource{
		NewQuestionID: func() string {
			drawn++
			return fmt.Sprintf("0000000000000000000000000000%04d", drawn)
		},
		Randbelow: func(int) int { return 0 },
	}
	shown, err := QuizTool(store, ToolArgs{
		"knowledge_point_id": "kp", "question": "Nadia has 4 boxes of 3 cans. How many cans?",
		"expected_answer": "12", "_session_id": "s1", "_turn_id": "t1",
	}, source)
	require.NoError(t, err)
	require.True(t, shown.Success, shown.Content)
	require.Contains(t, shown.Metadata, QuestionCardKey, "the question is put on the learner's card")

	again, err := QuizTool(store, ToolArgs{
		"knowledge_point_id": "kp", "question": "Nadia has 4 boxes of 3 cans. How many cans?",
		"expected_answer": "12", "_session_id": "s1", "_turn_id": "t2",
	}, source)
	require.NoError(t, err)
	require.True(t, again.Success, again.Content)
	require.Equal(t, "already_pending", again.Metadata["mastery_quiz"].(map[string]any)["status"])
	require.NotContains(t, again.Metadata, QuestionCardKey, "one question is one card")
	require.Contains(t, again.Content, "already on the learner's card")

	// The same question, asked for in a conversation that has no card for it.
	resumed, err := QuizTool(store, ToolArgs{
		"pending_action": "resume", "resume_question_id": "00000000000000000000000000000001",
		"_session_id": "s2", "_turn_id": "t3",
	}, source)
	require.NoError(t, err)
	require.True(t, resumed.Success, resumed.Content)
	require.Equal(t, "already_pending", resumed.Metadata["mastery_quiz"].(map[string]any)["status"])
	require.Contains(t, resumed.Metadata, QuestionCardKey, "this conversation has no card for it yet")
}

// A question asked again on an objective is asked in a new situation; the
// card still open is left as it is.
func TestAQuestionAskedAgainHasToBeANewOne(t *testing.T) {
	require.True(t, SameQuestion("Nadia has 4 boxes of 3 cans. How many cans?", "nadia has 7 boxes of 2 cans.  how many cans?"))
	require.True(t, SameQuestion("每盒有４个，共几盒？", "每盒有9个，共几盒？"), "width and numbers aside, the same question")
	require.False(t, SameQuestion("How many cans in all?", "How many boxes are there?"), "another question")
	require.False(t, SameQuestion("How many cans in all?", ""), "no question is no repeat")

	store := requirementStore(testKp("kp", KnowledgeProcedure))
	drawn := 0
	source := ToolSource{
		NewQuestionID: func() string {
			drawn++
			return fmt.Sprintf("0000000000000000000000000000%04d", drawn)
		},
		Randbelow: func(int) int { return 0 },
	}
	pose := func(question string) *ToolOutcome {
		outcome, err := QuizTool(store, ToolArgs{
			"knowledge_point_id": "kp", "question": question, "expected_answer": "18",
			"_session_id": "s1", "_turn_id": "t1",
		}, source)
		require.NoError(t, err)
		return outcome
	}
	const first = "Nadia has 4 boxes of 3 cans and 6 loose ones. How many cans in all?"
	shown := pose(first)
	require.True(t, shown.Success, shown.Content)

	// The card is still open: the same call poses nothing new, and is no
	// repeat.
	again := pose(first)
	require.True(t, again.Success, again.Content)
	require.Equal(t, "already_pending", again.Metadata["mastery_quiz"].(map[string]any)["status"])

	// Answered wrong, the step is asked again — and not in the same words.
	graded, err := GradeTool(context.Background(), store, ToolArgs{
		"question_id": "00000000000000000000000000000001", "answer": "13",
		"_session_id": "s1", "_turn_id": "t2",
	}, noticeJudge(VerdictIncorrect))
	require.NoError(t, err)
	require.True(t, graded.Success, graded.Content)
	repeated := pose("Nadia has 4 boxes of 3 cans and 6 loose ones.  How many cans in all? ")
	require.False(t, repeated.Success)
	require.Contains(t, repeated.Content, "The question was NOT posed: it is the one this objective was already asked")
	require.Contains(t, repeated.Content, "Pose it again in a new situation")
	require.Nil(t, store.store.progress.PendingQuestion, "nothing was posed")

	const fresh = "A crate holds 5 boxes of 4 cans and 2 loose ones. How many cans in all?"
	posed := pose(fresh)
	require.True(t, posed.Success, posed.Content)
	require.Equal(t, fresh, store.store.progress.LastQuestion["kp"], "the question now asked is the last one")
}
