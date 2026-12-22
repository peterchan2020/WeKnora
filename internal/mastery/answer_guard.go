package mastery

// The answer a learner has yet to earn. A route cut from a problem knows the
// problem's answer (see OutlineAnalysis), and a tutor that holds it back
// leaves the solving to the learner: what the dialogues showed was the answer
// in the tutor's first reply, in 30 of 40, before anything was taught.

import (
	"encoding/json"
	"regexp"
	"strings"
)

// What two spellings of one answer differ by: spacing, currency signs,
// thousands separators and the wrappers a formula puts around a unit.
var answerNoise = regexp.MustCompile(`[\s$,，]|\\,|\\!|\\text\{[^}]*\}|\\mathrm\{[^}]*\}`)

// numberAnswer is an answer that is a number alone.
var numberAnswer = regexp.MustCompile(`^\d+(?:\.\d+)?$`)

// wholeNumber is a number as written on its own: not part of a longer one,
// and not a digit of another.
var wholeNumber = regexp.MustCompile(`(^|[^\d.])(\d+(?:\.\d+)?)([^\d]|$)`)

// answerLead is what stands before a number where a result is stated: the
// sign of an equality, or a word that says "this is it".
var answerLead = regexp.MustCompile(`(?:\b(?:is|are|was|were|equals?|gives?|makes?|comes to|becomes|needs?|has|have|` +
	`left|remains?|costs?|earns?|answer|total|in all|altogether)\b` +
	`|=|≈|→|是|为|得|一共|总共|等于|就是|即|答案|共|剩下|还有)[^.;。；;]{0,16}$`)

// guardableDigits is how many digits a number alone has to have before it is
// read as the answer where it is written: a single digit is on every page as
// something else.
const guardableDigits = 2

// leadRunes is how far back before a number its lead-in is read.
const leadRunes = 28

// normalizeAnswer is an answer with what two spellings of it differ by taken
// off, in lower case.
func normalizeAnswer(text string) string {
	return strings.ToLower(PyStrip(answerNoise.ReplaceAllString(text, "")))
}

// answerNumber is the number an answer starts with, when it starts with one.
var answerNumber = regexp.MustCompile(`^\d+(?:\.\d+)?`)

// AnswerStated reports whether text states an answer. An answer with
// something beside its number — a unit, a thing counted — is stated wherever
// it is written in full. A number alone is stated only where a result is
// stated: as a whole number, after an equals sign or a word like "is" and
// "answer". A number the text only uses on the way is not by itself the
// answer, and a single digit is never read as one.
func AnswerStated(text, answer string) bool {
	answer = normalizeAnswer(answer)
	if answer == "" {
		return false
	}
	if !numberAnswer.MatchString(answer) {
		return strings.Contains(normalizeAnswer(text), answer)
	}
	return numberStatedAsResult(text, answer)
}

// numberStatedAsResult is whether a number is stated in text as a result: as
// a whole number, after a lead-in that says "this is it". A single digit is
// on every page as something else, and is never read as one.
func numberStatedAsResult(text, number string) bool {
	if len(strings.ReplaceAll(number, ".", "")) < guardableDigits {
		return false
	}
	said := strings.ToLower(strings.NewReplacer("$", "", ",", "", "，", "").Replace(text))
	for _, found := range wholeNumber.FindAllStringSubmatchIndex(said, -1) {
		// The number is the second group; the first is what stands before it.
		if said[found[4]:found[5]] != number {
			continue
		}
		lead := []rune(said[:found[4]])
		if len(lead) > leadRunes {
			lead = lead[len(lead)-leadRunes:]
		}
		if answerLead.MatchString(string(lead)) {
			return true
		}
	}
	return false
}

