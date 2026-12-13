package agent

/*
The assessment notices a turn's answer carries.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): the _assessment_outcome callback MasteryLoopCapability's
augment_kwargs hands mastery_assess (deeptutor/capabilities/mastery/loop.py),
and the notices its final_text_override puts in front of the turn's answer.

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
	"context"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/mastery"
)

// An answer that was not graded must not look graded. The tutor is told by its
// tool's own result to say when an explanation was not recorded, but its prose
// is not a reliable carrier of that: it may write "correct!" over an
// assessment the engine refused. So the turn itself keeps what the last
// assessment came to, and closes its answer with the notice.

// assessmentReport is the callback a tool call reports an assessment's
// outcome on. Every mastery_assess call of the turn takes a number, and only
// the latest call's report counts: one that recorded a verdict clears the
// notice, any other sets it. Any other tool is handed none.
func (e *AgentEngine) assessmentReport(toolName string) func(string) {
	if !agenttools.IsMasteryAssessTool(toolName) {
		return nil
	}
	e.progress.mu.Lock()
	defer e.progress.mu.Unlock()
	e.progress.assessmentSelection++
	selection := e.progress.assessmentSelection
	return func(outcome string) {
		e.progress.mu.Lock()
		defer e.progress.mu.Unlock()
		if e.progress.assessmentSelection != selection {
			return
		}
		if outcome == mastery.AssessmentRecorded {
			e.progress.assessmentNotice = ""
			return
		}
		e.progress.assessmentNotice = outcome
	}
}

// settleAssessmentNotice ends the turn's answer with what its last assessment
// came to. The answer is already on its stream, read as it was written; the
// notice is what the stream still has to show, appended the way every channel
// reads one — never a replacement, which a channel that only appends would
// show as the answer twice. Over a card nothing was said on that stream, and
// the notice is the whole of it. The caller sees to it that the turn really
// ends here; an answer still going elsewhere, on a message queued mid-run,
// gets its notice when it ends.
func (e *AgentEngine) settleAssessmentNotice(
	ctx context.Context, verdict *responseVerdict, sessionID string, cardAnswer bool,
) {
	outcome := e.assessmentNotice()
	if outcome == "" {
		return
	}
	// The learner's own line, in their language: a notice is the engine's, not
	// the tutor's prose, and an English learner at a Chinese interface reads
	// it in English (see noticeLanguage).
	notice := mastery.AssessmentNotice(outcome, e.noticeLanguage(ctx, verdict.finalAnswer))
	spoken := verdict.finalAnswer
	answer := mastery.WithAssessmentNotice(notice, spoken, cardAnswer)
	if answer == spoken {
		return
	}
	verdict.finalAnswer = answer
	// A held answer is emitted whole by the caller, notice and all.
	if verdict.held || e.holdCollaborationAnswer || e.eventBus == nil || verdict.answerID == "" {
		return
	}
	_ = e.eventBus.Emit(ctx, event.Event{
		ID: verdict.answerID, Type: event.EventAgentFinalAnswer,
		SessionID: sessionID,
		Data: event.AgentFinalAnswerData{
			Content: mastery.AssessmentNoticeChunk(notice, spoken), Truncated: verdict.truncated,
		},
	})
}

// assessmentNotice is the outcome of the turn's latest assessment: empty when
// the last one recorded a verdict, or when there was none.
func (e *AgentEngine) assessmentNotice() string {
	e.progress.mu.Lock()
	defer e.progress.mu.Unlock()
	return e.progress.assessmentNotice
}
