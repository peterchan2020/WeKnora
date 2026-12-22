package mastery

// mastery_repair_question where a recorded script cannot reach: what a void
// needs from outside the path, what a correction is fenced on, and the
// evidence rows a repair takes off the path or rewrites.

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// repairQuestion is a short question whose printed key is wrong.
func repairQuestion(aliases ...string) *PendingQuestion {
	return &PendingQuestion{
		QuestionID: "q-1", KnowledgePointID: "kp-1", ModuleID: "m-1",
		Prompt: "What is 2 + 2?", QuestionType: "short", ExpectedAnswer: "4",
		AcceptedAnswers: aliases, CreatedAt: 1_800_000_000.0,
	}
}

// repairStore poses question on a path and has it answered with answer — by
// the key, or by the judge when judged — unless answer is "".
func repairStore(t *testing.T, question *PendingQuestion, answer string, judged bool,
) replaySemanticStore {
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
	if answer == "" {
		return store
	}
	params := GradeInteractionParams{
		Answer: answer, Scheduler: NewScheduler(), SessionID: "s-1", TurnID: "t-2",
	}
	if !judged {
		require.NoError(t, store.Mutate(func(tx InteractionTx) error {
			_, _, err := GradeInteraction(tx, params)
			return err
		}))
		return store
	}
	require.NoError(t, store.Mutate(func(tx InteractionTx) error {
		_, err := RecordQuestionAnswer(tx, answer, "", "s-1", "t-2")
		return err
	}))
	_, _, err := GradeInteractionSemantic(context.Background(), store, params,
		noticeJudge(VerdictIncorrect))
	require.NoError(t, err)
	return store
}

// repairArgs is one mastery_repair_question call as the tutor writes it, in
// the session the question was posed in.
func repairArgs(fields ToolArgs) ToolArgs {
	merged := ToolArgs{"_session_id": "s-1", "_turn_id": "t-3"}
	for key, value := range fields {
		merged[key] = value
	}
	return merged
}

// A void needs no model, and takes the question by an id as the tutor wrote
// it. What it takes off the path is everything the attempt had left there.
func TestRepairToolVoidsWithoutAJudge(t *testing.T) {
	store := repairStore(t, repairQuestion(), "five", false)
	before := store.store.progress
	require.Len(t, before.QuizAttempts, 1)
	require.Len(t, before.ErrorRecords, 1)
	require.Len(t, before.LearningEvidence, 1)

	outcome, err := RepairTool(context.Background(), store, repairArgs(ToolArgs{
		"action": " void ", "reason": "  The key is wrong.  ", "question_id": " q-1 ",
	}), nil, ToolSource{})
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)
	payload := outcome.Metadata["mastery_repair_question"].(map[string]any)
	require.Equal(t, "void", payload["action"])
	require.Equal(t, "q-1", payload["question_id"])
	require.Nil(t, payload["is_correct"])
	require.Contains(t, payload["instruction"], "no longer counts as learner error")

	attempts := store.store.progress.QuizAttempts
	require.True(t, attempts[0].Voided)
	require.Equal(t, "The key is wrong.", attempts[0].VoidReason)
	require.Empty(t, store.store.progress.ErrorRecords)
	require.Empty(t, store.store.progress.LearningEvidence)
	require.Equal(t, true, store.store.interactions[0].Result["voided"])
	last := store.store.events[len(store.store.events)-1]
	require.Equal(t, "assessment.voided", last.Type)
	require.Equal(t, "s-1", last.SessionID)
	require.Equal(t, "t-3", last.TurnID)
}

// A correction that turns a right answer wrong opens an error record. Its id
// is the one the turn's source draws, or a random one when there is no source.
func TestRepairOpensAnErrorRecordWithTheIDItIsGiven(t *testing.T) {
	args := repairArgs(ToolArgs{
		"action": "correct", "expected_answer": "5", "reason": "The key was misprinted",
	})

	drawn := repairStore(t, repairQuestion(), "4", false)
	random, err := RepairTool(context.Background(), drawn, args,
		noticeJudge(VerdictCorrect), ToolSource{})
	require.NoError(t, err)
	require.True(t, random.Success, random.Content)
	records := drawn.store.progress.ErrorRecords
	require.Len(t, records, 1)
	require.Regexp(t, "^[0-9a-f]{32}$", records[0].ID)
	require.Equal(t, "active", records[0].Status)
	require.Equal(t, "q-1", records[0].QuestionID)

	sourced := repairStore(t, repairQuestion(), "4", false)
	named, err := RepairTool(context.Background(), sourced, args, noticeJudge(VerdictCorrect),
		ToolSource{NewQuestionID: func() string { return "record-7" }})
	require.NoError(t, err)
	require.True(t, named.Success, named.Content)
	require.Equal(t, "record-7", sourced.store.progress.ErrorRecords[0].ID)
}