// StatesAnswer is whether text states any of the answers — in full, as said
// again in other words (answerRestated), or, for one that carries a unit or
// names a thing counted, as its number stated as a result: "= 540" gives away
// "540 eggs" as surely as the words do. The wider reading is for what the
// tutor writes; whether the learner's own message already says an answer is
// read strictly (AnswerStated), so a number their solution passes through on
// the way to a wrong result does not set it free.
func StatesAnswer(text string, answers []string) bool {
	for _, answer := range answers {
		if AnswerStated(text, answer) {
			return true
		}
		if number := answerNumber.FindString(normalizeAnswer(answer)); number != "" &&
			numberStatedAsResult(text, number) {
			return true
		}
		if answerRestated(text, answer) {
			return true
		}
	}
	return false
}

// restatableRunes is how long an answer has to be, normalized, before it can
// be said again in other words: a shorter one is given away only as written.
const restatableRunes = 8

// restatedShare is how much of an answer a sentence has to carry — read in
// pairs of neighbouring characters — to say it again in other words. One
// clause of an answer says it on its own only where it is carried nearly as
// it is written: a clause is too short for its share to mean much.
const (
	restatedShare       = 0.6
	clauseRestatedShare = 0.9
)

// clauseRestatableRunes is how long a clause has to be to be read on its own.
const clauseRestatableRunes = 12

// answerClauses are what an answer's clauses are set off by.
var answerClauses = regexp.MustCompile(`[,，;；。：:！!？?\n（）()「」“”"]`)

// answerRestated is whether text says an answer again in other words: enough
// of the pairs of neighbouring characters of the answer — or of one clause of
// it long enough to say something on its own — are read in the text. What the
// dialogues showed was the option on the learner's card said again beside it
// with a word changed, which reading the option in full caught none of. A
// sentence that only names what the lesson is about carries too little of an
// answer to count.
func answerRestated(text, answer string) bool {
	key := normalizeAnswer(answer)
	if len([]rune(key)) < restatableRunes {
		return false
	}
	said := neighbouringPairs(normalizeAnswer(text))
	if carries(said, neighbouringPairs(key), restatedShare) {
		return true
	}
	for _, clause := range answerClauses.Split(answer, -1) {
		clause = normalizeAnswer(clause)
		if len([]rune(clause)) < clauseRestatableRunes {
			continue
		}
		if carries(said, neighbouringPairs(clause), clauseRestatedShare) {
			return true
		}
	}
	return false
}

// neighbouringPairs is every pair of neighbouring characters of a text.
func neighbouringPairs(text string) map[string]bool {
	runes := []rune(text)
	pairs := make(map[string]bool, len(runes))
	for at := 1; at < len(runes); at++ {
		pairs[string(runes[at-1:at+1])] = true
	}
	return pairs
}

// carries is whether said reads at least share of an answer's pairs.
func carries(said, answer map[string]bool, share float64) bool {
	if len(answer) == 0 {
		return false
	}
	read := 0
	for pair := range answer {
		if said[pair] {
			read++
		}
	}
	return float64(read) >= share*float64(len(answer))
}

// statesNumber is whether a number as written on its own occurs in text.
func statesNumber(text, number string) bool {
	for _, found := range wholeNumber.FindAllStringSubmatchIndex(text, -1) {
		if text[found[4]:found[5]] == number {
			return true
		}
	}
	return false
}

// answersAgree is whether two spellings say the same result: the same text,
// or the same number where one of them is a number alone — an answer key
// beside the answer a route holds back.
func answersAgree(a, b string) bool {
	one, other := normalizeAnswer(a), normalizeAnswer(b)
	switch {
	case one == "" || other == "":
		return false
	case one == other,
		numberAnswer.MatchString(one) && statesNumber(other, one),
		numberAnswer.MatchString(other) && statesNumber(one, other):
		return true
	}
	return false
}

// ── the answers a route holds back ──────────────────────────────────────────

