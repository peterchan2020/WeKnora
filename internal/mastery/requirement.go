package mastery

// How well a learner has to know an objective, as the route's designer
// classified it.
//
// The gate is one rule for every objective: recency-weighted accuracy against
// 0.9 for memory and procedure, a passing explanation for concept and design.
// Read over a route cut from a book, that asked three right answers of
// "which Part of the book holds the appendices" as it did of the build order —
// the overview a learner only needs to have heard of was examined as hard as
// what they came to be able to do. A requirement says what an objective's gate
// is for: this repository's own, not the port's.

import (
	"fmt"
	"regexp"
	"strings"
)

// Requirement is how well the learner has to know one objective.
type Requirement string

const (
	// RequirementMaster is an objective the learner has to be able to do or
	// explain on their own: the full gate, as every objective had it before
	// requirements existed.
	RequirementMaster Requirement = "master"
	// RequirementUnderstand is an objective the learner has to make sense of:
	// one right answer, or one passing explanation, clears it.
	RequirementUnderstand Requirement = "understand"
	// RequirementFamiliar is an objective the learner only needs to have heard
	// of: no question is asked on it, and being taught is all its gate asks.
	RequirementFamiliar Requirement = "familiar"
	// RequirementNone is an objective the route does not require at all: it is
	// on the route so the learner can see it was left out on purpose, and it is
	// neither taught nor examined.
	RequirementNone Requirement = "none"
)

// DefaultRequirement is what an objective a design left unclassified asks for.
// Nothing was said of it, and one right answer is the least that still
// confirms it: the full gate would examine an unclassified overview as hard
// as the goal's core, which is what requirements were added to stop.
const DefaultRequirement = RequirementUnderstand

// requirementKeys are the keys of a designed objective that may carry its
// requirement, and the spellings each value is read by. A route is designed
// in the learner's language, so the Chinese words are read as well as the
// field's own values.
var requirementKeys = []string{"requirement", "mastery_requirement"}

var requirementSpellings = map[string]Requirement{
	"master": RequirementMaster, "mastery": RequirementMaster, "掌握": RequirementMaster,
	"understand": RequirementUnderstand, "comprehension": RequirementUnderstand, "理解": RequirementUnderstand,
	"familiar": RequirementFamiliar, "familiarity": RequirementFamiliar, "aware": RequirementFamiliar,
	"know": RequirementFamiliar, "了解": RequirementFamiliar, "知道": RequirementFamiliar,
	"none": RequirementNone, "not_required": RequirementNone, "skip": RequirementNone, "不要求": RequirementNone,
}

// Requirement is the objective's requirement. An objective that carries none
// — every objective of a route designed before requirements existed — asks
// for mastery, as it always did: a stored route is not re-graded by a field it
// never had.
func (kp *KnowledgePoint) Requirement() Requirement {
	if kp == nil || strings.TrimSpace(string(kp.MasteryRequirement)) == "" {
		return RequirementMaster
	}
	return kp.MasteryRequirement
}

// IsExamined reports whether questions are asked on the objective: only one
// that asks for more than familiarity.
func (kp *KnowledgePoint) IsExamined() bool {
	switch kp.Requirement() {
	case RequirementFamiliar, RequirementNone:
		return false
	}
	return true
}

// ReadRequirement is the requirement a designed objective carries, under
// either of its keys. A blank or absent value is DefaultRequirement, and
// false says the value named no requirement there is.
func ReadRequirement(rawPoint map[string]any) (Requirement, bool) {
	for _, key := range requirementKeys {
		value, isText := rawPoint[key].(string)
		if !isText {
			continue
		}
		text := strings.TrimSpace(value)
		if text == "" {
			continue
		}
		if requirement, known := requirementSpellings[strings.ToLower(text)]; known {
			return requirement, true
		}
		return "", false
	}
	return DefaultRequirement, true
}

