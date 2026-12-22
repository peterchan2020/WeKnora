package mastery

// A reply sent from a question's card, written on the question it names. What
// the dialogues showed: a learner who wrote the right balances and the reason
// for them on a choice card, the tutor agreeing, and the card saying the
// answer could not be submitted — their words named two of the letters the
// options happened to carry, and nothing on the card let them say which one
// they meant. So a choice is answered by the option the learner confirms, the
// words beside it are their reason, and a reply that names no single option
// is sent back to the card to be confirmed — never graded, never guessed.

import "errors"

// CardReplyRejection is why a card's reply was not written on its question.
// Reason is one of the Rejection constants (see turn.go).
type CardReplyRejection struct {
	Reason string
}

func (e *CardReplyRejection) Error() string {
	return RejectionMessage(e.Reason)
}

// AsCardReplyRejection is the reason of the error when it is a card reply's
// rejection, "" otherwise.
func AsCardReplyRejection(err error) string {
	var rejected *CardReplyRejection
	if errors.As(err, &rejected) {
		return rejected.Reason
	}
	return ""
}

// CommitCardReply writes the reply a card sent on the question it named, in
// the unit of work the question was read in: a card answered twice, or a
// question completed since the card was shown, is caught where the reply
// would have been written rather than on a snapshot taken before it. text is
// the learner's words and choiceLabel the option they confirmed, "" for none.
//
// The question is read by its interaction, or — for a record kept before
// interactions were — as the path's pending question; a reply to a question
// that is neither is rejected as stale. What the reply names as its answer is
// cardReplyText's to say. What is written is what RecordQuestionAnswer keeps:
// the question still waiting is answered, a ruling that was not final is
// revised, and a completed question is left as it is for the ruling to say:
// the same reply again is the verdict it already has, and a different one is
// a card that was completed (see mastery_tutor.go).
func CommitCardReply(tx InteractionTx, questionID, text, choiceLabel, sessionID, turnID string) error {
	interaction := tx.GetInteraction(questionID)
	question := (*PendingQuestion)(nil)
	if interaction != nil {
		question = interaction.Question
	} else {
		pending := tx.Progress().PendingQuestion
		if pending == nil || pending.QuestionID != questionID {
			return &CardReplyRejection{Reason: RejectionStaleCard}
		}
		question = pending
	}
	answer, rejected := cardReplyText(question, text, choiceLabel)
	if rejected != "" {
		return &CardReplyRejection{Reason: rejected}
	}
	_, err := RecordQuestionAnswer(tx, answer, questionID, sessionID, turnID)
	return err
}

// cardReplyText is the answer a reply names on its question. On a choice the
// option the learner confirmed is the answer — it has to be one the question
// offers — and the words are left for the tutor as their reason. A choice
// answered in words alone is taken only where the words are the option by the
// card's own reading (an explicit letter, the option's full text); words that
// name no single option are sent back for the learner to confirm one. A
// question with no options takes the words. The second value is why the reply
// is sent back, "" once it names an answer.
func cardReplyText(question *PendingQuestion, text, choiceLabel string) (string, string) {
	if question.QuestionType != "choice" || len(question.ChoiceMap()) == 0 {
		return text, ""
	}
	if choiceLabel != "" {
		// The label as the card spells it: a lower-case tap is the same option.
		choiceLabel = PyUpper(PyStrip(choiceLabel))
		if !hasLabel(question.ChoiceMap(), choiceLabel) {
			return "", RejectionInvalidChoice
		}
		return choiceLabel, ""
	}
	if unresolvedChoiceReply(question, text) {
		return "", RejectionChoiceConfirmationRequired
	}
	return text, ""
}
