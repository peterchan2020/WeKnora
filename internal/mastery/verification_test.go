package mastery

// What a right answer still has to show before it clears a gate (see
// verification.go).

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

const verificationNow = 1_800_000_000.0

// verificationStore is a path with one procedure objective that one right
// answer clears — so that a gate shut by a pending verification is shut by
// that alone.
func verificationStore() replaySemanticStore {
	progress := NewLearningProgress("path-1", verificationNow)
	point := KnowledgePoint{
		ID: "kp-1", Name: "Judge how a transfer that fails halfway is handled", Type: KnowledgeProcedure,
		ModuleID: "m-1", PrerequisiteIDs: []string{}, TopicSourceIDs: []string{}, RequiredVisualTasks: []string{},
		MasteryRequirement: RequirementUnderstand,
	}
	module := NewLearningModule("m-1", "Transfers", 1)
	module.KnowledgePoints = []*KnowledgePoint{&point}
	ReplaceModules(progress, []*LearningModule{module})
	progress.KnowledgeTypes["kp-1"] = point.Type
	return replaySemanticStore{store: &replayStore{
		progress: progress, now: verificationNow,
		events: []replayEvent{{Type: "path.created", Payload: map[string]any{}}},
	}}
}

// poseForVerification puts question on the path's card, awaiting an answer.
func poseForVerification(t *testing.T, store replaySemanticStore, question *PendingQuestion) {
	t.Helper()
	require.NoError(t, store.Mutate(func(tx InteractionTx) error {
		if _, _, err := RegisterQuestion(tx, question, RegisterParams{
			PendingAction: PendingRetain, SessionID: "s-1", TurnID: "t-1",
		}); err != nil {
			return err
		}
		_, err := MarkQuestionAwaiting(tx, "", "s-1", "t-1")
		return err
	}))
}

// reasoningReturning is the reasoning judge, ruling as told and counting how
// often it was asked.
func reasoningReturning(verdict *ReasoningVerdict, err error) (ReasoningJudge, *int) {
	asked := 0
	return func(_ context.Context, _ JudgeItem) (*ReasoningVerdict, error) {
		asked++
		return verdict, err
	}, &asked
}

// gradeCard answers the card with the option confirmed and the reason written
// beside it, and returns what mastery_grade reported. A choice is settled by
// the exact grader, so the judge that rules on answers is never asked.
func gradeCard(t *testing.T, store replaySemanticStore, questionID, label, rationale string,
	reasoning ReasoningJudge,
) map[string]any {
	t.Helper()
	require.Empty(t, replyOf(t, store, questionID, "", label))
	args := ToolArgs{"question_id": questionID, "answer": label, "_session_id": "s-1", "_turn_id": "t-2"}
	if rationale != "" {
		args["_rationale"] = rationale
	}
	outcome, err := GradeToolWithReasoning(context.Background(), store, args,
		func(context.Context, []JudgeItem) (map[string]*Verdict, error) {
			t.Fatalf("the exact grader settles a choice; no judge is asked")
			return nil, nil
		}, reasoning)
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)
	return outcome.Metadata["mastery_grade"].(map[string]any)
}

func masteredOf(store replaySemanticStore) bool {
	return IsMastered(store.store.progress, store.store.progress.Modules[0].KnowledgePoints[0])
}