// A grade the judge gave is not re-graded by the key alone, and a correction
// commits only over the question it judged: once the path has moved on, the
// verdict is judged again or not at all.
func TestRepairQuestionIsFencedOnWhatWasJudged(t *testing.T) {
	ctx := context.Background()
	store := repairStore(t, repairQuestion(), "five", true)
	require.Equal(t, 0.9, store.store.interactions[0].Result["confidence"])

	err := store.Mutate(func(tx InteractionTx) error {
		_, err := RepairQuestionIn(tx, RepairParams{
			Action: "correct", ExpectedAnswer: "five", Reason: "The key was wrong",
		}, nil, nil)
		return err
	})
	require.EqualError(t, err,
		"A semantic verdict requires semantic re-evaluation; use repair_question_semantic.")

	params := RepairParams{
		Action:         "correct",
		ExpectedAnswer: "five",
		Reason:         "The key was wrong",
		SessionID:      "s-1",
		TurnID:         "t-3",
	}
	assessment, judged, err := assessCorrection(ctx, store, &params, noticeJudge(VerdictCorrect))
	require.NoError(t, err)
	require.Equal(t, "q-1", judged)

	// Another correction reached the path first.
	repaired, err := RepairTool(ctx, store, repairArgs(ToolArgs{
		"action": "correct", "expected_answer": "six", "reason": "A typo",
	}), noticeJudge(VerdictCorrect), ToolSource{})
	require.NoError(t, err)
	require.True(t, repaired.Success, repaired.Content)
	version := store.store.progress.Version

	err = store.Mutate(func(tx InteractionTx) error {
		_, err := RepairQuestionIn(tx, params, assessment, nil)
		return err
	})
	require.EqualError(t, err, "Question or answer changed during correction; retry.")
	require.Equal(t, version, store.store.progress.Version, "a refused commit leaves nothing behind")
}

// What a repair is given as the tutor wrote it is kept as it stands — the
// action whatever its case, the reason trimmed and, beyond 500 characters,
// cut — in the record the audit will read.
func TestRepairKeepsTheReasonToFiveHundredCharacters(t *testing.T) {
	long := strings.Repeat(" WHY ", 110) + strings.Repeat("😀", 60)
	store := repairStore(t, repairQuestion(), "", false)
	outcome, err := RepairTool(context.Background(), store, repairArgs(ToolArgs{
		"action": " VoId ", "reason": long, "_turn_id": "t-2",
	}), nil, ToolSource{})
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)

	last := store.store.events[len(store.store.events)-1]
	require.Equal(t, "assessment.voided", last.Type)
	reason, _ := last.Payload["reason"].(string)
	require.Equal(t, 500, len([]rune(reason)))
	require.True(t, strings.HasPrefix(reason, "WHY"), reason[:8])
	require.NotContains(t, reason, "😀", "what does not fit is cut, as it is")
	payload := outcome.Metadata["mastery_repair_question"].(map[string]any)
	require.Equal(t, "void", payload["action"])
}

// A corrected key is judged on its own: the aliases the old key had do not
// answer for it (upstream: test_corrected_key_does_not_inherit_old_aliases).
func TestCorrectedKeyDoesNotInheritOldAliases(t *testing.T) {
	store := repairStore(t, repairQuestion("four", "twice two"), "twice two", true)
	require.True(t, store.store.progress.QuizAttempts[0].IsCorrect)

	var seen JudgeItem
	judge := func(_ context.Context, items []JudgeItem) (map[string]*Verdict, error) {
		seen = items[0]
		return map[string]*Verdict{"q-1": {
			Result: VerdictIncorrect, Confidence: 0.99,
			Feedback: "The corrected question asks for six.",
		}}, nil
	}
	outcome, err := RepairTool(context.Background(), store, repairArgs(ToolArgs{
		"action": "correct", "expected_answer": "six", "reason": "Corrected the mistaken key.",
	}), judge, ToolSource{})
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)

	require.Equal(t, "six", seen["expected_answer"])
	require.Equal(t, []string{}, seen["accepted_answers"])
	payload := outcome.Metadata["mastery_repair_question"].(map[string]any)
	require.Equal(t, false, payload["is_correct"])
	require.Equal(t, "incorrect", *store.store.progress.QuizAttempts[0].Result)
	question := store.store.interactions[0].Question
	require.Equal(t, "six", question.ExpectedAnswer)
	require.Empty(t, question.AcceptedAnswers)
}

