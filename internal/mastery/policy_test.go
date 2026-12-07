package mastery

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Ports of deeptutor/learning/tests/test_policy.py at DeepTutor commit
// a3bbcc70b (v1.7.5): the per-type gate and the gate-driven "what's next"
// decision.

func policyProgress(kps ...*KnowledgePoint) *LearningProgress {
	progress := NewLearningProgress("b1", 0)
	module := NewLearningModule("m1", "M1", 0)
	module.KnowledgePoints = kps
	progress.Modules = []*LearningModule{module}
	progress.CurrentModuleID = "m1"
	for _, kp := range kps {
		progress.KnowledgeTypes[kp.ID] = kp.Type
	}
	return progress
}

func testKp(id string, kt KnowledgeType) *KnowledgePoint {
	return &KnowledgePoint{
		ID: id, Name: id, Type: kt, ModuleID: "m1",
		PrerequisiteIDs: []string{}, TopicSourceIDs: []string{},
		RequiredVisualTasks: []string{},
	}
}

func TestMemoryGateRequiresHighQuantitativeMastery(t *testing.T) {
	kp := testKp("kp1", KnowledgeMemory)
	progress := policyProgress(kp)
	progress.MasteryLevels["kp1"] = 0.8
	require.False(t, IsMastered(progress, kp))
	progress.MasteryLevels["kp1"] = 0.9
	require.True(t, IsMastered(progress, kp))
}

func TestProcedureGateUsesSameQuantitativeBar(t *testing.T) {
	kp := testKp("kp1", KnowledgeProcedure)
	progress := policyProgress(kp)
	progress.MasteryLevels["kp1"] = 0.89
	require.False(t, IsMastered(progress, kp))
}

func TestConceptGateIsQualitativeNotQuantitative(t *testing.T) {
	// A high accuracy score must NOT unlock a concept — only the qualitative
	// flag does.
	kp := testKp("kp1", KnowledgeConcept)
	progress := policyProgress(kp)
	progress.MasteryLevels["kp1"] = 1.0        // accuracy is high…
	require.False(t, IsMastered(progress, kp)) // …but the gate is qualitative
	progress.QualitativeMastery["kp1"] = true
	require.True(t, IsMastered(progress, kp))
}

func TestObjectiveStatusNewLearningMastered(t *testing.T) {
	kp := testKp("kp1", KnowledgeMemory)
	progress := policyProgress(kp)
	require.Equal(t, "new", ObjectiveStatus(progress, kp))
	progress.QuizAttempts = append(progress.QuizAttempts,
		NewQuizAttempt("q", "kp1", "", false, 0))
	require.Equal(t, "learning", ObjectiveStatus(progress, kp))
	progress.MasteryLevels["kp1"] = 0.95
	require.Equal(t, "mastered", ObjectiveStatus(progress, kp))
}

func TestLearnerOverrideAdvancesWithoutFakingAssessedMastery(t *testing.T) {
	kp1, kp2 := testKp("kp1", KnowledgeMemory), testKp("kp2", KnowledgeMemory)
	progress := policyProgress(kp1, kp2)
	progress.MasteryLevels["kp1"] = 0.2
	progress.LearnerMasteryOverrides["kp1"] = &LearnerMasteryOverride{
		KnowledgePointID: "kp1", Note: "Covered this in class", CreatedAt: 0,
	}

	require.False(t, IsAssessedMastered(progress, kp1))
	require.True(t, IsMastered(progress, kp1))
	require.Equal(t, "learner", SourceOfMastery(progress, kp1))
	require.Equal(t, "kp2", NextObjective(progress, 0, "").KnowledgePointID)

	summary := MapSummary(progress, 0)
	modules := summary["modules"].([]any)
	firstKp := modules[0].(map[string]any)["knowledge_points"].([]any)[0].(map[string]any)
	require.Equal(t, "mastered", firstKp["status"])
	require.Equal(t, "learner", firstKp["mastery_source"])
	require.Equal(t, 0.2, firstKp["mastery"])
	require.Equal(t, "Covered this in class", firstKp["override_note"])
}

func TestNextObjectiveSkipsMasteredAndReturnsFirstOpen(t *testing.T) {
	kp1, kp2 := testKp("kp1", KnowledgeMemory), testKp("kp2", KnowledgeMemory)
	progress := policyProgress(kp1, kp2)
	progress.MasteryLevels["kp1"] = 0.95 // already proven -> compression
	step := NextObjective(progress, 0, "")
	require.Equal(t, "kp2", step.KnowledgePointID)
	require.Equal(t, "probe", step.Action)
}

