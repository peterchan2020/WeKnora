package agent

// The lesson a sent-back round taught is shown with the question it was
// sent back for.
//
// A lesson that ends its reply without the question the route asks for is
// sent back for that question (see loopGuards.questionDue), and what the
// tutor wrote is then no answer of the turn: it is the record of a step. A
// tutor told to ask again comes back with the call and one line over it —
// "one quick check:" — so on a replay the learner met a question on an
// objective nobody had explained to them: the lesson was written, sent back,
// and shown nowhere but the steps. Teach, then ask, is two things the learner
// reads. So the lesson is kept when its round is sent back, the round that
// replaces it is held while it is written (see holdsAnswer), and unless that
// round teaches in its own words the lesson stands over its answer.

import (
	"strings"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// keepLesson keeps the lesson of a round the turn is sending back, to stand
// over the answer that replaces it. step is where the round is about to sit
// among the turn's. A lesson is kept when the learner could read it as an
// answer: it is written in their own language and states none they have yet
// to earn.
func (e *AgentEngine) keepLesson(lesson string, step int) {
	lesson = strings.TrimSpace(agenttools.StripThinkBlocks(lesson))
	if lesson == "" || e.holdCollaborationAnswer || e.unearnedAnswer(lesson) != "" {
		return
	}
	if learner := e.learnerLanguage(); learner != "" && !mastery.InLanguage(lesson, learner) {
		return
	}
	e.progress.mu.Lock()
	defer e.progress.mu.Unlock()
	e.progress.keptLesson, e.progress.keptStep = lesson, step
}

// lessonKept reports whether a lesson is kept for the answer a round is
// writing now.
func (e *AgentEngine) lessonKept() bool {
	return e.keptLesson() != ""
}

// keptLesson is the lesson kept for the answer a round is writing now, "" when none is.
func (e *AgentEngine) keptLesson() string {
	e.progress.mu.Lock()
	defer e.progress.mu.Unlock()
	return e.progress.keptLesson
}

// lessonOver is answer with the kept lesson standing over it, and forgets
// the lesson: it is spent on this answer, whatever the answer says. An answer
// that teaches in its own words said the lesson again, and stands alone.
// steps are the turn's: the lesson is the answer now, and left on its step
// would be said again in later turns and show again as a step on reload.
func (e *AgentEngine) lessonOver(answer string, steps []types.AgentStep) string {
	e.progress.mu.Lock()
	lesson, at := e.progress.keptLesson, e.progress.keptStep
	e.progress.keptLesson, e.progress.keptStep = "", -1
	e.progress.mu.Unlock()
	if lesson == "" || mastery.Teaches(answer) {
		return answer
	}
	if at >= 0 && at < len(steps) {
		steps[at].Thought, steps[at].Progress = "", ""
	}
	if strings.TrimSpace(answer) == "" {
		return lesson
	}
	return lesson + "\n\n" + answer
}
