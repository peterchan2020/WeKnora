package mastery

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Ports of deeptutor/learning/tests/test_models.py at DeepTutor commit
// a3bbcc70b (v1.7.5): enum values and legacy aliases, model defaults, and
// serialization round-trips. pydantic default_factory timestamps become
// explicit constructor arguments, so those asserts disappear.

func TestKnowledgeTypeValues(t *testing.T) {
	require.Equal(t, "memory", string(KnowledgeMemory))
	require.Equal(t, "concept", string(KnowledgeConcept))
	require.Equal(t, "procedure", string(KnowledgeProcedure))
	require.Equal(t, "design", string(KnowledgeDesign))
}

func TestKnowledgeTypeLegacyValues(t *testing.T) {
	mapped, err := ParseKnowledgeType("记忆型")
	require.NoError(t, err)
	require.Equal(t, KnowledgeMemory, mapped)
	mapped, err = ParseKnowledgeType("概念型")
	require.NoError(t, err)
	require.Equal(t, KnowledgeConcept, mapped)
	mapped, err = ParseKnowledgeType("程序型")
	require.NoError(t, err)
	require.Equal(t, KnowledgeProcedure, mapped)
	mapped, err = ParseKnowledgeType("设计型")
	require.NoError(t, err)
	require.Equal(t, KnowledgeDesign, mapped)
}

func TestKnowledgeTypeUnknownRejected(t *testing.T) {
	_, err := ParseKnowledgeType("nonsense")
	require.Error(t, err)
}

func TestErrorTypeValues(t *testing.T) {
	require.Equal(t, "structural", string(ErrorStructural))
	require.Equal(t, "deviation", string(ErrorDeviation))
	require.Equal(t, "application", string(ErrorApplication))
	require.Equal(t, "metacognitive", string(ErrorMetacognitive))
}

func TestErrorTypeLegacyValues(t *testing.T) {
	for legacy, expected := range map[string]ErrorType{
		"知识结构性": ErrorStructural,
		"理解偏差型": ErrorDeviation,
		"应用错误":  ErrorApplication,
		"元认知型":  ErrorMetacognitive,
	} {
		mapped, err := ParseErrorType(legacy)
		require.NoError(t, err)
		require.Equal(t, expected, mapped)
	}
}

func TestLearningStageValues(t *testing.T) {
	require.Equal(t, "diagnostic", string(StageDiagnostic))
	require.Equal(t, "explain", string(StageExplain))
	require.Equal(t, "feynman_check", string(StageFeynmanCheck))
	require.Equal(t, "practice", string(StagePractice))
	require.Equal(t, "error_diagnosis", string(StageErrorDiagnosis))
	require.Equal(t, "review", string(StageReview))
	require.Equal(t, "completed", string(StageCompleted))
}

func TestLearningStageLegacyStringValuesLoad(t *testing.T) {
	// Progress persisted by the older engine still deserializes by mapping
	// retired stage strings onto the nearest surviving stage.
	for legacy, expected := range map[string]LearningStage{
		"diagnostic_phase1":   StageDiagnostic,
		"diagnostic_phase2":   StageDiagnostic,
		"metacognitive_intro": StageExplain,
		"plan":                StageExplain,
		"pretest":             StageExplain,
		"practice_quiz":       StagePractice,
		"module_test":         StageReview,
	} {
		mapped, err := ParseLearningStage(legacy)
		require.NoError(t, err)
		require.Equal(t, expected, mapped)
	}
}

func TestKnowledgePointInstantiation(t *testing.T) {
	kp := &KnowledgePoint{ID: "kp1", Name: "Ohm's Law", Type: KnowledgeConcept, ModuleID: "m1"}
	require.Equal(t, "kp1", kp.ID)
	require.Equal(t, KnowledgeConcept, kp.Type)
}