func TestNextObjectiveNewIsProbeThenPracticeWhenSeen(t *testing.T) {
	kp := testKp("kp1", KnowledgeProcedure)
	progress := policyProgress(kp)
	require.Equal(t, "probe", NextObjective(progress, 0, "").Action)
	progress.QuizAttempts = append(progress.QuizAttempts,
		NewQuizAttempt("q", "kp1", "", false, 0))
	require.Equal(t, "practice", NextObjective(progress, 0, "").Action)
}

func TestNextObjectiveTeachesBeforeAssessingWhenLearnerRequestsIt(t *testing.T) {
	progress := policyProgress(testKp("kp1", KnowledgeProcedure))
	progress.LearnerProfile = &LearnerProfile{TeachingStrategy: "teach_first"}
	require.Equal(t, "teach", NextObjective(progress, 0, "").Action)
	progress.QuizAttempts = append(progress.QuizAttempts,
		NewQuizAttempt("q", "kp1", "", false, 0))
	require.Equal(t, "practice", NextObjective(progress, 0, "").Action)
}

func TestNextObjectiveQualitativeTypeRecommendsAssess(t *testing.T) {
	kp := testKp("kp1", KnowledgeDesign)
	progress := policyProgress(kp)
	progress.QualitativeMastery["kp1"] = false // seen but not passed
	require.Equal(t, "assess", NextObjective(progress, 0, "").Action)
}

func TestNextObjectivePendingQuestionTakesPrecedence(t *testing.T) {
	kp := testKp("kp1", KnowledgeMemory)
	progress := policyProgress(kp)
	progress.PendingQuestion = &PendingQuestion{
		QuestionID: "q1", KnowledgePointID: "kp1", Prompt: "?", ExpectedAnswer: "x",
	}
	step := NextObjective(progress, 0, "")
	require.Equal(t, "answer_pending", step.Action)
	require.Equal(t, "?", step.PendingPrompt)
}

func TestPendingChoiceContextIsStableAndDoesNotExposeAnswer(t *testing.T) {
	kp := testKp("kp1", KnowledgeMemory)
	progress := policyProgress(kp)
	progress.PendingQuestion = &PendingQuestion{
		QuestionID: "question-stable-1", KnowledgePointID: "kp1",
		Prompt: "Pick the blue option", QuestionType: "choice", ExpectedAnswer: "B",
		Options: []*PendingOption{{Label: "A", Body: "red"}, {Label: "B", Body: "blue"}},
	}

	payload := NextObjective(progress, 0, "").ToDict()

	require.Equal(t, "Pick the blue option", payload["pending_prompt"]) // legacy field
	require.Equal(t, map[string]any{
		"question_id":   "question-stable-1",
		"prompt":        "Pick the blue option",
		"question_type": "choice",
		"options": []any{
			map[string]any{"id": "A", "label": "A", "body": "red"},
			map[string]any{"id": "B", "label": "B", "body": "blue"},
		},
	}, payload["pending_question"])
	require.NotContains(t, payload["pending_question"].(map[string]any), "expected_answer")
}

func TestPendingNonChoiceContextKeepsTypeWithoutOptionsOrAnswer(t *testing.T) {
	kp := testKp("kp1", KnowledgeProcedure)
	progress := policyProgress(kp)
	progress.PendingQuestion = &PendingQuestion{
		QuestionID: "short-1", KnowledgePointID: "kp1",
		Prompt: "Name the invariant", QuestionType: "short", ExpectedAnswer: "server secret",
	}

	pending := NextObjective(progress, 0, "").ToDict()["pending_question"].(map[string]any)

	require.Equal(t, map[string]any{
		"question_id":   "short-1",
		"prompt":        "Name the invariant",
		"question_type": "short",
		"options":       []any{},
	}, pending)
}

func TestNextObjectiveDueReviewBeatsNewGround(t *testing.T) {
	kp1, kp2 := testKp("kp1", KnowledgeMemory), testKp("kp2", KnowledgeMemory)
	progress := policyProgress(kp1, kp2)
	now := float64(time.Now().Unix())    // review tasks carry due times near now
	progress.MasteryLevels["kp1"] = 0.95 // mastered, but due for review
	progress.ReviewQueue = []*ReviewTask{{
		ID: "r1", KnowledgePointID: "kp1", KnowledgeType: KnowledgeMemory,
		DueAt: now - 10, Priority: 1, State: &RepetitionState{NextReviewAt: now - 10},
	}}
	step := NextObjective(progress, now, "")
	require.Equal(t, "review", step.Action)
	require.Equal(t, "kp1", step.KnowledgePointID)
	require.Equal(t, 0.0, step.ForgettingRisk)
}

