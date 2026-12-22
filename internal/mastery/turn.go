package mastery

/*
Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/capabilities/mastery/loop.py (MasteryLoopCapability's
skip and grade seeds, and the stale-card seed) and the stale-card replay check
of deeptutor/services/session/turns/learning_adapter.py
(_is_mismatched_card_replay). The snapshot header is
deeptutor/capabilities/mastery/history.py's.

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

// A card answer is graded when the turn starts, so by the time the tutor reads
// anything the gate has ruled and the learner can already see the verdict on
// their card. Without the seeds below the tutor would open the turn looking at
// a bare "C" with no open question to match it to — and the engine would have
// nothing left to grade, since it is already done. So the ruling is stated as
// fact, and what is left for the tutor is the part only it can do: say what
// this attempt shows and carry on.

// SnapshotHeader is the first line of the per-turn mastery_status snapshot;
// its JSON payload follows. How to read the snapshot is stated once in the
// tutor's system prompt (see StatusGuide); the snapshot itself carries only
// this turn's state.
const SnapshotHeader = "[Current-turn mastery_status snapshot]\n"

// SkipSeed states that the learner's declined question is already gone, and
// that its objective went with it.
// Without it the tutor reads "let's skip this question" and reaches for
// mastery_skip_question — which then finds nothing open — or, not knowing the
// question is gone, poses it again. And told only to continue from
// mastery_status.next, it read the objective the gate still held as the one
// to examine, and asked a second question where the learner had just declined
// the first: so the seed says the objective is left for later, too.
const SkipSeed = "[Mastery] The learner declined the open question and the engine has " +
	"already dropped it — do not call mastery_skip_question, and do not " +
	"pose that same question again. Nothing was graded and no mastery " +
	"credit was given, so the objective's gate is exactly where it was. " +
	"Its objective is left for later, or a review of it put off: do not " +
	"pose another question on that objective now. Answer whatever they " +
	"asked, then continue with the next objective from mastery_status.next."

// StaleCardSeed explains a reply that was rejected because the card it answered
// was already completed, without attributing a historical grade to it.
const StaleCardSeed = "[Mastery] The learner replied to a card that was already completed. " +
	"This reply was rejected, NOT graded. Explain that the card is stale, " +
	"not that this answer is incorrect. Preserve the earlier attempt. " +
	"Do not call mastery_grade or mastery_assess for this reply, apply it " +
	"to another pending question, or treat it as new evidence. Offer a " +
	"new practice question through the normal mastery_quiz workflow " +
	"if the learner wants another attempt; never overwrite the old one."

// StaleCardRejection is what the card is told when its reply is rejected: the
// question was already completed.
const StaleCardRejection = "This question was already completed. This reply was not graded; " +
	"request a new practice question."

// UnsubmittedAnswerRejection is what the card is told when its answers could
// not be submitted at all.
const UnsubmittedAnswerRejection = "These answers could not be submitted. Please review or retry."

// Why a card's reply was not graded, as the card reads it. A rejection is not
// a verdict: nothing reached the gate, the attempt count and mastery stand as
// they were, and the card is left answerable. The reason says what the learner
// can do about it, and whether trying again is theirs to do.
const (
	// RejectionStaleCard: the question was completed before this reply came.
	RejectionStaleCard = "stale_card"
	// RejectionChoiceConfirmationRequired: a choice question was answered in
	// words that name no single option. Nothing is graded and nothing is
	// inferred — an account named A is not option A. The learner confirms an
	// option on the same card, their words kept beside it.
	RejectionChoiceConfirmationRequired = "choice_confirmation_required"
	// RejectionInvalidChoice: the option the learner confirmed is not one the
	// question offers — a card read on another revision of the question.
	RejectionInvalidChoice = "invalid_choice"
	// RejectionSaveFailed: the reply could not be written on the question.
	// Nothing was graded; the same reply may be sent again.
	RejectionSaveFailed = "save_failed"
	// RejectionGradeUnavailable: the reply was written on the question but
	// could not be ruled on — the judge was unreachable. Nothing is graded;
	// the same reply may be sent again.
	RejectionGradeUnavailable = "grade_unavailable"
)

// RejectionMessage is what the card is told of a rejection by its reason.
func RejectionMessage(reason string) string {
	switch reason {
	case RejectionStaleCard:
		return StaleCardRejection
	case RejectionChoiceConfirmationRequired:
		return "These words name no single option, so nothing was graded. " +
			"Confirm the option you choose on this card; what you wrote stays as your reason."
	case RejectionInvalidChoice:
		return "The option confirmed is not one this question offers, so nothing was graded. " +
			"Pick one of the options shown."
	case RejectionSaveFailed:
		return "These answers could not be saved, so nothing was graded. Please try again."
	case RejectionGradeUnavailable:
		return "These answers were saved but could not be graded just now. Please try again."
	}
	return UnsubmittedAnswerRejection
}

// RejectionSeed is what the tutor is told of a reply its card rejected, by the
// rejection's reason: empty for a stale card, which has its own seed
// (StaleCardSeed), and for a reason it does not know. What is left for the
// tutor is the same in each: the reply was no answer, the card is still open
// on the learner's screen and asking for one — said to the tutor plainly, for
// a tutor told only to stay quiet about the question took it for missing and
// asked the learner to answer in chat — and no verdict may be spoken over it.
func RejectionSeed(reason string) string {
	switch reason {
	case RejectionChoiceConfirmationRequired:
		return "[Mastery] The learner wrote on their answer card, but their words name no " +
			"single option of the choice question, so NOTHING was graded and no attempt was " +
			"counted. The card is still open on their screen with its question and options, " +
			"asking them to confirm an option; their words stay on it as their reason. Say " +
			"in a sentence that what they wrote named no option and that they tap the option " +
			"they mean on the card. Do not call mastery_grade or mastery_quiz for this reply, " +
			"do not pose the question again, do not say the card is missing or ask them to " +
			"answer in chat, and do not state or hint at the correct option. If they asked " +
			"something, answer it with a hint at most, and briefly."
	case RejectionInvalidChoice:
		return "[Mastery] The learner confirmed an option their card does not offer, so " +
			"NOTHING was graded and no attempt was counted. The card is still open on their " +
			"screen, asking them to pick one of its options; say so in a sentence. Do not " +
			"call mastery_grade or mastery_quiz for this reply, and do not state or hint at " +
			"the correct option."
	case RejectionSaveFailed:
		return "[Mastery] The learner answered on their card, but the answer could not be " +
			"recorded, so NOTHING was graded and no attempt was counted. The card is still " +
			"open on their screen, asking them to send the answer again; say so in a " +
			"sentence. Do not call mastery_grade or mastery_quiz for this reply, and do not " +
			"state or hint at the answer."
	case RejectionGradeUnavailable:
		return "[Mastery] The learner answered on their card; the answer is recorded, but the " +
			"engine could not rule on it just now, so NOTHING is graded and no attempt is " +
			"counted. The question is still open: call mastery_grade now to have the judge " +
			"rule on it. If that fails too, tell the learner the answer could not be graded " +
			"and ask them to send it again on the card. Do not state or hint at the answer."
	}
	return ""
}

// ReplayedGradeSeed is what the tutor is told, beside the ruling it already
// had, when the card's reply was one the engine had ruled on before — a
// second tab, a double tap, a retry after a timeout: the ruling the card
// shows is the one it already had, and nothing was graded this time. Without
// it the tutor reads the stored verdict as a fresh one and teaches the
// question again.
func ReplayedGradeSeed(grade map[string]any) string {
	result, _ := grade["result"].(map[string]any)
	seed := "[Mastery] This reply was sent again after the engine had already ruled on it — a second " +
		"tab, a double tap or a retry — so NOTHING was graded this time and no attempt was counted: " +
		"the ruling above is the one their card already showed (" + seedVerdict(result, grade) + "). " +
		"Say in a sentence that the card was already answered and that the result they have is the " +
		"one that counts. Do not teach this question again and do not pose it again; if a question " +
		"is already open on their card, leave it."
	if result["verification_required"] == true {
		seed += " " + VerificationSeed(asString(result["verification_reason"]), asString(result["reasoning_feedback"]))
	}
	return seed
}

// RationaleSeed is what the tutor is told of the reason the learner gave with
// a confirmed choice: their own words, which the card keeps beside the pick.
// Empty for no reason.
func RationaleSeed(rationale string) string {
	rationale = PyStrip(rationale)
	if rationale == "" {
		return ""
	}
	return "The learner confirmed this option on the card and wrote, in their own words: \"" +
		clampRunes(rationale, 2000) + "\". Their reason was not graded: say whether it holds " +
		"before you go on."
}

// GradeSeed is what the tutor is told about the answer the engine graded
// before it was asked anything. grade is mastery_grade's payload (see
// GradeToolPayload).
func GradeSeed(grade map[string]any) string {
	result, _ := grade["result"].(map[string]any)
	if result == nil {
		result = map[string]any{}
	}
	outcome := seedVerdict(result, grade)
	learnerAnswer := PyStrip(pyStr(result["learner_answer"]))
	learnerBody := PyStrip(pyStr(result["learner_body"]))
	picked := learnerAnswer
	if learnerBody != "" {
		picked = learnerAnswer + ": " + learnerBody
	}
	first := "[Mastery] The learner answered the open question on its card and the " +
		"engine reports: " + outcome
	if picked != "" {
		first += " (they answered \"" + picked + "\")"
	}
	lines := []string{first + ".", pyStr(result["feedback"])}
	if unfinal, ok := result["final"]; (ok && unfinal == false) || outcome == "ungraded" {
		lines = append(lines, "This is not a final grade and created no mastery penalty. "+
			"Ask for the needed clarification, preserve the same question, and assess an "+
			"explicit revised learner answer. Do not infer a wrong answer or replace this "+
			"question automatically.")
		return joinSeed(lines)
	}
	lines = append(lines, "The engine already graded this reply; do not call mastery_grade. "+
		"The card shows the saved final result. Do not repeat the answer key or grade this "+
		"reply again.")
	if result["verification_required"] == true {
		// The answer was right and its score stands, but the gate stays shut
		// until an independent right answer clears it (see verification.go).
		lines = append(lines, VerificationSeed(asString(result["verification_reason"]),
			asString(result["reasoning_feedback"])))
	}
	if grade["mastered"] == true {
		lines = append(lines, "This cleared the objective's gate. Say what the attempt showed, "+
			"then continue with mastery_status.next.")
	} else {
		lines = append(lines, "The gate is not cleared yet. Say what the attempt showed, teach "+
			"the gap if there is one, and pose the next question with mastery_quiz when you "+
			"are ready — that call ends the turn, so put it last.")
	}
	return joinSeed(lines)
}

// seedVerdict is a grade result's verdict: its own result where it names
// one, else what its correctness says, else ungraded.
func seedVerdict(result, grade map[string]any) string {
	if typed, ok := result["result"].(string); ok &&
		containsString([]string{"correct", "partial", "incorrect", "ungraded"}, typed) {
		return typed
	}
	correct, ok := result["is_correct"].(bool)
	if !ok {
		correct, ok = grade["is_correct"].(bool)
	}
	if !ok {
		return "ungraded"
	}
	if correct {
		return "correct"
	}
	return "incorrect"
}

func joinSeed(lines []string) string {
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if line != "" {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// MismatchedCardReplay reports whether a grade that came back as a replay —
// the question was already ruled on — does not assess this submission: the
// card the learner answered was completed by an earlier attempt or by another
// conversation. The actual receipt is compared, not a snapshot taken before
// grading, so another conversation completing the question cannot slip past.
// A choice is compared through the question's own options, so the same pick in
// another readable form is the same answer.
func MismatchedCardReplay(grade map[string]any, question *PendingQuestion, submission string) bool {
	result, _ := grade["result"].(map[string]any)
	if grade["replayed"] != true || result == nil || result["results"] != nil ||
		result["final"] == false {
		return false
	}
	current := PyStrip(submission)
	previous := PyStrip(pyStr(result["learner_answer"]))
	if current == previous {
		return false
	}
	if question != nil && question.QuestionType == "choice" {
		options := question.ChoiceMap()
		if IsReadableChoiceAnswer(current, options) {
			resolved := ResolveChoiceSubmission(current, options)
			return resolved == "" || resolved != ResolveChoiceSubmission(previous, options)
		}
	}
	return true
}

// OpeningSeed is the seed of a turn's opening: a rejected stale card, else the
// skip and the grade the engine made. Empty when the turn opened with neither.
func OpeningSeed(staleCard bool, skipped bool, grade map[string]any) string {
	switch {
	case staleCard:
		return StaleCardSeed
	case skipped && grade != nil:
		return SkipSeed + "\n\n" + GradeSeed(grade)
	case skipped:
		return SkipSeed
	case grade != nil:
		return GradeSeed(grade)
	}
	return ""
}