func TestKnowledgePointExtraIgnored(t *testing.T) {
	var kp KnowledgePoint
	payload := `{"id":"kp1","name":"x","type":"memory","module_id":"m1","unknown":99}`
	require.NoError(t, json.Unmarshal([]byte(payload), &kp))
	require.Equal(t, "kp1", kp.ID)
}

func TestLearningModuleDefaults(t *testing.T) {
	mod := NewLearningModule("m1", "Circuits", 1)
	require.Equal(t, 0.7, mod.PassThreshold)
	require.Empty(t, mod.KnowledgePoints)
}

func TestDiagnosticResultDefaults(t *testing.T) {
	dr := &DiagnosticResult{}
	require.Empty(t, dr.ModuleMastery)
	require.Equal(t, 0, dr.TotalQuestions)
	require.Equal(t, 0, dr.CorrectCount)
}

func TestDiagnosticResultExtraIgnored(t *testing.T) {
	var dr DiagnosticResult
	payload := `{"total_questions":5,"correct_count":3,"phase2_results":{"x":1}}`
	require.NoError(t, json.Unmarshal([]byte(payload), &dr))
	require.Equal(t, 5, dr.TotalQuestions)
	require.Equal(t, 3, dr.CorrectCount)
}

func TestQuizAttemptDefaults(t *testing.T) {
	qa := NewQuizAttempt("q1", "kp1", "", true, 0)
	require.Equal(t, "", qa.ModuleID)
	require.Nil(t, qa.ErrorType)
	require.Equal(t, 0.0, qa.MasteryEstimate)
	require.Equal(t, "", qa.SelfAttribution)
	require.NotNil(t, qa.Result)
	require.Equal(t, "correct", *qa.Result)
}

func TestQuizAttemptWithErrorType(t *testing.T) {
	qa := NewQuizAttempt("q1", "kp1", "", false, 0)
	application := ErrorApplication
	qa.ErrorType = &application
	require.NotNil(t, qa.ErrorType)
	require.Equal(t, ErrorApplication, *qa.ErrorType)
}

func TestRetryAttemptInstantiation(t *testing.T) {
	ra := &RetryAttempt{Timestamp: 0, IsCorrect: true, AttemptNumber: 2}
	require.Equal(t, 2, ra.AttemptNumber)
}

func TestErrorRecordDefaults(t *testing.T) {
	er := &ErrorRecord{
		ID: "e1", QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		ErrorType: ErrorMetacognitive, Status: "active",
	}
	require.Equal(t, "active", er.Status)
	require.Equal(t, "", er.AIConfirmation)
	require.Empty(t, er.RetryHistory)
}

func TestLearningEvidenceDefaults(t *testing.T) {
	ev := NewLearningEvidence("kp1")
	require.Equal(t, "mastery_path", ev.Source)
	require.Equal(t, "quiz", ev.AssessmentType)
	require.Equal(t, "incorrect", ev.Result)
	require.Nil(t, ev.Quality)
	require.Equal(t, 0, ev.HintsUsed)
	require.Equal(t, 1, ev.AttemptCount)
	require.Equal(t, "", ev.SessionID)
	require.Equal(t, "", ev.TurnID)
}

func TestRepetitionStateDefaults(t *testing.T) {
	rs := &RepetitionState{NextReviewAt: 0, DesiredRetention: 0.9}
	require.Equal(t, 0, rs.IntervalIndex)
	require.Equal(t, 0, rs.ConsecutiveCorrect)
	require.Equal(t, 0, rs.ConsecutiveWrong)
	require.Equal(t, 0.0, rs.Stability)
	require.Equal(t, 0.0, rs.Retrievability)
	require.Equal(t, 0.9, rs.DesiredRetention)
	require.Equal(t, 0, rs.ReviewCount)
	require.Equal(t, 0, rs.LapseCount)
	require.Nil(t, rs.LastReviewAt)
}

