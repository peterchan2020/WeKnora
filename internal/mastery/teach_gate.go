package mastery

// When a question on an objective has to wait for the tutor to teach it.
//
// The gate decides what is mastered and what comes next; it never said that a
// question comes after teaching. DeepTutor's tutor reads that off the learner
// profile, which this build does not mount: the profile's default probes an
// untouched objective before teaching it, and only a mastery_profile call —
// made by the tutor when the learner asks — turns that into teach-first. With
// nothing to make that call, every objective opened on a question, and one the
// learner had just missed opened on another.

import (
	"regexp"
	"unicode"
)

// The teaching strategies a path's learner profile records.
const (
	StrategyProbeFirst = "probe_first"
	StrategyTeachFirst = "teach_first"
)

// Why an objective is one a question has to wait for.
const (
	// TeachUntouched is an objective the learner has not been taught, on a
	// route that teaches before it quizzes.
	TeachUntouched = "They have not been taught this objective yet, and this route is taught before it is quizzed"
	// TeachMissed is an objective whose last answer was not right.
	TeachMissed = "Their last answer on it was not right"
	// TeachUnexplained is a concept or design objective whose explanation did
	// not pass.
	TeachUnexplained = "Their own explanation of it did not pass"
)

// teachFirstGoal matches a goal that asks to be taught: taken through
// something, shown how, read to.
var teachFirstGoal = regexp.MustCompile(`(?i)教我|带我|领我|陪我校|给我讲|讲一讲|讲讲|讲解|导读|精读|领读|` +
	`逐段|逐章|逐节|逐篇|翻译|先讲|先教|别考我|不要考我|不用考我|` +
	`\bteach me\b|\bwalk me through\b|\bexplain\b|\bread (it|this|that|through) (to|with) me\b|` +
	`\bguided reading\b|\btranslate\b|\bdon'?t quiz me\b`)

// testFirstGoal matches a goal that asks to be tested, or to go over what the
// learner already studied.
var testFirstGoal = regexp.MustCompile(`(?i)考考我|考我|测测我|测试我|测一测我|检验(一下)?(自己|我)|` +
	`检查(一下)?自己|摸底|自测|复习|抽查|来考|出题考|` +
	`\bquiz me\b|\btest me\b|\bexamine me\b|\bexam me\b|\bassess me\b|\bdrill me\b|` +
	`\breview\b|\brevise\b|\bpractice questions\b`)

// StrategyForGoal is the strategy a route is designed with. Nobody is asked
// how they want to be taught, so it is read off what they wrote: a learner who
// asks to be tested or to review is probed first, as the diagnostic default has
// it; anyone else is taught before any question — "teach me" is what a goal
// says, far more often than "test me".
func StrategyForGoal(goal string) string {
	if testFirstGoal.MatchString(goal) && !teachFirstGoal.MatchString(goal) {
		return StrategyProbeFirst
	}
	return StrategyTeachFirst
}

// SetTeachingStrategyFrom records on the path how its learner asked to be
// taught, read off text by StrategyForGoal.
func (p *LearningProgress) SetTeachingStrategyFrom(text string) {
	if p.LearnerProfile == nil {
		p.LearnerProfile = NewLearnerProfile()
	}
	p.LearnerProfile.TeachingStrategy = StrategyForGoal(text)
}

// TeachesFirst reports whether untouched objectives of the path are taught
// before any question on them.
func TeachesFirst(progress *LearningProgress) bool {
	return progress.LearnerProfile != nil &&
		progress.LearnerProfile.TeachingStrategy == StrategyTeachFirst
}

// TeachBeforeQuestion lists, by objective id, the objectives a question has
// to wait for the tutor to teach — each with why. An objective the learner has
// not been taught on a teach-first route is one, and so is one they have just
// missed, whatever the route's strategy: a question asked again over an
// unexplained gap is how a learner is quizzed on what nobody taught them. An
// objective that was answered right, or is mastered, waits for nothing.
func TeachBeforeQuestion(progress *LearningProgress) map[string]string {
	latest := map[string]*QuizAttempt{}
	for _, attempt := range progress.QuizAttempts {
		if attempt == nil || attempt.Voided {
			continue
		}
		latest[attempt.KnowledgePointID] = attempt
	}
	teachFirst := TeachesFirst(progress)
	waiting := map[string]string{}
	for _, module := range progress.Modules {
		for _, kp := range module.KnowledgePoints {
			// Nothing is asked on an objective that is not examined, so there
			// is no question on it to hold back for teaching.
			if kp == nil || !kp.IsExamined() || IsMastered(progress, kp) {
				continue
			}
			attempt, answered := latest[kp.ID]
			passed, explained := progress.QualitativeMastery[kp.ID]
			switch {
			case answered && !attempt.IsCorrect:
				waiting[kp.ID] = TeachMissed
			case explained && !passed:
				waiting[kp.ID] = TeachUnexplained
			case !answered && !explained && teachFirst:
				waiting[kp.ID] = TeachUntouched
			}
		}
	}
	return waiting
}

// TeachFirstRefusal is the result of a mastery_quiz call the engine puts back.
// reason is why the objective waits (TeachUntouched, TeachMissed or
// TeachUnexplained).
func TeachFirstRefusal(reason string) string {
	return "The question was NOT posed: " + reason + ", and nothing in this reply teaches it. " +
		"Only the text of a reply that poses the question beside nothing else reaches the learner as " +
		"its answer — text sent with other tool calls is a preamble. Read the passage the objective " +
		"is about and write the explanation first, then call mastery_quiz again after it in the same " +
		"reply, or end the turn with the explanation alone. Teaching alone never marks it mastered: " +
		"the check still goes through the gate."
}

// TeachingFloor is how much a reply has to explain before a question beside it
// is taught-first rather than quiz-first: about a sentence and a half of
// Chinese, or thirty words of English.
const TeachingFloor = 45

// Teaches reports whether text explains enough to stand as the teaching a
// question follows.
func Teaches(text string) bool {
	return TeachingUnits(text) >= TeachingFloor
}

// TeachingUnits measures how much text explains: an ideograph, kana or hangul
// syllable counts for one, a letter or digit of an alphabet for a quarter, and
// nothing else counts — not whitespace, punctuation, markdown, or the digits of
// a formula.
func TeachingUnits(text string) float64 {
	units := 0.0
	for _, r := range text {
		switch {
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
			units++
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			units += 0.25
		}
	}
	return units
}
