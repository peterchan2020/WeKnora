package mastery

/*
Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/capabilities/mastery/tools.py — what each of the tutor's
tools does once its arguments are read (MasteryStatusTool, MasteryQuizTool,
MasteryGradeTool, MasteryAssessTool, MasterySkipQuestionTool,
MasteryDeferObjectiveTool) and _shuffle_choice_options.

This build mounts the study mode only, and one question per card: question
groups and visual tasks are refused rather than registered, the review-mode
refusals never apply, there is no lesson packet to report a coverage gap, and
the auxiliary question bank upstream syncs every attempt to does not exist.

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

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ── what a tool has to say ──────────────────────────────────────────────────

// ToolOutcome is one mastery tool's result, as upstream's tools return one:
// whether it did what was asked, the text the model reads, and — for the
// tools a card is drawn from — the payload, under the tool's name. A
// structured result's text is that structure as JSON.
type ToolOutcome struct {
	Success  bool
	Content  string
	Metadata map[string]any
	// AssessmentOutcome is what a mastery_assess call came to, in the terms
	// DeepTutor's _assessment_outcome callback reports them; empty for every
	// other tool and for an assessment that was refused before any explanation
	// was submitted. See notices.go.
	AssessmentOutcome string
	// Rejection is why a mastery_grade call ruled on nothing, as a card's
	// reply reads it (see RejectionStaleCard): the question it named is no
	// longer the one open. Empty for every other outcome.
	Rejection string
}

// ToolArgs are a tool call's arguments as the model wrote them, plus what the
// turn adds under a leading underscore: _session_id, _turn_id and the turn's
// own user message, _learner_message.
type ToolArgs = map[string]any

// ToolSource is what posing a question needs from outside the path.
type ToolSource struct {
	// NewQuestionID is the id a new question takes.
	NewQuestionID func() string
	// Randbelow is one uniform draw below n: the shuffle that keeps the
	// right answer off one label.
	Randbelow func(n int) int
}

// toolFailure is a tool that did nothing: the text says why, and no card is
// drawn from it.
func toolFailure(content string) *ToolOutcome {
	return &ToolOutcome{Content: content}
}

// toolJSONText is a payload as JSON with its characters as they are.
func toolJSONText(payload map[string]any) string {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return ""
	}
	return strings.TrimSuffix(text.String(), "\n")
}

// argText is a string argument as the upstream tools read one: str(value or
// "") — absent, null, empty and false all read as "".
func argText(args ToolArgs, key string) string {
	return pyStr(args[key])
}

// argIsText is a string argument as Python's isinstance(x, str) tells it.
func argIsText(args ToolArgs, key string) (string, bool) {
	text, ok := args[key].(string)
	return text, ok
}

// argIsSet reports an argument the call carried with a value, as the upstream
// `kwargs.get(field) is not None` does.
func argIsSet(args ToolArgs, key string) bool {
	return args[key] != nil
}

// lifecycleFailure is a refused unit of work as the tool result it is: the
// engine's own message, and nothing done. Every lifecycle error counts, as
// upstream's MasteryInteractionError does with its subclasses.
func lifecycleFailure(err error) (*ToolOutcome, bool) {
	var (
		lifecycle *InteractionError
		pending   *NoPendingInteractionError
		stale     *StaleInteractionError
	)
	switch {
	case errors.As(err, &pending), errors.As(err, &stale):
		// Nothing is open under that name: a reply sent from a card is told
		// so by its reason (see CommitCardReply and turn.go).
		return &ToolOutcome{Content: err.Error(), Rejection: RejectionStaleCard}, true
	case errors.As(err, &lifecycle):
		return &ToolOutcome{Content: err.Error(), Rejection: lifecycle.Rejection}, true
	}
	return nil, false
}

// ── mastery_status ──────────────────────────────────────────────────────────

// StatusTool is mastery_status: the full map — the next objective, every
// objective's stage and the open question — or, narrowed, the working brief.
func StatusTool(store SemanticStore, identity StatusIdentity, options StatusOptions,
) (*ToolOutcome, error) {
	var payload map[string]any
	if err := store.Mutate(func(tx InteractionTx) error {
		payload = StatusPayload(tx.Progress(), identity, tx.ActiveInteraction(), options)
		return nil
	}); err != nil {
		return nil, err
	}
	return &ToolOutcome{
		Success:  true,
		Content:  toolJSONText(payload),
		Metadata: map[string]any{"mastery_status": payload},
	}, nil
}

// ── mastery_quiz ────────────────────────────────────────────────────────────

// QuestionCardKey is where a posed question's card travels in a mastery_quiz
// result, beside the tool's own payload.
const QuestionCardKey = "mastery_question"

// quizContractFields are the arguments a new question or a replacement is
// made of: a resume carries none of them.
var quizContractFields = []string{
	"knowledge_point_id", "question", "expected_answer", "question_type", "options",
	"explanation", "difficulty", "visual", "questions", "replace_question_id",
	"replacement_request",
}

// QuizTool is mastery_quiz: one question is built from the call, registered
// with its answer key server-side, and put in front of the learner on its
// card. The engine holds one open question per path, so a call while one is
// open re-presents that same card and poses nothing. Posing a question ends
// the turn — that is the caller's to do once this returns.
func QuizTool(store SemanticStore, args ToolArgs, source ToolSource) (*ToolOutcome, error) {
	sessionID, turnID := argText(args, "_session_id"), argText(args, "_turn_id")
	action := PyStrip(argText(args, "pending_action"))
	if action == "" {
		action = PendingRetain
	}
	// A blank optional id is absent; a real one still requires the resume
	// action. Model adapters include blank optional strings in their calls.
	resumeID := strings.TrimSpace(argText(args, "resume_question_id"))
	if action == PendingResume {
		if resumeID == "" || anyArgSet(args, quizContractFields) {
			return toolFailure("Resume needs only pending_action='resume' and the exact pending " +
				"parent resume_question_id; omit new-question and replacement arguments."), nil
		}
	} else if resumeID != "" {
		return toolFailure("resume_question_id requires pending_action='resume'."), nil
	}
	if action == PendingReplace {
		request, requestIsText := argIsText(args, "replacement_request")
		learner, learnerIsText := argIsText(args, "_learner_message")
		if !requestIsText || PyStrip(request) == "" || !learnerIsText ||
			!strings.Contains(learner, request) {
			// A card another conversation left open is not this one's to
			// replace, so the question is only retained.
			otherSession := false
			if err := store.Mutate(func(tx InteractionTx) error {
				active := tx.ActiveInteraction()
				otherSession = active != nil && sessionID != "" && active.SessionID != "" &&
					active.SessionID != sessionID
				return nil
			}); err != nil {
				return nil, err
			}
			if !otherSession {
				return toolFailure("Replacement needs a literal request from the current learner message."), nil
			}
			action = PendingRetain
		}
	}
	if questions, ok := args["questions"].([]any); ok && len(questions) > 0 {
		return toolFailure("Question groups are not available here: pose one question in each " +
			"mastery_quiz call."), nil
	}
	if visual, ok := args["visual"].(map[string]any); ok && len(visual) > 0 {
		return toolFailure("Visual questions are not available here: pose the question as text."), nil
	}

	var pending *PendingQuestion
	var echoedOptions bool
	if action != PendingResume {
		kpID := PyStrip(argText(args, "knowledge_point_id"))
		question := PyStrip(argText(args, "question"))
		expected := PyStrip(argText(args, "expected_answer"))
		if kpID == "" || question == "" || expected == "" {
			return toolFailure("mastery_quiz needs knowledge_point_id, question, and expected_answer."), nil
		}
		contract, err := NormalizeQuizContract(args["question_type"], args["options"], expected)
		if err != nil {
			return toolFailure(err.Error()), nil
		}
		// A stem that lists the choices would show each of them twice.
		question, echoedOptions = StripEchoedOptions(question, contract.Options)
		if contract.QuestionType == "choice" {
			contract.Options, contract.ExpectedAnswer = ShuffleChoiceOptions(
				contract.Options, contract.ExpectedAnswer, source.Randbelow)
		}
		pending = &PendingQuestion{
			QuestionID:       source.NewQuestionID(),
			KnowledgePointID: kpID,
			Prompt:           question,
			QuestionType:     contract.QuestionType,
			ExpectedAnswer:   contract.ExpectedAnswer,
			Options:          pendingOptions(contract.Options),
			Explanation:      clampRunes(PyStrip(argText(args, "explanation")), 2000),
			Difficulty:       NormalizeDifficulty(args["difficulty"]),
			VisualContext:    map[string]any{},
			AcceptedAnswers:  []string{},
			// What the tutor wrote in this turn before the call: the lesson
			// the card is put beside, for the ruling to read (see
			// verification.go). The engine hands it in; a model that wrote
			// one has it read for nothing.
			TeachingBefore: clampRunes(PyStrip(argText(args, "_teaching")), TeachingBeforeRunes),
		}
		if err := store.Mutate(func(tx InteractionTx) error {
			kp, moduleID, _ := FindKnowledgePoint(tx.Progress(), kpID)
			if kp == nil {
				return &InteractionError{Message: fmt.Sprintf(
					"Unknown objective %s; call mastery_status for valid ids.", pyReprOf(kpID))}
			}
			// An objective no question is asked on (see Requirement): no
			// question on it is posed, however well formed.
			if !kp.IsExamined() {
				return &InteractionError{Message: UnexaminedRefusal(kp)}
			}
			// A step asked again is asked in a new situation: the same words
			// with the same numbers ask whether they remember the last answer.
			// Showing again the card the path holds open poses nothing, and is
			// no new question.
			if !showingOpen(tx.ActiveInteraction(), sessionID) {
				if asked := tx.Progress().LastQuestion[kpID]; SameQuestion(asked, question) {
					return &InteractionError{Message: RepeatedQuestionRefusal(kp, asked)}
				}
			}
			pending.ModuleID = moduleID
			return nil
		}); err != nil {
			if outcome, refused := lifecycleFailure(err); refused {
				return outcome, nil
			}
			return nil, err
		}
	}

	var interaction *Interaction
	var created bool
	if err := store.Mutate(func(tx InteractionTx) error {
		var err error
		interaction, created, err = RegisterQuestion(tx, pending, RegisterParams{
			PendingAction: action, ReplaceQuestionID: argText(args, "replace_question_id"),
			ResumeQuestionID: resumeID, SessionID: sessionID, TurnID: turnID,
		})
		if err != nil || !created {
			return err
		}
		// The question now asked is the one this objective was asked last.
		progress := tx.Progress()
		if progress.LastQuestion == nil {
			progress.LastQuestion = map[string]string{}
		}
		progress.LastQuestion[interaction.Question.KnowledgePointID] = interaction.Question.Prompt
		tx.Touch()
		return nil
	}); err != nil {
		if outcome, refused := lifecycleFailure(err); refused {
			return outcome, nil
		}
		return nil, err
	}

	// The card and the diagnostic payload are read off the path as the
	// registration left it; the card then becomes the learner's to answer.
	var payload, card map[string]any
	qualitativePractice := false
	if err := store.Mutate(func(tx InteractionTx) error {
		progress := tx.Progress()
		posed := interaction.Question
		kp, _, _ := FindKnowledgePoint(progress, posed.KnowledgePointID)
		objectiveName := ""
		if kp != nil {
			objectiveName, qualitativePractice = progress.SafeName(kp.Name, progress.ObjectiveFallback()),
				qualitativeTypes[kp.Type]
		}
		card = BuildQuestionCard(posed, objectiveName, AttemptNumber(progress, posed.KnowledgePointID))
		payload = map[string]any{
			"status":             "registered",
			"path_revision":      progress.Version,
			"knowledge_point_id": posed.KnowledgePointID,
			"question_id":        posed.QuestionID,
			"pending_question":   PublicPendingQuestionOf(posed).ToDict(),
		}
		_, err := MarkQuestionAwaiting(tx, interaction.InteractionID, sessionID, turnID)
		return err
	}); err != nil {
		if outcome, refused := lifecycleFailure(err); refused {
			return outcome, nil
		}
		return nil, err
	}
	if !created {
		payload["status"] = "already_pending"
	}
	// A question the learner already has on their card in this conversation
	// is not shown again: one question is one card, and a second card for it
	// is a second thing to answer, each on its own. A question posed in
	// another conversation is shown here — this conversation has no card for
	// it yet.
	shown := created || !showingOpen(interaction, sessionID)
	metadata := map[string]any{"mastery_quiz": payload}
	if shown {
		metadata[QuestionCardKey] = card
	}
	return &ToolOutcome{
		Success:  true,
		Content:  quizNotice(created, shown, echoedOptions, qualitativePractice),
		Metadata: metadata,
	}, nil
}

func anyArgSet(args ToolArgs, keys []string) bool {
	for _, key := range keys {
		if args[key] != nil {
			return true
		}
	}
	return false
}

// showingOpen reports whether a mastery_quiz call that retains its pending
// action would only show again the question the path holds open — one this
// conversation posed — as RegisterQuestion hands that one back.
func showingOpen(active *Interaction, sessionID string) bool {
	return active != nil && !(sessionID != "" && active.SessionID != "" && active.SessionID != sessionID)
}

func pendingOptions(options []OptionPair) []*PendingOption {
	out := make([]*PendingOption, 0, len(options))
	for _, option := range options {
		out = append(out, &PendingOption{Label: option.Label, Body: option.Body})
	}
	return out
}

// quizNotice is what the model reads after a question was put on the card.
func quizNotice(created, shown, echoedOptions, qualitativePractice bool) string {
	var notice string
	switch {
	case created:
		notice = "The question is on the learner's answer card and this turn ends here. " +
			"Their answer arrives as the next message; grade it then with mastery_grade."
	case shown:
		// The engine holds one open question per path, and this conversation
		// has not shown it: the open question is put on the card here, and
		// nothing new is posed.
		notice = "No new question was posed: the question the path holds open was put on the " +
			"learner's card in this conversation. Its parameters were ignored. The turn ends " +
			"here — their answer arrives as the next message."
	default:
		// The engine holds one open question per path, and the learner already
		// has its card: a second call poses nothing and shows nothing. Said
		// plainly: a model that had already posed one this round could not
		// tell that its extra call did nothing, and kept making it.
		notice = "No new question was posed: the question the path holds open is already on " +
			"the learner's card, and this call added nothing to it — a question is one card, " +
			"and calling again does not bring it back. Its parameters were ignored. The turn " +
			"ends here — their answer arrives as the next message. " +
			"Posing a question ends the turn, so do not call any further tools after " +
			"mastery_quiz in the same round; nothing you plan after it will run."
	}
	if echoedOptions {
		// Said plainly so the next question is written correctly, rather than
		// silently repairing the same mistake every round.
		notice += " Note: your question text also listed the options, so the card would " +
			"have shown each choice twice — once as prose, once as a button. That list " +
			"was removed from the stem. Pass the ask in 'question' and the choices only " +
			"in 'options'."
	}
	if qualitativePractice {
		// A question is a fair way to probe a concept before teaching it, but
		// the attempt lands in mastery levels and the qualitative gate never
		// reads it: a tutor that assumes otherwise poses questions forever at
		// an objective no question can open.
		notice += " The CONCEPT / DESIGN objectives in this practice are gated " +
			"qualitatively: grading their answers will not open their qualitative gate, " +
			"however right the answers are. Use the cards to probe, then have the learner " +
			"explain the idea in their own words and record that with mastery_assess."
	}
	return notice
}

// ── mastery_grade ───────────────────────────────────────────────────────────

// GradeTool is mastery_grade: the learner's own answer to the question is
// ruled on — exactly against the stored key where the key settles it, by the
// judge otherwise — and mastery and review move with the verdict. The answer
// read is the turn's own user message when the call carries one, never a
// text the model authored: a model call outside a card turn must not credit
// mastery for its own words.
func GradeTool(ctx context.Context, store SemanticStore, args ToolArgs, judge Judge,
) (*ToolOutcome, error) {
	return GradeToolWithReasoning(ctx, store, args, judge, nil)
}

// GradeToolWithReasoning is GradeTool with the judge that rules on whether a
// right answer showed independent understanding (see verification.go). The
// reason the learner wrote beside a confirmed option travels as
// _rationale: never graded as the answer, read for what it says of their
// understanding.
func GradeToolWithReasoning(ctx context.Context, store SemanticStore, args ToolArgs, judge Judge,
	reasoningJudge ReasoningJudge,
) (*ToolOutcome, error) {
	sessionID, turnID := argText(args, "_session_id"), argText(args, "_turn_id")
	submittedID := strings.TrimSpace(argText(args, "question_id"))
	answer := argText(args, "answer")
	if learner, ok := args["_learner_message"]; ok {
		answer = pyStr(learner)
	}

	// What will be graded is read first: an answer the card already committed
	// is the one graded, and a choice has to resolve to one option.
	var (
		expected         *string
		answerForGrading *string
		choiceOptions    []OptionPair
		scheduler        *SpacedRepetitionScheduler
		refusal          *ToolOutcome
	)
	if err := store.Mutate(func(tx InteractionTx) error {
		progress := tx.Progress()
		scheduler = schedulerFor(progress)
		interaction := interactionToGrade(tx, submittedID)
		if interaction != nil && interaction.Status == InteractionAnswered {
			// The card committed the learner's exact reply — unless it was
			// unreadable clarifying prose, in which case a later readable
			// answer may still recover the gate.
			question := interaction.Question
			if _, hasLearner := args["_learner_message"]; hasLearner &&
				question.QuestionType != "choice" && len(question.Questions) == 0 {
				// A reply already ruled non-final was a question the learner
				// asked, not an answer being held: they asked for help, the
				// tutor explained, and they have now answered. Grading the
				// stored reply again graded the old help request again.
				if superseded := SupersedesUngradedReply(
					interaction.UserAnswer, answer, interaction.Result); superseded != "" {
					revised, err := RecordQuestionAnswer(tx, superseded, interaction.InteractionID,
						sessionID, turnID)
					if err != nil {
						return err
					}
					if revised != nil {
						interaction = revised
					}
				}
			}
			if question.QuestionType != "choice" ||
				IsReadableChoiceAnswer(interaction.UserAnswer, question.ChoiceMap()) {
				answer = interaction.UserAnswer
			}
		}
		pending := progress.PendingQuestion
		if interaction != nil {
			pending = interaction.Question
		}
		if pending == nil {
			return nil
		}
		if len(pending.Questions) > 0 {
			refusal = toolFailure("Question groups are not available here: pose one question in " +
				"each mastery_quiz call.")
			return nil
		}
		key := pending.ExpectedAnswer
		expected = &key
		if pending.QuestionType == "choice" {
			// The persisted options are the key a choice resolves to, and the
			// text behind the labels the card shows — on a verdict replayed to
			// a reply sent twice as much as on a fresh one.
			choiceOptions = pending.ChoiceMap()
			if interaction == nil || interaction.Status != InteractionGraded {
				if resolvedKey := ResolveAnswer(pending.ExpectedAnswer, choiceOptions); resolvedKey != "" {
					key = resolvedKey
				}
				resolved := ResolveChoiceSubmission(answer, choiceOptions)
				if resolved == "" {
					if HasOptionBodies(choiceOptions) {
						// Grading is a permanent, deterministic record. An answer
						// that maps onto no single option is unreadable, not wrong.
						refusal = unreadableChoiceResult(answer, choiceOptions)
						return nil
					}
					// A question with no recoverable bodies: the raw reply is the
					// only thing there is to compare.
					resolved = answer
				}
				answerForGrading = &resolved
			}
		}
		return nil
	}); err != nil {
		if outcome, refused := lifecycleFailure(err); refused {
			return outcome, nil
		}
		return nil, err
	}
	if refusal != nil {
		return refusal, nil
	}

	interaction, replayed, err := GradeInteractionSemanticJudged(ctx, store, GradeInteractionParams{
		Answer: answer, QuestionID: submittedID, AnswerForGrading: answerForGrading,
		ExpectedAnswer: expected, ResolvedChoiceOptions: choiceOptions, Scheduler: scheduler,
		SessionID: sessionID, TurnID: turnID, Rationale: argText(args, "_rationale"),
	}, judge, reasoningJudge)
	if err != nil {
		if outcome, refused := lifecycleFailure(err); refused {
			// The common way here is grading something the turn already ruled
			// on: an answer sent from a card is graded before the tutor
			// starts, and a graded question is no longer the open one.
			return &ToolOutcome{
				Content: outcome.Content + " — if the learner answered on their card, the " +
					"engine graded it when this turn began and the verdict is in your briefing " +
					"above. Give them feedback and carry on; do not grade it again.",
				Rejection: outcome.Rejection,
			}, nil
		}
		return nil, err
	}
	var payload map[string]any
	if err := store.Mutate(func(tx InteractionTx) error {
		payload = GradeToolPayload(tx.Progress(), tx.Now(), interaction, replayed, answer, expected,
			choiceOptions)
		return nil
	}); err != nil {
		return nil, err
	}
	return &ToolOutcome{
		Success:  true,
		Content:  toolJSONText(payload),
		Metadata: map[string]any{"mastery_grade": payload},
	}, nil
}

// GradeToolPayload is what mastery_grade reports once a question is ruled on:
// the verdict for the card — the answer key released with it — where the
// objective stands, and what to do next. expected is the key a choice was
// resolved to, nil when no question was pending; answer is the submission,
// which the card shows when the question stored none.
func GradeToolPayload(progress *LearningProgress, now float64, interaction *Interaction,
	replayed bool, answer string, expected *string, choiceOptions []OptionPair,
) map[string]any {
	pending := interaction.Question
	result := interaction.Result
	resultText := pyStr(result["result"])
	kp, _, _ := FindKnowledgePoint(progress, pending.KnowledgePointID)
	mastered := kp != nil && IsMastered(progress, kp)
	mastery, threshold, gate := 0.0, 0.0, ""
	if kp != nil {
		mastery = PyRound(DisplayMastery(progress, kp), 3)
		threshold = PyRound(ObjectiveThreshold(kp), 3)
		gate = GateKind(kp)
	}
	// What to do after the verdict. A qualitative objective needs its own
	// branch: quiz accuracy never moves that gate, so telling the model to
	// pose another question here is telling it to loop forever on an
	// objective no question can clear.
	nextMove := "going on the same objective — teach the gap this attempt exposed, and " +
		"when you pose the next question with mastery_quiz put that call last, since it ends the turn."
	switch {
	case result["verification_required"] == true:
		nextMove = "going on the same objective — the answer was right, but it does not show that they " +
			"can do this on their own, so the gate stays shut. Pose a verification question with " +
			"mastery_quiz: the same objective in a NEW situation (other numbers, another case), with no " +
			"answer and no hint in your reply, and without working its key steps through first. That " +
			"call ends the turn, so put it last."
	case mastered:
		nextMove = "going: this objective is mastered, so continue with mastery_status.next."
	case gate == "qualitative":
		nextMove = "going on the same objective — but this one is gated qualitatively, so more " +
			"questions cannot clear it however many the learner gets right. Teach the gap " +
			"this attempt exposed, then ask them to explain the idea in their own words and " +
			"record your judgement with mastery_assess. That call is the only thing that " +
			"opens this gate."
	case kp != nil && kp.Requirement() == RequirementUnderstand:
		nextMove = "going on the same objective — one right answer clears it, so pose the next " +
			"question with mastery_quiz, that call last since it ends the turn."
	}
	if resultText == "ungraded" {
		nextMove = "going with source clarification or an explanation. This was ungraded, created " +
			"no negative evidence and did not change mastery. Do not turn uncertainty into a wrong answer."
	}
	// The answer key is released to the learner's card now that the gate has
	// ruled; an ungraded reply gets the diagnosis in its place.
	key, explanation := "", pending.Explanation
	if expected != nil {
		key = *expected
	}
	if resultText == "ungraded" {
		key, explanation = "", pyStr(result["feedback"])
		if explanation == "" {
			explanation = pyStr(result["diagnosis"])
		}
	}
	learnerAnswer := interaction.UserAnswer
	if learnerAnswer == "" {
		learnerAnswer = answer
	}
	// True, false, or nil when the gate issued no verdict.
	var isCorrect any
	if value, ok := result["is_correct"].(bool); ok {
		isCorrect = value
	}
	payload := map[string]any{
		"is_correct":         isCorrect,
		"replayed":           replayed,
		"path_revision":      progress.Version,
		"knowledge_point_id": pending.KnowledgePointID,
		"question_id":        pending.QuestionID,
		"mastery":            mastery,
		"threshold":          threshold,
		// Which gate that number is being read against: a qualitative
		// objective reports mastery 1.0 / threshold 1.0 / mastered false.
		"gate":     gate,
		"mastered": mastered,
		"next":     NextObjective(progress, now, "").ToDict(),
		"result": BuildGradeResult(GradeResultParams{
			QuestionID:           pending.QuestionID,
			IsCorrect:            resultBoolPtr(result, "is_correct"),
			LearnerAnswer:        learnerAnswer,
			CorrectLabel:         key,
			ChoiceOptions:        choiceOptions,
			Explanation:          explanation,
			Result:               resultText,
			Final:                resultBoolDefault(result, "final", true),
			NeedsClarification:   resultBoolDefault(result, "needs_clarification", false),
			Feedback:             pyStr(result["feedback"]),
			Confidence:           resultFloatPtr(result, "confidence"),
			Independent:          resultBoolPtr(result, "independent"),
			Reasoning:            pyStr(result["reasoning"]),
			ReasoningFeedback:    pyStr(result["reasoning_feedback"]),
			VerificationRequired: result["verification_required"] == true,
			VerificationReason:   pyStr(result["verification_reason"]),
		}),
		// A graded card is not an answer to the learner. The verdict and the
		// explanation are now on it, so a model that stops here leaves the
		// turn silent behind a card that only says "correct".
		"instruction": "The card now shows the verdict, the correct option and your " +
			"explanation, so do not restate the answer key. Say what this attempt tells you " +
			"about their grasp of the objective, then keep " + nextMove +
			" Never end the turn without saying anything.",
	}
	// What the objective asked is said where it was not mastery: the card
	// names a cleared objective by what cleared it.
	if kp != nil {
		if requirement := kp.Requirement(); requirement != RequirementMaster {
			payload["requirement"] = string(requirement)
		}
	}
	return payload
}

func unreadableChoiceResult(answer string, options []OptionPair) *ToolOutcome {
	shown := make([]string, 0, len(options))
	for _, option := range options {
		shown = append(shown, option.Label+" = "+option.Body)
	}
	text := fmt.Sprintf("Could not tell which option %s picks, so it was NOT graded. ",
		pyReprOf(answer))
	if PyStrip(answer) == "" {
		text = "The learner has not answered this question yet, so there is nothing to grade. "
	}
	return toolFailure(text + "The options are: " + strings.Join(shown, "; ") +
		". Do NOT call mastery_grade again in this turn: mastery_grade always reads the " +
		"learner's own message, not your answer argument. Ask the learner which one they " +
		"choose (or call mastery_quiz to put the question back in front of them), or if " +
		"they asked to skip the question, call mastery_skip_question. Do not treat this as " +
		"a wrong answer.")
}

func resultBoolPtr(result map[string]any, key string) *bool {
	if value, ok := result[key].(bool); ok {
		return &value
	}
	return nil
}

func resultBoolDefault(result map[string]any, key string, fallback bool) bool {
	if value, ok := result[key].(bool); ok {
		return value
	}
	return fallback
}

func resultFloatPtr(result map[string]any, key string) *float64 {
	if value, ok := result[key].(float64); ok {
		return &value
	}
	return nil
}

// ── mastery_assess ──────────────────────────────────────────────────────────

// AssessTool is mastery_assess: the learner's explanation of a concept-type
// objective, in their own words, is judged and a final verdict recorded on
// the objective's gate. The explanation read is the turn's own user message;
// `passed` and `feedback` are compatibility hints the server ignores.
func AssessTool(ctx context.Context, store SemanticStore, args ToolArgs, judge Judge,
) (*ToolOutcome, error) {
	kpID := PyStrip(argText(args, "knowledge_point_id"))
	if kpID == "" {
		return toolFailure("mastery_assess needs a knowledge_point_id."), nil
	}
	learnerAnswer := PyStrip(argText(args, "_learner_message"))
	sessionID, turnID := argText(args, "_session_id"), argText(args, "_turn_id")

	var scheduler *SpacedRepetitionScheduler
	if err := store.Mutate(func(tx InteractionTx) error {
		progress := tx.Progress()
		scheduler = schedulerFor(progress)
		kp, _, _ := FindKnowledgePoint(progress, kpID)
		switch {
		case kp == nil:
			return &InteractionError{Message: fmt.Sprintf(
				"Unknown objective %s; call mastery_status for valid ids.", pyReprOf(kpID))}
		case !kp.IsExamined():
			return &InteractionError{Message: UnexaminedRefusal(kp)}
		case !qualitativeTypes[kp.Type]:
			return &InteractionError{Message: fmt.Sprintf(
				"Objective %s is a %s type — gate it with mastery_quiz + mastery_grade, "+
					"not mastery_assess.", pyReprOf(kp.Name), kp.Type)}
		}
		return nil
	}); err != nil {
		if outcome, refused := lifecycleFailure(err); refused {
			return outcome, nil
		}
		return nil, err
	}

	receipt, err := AssessQualitativeSemantic(ctx, store, AssessQualitativeParams{
		KnowledgePointID: kpID, LearnerAnswer: learnerAnswer, Scheduler: scheduler,
		SessionID: sessionID, TurnID: turnID,
	}, judge)
	if err != nil {
		if outcome, refused := lifecycleFailure(err); refused {
			// Nothing of the explanation reached the gate: the turn says so
			// beside whatever the tutor goes on to write.
			outcome.AssessmentOutcome = AssessmentNotRecorded
			return outcome, nil
		}
		return nil, err
	}
	if receipt["final"] != true {
		// In a session the explanation is kept and graded together with the
		// follow-up, so "progress unchanged" alone would misstate it.
		payload := map[string]any{"knowledge_point_id": kpID}
		for key, value := range receipt {
			payload[key] = value
		}
		// Without a session nothing is kept for a follow-up, so this answer
		// was simply not recorded.
		outcomeName := AssessmentNotRecorded
		if PyStrip(sessionID) != "" {
			outcomeName = AssessmentNeedsClarification
		}
		return &ToolOutcome{
			Success:           true,
			Content:           toolJSONText(payload),
			Metadata:          map[string]any{"mastery_assess": payload},
			AssessmentOutcome: outcomeName,
		}, nil
	}

	var payload map[string]any
	if err := store.Mutate(func(tx InteractionTx) error {
		payload = AssessToolPayload(tx.Progress(), tx.Now(), kpID, receipt)
		return nil
	}); err != nil {
		return nil, err
	}
	return &ToolOutcome{
		Success:  true,
		Content:  toolJSONText(payload),
		Metadata: map[string]any{"mastery_assess": payload},
		// A final verdict clears whatever an earlier assessment of the turn
		// had left unsaid to be said.
		AssessmentOutcome: AssessmentRecorded,
	}, nil
}

// AssessToolPayload is what mastery_assess reports once a final verdict is
// recorded: where the objective stands and what to do next.
func AssessToolPayload(progress *LearningProgress, now float64, kpID string,
	receipt map[string]any,
) map[string]any {
	passed := receipt["result"] == "correct"
	kp, _, _ := FindKnowledgePoint(progress, kpID)
	mastered := kp != nil && IsMastered(progress, kp)
	mastery := 0.0
	if kp != nil {
		mastery = PyRound(DisplayMastery(progress, kp), 3)
	}
	nextStep := NextObjective(progress, now, "").ToDict()
	payload := map[string]any{
		"knowledge_point_id": kpID,
		"path_revision":      progress.Version,
		"passed":             passed,
		"mastered":           mastered,
		"mastery":            mastery,
		"next":               nextStep,
		"instruction":        assessNextMove(mastered, nextStep),
	}
	for key, value := range receipt {
		payload[key] = value
	}
	if missing, _ := receipt["missing"].(string); !passed && missing != "" {
		// Follow-ups that circle around the gap earn "correct!" in chat and
		// the same partial at the gate: target the named element.
		payload["next_step"] = "Ask the learner one question for exactly this missing element: " +
			missing + ". If it was not taught yet in this conversation, briefly explain it " +
			"from the sources first, then ask for it. Do not ask other sub-questions " +
			"before it. Record the reply with mastery_assess."
		if !mastered {
			// The generic "explain it again" move would compete with it.
			payload["instruction"] = payload["next_step"]
		}
	}
	return payload
}

// assessNextMove is what to do after a final qualitative verdict. Without
// it, a passing explanation tends to end the turn on an announcement of the
// next topic, which leaves the learner nothing to answer.
func assessNextMove(mastered bool, nextStep map[string]any) string {
	if !mastered {
		return "The gate is not cleared. Explain the gap this explanation left (for a partial " +
			"result, name the missing part), then ask the learner to explain it again and " +
			"record that with mastery_assess."
	}
	if nextStep["action"] == "complete" {
		return "This cleared the objective's gate and the path is complete. Say what the " +
			"explanation showed and tell the learner the path is done."
	}
	return "This cleared the objective's gate. Say briefly what the explanation showed, " +
		"then continue with `next` in this same reply: start its lesson or ask its first " +
		"question. Do not end the turn on an announcement of what comes next."
}

// ── mastery_skip_question ───────────────────────────────────────────────────

// SkipTool is mastery_skip_question: the open question is abandoned without
// being graded. Every attempt and mastery level already earned stays; the
// abandoned question earns nothing.
func SkipTool(store SemanticStore) (*ToolOutcome, error) {
	return skipTool(store, false)
}

// SkipSettingAsideTool is mastery_skip_question as the tutor's tool runs it
// here: SkipTool, and then the objective of the declined question is set
// aside with it (see skip_aside.go). The replay of upstream's lifecycle runs
// SkipTool itself, which leaves the objective where it was.
func SkipSettingAsideTool(store SemanticStore) (*ToolOutcome, error) {
	return skipTool(store, true)
}

func skipTool(store SemanticStore, setAside bool) (*ToolOutcome, error) {
	var questionID, objectiveID string
	var skipped, deferred, postponed bool
	if err := store.Mutate(func(tx InteractionTx) error {
		if active := tx.ActiveInteraction(); active != nil {
			questionID = active.InteractionID
			objectiveID = active.Question.KnowledgePointID
		} else if pending := tx.Progress().PendingQuestion; setAside && pending != nil {
			objectiveID = pending.KnowledgePointID
		}
		var err error
		skipped, err = AbandonActiveQuestion(tx)
		if err != nil || !skipped || !setAside {
			return err
		}
		deferred, postponed = SetAsideSkipped(tx, objectiveID)
		return nil
	}); err != nil {
		if outcome, refused := lifecycleFailure(err); refused {
			return outcome, nil
		}
		return nil, err
	}
	var payload map[string]any
	if err := store.Mutate(func(tx InteractionTx) error {
		payload = SkipToolPayload(tx.Progress(), tx.Now(), skipped, questionID)
		if setAside {
			payload = SkipSettingAsidePayload(payload, objectiveID, deferred, postponed)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return &ToolOutcome{
		Success:  true,
		Content:  toolJSONText(payload),
		Metadata: map[string]any{"mastery_skip_question": payload},
	}, nil
}

// SkipToolPayload is what mastery_skip_question reports.
func SkipToolPayload(progress *LearningProgress, now float64, skipped bool, questionID string,
) map[string]any {
	status, instruction := "no_pending_question", "No question was open; follow mastery_status.next."
	if skipped {
		status = "skipped"
		instruction = "The question was abandoned without an attempt or mastery credit. " +
			"Continue the objective from mastery_status.next and register a different " +
			"question with mastery_quiz."
	}
	return map[string]any{
		"status":        status,
		"skipped":       skipped,
		"path_revision": progress.Version,
		"question_id":   questionID,
		"next":          NextObjective(progress, now, "").ToDict(),
		"instruction":   instruction,
	}
}

// ── mastery_defer_objective ─────────────────────────────────────────────────

// DeferTool is mastery_defer_objective: the objective — the one named, else
// the pending question's, else the next one — is left for later. It is not
// marked mastered, and its open question is abandoned.
func DeferTool(store SemanticStore, args ToolArgs) (*ToolOutcome, error) {
	var details map[string]any
	if err := store.Mutate(func(tx InteractionTx) error {
		var err error
		details, err = DeferObjectiveIn(tx, PyStrip(argText(args, "knowledge_point_id")),
			argText(args, "reason"), argText(args, "_session_id"), argText(args, "_turn_id"))
		return err
	}); err != nil {
		if outcome, refused := lifecycleFailure(err); refused {
			return outcome, nil
		}
		return nil, err
	}
	var payload map[string]any
	if err := store.Mutate(func(tx InteractionTx) error {
		payload = DeferToolPayload(tx.Progress(), tx.Now(), details)
		return nil
	}); err != nil {
		return nil, err
	}
	return &ToolOutcome{
		Success:  true,
		Content:  toolJSONText(payload),
		Metadata: map[string]any{"mastery_defer_objective": payload},
	}, nil
}

// DeferToolPayload is what mastery_defer_objective reports.
func DeferToolPayload(progress *LearningProgress, now float64, details map[string]any,
) map[string]any {
	kpID, _ := details["knowledge_point_id"].(string)
	kp, _, _ := FindKnowledgePoint(progress, kpID)
	return map[string]any{
		"status":             "deferred",
		"knowledge_point_id": kpID,
		"path_revision":      progress.Version,
		"mastered":           kp != nil && IsMastered(progress, kp),
		"abandoned_question": details["abandoned_question"],
		"next":               NextObjective(progress, now, "").ToDict(),
		"map":                MapSummary(progress, now),
		"instruction": "The objective is deferred, not mastered. Continue with " +
			"mastery_status.next. Do not treat this as clearing the gate.",
	}
}
