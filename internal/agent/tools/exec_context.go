package tools

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
)

type execCtxKey struct{}

// ToolExecContext is attached to context during agent tool execution (per tool call).
type ToolExecContext struct {
	SessionID          string
	AssistantMessageID string
	RequestID          string
	ToolCallID         string
	UserID             string // principal storage ID of the originating session; used by HITL gates for authorization (issue #1173)
	EventBus           *event.EventBus
	// UserQuery is the text of the user's message this turn answers, as they
	// wrote it. A tool that must act on what the user actually said — never on
	// a version a model authored — reads it here.
	UserQuery string
	// TutorText is what the tutor wrote in this turn before the call, as the
	// model wrote it. mastery_quiz keeps it on the question it poses, for the
	// ruling to tell a question the tutor had already worked through from one
	// the learner answered on their own. It is never shown to the learner.
	TutorText string
	// MasteryMaterials is what this turn bound to the conversation — knowledge
	// bases and documents named with @, the text of uploads — as
	// mastery_design_path designs a route off it. Nil when the turn bound
	// nothing.
	MasteryMaterials *types.MasteryMaterials
	// AssessmentOutcome reports what a mastery_assess call came to, as
	// DeepTutor's augment_kwargs hands that tool an _assessment_outcome
	// callback: the turn keeps the latest assessment's outcome and ends its
	// answer with the notice it calls for. Set on a mastery_assess call alone;
	// nil when the run keeps none.
	AssessmentOutcome func(outcome string)
	// ApprovalCtx is the parent ctx WITHOUT defaultToolExecTimeout; used when the tool
	// must wait for human approval that may exceed normal tool exec timeout (issue #1173).
	// Falls back to the per-tool execCtx when nil.
	ApprovalCtx context.Context
	// ExecTimeout mirrors the per-tool exec timeout the engine applied to the
	// outer ctx. Tools that legitimately consume that ctx (e.g. MCP human
	// approval) can re-derive a fresh timeout from ApprovalCtx using this
	// value instead of hard-coding a duration. Zero means "fallback to 60s".
	ExecTimeout time.Duration
	// Snapshot, when set, captures the run so it can be resumed from this
	// call. A tool that raises a suspendable prompt passes the result along;
	// nil means the run cannot be suspended and prompts wait synchronously.
	Snapshot func() (data []byte, version int, err error)
	// Answered is set on the call a resumed run was suspended on: the prompt
	// it raised, now answered. The tool acts on the answer instead of
	// raising the prompt again.
	Answered *types.AgentPrompt
	// Mode says whether the client can show and answer prompts; IM and
	// MCP-server runs have no such surface.
	Mode types.RunMode
}

// Attended reports whether a client can answer prompts now.
func (m *ToolExecContext) Attended() bool { return m != nil && m.Mode.Attended() }

// CanAsk reports whether the run may raise an approval, now or by suspending
// until its owner answers.
func (m *ToolExecContext) CanAsk() bool {
	return m != nil && m.Mode.Normalize() != types.RunModeUnattended
}

// WithToolExecContext returns ctx that carries ToolExecContext for MCP approval and similar features.
func WithToolExecContext(ctx context.Context, meta *ToolExecContext) context.Context {
	if meta == nil {
		return ctx
	}
	return context.WithValue(ctx, execCtxKey{}, meta)
}

// ToolExecFromContext returns metadata attached by the agent engine, if any.
func ToolExecFromContext(ctx context.Context) (*ToolExecContext, bool) {
	v := ctx.Value(execCtxKey{})
	if v == nil {
		return nil, false
	}
	meta, ok := v.(*ToolExecContext)
	return meta, ok && meta != nil
}
