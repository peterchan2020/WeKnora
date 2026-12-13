package mastery

// A turn on a route that asks for a question, and ends without one.
//
// The tutor's prompt makes the learner's card the only way a question is
// posed, and a reply that says the card is there and posts none is read by
// how such a reply is worded (see card_announcement.go). What the dialogues
// showed is that the wording does not hold: "A new situation: Ama's
// oranges.", "Here it is now, same step: the intermediate subtraction, new
// situation with Ama's oranges." — the question designed in the reasoning,
// the words that would have introduced it, and no call at all, three turns
// running. The route itself says what the turn owes: its next step is one
// that is worked by asking, and nothing holds a question back. So a turn is
// read against that, whatever its reply calls the question.

// AsksForQuestion reports whether an action of the route's next step is one
// that is worked by asking: a practice question below the gate, a first probe
// of an untouched objective, or a review that is due. Teaching is not, nor an
// assessed explanation, nor a question already posed and waiting for its
// answer.
func AsksForQuestion(action string) bool {
	switch action {
	case "practice", "probe", "review":
		return true
	}
	return false
}

// The line a turn's answer closes with when the route asked for its question
// and the tutor's reply, sent back once for it, still posted no card.
const (
	questionPendingEN = "The next question is not on a card yet. Reply “continue” and it will be sent."
	questionPendingZH = "下一题还没有发到卡片上。回复「继续」，我这就发出来。"
)

// QuestionPendingNotice is that line, in the learner's language.
func QuestionPendingNotice(language string) string {
	return pickText(questionPendingZH, questionPendingEN, language)
}