// KeepWorkedAnswers records on a route cut from a problem what its analysis
// learned of the problem and of the learner's own try at it (see
// OutlineAnalysis). The answer is the tutor's to hold back until the learner
// has it themselves — and they already do when the solution they brought was
// right, or when their message already says the answer: nothing they wrote
// can be held back from them. goal is that message.
func KeepWorkedAnswers(progress *LearningProgress, goal string, analysis *OutlineAnalysis) {
	if analysis == nil {
		return
	}
	progress.LearnerAttempt = analysis.LearnerAttempt
	progress.AnswerEarned = analysis.LearnerAttempt == AttemptCorrect
	progress.WorkedAnswers = nil
	answer := PyStrip(analysis.WorkedAnswer)
	if answer == "" || normalizeAnswer(answer) == "" || len([]rune(answer)) > analysisAnswerRunes {
		return
	}
	progress.WorkedAnswers = []string{answer}
	if AnswerStated(goal, answer) {
		progress.AnswerEarned = true
	}
}

// UnearnedAnswers is the answers of the route's problems the learner has yet
// to produce themselves, as a turn opens: none once they have — the solution
// they brought was right, or a question keyed to the answer was answered
// right — and none on a route cut from no problem.
func UnearnedAnswers(tx InteractionTx) []string {
	progress := tx.Progress()
	if progress.AnswerEarned || len(progress.WorkedAnswers) == 0 {
		return nil
	}
	for _, attempt := range progress.QuizAttempts {
		if !attempt.IsCorrect || attempt.Voided {
			continue
		}
		interaction := tx.GetInteraction(attempt.QuestionID)
		if interaction == nil || interaction.Question == nil {
			continue
		}
		keys := append([]string{interaction.Question.ExpectedAnswer}, interaction.Question.AcceptedAnswers...)
		for _, key := range keys {
			for _, answer := range progress.WorkedAnswers {
				if answersAgree(key, answer) {
					return nil
				}
			}
		}
	}
	return progress.WorkedAnswers
}

// WithoutAnswer is the reply without what states one of the answers: every
// sentence that states one, and every quoted line that does — the material's
// solution is the answer as much as the tutor's own words are. What else the
// reply says stays where it stood. "", when the answer is all it said.
func WithoutAnswer(text string, answers []string) string {
	return withoutStated(text, answers, func(said, answer string) bool {
		return StatesAnswer(said, []string{answer})
	})
}

// withoutStated is WithoutAnswer for any reading of what it is to state an
// answer: states is asked of each sentence (and each quoted line) and of each
// answer in turn, so that a reading which knows more of an answer than its
// words — the numbers a key names — reads the same text.
func withoutStated(text string, answers []string, states func(said, answer string) bool) string {
	said := PyStrip(text)
	if !statesAny(said, answers, states) {
		return said
	}
	dropped := make([]bool, len(said))
	drop := func(from, to int) {
		for at := max(from, 0); at < min(to, len(dropped)); at++ {
			dropped[at] = true
		}
	}
	for at := 0; at < len(said); {
		end := at + strings.IndexByte(said[at:], '\n') + 1
		if end <= at {
			end = len(said)
		}
		if strings.HasPrefix(strings.TrimSpace(said[at:end]), ">") && statesAny(said[at:end], answers, states) {
			drop(at, end)
		}
		at = end
	}
	// A sentence is read where it lies in the tutor's own words — a quoted
	// line is no sentence of theirs, and was read line by line above.
	body := ownWords(said)
	for _, unit := range sentences(said) {
		if statesAny(body[unit.start:unit.end], answers, states) {
			drop(unit.start, unit.end)
		}
	}
	// The reply is put back line by line. A line that said only the answer
	// leaves a blank one where it stood, so the paragraphs around it stay
	// apart; a line left with its list mark or its table bar alone says the
	// same nothing.
	var kept []string
	for at := 0; at < len(said); {
		end := at + strings.IndexByte(said[at:], '\n') + 1
		if end <= at {
			end = len(said)
		}
		line := []byte(said[at:end])
		spoken := false
		for index := range line {
			if dropped[at+index] {
				line[index] = ' '
			} else if line[index] != ' ' && line[index] != '\t' && line[index] != '\r' && line[index] != '\n' {
				spoken = true
			}
		}
		text := strings.TrimSpace(string(line))
		if text == "" || strings.Trim(text, "-*+>0123456789.| #") == "" {
			spoken = false
		}
		if spoken {
			kept = append(kept, answerGap.ReplaceAllString(strings.TrimRight(string(line), " \t\r\n"), "$1 "))
		} else if len(kept) > 0 && kept[len(kept)-1] != "" {
			kept = append(kept, "")
		}
		at = end
	}
	return PyStrip(strings.Join(kept, "\n"))
}