func TestRepetitionStateLegacyPayloadWithoutRetentionFields(t *testing.T) {
	var rs RepetitionState
	payload := `{"interval_index":2,"consecutive_correct":1,"consecutive_wrong":0,` +
		`"next_review_at":123456.0}`
	require.NoError(t, json.Unmarshal([]byte(payload), &rs))
	require.Equal(t, 2, rs.IntervalIndex)
	require.Equal(t, 123456.0, rs.NextReviewAt)
	require.Equal(t, 0.0, rs.Stability)
	require.Nil(t, rs.LastReviewAt)
}

func TestReviewTaskInstantiation(t *testing.T) {
	rs := &RepetitionState{NextReviewAt: 0, DesiredRetention: 0.9}
	rt := &ReviewTask{
		ID: "r1", KnowledgePointID: "kp1", KnowledgeType: KnowledgeMemory,
		DueAt: 0, Priority: 1, State: rs,
	}
	require.Equal(t, 1, rt.Priority)
	require.Equal(t, 0.0, rt.ForgettingRisk)
	require.Equal(t, "", rt.Reason)
}

func TestLearningProgressDefaults(t *testing.T) {
	lp := NewLearningProgress("b1", 0)
	require.Equal(t, StageDiagnostic, lp.CurrentStage)
	require.Equal(t, 0, lp.CurrentKpIndex)
	require.Equal(t, "", lp.CurrentModuleID)
	require.Nil(t, lp.Diagnostic)
	require.Empty(t, lp.Modules)
	require.Empty(t, lp.MasteryLevels)
	require.Empty(t, lp.ErrorRecords)
	require.Empty(t, lp.LearningEvidence)
	require.Empty(t, lp.ReviewQueue)
	require.Empty(t, lp.FeynmanRetries)
	require.Empty(t, lp.FeynmanExplanations)
	require.Empty(t, lp.StageFailureCounts)
	require.Empty(t, lp.StageFailureNotes)
	require.Equal(t, 0, lp.Version)
}

func TestLearningProgressExtraIgnored(t *testing.T) {
	var lp LearningProgress
	payload := `{"book_id":"b1","learning_mode":"mastery","module_stage":"pretest",` +
		`"custom_field":"hello"}`
	require.NoError(t, json.Unmarshal([]byte(payload), &lp))
	require.Equal(t, "b1", lp.BookID)
}

// TestLearningProgressRoundtrip mirrors test_learning_progress_roundtrip.
func TestLearningProgressRoundtrip(t *testing.T) {
	lp := NewLearningProgress("b1", 0)
	lp.MasteryLevels["kp1"] = 0.8
	lp.KnowledgeTypes["kp1"] = KnowledgeConcept
	lp.FeynmanRetries["kp1"] = 2
	lp.StageFailureCounts["explain"] = 1
	data, err := json.Marshal(lp)
	require.NoError(t, err)
	var lp2 LearningProgress
	require.NoError(t, json.Unmarshal(data, &lp2))
	require.Equal(t, "b1", lp2.BookID)
	require.Equal(t, 0.8, lp2.MasteryLevels["kp1"])
	require.Equal(t, KnowledgeConcept, lp2.KnowledgeTypes["kp1"])
	require.Equal(t, 2, lp2.FeynmanRetries["kp1"])
	require.Equal(t, 1, lp2.StageFailureCounts["explain"])
	require.Equal(t, StageDiagnostic, lp2.CurrentStage)
	require.Empty(t, lp2.LearningEvidence)
}

func TestLearningEvidenceRoundtrip(t *testing.T) {
	lp := NewLearningProgress("b1", 0)
	event := NewLearningEvidence("kp1")
	quality := 1.0
	event.Quality = &quality
	event.Result = "correct"
	event.AttemptCount = 2
	event.SessionID = "s1"
	event.TurnID = "t1"
	lp.LearningEvidence = []*LearningEvidence{event}
	data, err := json.Marshal(lp)
	require.NoError(t, err)
	var restored LearningProgress
	require.NoError(t, json.Unmarshal(data, &restored))
	require.Len(t, restored.LearningEvidence, 1)
	loaded := restored.LearningEvidence[0]
	require.Equal(t, "kp1", loaded.KnowledgePointID)
	require.Equal(t, "correct", loaded.Result)
	require.NotNil(t, loaded.Quality)
	require.Equal(t, 1.0, *loaded.Quality)
	require.Equal(t, "s1", loaded.SessionID)
}

