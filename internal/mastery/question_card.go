package mastery

/*
Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/learning/question_card.py. The visual part of a card is
not ported.

Copyright The DeepTutor Authors (HKUDS)

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Display names of the cards a mastery question travels in: the posed
// question, and the graded result that replaces it on the answered card. A
// designed route travels in its own, awaiting the learner's confirmation.
const (
	DisplayTypeMasteryQuestion = "mastery_question"
	DisplayTypeMasteryGrade    = "mastery_grade"
	DisplayTypeMasteryStatus   = "mastery_status"
	DisplayTypeMasteryRoute    = "mastery_route"
)

// AttemptNumber reports which attempt on this objective the next answer will
// be (1-based). Counted from the durable attempt log rather than tracked
// separately: a question posed twice because a turn was interrupted must not
// inflate it.
func AttemptNumber(progress *LearningProgress, knowledgePointID string) int {
	if knowledgePointID == "" {
		return 1
	}
	attempts := 0
	for _, attempt := range progress.QuizAttempts {
		if attempt.KnowledgePointID == knowledgePointID {
			attempts++
		}
	}
	return attempts + 1
}

// BuildQuestionCard is the payload of one posed mastery question. It never
// carries the expected answer or the explanation: both are withheld until the
// answer is committed, and this payload is rendered to the learner.
func BuildQuestionCard(pending *PendingQuestion, objectiveName string, attempt int) map[string]any {
	public := PublicPendingQuestionOf(pending)
	options := make([]map[string]any, 0, len(public.Options))
	for _, option := range public.Options {
		options = append(options, map[string]any{"label": option.Label, "body": option.Body})
	}
	payload := map[string]any{
		"question_id":   public.QuestionID,
		"prompt":        public.Prompt,
		"question_type": public.QuestionType,
		"objective": map[string]any{
			"id":   pending.KnowledgePointID,
			"name": objectiveName,
		},
		"difficulty": pending.Difficulty,
		"attempt":    max(1, attempt),
		"options":    options,
		// Every mastery question takes a typed answer: a learner who can only
		// tap a letter cannot say "I don't know" or show their work.
		"allow_free_text": true,
	}
	if len(pending.Questions) > 0 {
		cards := make([]map[string]any, 0, len(pending.Questions))
		for _, leaf := range pending.Questions {
			cards = append(cards, BuildQuestionCard(leaf, "", 1))
		}
		payload["questions"] = cards
	}
	return payload
}

// GradeResultParams is what the answered card shows once the gate has ruled
// on it.
type GradeResultParams struct {
	QuestionID string
	// IsCorrect is nil when the gate issued no verdict.
	IsCorrect          *bool
	LearnerAnswer      string
	CorrectLabel       string
	ChoiceOptions      []OptionPair
	Explanation        string
	Result             string
	Independent        *bool
	Final              bool
	NeedsClarification bool
	Feedback           string
	Confidence         *float64
	// Reasoning is what the judge made of the reason the learner gave with
	// the option they confirmed: sound, contradicted or unclear; empty when
	// no reason was read. ReasoningFeedback says what does not hold.
	Reasoning         string
	ReasoningFeedback string
	// VerificationRequired marks a right answer that left the objective
	// waiting to be verified, VerificationReason why (see verification.go).
	VerificationRequired bool
	VerificationReason   string
}

// BuildGradeResult is safe to send now and only now: the expected answer and
// the explanation are the answer key, withheld while the question is open and
// released the moment it is graded — which is exactly when they are worth
// reading.
func BuildGradeResult(params GradeResultParams) map[string]any {
	label := PyStrip(params.CorrectLabel)
	picked := PyStrip(params.LearnerAnswer)
	learnerBody := ""
	if picked != "" {
		learnerBody = orDefault(optionBody(params.ChoiceOptions, picked), "")
	}
	payload := map[string]any{
		"question_id":         params.QuestionID,
		"is_correct":          params.IsCorrect,
		"final":               params.Final,
		"needs_clarification": params.NeedsClarification,
		"feedback":            params.Feedback,
		"confidence":          params.Confidence,
		"learner_answer":      params.LearnerAnswer,
		// The option text behind the picked letter: the card may show the
		// options in a different order than the tutor registered them, so the
		// letter alone does not say what the learner chose.
		"learner_body":  learnerBody,
		"correct_label": label,
		"correct_body":  optionBody(params.ChoiceOptions, label),
		"explanation":   params.Explanation,
	}
	if label == "" {
		payload["correct_body"] = ""
	}
	if params.Result != "" {
		payload["result"] = params.Result
	}
	if params.Independent != nil {
		payload["independent"] = *params.Independent
	}
	if params.Reasoning != "" {
		payload["reasoning"] = params.Reasoning
	}
	if params.ReasoningFeedback != "" {
		payload["reasoning_feedback"] = params.ReasoningFeedback
	}
	if params.VerificationRequired {
		payload["verification_required"] = true
		if params.VerificationReason != "" {
			payload["verification_reason"] = params.VerificationReason
		}
	}
	return payload
}

func optionBody(options []OptionPair, label string) string {
	for _, option := range options {
		if option.Label == label {
			return orDefault(option.Body, "")
		}
	}
	return ""
}