// A correction leaves one verdict on the question: the re-grade's. What the
// old key's verdict said — the gap it found, the feedback it wrote — is gone,
// what was said of the learner's own answer is kept, and the standard on the
// card is the corrected one.
func TestACorrectionLeavesTheRegradeAloneOnTheQuestion(t *testing.T) {
	question := repairQuestion()
	question.Explanation = "The answer is four, and the card says so."
	store := repairStore(t, question, "四个左右", true)
	old := store.store.interactions[0].Result
	require.Equal(t, "incorrect", old["result"])
	old["missing"] = "仍需重新摆出并保留敏感候选。"
	old["independent"] = true

	judge := func(_ context.Context, _ []JudgeItem) (map[string]*Verdict, error) {
		return map[string]*Verdict{"q-1": {
			Result: VerdictCorrect, Confidence: 0.96, Feedback: "合格。", ReferenceAnswer: "4",
		}}, nil
	}
	outcome, err := RepairTool(context.Background(), store, repairArgs(ToolArgs{
		"action": "correct", "expected_answer": "four", "reason": "The key was right all along.",
		"explanation": "成批操作同生共死；对方否认后尊重其说法同样合格。",
	}), judge, ToolSource{})
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)

	result := store.store.interactions[0].Result
	require.Equal(t, "correct", result["result"])
	require.Equal(t, true, result["is_correct"])
	require.Equal(t, "合格。", result["feedback"])
	require.NotContains(t, result, "missing", "a gap that is no longer a gap does not stand beside the verdict")
	require.Equal(t, true, result["independent"], "what was said of the answer itself is kept")
	require.Equal(t, true, result["corrected"])
	require.Equal(t, "成批操作同生共死；对方否认后尊重其说法同样合格。", store.store.interactions[0].Question.Explanation)
	payload := outcome.Metadata["mastery_repair_question"].(map[string]any)
	require.Equal(t, true, payload["regraded"])
	require.Equal(t, "成批操作同生共死；对方否认后尊重其说法同样合格。", payload["explanation"])
	require.Contains(t, payload["instruction"], "re-graded")
}

// A correction of a question nobody answered re-keys it and says so: no
// verdict is written on an answer that was never given, none is reported, and
// the standard written for the old key is not left on the card.
func TestACorrectionOfAnUnansweredQuestionLeavesNoVerdict(t *testing.T) {
	question := repairQuestion()
	question.Explanation = "Written for the old key."
	store := repairStore(t, question, "", false)
	outcome, err := RepairTool(context.Background(), store, repairArgs(ToolArgs{
		"action": "correct", "expected_answer": "four", "reason": "Re-key it.",
	}), noticeJudge(VerdictCorrect), ToolSource{})
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)

	result := store.store.interactions[0].Result
	require.NotContains(t, result, "result", "a question nobody answered has no verdict")
	require.NotContains(t, result, "feedback")
	require.Equal(t, true, result["corrected"])
	require.Equal(t, "four", store.store.interactions[0].Question.ExpectedAnswer)
	require.Empty(t, store.store.interactions[0].Question.Explanation)
	payload := outcome.Metadata["mastery_repair_question"].(map[string]any)
	require.Equal(t, false, payload["regraded"])
	require.Equal(t, "", payload["result"])
	require.Nil(t, payload["is_correct"])
	require.Contains(t, payload["instruction"], "still open")
}