func TestDueReviewsOrderByForgettingRiskBeforePriority(t *testing.T) {
	kp1, kp2 := testKp("kp_high", KnowledgeMemory), testKp("kp_low", KnowledgeMemory)
	progress := policyProgress(kp1, kp2)
	progress.MasteryLevels["kp_high"] = 0.95
	progress.MasteryLevels["kp_low"] = 0.95
	now := float64(time.Now().Unix())
	progress.ReviewQueue = []*ReviewTask{
		{
			ID: "r_low", KnowledgePointID: "kp_low", KnowledgeType: KnowledgeMemory,
			DueAt: now - 10, Priority: 1, State: &RepetitionState{NextReviewAt: now - 10},
			ForgettingRisk: 0.2, Reason: "due now; retrievability 90%.",
		},
		{
			ID: "r_high", KnowledgePointID: "kp_high", KnowledgeType: KnowledgeMemory,
			DueAt: now - 10, Priority: 5, State: &RepetitionState{NextReviewAt: now - 10},
			ForgettingRisk: 0.85,
			Reason:         "due now; retrievability 40% below 90% target; 1 lapse.",
		},
	}
	due := DueReviews(progress, now)
	require.Len(t, due, 2)
	require.Equal(t, "kp_high", due[0].KnowledgePointID)
	require.Equal(t, "kp_low", due[1].KnowledgePointID)
	step := NextObjective(progress, now, "")
	require.Equal(t, "kp_high", step.KnowledgePointID)
	require.Equal(t, 0.85, step.ForgettingRisk)
	require.Contains(t, step.Reason, "retrievability")
}

func TestUnmasteredDueTasksDoNotBecomeReviewWork(t *testing.T) {
	kp := testKp("kp1", KnowledgeMemory)
	progress := policyProgress(kp)
	progress.QuizAttempts = append(progress.QuizAttempts,
		NewQuizAttempt("failed", "kp1", "", false, 0))
	now := float64(time.Now().Unix())
	progress.ReviewQueue = []*ReviewTask{{
		ID: "r1", KnowledgePointID: "kp1", KnowledgeType: KnowledgeMemory,
		DueAt: now - 10, Priority: 1, State: &RepetitionState{NextReviewAt: now - 10},
	}}

	require.Empty(t, DueReviews(progress, now))
	step := NextObjective(progress, now, "")
	require.Equal(t, "practice", step.Action)
	require.Equal(t, "kp1", step.KnowledgePointID)
}

func TestNextObjectiveCompleteWhenAllMastered(t *testing.T) {
	kp := testKp("kp1", KnowledgeMemory)
	progress := policyProgress(kp)
	progress.MasteryLevels["kp1"] = 0.95
	require.Equal(t, "complete", NextObjective(progress, 0, "").Action)
}

func TestNextObjectiveSkipsDeferredWithoutTreatingItAsMastered(t *testing.T) {
	kp1, kp2 := testKp("kp1", KnowledgeMemory), testKp("kp2", KnowledgeMemory)
	progress := policyProgress(kp1, kp2)
	progress.DeferredObjectives["kp1"] = &DeferredObjective{
		KnowledgePointID: "kp1", Note: "later", CreatedAt: 0,
	}

	step := NextObjective(progress, 0, "")
	require.Equal(t, "kp2", step.KnowledgePointID)
	require.False(t, IsMastered(progress, kp1))
	require.False(t, IsAssessedMastered(progress, kp1))
	require.Equal(t, "new", ObjectiveStatus(progress, kp1))
	summary := MapSummary(progress, 0)
	firstKp := summary["modules"].([]any)[0].(map[string]any)["knowledge_points"].([]any)[0].(map[string]any)
	require.Equal(t, true, firstKp["deferred"])
	require.Equal(t, "new", firstKp["status"])
}

func TestNextObjectiveReturnsDeferredWhenNothingElseIsOpen(t *testing.T) {
	kp := testKp("kp1", KnowledgeMemory)
	progress := policyProgress(kp)
	progress.DeferredObjectives["kp1"] = &DeferredObjective{KnowledgePointID: "kp1", CreatedAt: 0}
	step := NextObjective(progress, 0, "")
	require.Equal(t, "kp1", step.KnowledgePointID)
	require.Equal(t, "probe", step.Action)
}

func TestMapSummaryCountsAndCompletion(t *testing.T) {
	kp1, kp2 := testKp("kp1", KnowledgeMemory), testKp("kp2", KnowledgeConcept)
	progress := policyProgress(kp1, kp2)
	progress.MasteryLevels["kp1"] = 0.95
	summary := MapSummary(progress, 0)
	require.Equal(t, map[string]int{"mastered": 1, "learning": 0, "new": 1, "total": 2},
		summary["counts"])
	require.Equal(t, false, summary["complete"])
	progress.QualitativeMastery["kp2"] = true
	require.Equal(t, true, MapSummary(progress, 0)["complete"])
}

