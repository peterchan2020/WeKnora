package mastery

// The answer key of a posed question, as the texts that give it away. The key
// is the server's until the learner has answered (see question_card.go), and
// what the tutor writes around the card — the words before the call, the reply
// beside it, a note of progress, a reply to a question asked while it is still
// open — is read for it the way a worked problem's answer is (see
// answer_guard.go). What the dialogues showed was the question designed in the
// tutor's reasoning and its answer written in the words that introduced it.

import "strings"

// answerKeyTexts is every text that states a question's key: its expected
// answer, each accepted one, the body of the option a choice resolves to, and
// every number of two or more digits in any of them — a key naming two
// balances is given away by either. A bare option letter states nothing on
// its own and is left out: it is on every page as something else.
func answerKeyTexts(expected string, accepted []string, options []OptionPair) []string {
	keys := append([]string{expected}, accepted...)
	if len(options) > 0 {
		if label := ResolveAnswer(expected, options); label != "" {
			keys = append(keys, optionBody(options, label))
		}
		// An accepted answer names an option by its body alone: a letter it
		// carries is the model's own, from before the options were shuffled.
		for _, key := range accepted {
			for _, option := range options {
				if squeezed(option.Body) == squeezed(key) {
					keys = append(keys, option.Body)
				}
			}
		}
	}
	var out []string
	seen := make(map[string]bool, len(keys))
	add := func(text string) {
		text = PyStrip(text)
		normalized := normalizeAnswer(text)
		if len(normalized) < 2 || seen[normalized] {
			return
		}
		seen[normalized] = true
		out = append(out, text)
	}
	for _, key := range keys {
		add(key)
		for _, number := range questionDigits.FindAllString(key, -1) {
			if len(strings.ReplaceAll(number, ".", "")) >= guardableDigits {
				add(number)
			}
		}
	}
	return out
}

// QuestionAnswerKeys is the key of a stored question, as the texts that state
// it; none for no question.
func QuestionAnswerKeys(question *PendingQuestion) []string {
	if question == nil {
		return nil
	}
	return answerKeyTexts(question.ExpectedAnswer, question.AcceptedAnswers, question.ChoiceMap())
}

// PosedAnswerKeys is the key of the question a mastery_quiz call posed, read
// off the arguments as the model wrote them. Options that cannot be read
// contribute no option body; the call was refused over them anyway.
func PosedAnswerKeys(args ToolArgs) []string {
	options, err := ReadChoiceOptions(args["options"])
	if err != nil {
		options = nil
	}
	return answerKeyTexts(PyStrip(argText(args, "expected_answer")), nil, options)
}

// PendingAnswerKeys is the key of the question the path holds open, while it
// still awaits the learner's answer: none when nothing is open, and none once
// it is answered — the tutor may then discuss what they wrote. The key of a
// group stays with its leaves (see PendingQuestion.Questions).
func PendingAnswerKeys(tx InteractionTx) []string {
	active := tx.ActiveInteraction()
	if active == nil || len(active.Question.Questions) > 0 ||
		(active.Status != InteractionRegistered && active.Status != InteractionAwaitingInput) {
		return nil
	}
	return QuestionAnswerKeys(active.Question)
}
