package mastery

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Ports of the pure parts of deeptutor/learning/tests/test_grading.py at
// DeepTutor commit a3bbcc70b (v1.7.5), including the fail-closed post-answer
// pipeline (grade_and_record without the store).

func TestChoiceGrading(t *testing.T) {
	require.True(t, GradeAnswer("A", "A", "choice"))
	require.True(t, GradeAnswer("b", "B", "choice"))
	require.True(t, GradeAnswer("A ", " A", "choice"))
	require.False(t, GradeAnswer("C", "A", "choice"))
}

func TestShortGrading(t *testing.T) {
	require.True(t, GradeAnswer("photosynthesis", "photosynthesis", "short"))
	// "photosynthesi" vs "photosynthesis" — high similarity
	require.True(t, GradeAnswer("photosynthesi", "photosynthesis", "short"))
	require.False(t, GradeAnswer("completely different", "photosynthesis", "short"))
}

func TestNumericKeyIsNeverFuzzyMatched(t *testing.T) {
	for _, c := range [][2]string{
		{"1250.60", "1250.50"},
		{"-200", "200"},
		{"x=3, y=4", "x=3, y=5"},
		{"125000", "125.000"},
	} {
		require.False(t, GradeAnswer(c[0], c[1], "short"), "%q vs %q", c[0], c[1])
	}
}

func TestNumericFormatsAreAccepted(t *testing.T) {
	for _, c := range [][2]string{
		{"1.250,50", "1250.50"},
		{"1250,50 €", "1250.50"},
		{"1/8", "0.125"},
		{"12.5%", "0.125"},
	} {
		require.True(t, GradeAnswer(c[0], c[1], "short"), "%q vs %q", c[0], c[1])
	}
}

func TestKeysWithOtherDigitsAreNeverFuzzyMatched(t *testing.T) {
	// The parser rejects these keys, but a digit change is never a typo.
	for _, c := range [][2]string{
		{"1.240,-", "1.250,-"},
		{"EUR 1.240,-", "EUR 1.250,-"},
		{"(1.240)", "(1.250)"},
		{"31.12.2025", "31.12.2026"},
		{"1.000-1.240", "1.000-1.250"},
		{"1.250 €/Stk.", "1.260 €/Stk."},
		{"IFRS 11", "IFRS 10"},
	} {
		require.False(t, GradeAnswer(c[0], c[1], "short"), "%q vs %q", c[0], c[1])
	}
}

func TestFuzzyMatchStillToleratesTyposAroundTheSameDigits(t *testing.T) {
	require.True(t, GradeAnswer("ifrs 10 consolidaton", "IFRS 10 consolidation", "short"))
	require.True(t, GradeAnswer("1.250,--", "1.250,-", "short"))
}

func TestShortLongExpectedNoFuzzy(t *testing.T) {
	longExpected := ""
	for range 31 {
		longExpected += "a"
	}
	require.True(t, GradeAnswer(longExpected, longExpected, "short"))
	require.False(t, GradeAnswer("something else entirely", longExpected, "short"))
}

func TestOpenGrading(t *testing.T) {
	expected := "cell membrane, nucleus, mitochondria"
	require.True(t, GradeAnswer(
		"The cell has a cell membrane and nucleus, with mitochondria for energy",
		expected, "open"))
	require.False(t, GradeAnswer("I don't know anything about cells", expected, "open"))
	// Chinese separators split keywords too.
	require.True(t, GradeAnswer("光合作用发生在叶绿体中，需要二氧化碳",
		"光合作用；叶绿体；二氧化碳", "open"))
}

func TestGradingEdgeCases(t *testing.T) {
	require.False(t, GradeAnswer("anything", "", "short"))
	require.False(t, GradeAnswer("anything", "  ", "short"))
	require.False(t, GradeAnswer("", "expected", "short"))
	// Regression: 'expected in user' substring match must not cause a false
	// positive.
	require.False(t, GradeAnswer(
		"I do not know electromagnetic induction but maybe something else",
		"electromagnetic induction", "short"))
	require.False(t, GradeAnswer("a", "a", "unknown"))
}

func TestClassifyError(t *testing.T) {
	// Blank means "I didn't know" (metacognitive); anything else is treated
	// as a wrong application.
	require.Equal(t, ErrorMetacognitive, ClassifyError(""))
	require.Equal(t, ErrorMetacognitive, ClassifyError("   \n\t  "))
	require.Equal(t, ErrorApplication, ClassifyError("the answer is 42"))
}