// The option is right, the reason the learner wrote for it contradicts the
// key: the score stands, the gate stays shut, and the card says which of the
// three things it is.
func TestARightAnswerWhoseReasonContradictsTheKeyLeavesTheObjectiveWaiting(t *testing.T) {
	store := verificationStore()
	poseForVerification(t, store, transferChoice())
	judge, asked := reasoningReturning(&ReasoningVerdict{
		Status: ReasoningContradicted, Feedback: "A rollback never undoes a committed debit.",
	}, nil)

	grade := gradeCard(t, store, "q-tx", "B", "最后一次回滚会撤销已经提交的扣款", judge)
	require.Equal(t, 1, *asked, "a right answer with a reason beside it is read for its independence")
	result := grade["result"].(map[string]any)
	isCorrect, ruled := result["is_correct"].(*bool)
	require.True(t, ruled)
	require.True(t, *isCorrect, "the option's score stands")
	require.Equal(t, ReasoningContradicted, result["reasoning"])
	require.Equal(t, "A rollback never undoes a committed debit.", result["reasoning_feedback"])
	require.Equal(t, true, result["verification_required"])
	require.Equal(t, VerificationContradictedReasoning, result["verification_reason"])
	require.Equal(t, false, grade["mastered"])

	require.NotNil(t, VerificationPending(store.store.progress, "kp-1"))
	require.False(t, masteredOf(store), "the objective is not mastered whatever its score says")
	require.Equal(t, "verify", NextObjective(store.store.progress, verificationNow, "").Action)
	require.Contains(t, GradeSeed(grade), "NOT mastered")
	require.Contains(t, GradeSeed(grade), "contradicts the key")
}

// The question whose key steps the tutor had just carried out in front of
// the learner is not one they answered on their own: right, and unverified.
func TestAQuestionTheTutorWorkedThroughLeavesTheObjectiveWaiting(t *testing.T) {
	store := verificationStore()
	question := transferChoice()
	question.TeachingBefore = "Steps 1 to 7 of the same transfer: A is back to 500. Only the last debit of B is left."
	poseForVerification(t, store, question)
	judge, asked := reasoningReturning(&ReasoningVerdict{
		Status: ReasoningUnclear, Guided: true, Feedback: "Seven of its eight steps were just done for them.",
	}, nil)

	grade := gradeCard(t, store, "q-tx", "B", "", judge)
	require.Equal(t, 1, *asked)
	result := grade["result"].(map[string]any)
	require.Equal(t, true, result["verification_required"])
	require.Equal(t, VerificationGuidedQuestion, result["verification_reason"])
	require.False(t, masteredOf(store))
}

// A question whose key the route the learner read already states shows
// nothing they could not read off their own route.
func TestAQuestionWhoseKeyTheRouteStatesLeavesTheObjectiveWaiting(t *testing.T) {
	store := verificationStore()
	store.store.progress.Modules[0].KnowledgePoints[0].Name = "Roll back the whole transaction when one step fails"
	poseForVerification(t, store, transferChoice())
	judge, asked := reasoningReturning(nil, nil)

	grade := gradeCard(t, store, "q-tx", "B", "", judge)
	require.Equal(t, 0, *asked, "a question that is not independent is read for nothing")
	result := grade["result"].(map[string]any)
	require.Equal(t, false, result["independent"])
	require.Equal(t, true, result["verification_required"])
	require.Equal(t, VerificationAnswerSeen, result["verification_reason"])
	require.False(t, masteredOf(store))
}

// No reason written is no reason to doubt: a right answer with nothing
// beside it clears what an earlier answer left waiting, and a judge that
// cannot be reached rules nothing.
func TestAnIndependentRightAnswerWithNothingAgainstItClearsTheWait(t *testing.T) {
	store := verificationStore()
	poseForVerification(t, store, transferChoice())
	judge, _ := reasoningReturning(&ReasoningVerdict{Status: ReasoningContradicted}, nil)
	gradeCard(t, store, "q-tx", "B", "the last rollback undoes the committed debit", judge)
	require.NotNil(t, VerificationPending(store.store.progress, "kp-1"))

	second := transferChoice()
	second.QuestionID = "q-tx2"
	poseForVerification(t, store, second)
	unreached, asked := reasoningReturning(nil, context.DeadlineExceeded)
	grade := gradeCard(t, store, "q-tx2", "B", "", unreached)
	require.Equal(t, 0, *asked, "nothing beside the answer needs a ruling")
	result := grade["result"].(map[string]any)
	require.NotContains(t, result, "verification_required")
	require.Nil(t, VerificationPending(store.store.progress, "kp-1"))
	require.True(t, masteredOf(store))
	require.Equal(t, true, grade["mastered"])

	// A right answer with a reason that holds is read, and holds.
	third := transferChoice()
	third.QuestionID = "q-tx3"
	poseForVerification(t, store, third)
	sound, asked := reasoningReturning(&ReasoningVerdict{Status: ReasoningSound}, nil)
	grade = gradeCard(t, store, "q-tx3", "B", "只有两条都成功才提交，否则整笔回退", sound)
	require.Equal(t, 1, *asked)
	require.Equal(t, ReasoningSound, grade["result"].(map[string]any)["reasoning"])
	require.NotContains(t, grade["result"].(map[string]any), "verification_required")
}