// answerGap is the blank a dropped sentence leaves in the middle of a line,
// where the words around it were on the same line.
var answerGap = regexp.MustCompile(`(\S)[ \t]{3,}`)

// statesAny reports whether said states any of the answers under the reading
// states takes.
func statesAny(said string, answers []string, states func(said, answer string) bool) bool {
	for _, answer := range answers {
		if states(said, answer) {
			return true
		}
	}
	return false
}

// answerHeldLines are what a reply that said nothing but the answer is
// replaced with, in the two languages the prompt pack is written in.
const (
	answerHeldEN = "I'll leave the last step to you: work it through with what we just covered, and tell me " +
		"what you get."
	answerHeldZH = "最后一步留给你自己算：用刚才讲的方法做一遍，把你得到的结果告诉我。"
)

// AnswerHeldLine is that line, in the learner's language.
func AnswerHeldLine(language string) string {
	return pickText(answerHeldZH, answerHeldEN, language)
}

// AnswerLeakNotice is what a round is sent back with when its reply states an
// answer the learner has yet to earn.
func AnswerLeakNotice(answer string) string {
	message, _ := json.Marshal("Your reply gives away the final answer of the learner's problem — " + answer +
		" — before they have worked it out themselves. Rewrite the whole reply without it: do not state or " +
		"hint at that result, and do not quote the line of the material that holds it. Teach the step that " +
		"went wrong instead — on this problem up to the step before the last, or on an example with other " +
		"numbers — and leave the last step and the result to the learner. A question that is due goes on " +
		"its card, for the learner to answer there.")
	return "<runtime_event>\n" +
		"{\"source\":\"runtime\",\"type\":\"answer_stated\",\"message\":" + string(message) + "}\n</runtime_event>"
}

// ── the question asked twice ────────────────────────────────────────────────

// questionDigits is every number of a question, which a new situation changes.
var questionDigits = regexp.MustCompile(`\d+(?:\.\d+)?`)

// questionWidths are the full-width forms a question may be written with.
var questionWidths = strings.NewReplacer("？", "?", "，", ",", "。", ".", "：", ":", "（", "(", "）", ")",
	"＝", "=", "＋", "+", "－", "-", "×", "x", "÷", "/", "％", "%", "　", " ",
	"０", "0", "１", "1", "２", "2", "３", "3", "４", "4", "５", "5", "６", "6", "７", "7", "８", "8", "９", "9")

// questionShape is a question with what a new situation changes taken off:
// its numbers, the spacing, the case and the width of its marks.
func questionShape(text string) string {
	shaped := strings.ToLower(questionWidths.Replace(PyStrip(text)))
	shaped = questionDigits.ReplaceAllString(shaped, "#")
	return strings.Join(strings.Fields(shaped), " ")
}

// SameQuestion reports whether two questions ask the same thing in the same
// situation: they differ at most in numbers' values, spacing, case or
// full-width marks. A blank question is the same as none.
func SameQuestion(asked, next string) bool {
	shape := questionShape(next)
	return shape != "" && shape == questionShape(asked)
}

// RepeatedQuestionRefusal is the result of a mastery_quiz call whose question
// is the one the objective was asked before.
func RepeatedQuestionRefusal(kp *KnowledgePoint, asked string) string {
	name := ""
	if kp != nil {
		name = kp.Name
	}
	return "The question was NOT posed: it is the one this objective was already asked — \"" +
		clampRunes(PyStrip(asked), 80) + "\". Pose it again in a new situation — other numbers, another case " +
		"or another wording — so that it still asks for " + name + ", and call mastery_quiz again with the " +
		"same knowledge_point_id."
}
