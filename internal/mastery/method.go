package mastery

// How an objective is taught and checked, by what kind of knowledge it is. The
// dialogues showed one lesson for every objective — its meaning, and an
// example — where a step wants a worked example whose last move is the
// learner's, a concept wants the learner's way set beside the right one, a
// fact wants a short statement and a recall, and a piece of work wants the
// learner's own account of how to meet it: kinds of knowledge are gained in
// different ways, and so are taught and tested differently (the Knowledge-
// Learning-Instruction framework). The engine names the way on the objective
// the tutor works on next; the tutor follows it.

import "strings"

// Method is the way one objective is taught and checked.
type Method struct {
	// Way names it: one of the Way constants.
	Way string
	// Teach is how the tutor teaches it, and Ask how the learner is asked to
	// show it.
	Teach, Ask string
}

// The ways, by kind of knowledge.
const (
	// WayFadedExample is a procedure: a worked example whose last step is the
	// learner's to complete.
	WayFadedExample = "faded_example"
	// WayContrast is a concept: the learner's way beside the right one.
	WayContrast = "contrast"
	// WayRecall is a fact or term: said once, asked again.
	WayRecall = "recall"
	// WayExplain is a piece of work to design: the learner lays out how they
	// would meet it.
	WayExplain = "explain"
	// WayPractice is an objective of a kind the engine does not know.
	WayPractice = "practice"
)

// wayOf is the way an objective of a knowledge type is taught.
func wayOf(knowledgeType string) string {
	switch knowledgeType {
	case string(KnowledgeProcedure):
		return WayFadedExample
	case string(KnowledgeConcept):
		return WayContrast
	case string(KnowledgeMemory):
		return WayRecall
	case string(KnowledgeDesign):
		return WayExplain
	}
	return WayPractice
}

// ways is how each way is taught and asked.
var ways = map[string][2]string{
	WayFadedExample: {
		"Show this step as a worked example: the moves before the last are done in full, and the last is left " +
			"blank for the learner to complete.",
		"One question on this step alone, in numbers or a situation the learner has not seen; when they took a " +
			"wrong way on it, one of the wrong options is theirs.",
	},
	WayContrast: {
		"Set the right way beside the way the learner went, and name the one feature that tells them apart.",
		"Have the learner explain the idea back in their own words, and rule on that with mastery_assess; a " +
			"card may ask for the feature that tells the ways apart, but the explanation is what counts.",
	},
	WayRecall: {
		"State the fact or term in one sentence, with what makes it stick — a pattern, a picture, a mnemonic.",
		"One short recall question; what is due again later is on the review schedule.",
	},
	WayExplain: {
		"Walk through what the piece of work has to meet, on one example of it, and leave the learner's own to them.",
		"Have the learner lay out how they would meet it, and rule on that with mastery_assess.",
	},
	WayPractice: {
		"Say what it means with one example that is not the learner's own problem.",
		"One question on it.",
	},
}

// TeachingMethod is how the objective the tutor works on next is taught and
// checked: by its kind of knowledge, and by where the learner stands on it —
// what their own attempt got wrong, whether this is a first asking, a sitting
// again, or teaching alone — and, on a route cut from a problem whose answer
// they have yet to produce, with that answer left to them. nil when there is
// no such objective.
func TeachingMethod(progress *LearningProgress, step *NextStep) *Method {
	if step == nil {
		return nil
	}
	way := wayOf(step.KnowledgePointType)
	method := &Method{Way: way, Teach: ways[way][0], Ask: ways[way][1]}
	if step.LearnerError != "" {
		method.Teach = "Start from what the learner got wrong on this step (learner_error). " + method.Teach
	}
	switch step.Action {
	case "teach":
		method.Ask = "Nothing: being taught is all this objective asks. Go on to the next one."
	case "probe":
		method.Ask = "Ask first — the learner may already have it: " + lowerFirst(method.Ask) +
			" Teach only what the answer shows is missing."
	case "review":
		method.Teach = "Due again from an earlier sitting, so the question comes first: " + lowerFirst(method.Ask) +
			" Explain only if the answer slips."
		method.Ask = "The question the teaching names, as the review asks it."
	}
	if progress != nil && !progress.AnswerEarned && len(progress.WorkedAnswers) > 0 {
		method.Teach += " The final result of their problem stays with the learner: teach up to the step " +
			"before the last."
	}
	return method
}

// lowerFirst is text with its first letter in lower case.
func lowerFirst(text string) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return text
	}
	return string(append([]rune(strings.ToLower(string(runes[0]))), runes[1:]...))
}

// ToDict is the method as the tutor's status carries it.
func (m *Method) ToDict() map[string]any {
	if m == nil {
		return nil
	}
	return map[string]any{"way": m.Way, "teach": m.Teach, "ask": m.Ask}
}