func TestPendingChoiceRoundtripPreservesQuestionAndOptionIds(t *testing.T) {
	// Registered in the flat "A: body" shape older versions wrote, and read
	// back split — the migration runs on the way in, once.
	legacy := `{"book_id":"b1","pending_question":{"question_id":"question-1",` +
		`"knowledge_point_id":"kp1","prompt":"Pick one","question_type":"choice",` +
		`"expected_answer":"B","options":["A: first","B: second"]}}`
	var restored LearningProgress
	require.NoError(t, json.Unmarshal([]byte(legacy), &restored))

	require.NotNil(t, restored.PendingQuestion)
	require.Equal(t, "question-1", restored.PendingQuestion.QuestionID)
	choiceMap := restored.PendingQuestion.ChoiceMap()
	require.Len(t, choiceMap, 2)
	require.Equal(t, "A", choiceMap[0].Label)
	require.Equal(t, "first", choiceMap[0].Body)
	require.Equal(t, "B", choiceMap[1].Label)
	require.Equal(t, "second", choiceMap[1].Body)
	require.Equal(t, "B", restored.PendingQuestion.ExpectedAnswer)
}

func TestPendingQuestionGroupValidation(t *testing.T) {
	group := `{"question_id":"g1","knowledge_point_id":"kp1","question_type":"group",` +
		`"questions":[` +
		`{"question_id":"leaf1","knowledge_point_id":"kp1","prompt":"P1",` +
		`"question_type":"short","expected_answer":"a"},` +
		`{"question_id":"leaf2","knowledge_point_id":"kp2","prompt":"P2",` +
		`"question_type":"short","expected_answer":"b"}]}`
	var groupQuestion PendingQuestion
	require.NoError(t, json.Unmarshal([]byte(group), &groupQuestion))
	require.Len(t, groupQuestion.Questions, 2)

	// Only a group may contain questions; a group needs 2-4 distinct leaves.
	orphan := `{"question_id":"x","knowledge_point_id":"kp1","question_type":"short",` +
		`"expected_answer":"a","questions":[{"question_id":"y",` +
		`"knowledge_point_id":"kp1","question_type":"short","expected_answer":"b"}]}`
	var bad PendingQuestion
	require.Error(t, json.Unmarshal([]byte(orphan), &bad))
}

func TestLegacyProgressRoundtrip(t *testing.T) {
	// A payload persisted by the old engine (retired stage + dropped fields)
	// must still deserialize, mapping the stage and ignoring removed keys.
	var lp LearningProgress
	payload := `{"book_id":"b1","current_stage":"pretest","learning_mode":"mastery",` +
		`"module_stage":"phase1"}`
	require.NoError(t, json.Unmarshal([]byte(payload), &lp))
	require.Equal(t, "b1", lp.BookID)
	require.Equal(t, StageExplain, lp.CurrentStage)
}

func TestErrorRecordRoundtrip(t *testing.T) {
	er := &ErrorRecord{
		ID: "e1", QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		ErrorType: ErrorApplication, Status: "active",
	}
	data, err := json.Marshal(er)
	require.NoError(t, err)
	var er2 ErrorRecord
	require.NoError(t, json.Unmarshal(data, &er2))
	require.Equal(t, ErrorApplication, er2.ErrorType)
	require.Equal(t, "active", er2.Status)
}