// UnexaminedRefusal is what a question, or an assessment, on an objective that
// is not examined is told. The tutor that asked is not left to guess what to
// do with the objective: it is named, and what its gate asks is said.
func UnexaminedRefusal(kp *KnowledgePoint) string {
	if kp.Requirement() == RequirementNone {
		return fmt.Sprintf("No question is asked on %s: the route does not require it, and nothing is "+
			"taught or examined on it. Do not ask for it in any other way either. Follow mastery_status.next.",
			pyReprOf(kp.Name))
	}
	return fmt.Sprintf("No question is asked on %s: the route asks only that the learner be familiar "+
		"with it, and being taught is all its gate asks. Do not ask for it in any other way either — "+
		"teach it from the sources and go on to what mastery_status.next says.", pyReprOf(kp.Name))
}

// isClassified reports whether a designed objective says a requirement of
// itself, under either of its keys: a blank or absent value says nothing.
func isClassified(rawPoint map[string]any) bool {
	for _, key := range requirementKeys {
		if value, isText := rawPoint[key].(string); isText && strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

// WithDefaultRequirements gives every objective of a route that says no
// requirement of itself the default one. A design is read by it and not by
// MaterializeModules, which leaves an objective exactly as upstream's does:
// a stored route that predates requirements keeps asking for mastery.
func WithDefaultRequirements(modules []*LearningModule) {
	for _, module := range modules {
		for _, kp := range module.KnowledgePoints {
			if strings.TrimSpace(string(kp.MasteryRequirement)) == "" {
				kp.MasteryRequirement = DefaultRequirement
			}
		}
	}
}

// lessonRequestLimit is how long a learner's message asking for the lesson can
// be: a longer one says too much to be only "go on".
const lessonRequestLimit = 30

// otherRequest is what a learner's message says when it asks for something
// other than the lesson — a question, or how the route stands.
var otherRequest = regexp.MustCompile(`[?？]|吗|呢|什么|为什么|怎么|怎样|如何|哪|多少|进度|状态|评分|成绩|` +
	`出题|考我|测试|查一?下|看一?下|说一?下|告诉|\b(why|what|how|when|where|who|progress|status|score|quiz|test)\b`)

// ContinuesLesson reports a learner's message that asks for the lesson and
// nothing else — "继续", "好，开始", "下一项" — so that a turn opened on an
// objective only to be taught counts as having taught it when its reply
// explains. A message that asks for something else has its answer in that,
// however long the reply: a progress report teaches nothing. What was
// reported: a turn opened on an objective to teach, was asked how the route
// stood, and left the objective recorded as taught by a table of statuses.
func ContinuesLesson(query string) bool {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return true
	}
	if len([]rune(trimmed)) > lessonRequestLimit || otherRequest.MatchString(strings.ToLower(trimmed)) {
		return false
	}
	return true
}

// IsTaught reports whether an objective was taught: a turn that opened on it
// as the one to teach ended in a lesson (see RecordTaught).
func IsTaught(progress *LearningProgress, kpID string) bool {
	explained := progress.ExplainedObjectives[kpID]
	if explained == nil {
		return false
	}
	coverage, _ := explained["coverage"].(string)
	return coverage == TaughtCoverage
}

// TaughtCoverage is the coverage a taught objective's record carries.
const TaughtCoverage = "taught"

// RecordTaught keeps that the objective was taught, in the turn that taught
// it. It is the record the gate of a familiar objective reads, so it is
// written once and never rewritten: a second lesson on the same objective
// leaves the first turn's name on it.
func RecordTaught(progress *LearningProgress, kpID, sessionID, turnID string, now float64) {
	progress.EnsureMaps()
	if progress.ExplainedObjectives[kpID] != nil {
		return
	}
	progress.ExplainedObjectives[kpID] = map[string]any{
		"knowledge_point_id": kpID,
		"coverage":           TaughtCoverage,
		"delivery":           map[string]any{"session_id": sessionID, "turn_id": turnID},
	}
	progress.UpdatedAt = now
}