func TestObjectiveReportGathersTheWholeEvidenceTrail(t *testing.T) {
	kp := testKp("kp1", KnowledgeMemory)
	progress := policyProgress(kp)
	progress.MasteryLevels["kp1"] = 0.5
	wrong := NewQuizAttempt("q1", "kp1", "m1", false, 0)
	wrong.UserAnswer = "7"
	application := ErrorApplication
	wrong.ErrorType = &application
	right := NewQuizAttempt("q2", "kp1", "m1", true, 0)
	right.UserAnswer = "4"
	other := NewQuizAttempt("q3", "other", "m1", true, 0)
	progress.QuizAttempts = []*QuizAttempt{wrong, right, other}
	progress.ErrorRecords = []*ErrorRecord{{
		ID: "e1", QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		ErrorType: ErrorApplication, Status: "active", RetryHistory: []*RetryAttempt{},
	}}
	state := &RepetitionState{
		IntervalIndex: 2, ConsecutiveCorrect: 1, NextReviewAt: 1000.0,
		DesiredRetention: 0.9,
	}
	progress.RepetitionStates.Set("kp1", state)
	progress.ReviewQueue = []*ReviewTask{{
		ID: "r1", KnowledgePointID: "kp1", KnowledgeType: KnowledgeMemory,
		DueAt: 1000.0, Priority: 1, State: state,
	}}

	report := ObjectiveReport(progress, "kp1", 0)

	require.NotNil(t, report)
	require.Equal(t, "M1", report["module_name"])
	require.Equal(t, "quantitative", report["gate"])
	require.Equal(t, 0.9, report["threshold"])
	require.Equal(t, false, report["mastered"])
	// Only this objective's attempts, in order, with their grading outcome.
	attempts := report["attempts"].([]any)
	require.Len(t, attempts, 2)
	require.Equal(t, "q1", attempts[0].(map[string]any)["question_id"])
	require.Equal(t, "q2", attempts[1].(map[string]any)["question_id"])
	require.Equal(t, 1, report["correct_count"])
	require.Equal(t, "application", attempts[0].(map[string]any)["error_type"])
	review := report["review"].(map[string]any)
	require.Equal(t, 1000.0, review["due_at"])
	require.Equal(t, 2, review["interval_index"])
	require.Contains(t, review, "stability")
	require.Contains(t, review, "retrievability")
	require.Contains(t, review, "forgetting_risk")
	require.Contains(t, review, "reason")
	require.Equal(t, 0.9, review["desired_retention"])
	errorsOut := report["errors"].([]any)
	require.Len(t, errorsOut, 1)
	require.Equal(t, "e1", errorsOut[0].(map[string]any)["id"])
}

func TestObjectiveReportCarriesQualitativeEvidence(t *testing.T) {
	kp := testKp("kp1", KnowledgeConcept)
	progress := policyProgress(kp)
	progress.QualitativeMastery["kp1"] = true
	progress.FeynmanExplanations["kp1"] = "It routes by intent."

	report := ObjectiveReport(progress, "kp1", 0)

	require.NotNil(t, report)
	require.Equal(t, "qualitative", report["gate"])
	require.Equal(t, true, report["mastered"])
	require.Equal(t, "It routes by intent.", report["explanation"])
	require.Nil(t, report["review"])
}

func TestObjectiveReportIsNoneForAnUnknownObjective(t *testing.T) {
	require.Nil(t, ObjectiveReport(policyProgress(testKp("kp1", KnowledgeMemory)),
		"nope", 0))
}

func TestPathDisplayNamePrefersThePathsOwnName(t *testing.T) {
	progress := policyProgress(testKp("kp1", KnowledgeMemory))
	progress.Name = "一元二次方程基础"
	require.Equal(t, "一元二次方程基础", PathDisplayName(progress))
}

func TestPathDisplayNameFallsBackToTheFirstModule(t *testing.T) {
	// How every unnamed path was named before paths had names.
	progress := policyProgress(testKp("kp1", KnowledgeMemory))
	require.Equal(t, "M1", PathDisplayName(progress))
}

func TestPathDisplayNameFallsBackToTheIDWithNoModules(t *testing.T) {
	require.Equal(t, "b1", PathDisplayName(NewLearningProgress("b1", 0)))
}

func TestPathDisplayNameIgnoresABlankName(t *testing.T) {
	progress := policyProgress(testKp("kp1", KnowledgeMemory))
	progress.Name = "   "
	require.Equal(t, "M1", PathDisplayName(progress))
}

func TestMapSummaryCarriesTheDisplayName(t *testing.T) {
	// So the dashboard and the composer strip read it instead of deriving it.
	progress := policyProgress(testKp("kp1", KnowledgeMemory))
	progress.Name = "Quadratics"
	require.Equal(t, "Quadratics", MapSummary(progress, 0)["name"])
}