func TestReviewStrategyTemplateValidation(t *testing.T) {
	intervals := map[KnowledgeType][]int{
		KnowledgeMemory: {0, 1, 3}, KnowledgeConcept: {3, 7},
		KnowledgeProcedure: {3, 7}, KnowledgeDesign: {14},
	}
	valid := &ReviewStrategyTemplate{
		TemplateID: "preset-daily-long-term", Name: "Daily", Intervals: intervals,
	}
	require.NoError(t, valid.Validate())

	// A template must cover every knowledge type.
	missing := &ReviewStrategyTemplate{
		TemplateID: "x1", Name: "X",
		Intervals: map[KnowledgeType][]int{KnowledgeMemory: {0, 1}},
	}
	require.Error(t, missing.Validate())

	// Only the first round may repeat same day, and rounds must not shorten.
	backwards := &ReviewStrategyTemplate{
		TemplateID: "x1", Name: "X",
		Intervals: map[KnowledgeType][]int{
			KnowledgeMemory: {1, 0}, KnowledgeConcept: {3}, KnowledgeProcedure: {3},
			KnowledgeDesign: {14},
		},
	}
	require.Error(t, backwards.Validate())

	badID := &ReviewStrategyTemplate{
		TemplateID: "UPPER", Name: "X",
		Intervals: map[KnowledgeType][]int{
			KnowledgeMemory: {0}, KnowledgeConcept: {3}, KnowledgeProcedure: {3},
			KnowledgeDesign: {14},
		},
	}
	require.Error(t, badID.Validate())
}

func TestReviewStrategyBindingSnapshot(t *testing.T) {
	template := BuiltinTemplates(0)["preset-exam-cramming"]
	require.True(t, template.Builtin)
	require.NotNil(t, template.DesiredRetention)
	require.Equal(t, 0.95, *template.DesiredRetention)
	// Builtins are stamped with the time they were asked for, as the upstream
	// defaults stamp them with the call time.
	stamped := BuiltinTemplates(1234.0)["preset-exam-cramming"]
	require.Equal(t, 1234.0, stamped.CreatedAt)
	require.Equal(t, 1234.0, stamped.UpdatedAt)

	binding := template.AsBinding(1234.0)
	require.Equal(t, template.TemplateID, binding.TemplateID)
	require.Equal(t, template.Name, binding.Name)
	require.True(t, binding.Builtin)
	require.Equal(t, template.Intervals, binding.Intervals)
	require.Equal(t, 1234.0, binding.BoundAt)

	// The scheduler a bound path schedules with honours the snapshot.
	progress := NewLearningProgress("b1", 0)
	progress.ReviewStrategy = binding
	scheduler := SchedulerForProgress(progress)
	sequences := scheduler.IntervalSequences()
	require.Equal(t, []float64{0, 1, 1, 2, 3, 4, 7}, sequences[KnowledgeMemory])
	require.Equal(t, []float64{3, 7, 14}, sequences[KnowledgeDesign])

	// A path without a binding schedules by Ebbinghaus's curve, every type of
	// objective alike; the historical template is what a scheduler built with
	// no sequences of its own schedules by.
	unbound := SchedulerForProgress(NewLearningProgress("b2", 0))
	for _, kt := range []KnowledgeType{KnowledgeMemory, KnowledgeConcept, KnowledgeProcedure, KnowledgeDesign} {
		require.Equal(t, EbbinghausRounds, unbound.IntervalSequences()[kt], kt)
	}
	require.Equal(t, []float64{0, 1, 3, 7, 14, 30, 60}, NewScheduler().IntervalSequences()[KnowledgeMemory])
}