// newKpProgress mirrors _progress_with_kp from the Python tests.
func newKpProgress(kpType KnowledgeType) *LearningProgress {
	progress := NewLearningProgress("book1", 0)
	kp := &KnowledgePoint{
		ID: "kp1", Name: "KP1", Type: kpType, ModuleID: "m1",
		PrerequisiteIDs: []string{}, TopicSourceIDs: []string{},
		RequiredVisualTasks: []string{},
	}
	module := NewLearningModule("m1", "Module 1", 0)
	module.KnowledgePoints = []*KnowledgePoint{kp}
	progress.Modules = []*LearningModule{module}
	progress.KnowledgeTypes["kp1"] = kpType
	return progress
}

func TestGradeFailClosedNoExpectedAnswer(t *testing.T) {
	progress := newKpProgress(KnowledgeConcept)
	isCorrect, err := ApplyGrade(progress, GradeParams{
		QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		UserAnswer: "anything plausible", ExpectedAnswer: "", QuestionType: "short",
	}, nil, 0)

	require.NoError(t, err)
	require.False(t, isCorrect)
	require.Len(t, progress.QuizAttempts, 1)
	attempt := progress.QuizAttempts[0]
	require.False(t, attempt.IsCorrect)
	// Non-blank wrong answer is an application error and opens an error record.
	require.NotNil(t, attempt.ErrorType)
	require.Equal(t, ErrorApplication, *attempt.ErrorType)
	require.Len(t, progress.ErrorRecords, 1)
	require.Equal(t, "active", progress.ErrorRecords[0].Status)
	require.Equal(t, ErrorApplication, progress.ErrorRecords[0].ErrorType)
}

func TestGradeFailClosedBlankWrongAnswerIsMetacognitive(t *testing.T) {
	progress := newKpProgress(KnowledgeConcept)
	isCorrect, err := ApplyGrade(progress, GradeParams{
		QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		UserAnswer: "", ExpectedAnswer: "photosynthesis", QuestionType: "short",
	}, nil, 0)
	require.NoError(t, err)
	require.False(t, isCorrect)
	require.NotNil(t, progress.QuizAttempts[0].ErrorType)
	require.Equal(t, ErrorMetacognitive, *progress.QuizAttempts[0].ErrorType)
}

func TestGradeCorrectAnswerCapsSingleAttemptMastery(t *testing.T) {
	progress := newKpProgress(KnowledgeConcept)
	isCorrect, err := ApplyGrade(progress, GradeParams{
		QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		UserAnswer: "photosynthesis", ExpectedAnswer: "photosynthesis",
		QuestionType: "short",
	}, nil, 0)
	require.NoError(t, err)
	require.True(t, isCorrect)
	require.True(t, progress.QuizAttempts[0].IsCorrect)
	require.Nil(t, progress.QuizAttempts[0].ErrorType)
	// A single correct attempt is capped at low confidence (0.5), never 1.0.
	require.Equal(t, 0.5, progress.MasteryLevels["kp1"])
	require.Empty(t, progress.ErrorRecords)
}

func TestGradeCorrectAnswerGraduatesExistingErrorRecord(t *testing.T) {
	progress := newKpProgress(KnowledgeConcept)
	// First a wrong answer opens an error record...
	_, err := ApplyGrade(progress, GradeParams{
		QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		UserAnswer: "wrong guess", ExpectedAnswer: "photosynthesis",
		QuestionType: "short",
	}, nil, 0)
	require.NoError(t, err)
	require.Equal(t, "active", progress.ErrorRecords[0].Status)

	// ...then a correct retry graduates it.
	_, err = ApplyGrade(progress, GradeParams{
		QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		UserAnswer: "photosynthesis", ExpectedAnswer: "photosynthesis",
		QuestionType: "short",
	}, nil, 0)
	require.NoError(t, err)
	require.Equal(t, "graduated", progress.ErrorRecords[0].Status)
}

func TestGradeSchedulerAdvancesRepetitionAndBuildsQueue(t *testing.T) {
	progress := newKpProgress(KnowledgeConcept)
	scheduler := NewScheduler()
	_, err := ApplyGrade(progress, GradeParams{
		QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
		UserAnswer: "photosynthesis", ExpectedAnswer: "photosynthesis",
		QuestionType: "short",
	}, scheduler, 0)
	require.NoError(t, err)

	// A repetition state was created and the review queue rebuilt from it.
	_, hasState := progress.RepetitionStates.Get("kp1")
	require.True(t, hasState)
	require.Len(t, progress.ReviewQueue, 1)
	require.Equal(t, "kp1", progress.ReviewQueue[0].KnowledgePointID)
	require.Len(t, progress.LearningEvidence, 1)
	require.Equal(t, "correct", progress.LearningEvidence[0].Result)
}

func TestSupersedesUngradedReplyInMemory(t *testing.T) {
	// Covered by the golden vectors; this pins the caller contract.
	require.Equal(t, "later", SupersedesUngradedReply("earlier", "later",
		map[string]any{"final": false}))
	require.Equal(t, "", SupersedesUngradedReply("earlier", "later",
		map[string]any{"final": true}))
}