// An exact re-grade reads its feedback off the corrected standard: the
// explanation the correction brought, or a plain line where it brought none.
// It is never the explanation written for the key that was corrected.
func TestAnExactRegradeIsReadOffTheCorrectedStandard(t *testing.T) {
	question := repairQuestion()
	question.Explanation = "Written for the old key."
	store := repairStore(t, question, "4", false)
	outcome, err := RepairTool(context.Background(), store, repairArgs(ToolArgs{
		"action": "correct", "expected_answer": "4", "reason": "The key was right.",
		"explanation": "Two and two make four.",
	}), noticeJudge(VerdictCorrect), ToolSource{})
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)
	require.Equal(t, "Two and two make four.", store.store.interactions[0].Result["feedback"])

	store = repairStore(t, question, "4", false)
	outcome, err = RepairTool(context.Background(), store, repairArgs(ToolArgs{
		"action": "correct", "expected_answer": "4", "reason": "The key was right.",
	}), noticeJudge(VerdictCorrect), ToolSource{})
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)
	require.Equal(t, "Matches the stored answer.", store.store.interactions[0].Result["feedback"])
}

// The evidence a quiz attempt leaves follows the attempt: a row that names
// the question by that id, and an older row that does not by its objective
// and a narrow window. When fewer rows name a question than there are
// attempts, the rest are taken to be older rows, the latest first.
func TestQuizEvidenceFollowsItsAttempts(t *testing.T) {
	row := func(kp, question, kind string, at float64) *LearningEvidence {
		return &LearningEvidence{
			KnowledgePointID: kp, QuestionID: question, AssessmentType: kind,
			Timestamp: at, Result: "incorrect",
		}
	}
	times := func(rows []*LearningEvidence) []float64 {
		at := []float64{}
		for _, evidence := range rows {
			at = append(at, evidence.Timestamp)
		}
		return at
	}
	older := func(kp string, at float64) *QuizAttempt {
		return &QuizAttempt{KnowledgePointID: kp, Timestamp: at}
	}

	progress := &LearningProgress{LearningEvidence: []*LearningEvidence{
		row("kp-1", "q-1", "quiz", 10), row("kp-1", "", "quiz", 11),
		row("kp-1", "", "review", 14), row("kp-2", "", "quiz", 11.5),
		row("kp-1", "", "qualitative", 13),
	}}
	DropQuizEvidenceForAttempts(progress, []*QuizAttempt{
		{QuestionID: "q-1", KnowledgePointID: "kp-1", Timestamp: 11},
		{QuestionID: "q-2", KnowledgePointID: "kp-1", Timestamp: 13.5},
	})
	// q-1's own row, and the older row the second attempt falls inside of.
	require.Equal(t, []float64{11, 11.5, 13}, times(progress.LearningEvidence))

	// No row names either attempt, and none falls inside their windows: one
	// older row goes per attempt, the latest first.
	progress = &LearningProgress{LearningEvidence: []*LearningEvidence{
		row("kp-1", "", "quiz", 5), row("kp-2", "", "quiz", 6),
		row("kp-1", "", "quiz", 9), row("kp-1", "", "qualitative", 8),
	}}
	DropQuizEvidenceForAttempts(progress, []*QuizAttempt{older("kp-1", 20), older("kp-1", 21)})
	require.Equal(t, []float64{6, 8}, times(progress.LearningEvidence))

	// A corrected key rewrites what its attempts left: the row's result and
	// quality follow the new verdict, and hints still cap a right answer.
	partial := "partial"
	progress = &LearningProgress{LearningEvidence: []*LearningEvidence{
		row("kp-1", "q-1", "quiz", 10), row("kp-1", "", "quiz", 13),
		row("kp-1", "q-3", "quiz", 12),
	}}
	progress.LearningEvidence[1].HintsUsed = 2
	UpdateQuizEvidenceForAttempts(progress, []*QuizAttempt{
		{QuestionID: "q-1", KnowledgePointID: "kp-1", Timestamp: 11, Result: &partial},
		{QuestionID: "q-2", KnowledgePointID: "kp-1", Timestamp: 12.5, IsCorrect: true},
	})
	rows := progress.LearningEvidence
	require.Equal(t, "partial", rows[0].Result)
	require.Equal(t, 0.5, *rows[0].Quality)
	require.Equal(t, "correct", rows[1].Result)
	require.Equal(t, 0.6, *rows[1].Quality)
	// A row no attempt claims is left as it was.
	require.Equal(t, "incorrect", rows[2].Result)
	require.Nil(t, rows[2].Quality)
}