func TestBuiltinTemplateIDsAreSorted(t *testing.T) {
	ids := BuiltinTemplateIDs()
	require.Equal(t, []string{
		"preset-daily-long-term", "preset-exam-cramming",
		"preset-language", "preset-science",
	}, ids)
	// The listing and the templates name the same presets.
	keys := make([]string, 0, 4)
	for id := range BuiltinTemplates(0) {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	require.Equal(t, keys, ids)
}

func TestLearnerProfileDefaults(t *testing.T) {
	profile := NewLearnerProfile()
	require.True(t, profile.IsEmpty())
	profile.PriorKnowledge = "some background"
	require.False(t, profile.IsEmpty())
	// A nil profile reads as empty too.
	var nilProfile *LearnerProfile
	require.True(t, nilProfile.IsEmpty())
}

// mustVerdict builds a verdict the upstream model accepts.
func mustVerdict(t *testing.T, result VerdictResult, confidence float64, feedback string) *Verdict {
	t.Helper()
	verdict, err := NewVerdict(result, confidence, feedback)
	require.NoError(t, err)
	return verdict
}

func TestVerdictReceipt(t *testing.T) {
	verdict := mustVerdict(t, VerdictCorrect, 1.0, "well reasoned").
		WithMissing("  the unit  ")
	receipt := verdict.Receipt()
	require.Equal(t, "correct", receipt["result"])
	require.Equal(t, true, receipt["final"])
	require.Equal(t, false, receipt["needs_clarification"])
	require.Equal(t, true, receipt["is_correct"])
	require.NotContains(t, receipt, "missing")
	require.NotContains(t, receipt, "reference_answer")

	verdict = mustVerdict(t, VerdictCorrect, 1.0, "ok").WithMissing("the unit")
	receipt = verdict.Receipt()
	require.NotContains(t, receipt, "missing")

	verdict = mustVerdict(t, VerdictIncorrect, 1.0, "missing a step").WithMissing("the unit")
	receipt = verdict.Receipt()
	require.Equal(t, "incorrect", receipt["result"])
	require.Equal(t, false, receipt["is_correct"])
	require.Equal(t, "the unit", receipt["missing"])

	// Below the confidence bar the verdict is not final.
	verdict = mustVerdict(t, VerdictIncorrect, 0.5, "unsure")
	receipt = verdict.Receipt()
	require.Equal(t, "ungraded", receipt["result"])
	require.Equal(t, false, receipt["final"])
	require.Equal(t, true, receipt["needs_clarification"])
	require.Nil(t, receipt["is_correct"])
}

// TestVerdictFieldConstraints pins the upstream Field(ge=0, le=1) and
// min/max_length rules, with the error texts the Python generator recorded.
func TestVerdictFieldConstraints(t *testing.T) {
	verdict, err := NewVerdict(VerdictCorrect, 1.0, strings.Repeat("f", 2000))
	require.NoError(t, err)
	require.Equal(t, 2000, len(verdict.Feedback))

	_, err = NewVerdict(VerdictCorrect, 1.0, strings.Repeat("f", 2001))
	require.ErrorContains(t, err, "feedback must be 1 to 2000 characters, got 2001")
	_, err = NewVerdict(VerdictCorrect, 1.0, "")
	require.ErrorContains(t, err, "feedback must be 1 to 2000 characters, got 0")
	_, err = NewVerdict(VerdictCorrect, 1.01, "ok")
	require.ErrorContains(t, err, "confidence 1.01 is outside [0, 1]")
	_, err = NewVerdict(VerdictCorrect, math.NaN(), "ok")
	require.ErrorContains(t, err, "confidence nan is outside [0, 1]")
	_, err = NewVerdict(VerdictResult("voided"), 1.0, "ok")
	require.ErrorContains(t, err, `unknown verdict result "voided"`)

	overlong := &Verdict{
		Result: VerdictCorrect, Confidence: 1.0, Feedback: "ok",
		ReferenceAnswer: strings.Repeat("r", 6001),
	}
	require.ErrorContains(t, overlong.Validate(),
		"reference_answer must be at most 6000 characters")
}

// TestVerdictMissingIsBoundedStrippedText pins the before-validator on
// missing: whatever comes in is stripped and cut to 1000 characters, and it
// never invalidates the verdict.
func TestVerdictMissingIsBoundedStrippedText(t *testing.T) {
	verdict := mustVerdict(t, VerdictIncorrect, 1.0, "incomplete").
		WithMissing("\x1c\x00a missing unit" + strings.Repeat("!", 1000))
	require.Len(t, []rune(verdict.Missing), 1000)
	require.True(t, strings.HasPrefix(verdict.Missing, "\x00a missing unit"))
}