// A verification question answered wrongly is practice still owed: the wait
// stands, and a wrong answer is never read for its reason.
func TestAWrongAnswerToTheVerificationQuestionKeepsTheWait(t *testing.T) {
	store := verificationStore()
	poseForVerification(t, store, transferChoice())
	judge, _ := reasoningReturning(&ReasoningVerdict{Status: ReasoningContradicted}, nil)
	gradeCard(t, store, "q-tx", "B", "the last rollback undoes the committed debit", judge)

	second := transferChoice()
	second.QuestionID = "q-tx2"
	poseForVerification(t, store, second)
	unasked, asked := reasoningReturning(&ReasoningVerdict{Status: ReasoningSound}, nil)
	grade := gradeCard(t, store, "q-tx2", "A", "it commits the first step", unasked)
	require.Equal(t, 0, *asked, "a wrong answer clears nothing, whatever its reason")
	isCorrect, ruled := grade["result"].(map[string]any)["is_correct"].(*bool)
	require.True(t, ruled)
	require.False(t, *isCorrect)
	require.NotNil(t, VerificationPending(store.store.progress, "kp-1"))
	require.False(t, masteredOf(store))
}

// The reasoning judge is asked once, with the question, its key, the answer,
// the reason beside it and what the tutor had taught before the card; its
// reply is read as the three things it can say.
func TestTheReasoningJudgeIsAskedWhatItNeedsAndReadStrictly(t *testing.T) {
	question := transferChoice()
	question.TeachingBefore = "Seven of the eight steps, done."
	var instruction string
	var payload any
	judge := func(_ context.Context, got string, item any) (any, error) {
		instruction, payload = got, item
		return DecodeJSONOrdered(`{"reasoning":"contradicted","guided":true,"feedback":"It does not hold."}`)
	}
	verdict, err := JudgeReasoning(context.Background(), judge,
		NewReasoningItem(question, "B", "the last rollback undoes the committed debit"))
	require.NoError(t, err)
	require.Equal(t, &ReasoningVerdict{
		Status: ReasoningContradicted, Guided: true, Feedback: "It does not hold.",
	}, verdict)
	require.Equal(t, ReasoningInstruction(), instruction)
	shown := payload.([]map[string]any)[0]
	require.Equal(t, "B", shown["answer"])
	require.Equal(t, "the last rollback undoes the committed debit", shown["rationale"])
	require.Equal(t, "Seven of the eight steps, done.", shown["teaching_before_card"])

	// A reply that says nothing of the reasoning is no ruling.
	_, err = JudgeReasoning(context.Background(), func(context.Context, string, any) (any, error) {
		return DecodeJSONOrdered(`{"reasoning":"probably","guided":false}`)
	}, NewReasoningItem(question, "B", ""))
	require.Error(t, err)

	// Without a reason and without teaching nothing needs a ruling.
	question.TeachingBefore = ""
	require.False(t, NeedsReasoningCheck(question, ""))
	require.True(t, NeedsReasoningCheck(question, "because"))
	question.TeachingBefore = "Seven of the eight steps, done."
	require.True(t, NeedsReasoningCheck(question, ""))
	question.AssistanceUsed = true
	require.False(t, NeedsReasoningCheck(question, "because"),
		"a question that is not independent is read for nothing")
}
