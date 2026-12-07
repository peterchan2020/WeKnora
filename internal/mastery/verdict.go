package mastery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"
)

/*
Assessment verdict values shared by producers, persistence, and the API.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), file
deeptutor/core/assessment.py, commit a3bbcc70b (v1.7.5).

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

// VerdictResult enumerates the possible grading outcomes.
type VerdictResult string

// The four verdict results, in the engine's canonical spelling.
const (
	VerdictCorrect   VerdictResult = "correct"
	VerdictPartial   VerdictResult = "partial"
	VerdictIncorrect VerdictResult = "incorrect"
	VerdictUngraded  VerdictResult = "ungraded"
)

// FinalConfidence is the bar a provider verdict must clear to be recorded as
// final; below it the verdict is downgraded to "ungraded".
const FinalConfidence = 0.8

// Verdict is one grading outcome for a learner answer.
type Verdict struct {
	Result          VerdictResult `json:"result"`
	Confidence      float64       `json:"confidence"`
	Feedback        string        `json:"feedback"`
	ReferenceAnswer string        `json:"reference_answer"`
	// Missing is the single most important element still missing or wrong,
	// so the tutor can ask exactly for it instead of drifting into side
	// questions. Advisory only: its shape never invalidates a verdict.
	Missing string `json:"missing"`
	// AssessmentScope marks a verdict that graded only the sources covering
	// part of an objective. The upstream model has no such field — its
	// service adds the scope to the receipt it hands to the evidence
	// recorder — so it travels here and the evidence row copies it.
	AssessmentScope string `json:"assessment_scope,omitempty"`
}

// NewVerdict builds a verdict under the upstream field constraints (see
// Validate).
func NewVerdict(result VerdictResult, confidence float64, feedback string) (*Verdict, error) {
	verdict := &Verdict{Result: result, Confidence: confidence, Feedback: feedback}
	return verdict, verdict.Validate()
}

// UnmarshalJSON reads a judge's verdict the way the upstream model does:
// result, confidence and feedback have to be there, no other key may be, and
// missing goes through its before-validator whatever shape it has. The field
// rules then run as Validate.
func (v *Verdict) UnmarshalJSON(data []byte) error {
	fields, err := recordKeys(data)
	if err != nil {
		return err
	}
	for key := range fields {
		switch key {
		case "result", "confidence", "feedback", "reference_answer", "missing":
		default:
			return fmt.Errorf("a verdict has no field %q", key)
		}
	}
	var verdict Verdict
	if err := requiredField(fields, "result", &verdict.Result); err != nil {
		return err
	}
	if err := requiredField(fields, "confidence", &verdict.Confidence); err != nil {
		return err
	}
	if err := requiredField(fields, "feedback", &verdict.Feedback); err != nil {
		return err
	}
	if _, ok := fields["reference_answer"]; ok {
		if err := requiredField(fields, "reference_answer", &verdict.ReferenceAnswer); err != nil {
			return err
		}
	}
	if raw, ok := fields["missing"]; ok {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var missing any
		if err := dec.Decode(&missing); err != nil {
			return fmt.Errorf("missing: %w", err)
		}
		verdict.WithMissing(missing)
	}
	*v = verdict
	return v.Validate()
}

// requiredField reads a field the model requires: absent and null are errors.
func requiredField(fields map[string]json.RawMessage, key string, target any) error {
	raw, ok := fields[key]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fmt.Errorf("%s is required", key)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	return nil
}

// Validate enforces the upstream field constraints: a known result, a
// confidence within [0, 1], feedback of 1–2000 characters, and a reference
// answer of at most 6000.
func (v *Verdict) Validate() error {
	switch v.Result {
	case VerdictCorrect, VerdictPartial, VerdictIncorrect, VerdictUngraded:
	default:
		return fmt.Errorf("unknown verdict result %q", v.Result)
	}
	if !isFinite(v.Confidence) || v.Confidence < 0 || v.Confidence > 1 {
		return fmt.Errorf("confidence %s is outside [0, 1]", pyFloatStr(v.Confidence))
	}
	if length := utf8.RuneCountInString(v.Feedback); length < 1 || length > 2000 {
		return fmt.Errorf("feedback must be 1 to 2000 characters, got %d", length)
	}
	if utf8.RuneCountInString(v.ReferenceAnswer) > 6000 {
		return errors.New("reference_answer must be at most 6000 characters")
	}
	return nil
}

// WithMissing sets the advisory missing element. Like the upstream
// before-validator it takes whatever the caller decoded and stores
// str(value or ""), stripped and cut to 1000 characters.
func (v *Verdict) WithMissing(missing any) *Verdict {
	v.Missing = clampRunes(PyStrip(pyStr(missing)), 1000)
	return v
}

// Receipt renders the verdict as the payload callers consume. A verdict below
// the confidence bar is not final: it downgrades to ungraded and asks for
// clarification. The reference answer travels only when present, and the
// missing element only when the result is not already correct.
func (v *Verdict) Receipt() map[string]any {
	final := v.Result != VerdictUngraded && v.Confidence >= FinalConfidence
	result := v.Result
	if !final {
		result = VerdictUngraded
	}
	var isCorrect any
	switch result {
	case VerdictCorrect:
		isCorrect = true
	case VerdictIncorrect:
		isCorrect = false
	default:
		isCorrect = nil
	}
	receipt := map[string]any{
		"result":              string(result),
		"final":               final,
		"needs_clarification": !final,
		"is_correct":          isCorrect,
		"feedback":            v.Feedback,
		"confidence":          v.Confidence,
	}
	if v.ReferenceAnswer != "" {
		receipt["reference_answer"] = v.ReferenceAnswer
	}
	missing := PyStrip(v.Missing)
	if missing != "" && result != VerdictCorrect {
		receipt["missing"] = missing
	}
	return receipt
}
