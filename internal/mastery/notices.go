package mastery

/*
Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): the assessment notices of
deeptutor/capabilities/mastery/prompts/{zh,en}/mastery_loop.yaml, and the
outcomes MasteryAssessTool reports through _assessment_outcome
(deeptutor/capabilities/mastery/tools.py) as MasteryLoopCapability's
final_text_override keeps them (deeptutor/capabilities/mastery/loop.py).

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

import "strings"

// An answer that was not graded must not look graded: the tutor's prose alone
// is not a reliable carrier of that, so the turn itself says how the last
// assessment ended. The outcome of upstream's coverage_gap and covered_only
// belongs to source evidence packets this build does not prepare, and
// profile_not_saved to the learner profile it does not keep.

// What a mastery_assess call came to, in the terms DeepTutor's
// _assessment_outcome callback reports them.
const (
	// AssessmentRecorded is a final verdict on the objective's gate.
	AssessmentRecorded = "recorded"
	// AssessmentNotRecorded is an explanation nothing of which reached the
	// gate.
	AssessmentNotRecorded = "not_recorded"
	// AssessmentNeedsClarification is an explanation kept to be graded
	// together with the follow-up it asks for.
	AssessmentNeedsClarification = "needs_clarification"
)

// The notices themselves, in the two languages the prompt pack is written in.
const (
	assessmentNotRecordedEN = "Assessment status: your last answer was not recorded as an " +
		"assessment for this objective, so your progress is unchanged."
	assessmentNeedsClarificationEN = "Assessment status: not graded yet. Add the missing " +
		"point; your answer so far will be graded together with it."
	assessmentNotRecordedZH        = "评估状态：你刚才的回答没有被记录为本学习目标的评估，学习进度未变。"
	assessmentNeedsClarificationZH = "评估状态：尚未评分。请补充缺失的要点，你目前的回答会与补充内容一起评分。"
)

// AssessmentNotice is the line a turn's answer carries when its last
// assessment recorded nothing, in the learner's language; empty for a final
// verdict and for any outcome that is not one of the three.
func AssessmentNotice(outcome, language string) string {
	switch outcome {
	case AssessmentNotRecorded:
		return pickText(assessmentNotRecordedZH, assessmentNotRecordedEN, language)
	case AssessmentNeedsClarification:
		return pickText(assessmentNeedsClarificationZH, assessmentNeedsClarificationEN, language)
	}
	return ""
}

// WithAssessmentNotice is the text a turn ends with: the tutor's own words,
// then the notice. DeepTutor writes the notice first. An answer here reaches
// the learner as it is written, and a line put before words already on screen
// would have to replace them on every channel that reads the stream — a
// channel that only appends would show the answer twice. So the notice closes
// the answer, the same on screen as in the record. Over a card it stands
// alone, and a turn with neither text nor a card carries nothing: a notice is
// put on a real answer, never on work still in progress.
func WithAssessmentNotice(notice, answer string, cardPosted bool) string {
	if notice == "" || strings.TrimSpace(answer) == "" && !cardPosted {
		return answer
	}
	if strings.TrimSpace(answer) == "" {
		return notice
	}
	return answer + "\n\n" + notice
}

// AssessmentNoticeChunk is what the settled answer adds to the one the turn
// had: the piece a stream that already carried the answer still has to show.
func AssessmentNoticeChunk(notice, answer string) string {
	if notice == "" || strings.TrimSpace(answer) == "" {
		return notice
	}
	return "\n\n" + notice
}

// ReportsAssessmentOutcome reports whether an outcome is one a tool hands the
// turn: the empty outcome of an assessment refused before any explanation was
// submitted is not, and leaves whatever an earlier assessment of the turn
// said.
func ReportsAssessmentOutcome(outcome string) bool {
	switch outcome {
	case AssessmentRecorded, AssessmentNotRecorded, AssessmentNeedsClarification:
		return true
	}
	return false
}
