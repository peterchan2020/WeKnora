package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/collaboration"
	"github.com/Tencent/WeKnora/internal/agent/compaction"
	"github.com/Tencent/WeKnora/internal/agent/skills"
	agenttoken "github.com/Tencent/WeKnora/internal/agent/token"
	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/common"
	appconfig "github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
)

// langfuseQueryPreview caps the query length we ship as the agent.execute
// span input — long quoted-context queries can be many KB of prose.
const langfuseQueryPreview = 2000

// AgentEngine is the core engine for running ReAct agents.
//
// History persistence note: the engine is stateless across turns. Conversation
// history is rebuilt from the DB once per turn by the caller
// (see service.LoadAgentHistory) and passed into Execute as llmContext. The
// engine therefore does not maintain its own cache, system-prompt store, or
// cross-turn buffer.
type AgentEngine struct {
	collaboration        *collaboration.Binding
	config               *types.AgentConfig
	toolRegistry         *agenttools.ToolRegistry
	chatModel            chat.Chat
	eventBus             *event.EventBus
	knowledgeBasesInfo   []*KnowledgeBaseInfo    // Detailed knowledge base information for prompt
	selectedDocs         []*SelectedDocumentInfo // User-selected documents (via @ mention)
	pinnedMCPServices    []*PinnedMCPServiceInfo // User @mentioned MCP services for this turn
	pinnedSkills         []*PinnedSkillInfo      // User @mentioned skills for this turn
	questionOrigin       *QuestionOriginInfo     // Source of a picked suggested question, if any
	pageContext          *PageContextInfo        // Page the user has open, if any
	assistantName        string                  // Workspace name for the assistant, if renamed
	sessionID            string                  // Session ID for logging and event emission
	systemPromptTemplate string                  // System prompt template (optional, uses default if empty)
	memoryPrompt         string                  // Long-term memory envelope appended to the system prompt
	runNote              string                  // How this run was started; see SetRunNote
	skillsManager        *skills.Manager         // Skills manager for Progressive Disclosure (optional)
	appConfig            *appconfig.Config       // Application config for prompt template resolution (optional)
	imageDescriber       ImageDescriberFunc      // VLM function for describing images in tool results (optional)
	imageDescribeSlots   chan struct{}           // Bounds VLM calls across parallel tool calls
	tokenEstimator       *agenttoken.Estimator   // Token estimator for context window management, calibrated
	rawEstimator         *agenttoken.Estimator   // Same tokenizer at scale 1, for measuring the calibration
	compactor            *compaction.Compactor   // Summarizes older history to fit the context window (nil = disabled)
	lastUsage            types.TokenUsage        // Token usage from the most recent LLM call
	lastSentMsgCount     int                     // Number of messages sent in the most recent LLM call
	// overflowRecovered records that this turn already spent its one
	// compact-and-retry on a context overflow. A second attempt would mean
	// history size was never the problem, and looping on it burns the round
	// budget without changing anything.
	overflowRecovered bool
	// compactionExhaustedAt is the message count at which compaction last
	// reported it could free nothing. Below that count the answer has not
	// changed, so there is no reason to spend another summarization call.
	compactionExhaustedAt int
	// checkpointSink, when set, persists compactions that end on a stored
	// turn so later turns start from them. Nil keeps compaction turn-local.
	checkpointSink types.ContextCheckpointSink
	// calibration learns the provider's tokens per estimated token from
	// consecutive requests (see calibrateEstimator).
	calibration tokenCalibration
	// contextRewrites counts compactions and tool-result trims. Either one
	// changes messages an earlier request already sent, so the next request
	// cannot be compared with that one for calibration.
	contextRewrites int
	modelContext    *modelcontext.Registry // single request-local boundary for every model handle
	// steerSink, when set, lets users append messages into the running turn.
	// Drained at every round boundary; nil disables mid-run injection.
	steerSink         types.SteerSink
	allowSteerOverrun bool // one extra ReAct round after a loop-end inject past MaxIterations
	steerOverruns     int  // how many times this turn has already used the extra round
	// backgroundRun, when set, supplies background-work notices and reminders
	// at the same two boundaries as steer. Nil disables them.
	backgroundRun   BackgroundRun
	workspaceLayout sandbox.WorkspaceLayout
	desktopEnabled  bool
	// suspendable lets a user prompt end the run so it can be resumed later;
	// suspendRequest is saved with the run for that (see EnableSuspension).
	suspendable    bool
	suspendRequest []byte
	// collaborationOnlySuspension limits suspension to collaboration waits.
	collaborationOnlySuspension bool
	// mode: whether the client renders prompt cards and can answer them.
	mode     types.RunMode
	progress turnProgress
	// Hold speculative parent prose until delegated work has been reviewed.
	holdCollaborationAnswer bool
	// masteryTurn is what a turn on a mastery path opens with, if any: the
	// path's status as the turn reads it, and the rulings the engine made on
	// the learner's card before the model was asked anything.
	masteryTurn *types.MasteryTurnOpening
	// masteryClosing reads the status of the path a turn is on as the turn
	// leaves it, when the turn has a word to add on it; see SetMasteryClosing.
	masteryClosing types.MasteryClosing
	// masteryLesson reports, as a turn that opened on an objective only to be
	// taught ends, whether its reply taught it; see SetMasteryLesson.
	masteryLesson types.MasteryLesson
	// masteryQuoteReader reads back, by id, the chunks a tutor's reply quotes
	// that no tool of the turn returned; see SetMasteryQuoteReader.
	masteryQuoteReader types.MasteryQuoteReader
	// hiddenAnswers are the final answers of the route's problems the learner
	// has yet to earn, and owed the same as this turn reads them (see
	// answer_guard.go). holdAnswer is whether the round being written has its
	// text held back until it is read for them, and answersRead whether a turn
	// that could design a route has had its answers — or its none.
	hiddenAnswers       []string
	owed                []string
	holdAnswer          bool
	answersRead         bool
	masteryAnswerReader types.MasteryAnswerReader
	// teaching is what the tutor wrote in this turn before its tool calls,
	// round by round: the lesson a question posed in the turn is put beside
	// (see noteTeaching).
	teaching []string
}

// maxSteerOverruns caps loop-end injects past MaxIterations. One extra round
// lets a last-moment nudge (a steered message or a background reminder) revise
// the answer; further injects stay queued for a follow-up turn instead of
// stretching the same run indefinitely.
const maxSteerOverruns = 1

// ImageDescriberFunc generates a text description of an image.
// Signature matches vlm.VLM.Predict so it can be injected without importing the vlm package.
type ImageDescriberFunc func(ctx context.Context, imgBytes []byte, prompt string) (string, error)

// NewAgentEngine creates a new agent engine
func NewAgentEngine(
	config *types.AgentConfig,
	chatModel chat.Chat,
	toolRegistry *agenttools.ToolRegistry,
	eventBus *event.EventBus,
	knowledgeBasesInfo []*KnowledgeBaseInfo,
	selectedDocs []*SelectedDocumentInfo,
	sessionID string,
	systemPromptTemplate string,
) *AgentEngine {
	if eventBus == nil {
		eventBus = event.NewEventBus()
	}
	tokenEst, err := agenttoken.NewEstimator()
	if err != nil {
		return nil
	}
	// The previous turn's measured scale, so this turn's first compaction
	// check is calibrated before it has a provider count of its own.
	tokenEst.SetScale(config.ContextTokenScale)
	engine := &AgentEngine{
		config:               config,
		toolRegistry:         toolRegistry,
		chatModel:            chatModel,
		eventBus:             eventBus,
		knowledgeBasesInfo:   knowledgeBasesInfo,
		selectedDocs:         selectedDocs,
		sessionID:            sessionID,
		systemPromptTemplate: systemPromptTemplate,
		tokenEstimator:       tokenEst,
		rawEstimator:         tokenEst.Unscaled(),
		modelContext:         modelcontext.NewRegistry(config.CitationsEnabled()),
	}

	engine.compactor = compaction.New(chatModel, tokenEst, compaction.Settings{
		Enabled:          true,
		MaxContextTokens: config.MaxContextTokens,
		ReserveTokens:    engine.contextReserveTokens(),
		KeepRecentTokens: config.CompactionKeepRecentTokens,
		MaxSummaryTokens: engine.getCompletionTokenBudget(),
		StallTimeout:     engine.getLLMStallTimeout(),
	})

	return engine
}

// SetQuestionOrigin records the knowledge source of a suggested question the
// user picked for this turn; nil clears it.
func (e *AgentEngine) SetQuestionOrigin(origin *QuestionOriginInfo) {
	e.questionOrigin = origin
}

// SetMasteryTurn records what a turn on a mastery path opens with: the path's
// status as this turn reads it, and the rulings the engine made on the
// learner's card before the model was asked anything; nil clears it.
func (e *AgentEngine) SetMasteryTurn(turn *types.MasteryTurnOpening) {
	e.masteryTurn = turn
	e.hiddenAnswers, e.owed = nil, nil
	e.teaching = nil
	if turn != nil {
		e.hiddenAnswers = append([]string(nil), turn.HiddenAnswers...)
	}
}

// SetMasteryClosing records how a turn on a mastery path closes: the reader of
// the route's status as the turn leaves it, asked once the tutor is done and
// only of a turn that touched the path; nil clears it.
func (e *AgentEngine) SetMasteryClosing(closing types.MasteryClosing) {
	e.masteryClosing = closing
}

// SetMasteryLesson records how a turn on a mastery path reports its lesson:
// asked once the tutor is done, of a turn whose reply explains enough to
// stand as teaching (see types.MasteryLesson); nil clears it.
func (e *AgentEngine) SetMasteryLesson(lesson types.MasteryLesson) {
	e.masteryLesson = lesson
}

// SetMasteryQuoteReader records how a turn on a mastery path reads back the
// chunks its reply quotes that no tool of the turn returned (see
// types.MasteryQuoteReader); nil clears it.
func (e *AgentEngine) SetMasteryQuoteReader(reader types.MasteryQuoteReader) {
	e.masteryQuoteReader = reader
}

// SetPageContext records the WeKnora page the user has open for this turn;
// nil clears it.
func (e *AgentEngine) SetPageContext(page *PageContextInfo) {
	e.pageContext = page
}

// SetAssistantName records the name the workspace gave the assistant; empty
// keeps the one in the system prompt.
func (e *AgentEngine) SetAssistantName(name string) {
	e.assistantName = name
}

// SetPinnedMentions sets per-turn @mention scope for MCP services and skills.
func (e *AgentEngine) SetPinnedMentions(mcpServices []*PinnedMCPServiceInfo, skills []*PinnedSkillInfo) {
	e.pinnedMCPServices = mcpServices
	e.pinnedSkills = skills
}

// SetWorkspaceLayout injects the session's real workspace into the system
// prompt. Host sessions must pass the user directory so the model does not
// keep listing /workspace.
func (e *AgentEngine) SetWorkspaceLayout(layout sandbox.WorkspaceLayout) {
	if e == nil {
		return
	}
	e.workspaceLayout = layout
}

// SetDesktopEnabled tells the system prompt that the session's sandbox has a
// graphical desktop the user can watch.
func (e *AgentEngine) SetDesktopEnabled(enabled bool) {
	if e == nil {
		return
	}
	e.desktopEnabled = enabled
}

func (e *AgentEngine) systemPromptOptions(ctx context.Context) *BuildSystemPromptOptions {
	opts := &BuildSystemPromptOptions{
		Language:         types.LanguageNameFromContext(ctx),
		Config:           e.appConfig,
		SkillInstallMode: e.config.SkillInstallMode(),
		MemoryPrompt:     e.memoryPrompt,
		ProtocolPrompt:   e.modelContext.ProtocolPrompt(),
		WorkspaceLayout:  e.workspaceLayout,
		DesktopEnabled:   e.desktopEnabled,
	}
	if e.skillsManager != nil && e.skillsManager.IsEnabled() {
		opts.SkillsMetadata = e.skillsManager.GetAllMetadata()
	}
	if e.toolRegistry != nil {
		opts.SelectedTools = e.toolRegistry.ListTools()
		if _, err := e.toolRegistry.GetTool("local_browser"); err == nil {
			metadata := make([]*skills.SkillMetadata, 0, len(opts.SkillsMetadata))
			for _, item := range opts.SkillsMetadata {
				if item != nil && item.Name != "browser" && item.Name != "browser-skill" {
					metadata = append(metadata, item)
				}
			}
			opts.SkillsMetadata = metadata
		}
		_, err := e.toolRegistry.GetTool(agenttools.ToolShellExec)
		opts.ShellExecEnabled = err == nil
	}
	return opts
}

func (e *AgentEngine) buildSystemPrompt(ctx context.Context) string {
	sections := BuildSystemPromptSections(
		e.knowledgeBasesInfo,
		e.config.WebSearchEnabled,
		e.systemPromptOptions(ctx),
		e.systemPromptTemplate,
	)
	for _, section := range sections {
		logger.Debugf(ctx, "[Agent][Prompt] section=%s bytes=%d", section.Name, len(section.Content))
	}
	prompt := renderSystemPromptSections(sections) + e.collaborationGuidance()
	if e.tutorsMastery() {
		// The run shares repeated mastery state across its tool results
		// (shareMasteryState); a reference is only as good as its reading.
		prompt += mastery.StateReferenceNotice
	}
	if e.runNote != "" {
		prompt += "\n\n" + e.runNote
	}
	return prompt
}

// SetRunNote adds note to the end of this run's system prompt.
func (e *AgentEngine) SetRunNote(note string) {
	e.runNote = strings.TrimSpace(note)
}

// SetMemoryPrompt supplies the long-term memory envelope for this run. Empty
// input leaves the system prompt untouched.
func (e *AgentEngine) SetMemoryPrompt(prompt string) {
	e.memoryPrompt = prompt
}

// NewAgentEngineWithSkills creates a new agent engine with skills support
func NewAgentEngineWithSkills(
	config *types.AgentConfig,
	chatModel chat.Chat,
	toolRegistry *agenttools.ToolRegistry,
	eventBus *event.EventBus,
	knowledgeBasesInfo []*KnowledgeBaseInfo,
	selectedDocs []*SelectedDocumentInfo,
	sessionID string,
	systemPromptTemplate string,
	skillsManager *skills.Manager,
) *AgentEngine {
	engine := NewAgentEngine(
		config,
		chatModel,
		toolRegistry,
		eventBus,
		knowledgeBasesInfo,
		selectedDocs,
		sessionID,
		systemPromptTemplate,
	)
	engine.skillsManager = skillsManager
	return engine
}

// SetAppConfig sets the application config for prompt template resolution.
// This allows the engine to read default prompts from config/prompt_templates/ YAML files.
func (e *AgentEngine) SetAppConfig(cfg *appconfig.Config) {
	e.appConfig = cfg
}

// SetImageDescriber sets the VLM function for generating text descriptions of images
// in tool results. When set and the chat model cannot view images, tool result
// images are described while their tool call runs and the descriptions are
// appended to the tool message content.
func (e *AgentEngine) SetImageDescriber(fn ImageDescriberFunc) {
	e.imageDescriber = fn
	e.imageDescribeSlots = make(chan struct{}, toolImageDescribeConcurrency)
}

// describeToolImages runs inside the tool call, so the UI keeps showing the
// call as running while the vision model works and the description lands in
// the tool result the user sees.
func (e *AgentEngine) describeToolImages(ctx context.Context, result *types.ToolResult) {
	if result == nil || !result.Success || len(result.Images) == 0 || e.imageDescriber == nil ||
		(e.config != nil && e.config.ChatModelSupportsVision) {
		return
	}
	if len(result.ImageDescriptions) != len(result.Images) {
		result.ImageDescriptions = e.describeImages(ctx, result.Images, toolImagePrompts(result))
	}
	if result.Data != nil {
		result.Data["image_descriptions"] = result.ImageDescriptions
	}
}

// SetSkillsManager sets the skills manager for the engine
func (e *AgentEngine) SetSkillsManager(manager *skills.Manager) {
	e.skillsManager = manager
}

// GetSkillsManager returns the skills manager
func (e *AgentEngine) GetSkillsManager() *skills.Manager {
	return e.skillsManager
}

// estimateCurrentTokens returns the best estimate of the current context token
// count:
//
//   - When API usage from a previous round is available, that number is the
//     baseline (the provider already billed tools + system + history) and only
//     the messages appended since then are BPE-estimated.
//   - Otherwise it is a pure message-size estimate. Tool schemas are NOT
//     added here. Adding 232 tool schemas (~105k) to a 12k conversation made
//     every round look over the 111k threshold even after a successful
//     compaction.
//
// The baseline already contains the assistant reply, as the `output` half of
// the round that produced it. So the delta must start *after* that reply.
func (e *AgentEngine) estimateCurrentTokens(messages []chat.Message) int {
	if baseline := contextTokensFromUsage(e.lastUsage); baseline > 0 &&
		e.lastSentMsgCount > 0 && e.lastSentMsgCount <= len(messages) {
		return baseline + e.tokenEstimator.EstimateMessages(messages[e.deltaStart(messages):])
	}
	return e.tokenEstimator.EstimateMessages(messages)
}

// deltaStart is the first message not already accounted for by e.lastUsage.
func (e *AgentEngine) deltaStart(messages []chat.Message) int {
	start := e.lastSentMsgCount
	// The reply to the previous request lands here. Its tokens are the usage's
	// completion half, so skip it — but only if it is really there, since a
	// failed round appends nothing.
	if start < len(messages) && messages[start].Role == "assistant" {
		start++
	}
	return start
}

// contextTokensFromUsage reduces a usage report to the size of the context it
// describes. Cache counters are not added in: WeKnora normalizes PromptTokens
// to the provider's full input count, with read/write/miss as descriptive
// subsets of it (see types.TokenUsage.SetPromptCacheUsage).
func contextTokensFromUsage(usage types.TokenUsage) int {
	if usage.TotalTokens > 0 {
		return usage.TotalTokens
	}
	return usage.PromptTokens + usage.CompletionTokens
}

// Execute executes the agent with conversation history and streaming output
// All events are emitted to EventBus and handled by subscribers (like Handler layer)
func (e *AgentEngine) Execute(
	ctx context.Context,
	sessionID, messageID, query string,
	llmContext []chat.Message,
	imageURLs ...[]string,
) (*types.AgentState, error) {
	logger.Infof(ctx, "[Agent] Starting execution: session=%s, message=%s, query_len=%d, context_msgs=%d",
		sessionID, messageID, len(query), len(llmContext))
	// Ensure tools are cleaned up after execution
	defer e.toolRegistry.Cleanup(ctx)

	common.PipelineInfo(ctx, "Agent", "execute_start", map[string]interface{}{
		"session_id":   sessionID,
		"message_id":   messageID,
		"query":        query,
		"context_msgs": len(llmContext),
	})

	// Open a top-level Langfuse span so the agent run — including every
	// round's LLM call and every tool execution — groups under a single
	// node in the Langfuse UI instead of being flat children of the HTTP
	// trace. No-op when Langfuse is disabled.
	imgCount := 0
	if len(imageURLs) > 0 {
		imgCount = len(imageURLs[0])
	}
	kbIDs := make([]string, 0, len(e.knowledgeBasesInfo))
	for _, kb := range e.knowledgeBasesInfo {
		if kb != nil {
			kbIDs = append(kbIDs, kb.ID)
		}
	}
	spanCtx, agentSpan := langfuse.GetManager().StartSpan(ctx, langfuse.SpanOptions{
		Name: "agent.execute",
		Input: map[string]interface{}{
			"query":        truncateRunes(query, langfuseQueryPreview),
			"query_len":    len(query),
			"context_msgs": len(llmContext),
			"image_count":  imgCount,
		},
		Metadata: map[string]interface{}{
			"session_id":          sessionID,
			"message_id":          messageID,
			"max_iterations":      e.config.MaxIterations,
			"parallel_tool_calls": e.config.ParallelToolCalls,
			"web_search":          e.config.WebSearchEnabled,
			"multi_turn":          e.config.MultiTurnEnabled,
			"knowledge_base_ids":  kbIDs,
			"allowed_tools":       e.config.AllowedTools,
		},
	})
	ctx = spanCtx

	// Initialize state
	state := &types.AgentState{
		RoundSteps:    []types.AgentStep{},
		KnowledgeRefs: []*types.SearchResult{},
		IsComplete:    false,
		CurrentRound:  0,
		// A turn that measures no scale of its own (no tool call, so no two
		// requests to compare) passes on the one it started from, so the
		// newest turn always carries the latest known scale and the loader
		// never has to look past its first page for one.
		TurnUsage: types.TokenUsage{ContextTokenScale: e.config.ContextTokenScale},
	}
	// What the engine ruled before the model was asked anything belongs to the
	// turn's record from its first moment.
	e.recordOpeningRulings(ctx, state, sessionID)

	// Build system prompt using progressive RAG prompt
	// If skills are enabled, include skills metadata (Level 1 - Progressive Disclosure)
	systemPrompt := e.buildSystemPrompt(ctx)
	logger.Debugf(ctx, "[Agent] SystemPrompt: %d chars", len(systemPrompt))

	// Initialize messages with history
	var imgs []string
	if len(imageURLs) > 0 {
		imgs = imageURLs[0]
	}
	e.beginTurn(query, imgs, state)
	messages := e.buildMessagesWithLLMContext(systemPrompt, query, sessionID, llmContext, imgs)
	if e.toolRegistry != nil {
		e.toolRegistry.RememberMCPHistory(messages)
		e.toolRegistry.RefreshMCPTools(ctx)
	}

	// Get tool definitions for function calling
	tools := e.buildToolsForLLM()
	toolListStr := strings.Join(listToolNames(tools), ", ")
	logger.Infof(ctx, "[Agent] Ready: %d messages, %d tools [%s], mcp_catalog=%d chars, %d images",
		len(messages), len(tools), toolListStr, mcpCatalogDescriptionLen(tools), len(imgs))
	common.PipelineInfo(ctx, "Agent", "tools_ready", map[string]interface{}{
		"session_id": sessionID,
		"tool_count": len(tools),
		"tools":      toolListStr,
	})

	_, err := e.executeLoop(ctx, state, query, messages, tools, sessionID, messageID)
	if err != nil {
		logger.Errorf(ctx, "[Agent] Execution failed: %v", err)
		e.eventBus.Emit(ctx, event.Event{
			ID:        generateEventID("error"),
			Type:      event.EventError,
			SessionID: sessionID,
			Data: event.ErrorData{
				Error:     err.Error(),
				Stage:     "agent_execution",
				SessionID: sessionID,
			},
		})
		finishAgentSpan(agentSpan, state, err)
		return nil, err
	}

	logger.Infof(ctx, "[Agent] Completed: %d rounds, %d steps, complete=%v",
		state.CurrentRound, len(state.RoundSteps), state.IsComplete)
	common.PipelineInfo(ctx, "Agent", "execute_complete", map[string]interface{}{
		"session_id": sessionID,
		"rounds":     state.CurrentRound,
		"steps":      len(state.RoundSteps),
		"complete":   state.IsComplete,
	})
	finishAgentSpan(agentSpan, state, nil)
	return state, nil
}

// recordOpeningRulings puts the rulings the engine made before this turn
// started on the turn's record, and publishes them as the tool results they
// are.
func (e *AgentEngine) recordOpeningRulings(ctx context.Context, state *types.AgentState, sessionID string) {
	if e.masteryTurn == nil {
		return
	}
	for _, step := range e.masteryTurn.Steps {
		e.publishRuling(ctx, state, sessionID, step)
	}
}

// recordClosingStatus keeps the route's status with the turn that finished
// the route, or reopened it, and publishes it as the status tool's result —
// after everything the tutor said, as the turn's last word on the route. Only
// a turn that touched the path can have left it other than it opened, so only
// such a turn is asked: one that ran a tool on it, or one whose lesson was
// reported — a lesson is recorded by the turn itself, and the turn that
// teaches the last objective of a route is the one that finishes it.
// Whatever goes wrong reading the status leaves the turn as the tutor made
// it.
func (e *AgentEngine) recordClosingStatus(ctx context.Context, state *types.AgentState, sessionID string,
	lessonReported bool,
) {
	if e.masteryClosing == nil || !(lessonReported || touchedMasteryPath(state.RoundSteps)) {
		return
	}
	step, err := e.masteryClosing(ctx, e.masteryTurn != nil && e.masteryTurn.Complete)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the route's status could not be read as the turn ended, session %s: %v",
			sessionID, err)
		return
	}
	if step == nil {
		return
	}
	// It comes after the tutor's last round, and is kept there.
	step.Iteration = state.CurrentRound
	e.publishRuling(ctx, state, sessionID, *step)
}

// recordMasteryLesson reports the turn's lesson to the path, before the
// status is read as the turn leaves it: the reply the learner read, the
// objective the learner asked the turn to teach (see lessonAsked), and the
// message the learner opened the turn with. It reports whether the path was
// told.
func (e *AgentEngine) recordMasteryLesson(ctx context.Context, state *types.AgentState) bool {
	if e.masteryLesson == nil || e.masteryTurn == nil || !e.lessonGiven(state) {
		return false
	}
	reply := agenttools.StripThinkBlocks(state.FinalAnswer)
	if err := e.masteryLesson(ctx, reply, e.lessonAsked(state), e.turnQuery()); err != nil {
		logger.Warnf(ctx, "[Mastery] the lesson of the turn could not be recorded, session %s: %v",
			e.sessionID, err)
		return false
	}
	return true
}

// lessonGiven reports a turn that may be read for the lessons it gave. The
// turn ended whole, and either the tutor's answer or the learner's own
// message says enough to have settled something — a turn cut short, or one
// that answered in a line, settled nothing — and it did not lay the route
// out again, for a route's own outline names every objective on it and
// explains none. Every other turn is read for what it settled, which the
// path rules on from the turn itself: a tutor teaches in the turn the
// learner asked their question in, not only in the turn that opened on an
// objective to teach, and a learner who states what they know in their own
// words has shown it, whatever the turn opened on.
func (e *AgentEngine) lessonGiven(state *types.AgentState) bool {
	if !state.IsComplete || routeDesigned(state.RoundSteps) {
		return false
	}
	return mastery.Teaches(agenttools.StripThinkBlocks(state.FinalAnswer)) || mastery.Teaches(e.turnQuery())
}

// lessonAsked is the objective the learner asked this turn to be taught, and
// nothing else: the turn opened on an objective that asks for nothing but
// teaching, the learner asked for that lesson — the route's own card asks
// for the turn that starts it in its own words, which are the learner's "go
// on" — and the turn did not set that objective aside. Any other turn names
// nothing, however long its reply: a reply to "看一下学习进度" is a progress
// report, and only what a reply itself explains is taught.
func (e *AgentEngine) lessonAsked(state *types.AgentState) string {
	if e.masteryTurn.TeachOnly == "" || objectiveSetAside(state.RoundSteps) {
		return ""
	}
	if e.masteryTurn.Seed == mastery.ConfirmSeed || mastery.ContinuesLesson(e.turnQuery()) {
		return e.masteryTurn.TeachOnly
	}
	return ""
}

// objectiveSetAside reports a turn that ran one of the tutor's tools that
// moves the route on from the objective it opened on: a question declined, an
// objective deferred. What the tutor taught after that was something else,
// and is not the lesson this turn opened for.
func objectiveSetAside(steps types.AgentSteps) bool {
	for _, step := range steps {
		for _, call := range step.ToolCalls {
			switch call.Name {
			case agenttools.ToolMasterySkipQuestion, agenttools.ToolMasteryDeferObjective:
				return true
			}
		}
	}
	return false
}

// routeDesigned reports a turn that laid the route out again.
func routeDesigned(steps types.AgentSteps) bool {
	for _, step := range steps {
		for _, call := range step.ToolCalls {
			if call.Name == agenttools.ToolMasteryDesignPath {
				return true
			}
		}
	}
	return false
}

// touchedMasteryPath reports a turn that ran one of the tutor's tools on the
// path other than the one that only reads it: the tutor's own call, or the
// engine's ruling on a card. It is the service's rule for which run holds a
// path (see masteryReachesAPath), read off what the turn did.
func touchedMasteryPath(steps types.AgentSteps) bool {
	for _, step := range steps {
		for _, call := range step.ToolCalls {
			if call.Name != agenttools.ToolMasteryStatus && agenttools.IsMasteryTool(call.Name) {
				return true
			}
		}
	}
	return false
}

// publishRuling puts one of the engine's own records on the turn's, and
// publishes it as the tool result it is: the card the learner answered shows
// its verdict at once, and again after a reload, since the record is what
// persists. It is not the model's call — nothing here hands it to the model,
// whose briefing states the ruling instead — and no round of the loop counts
// it as work it did.
func (e *AgentEngine) publishRuling(ctx context.Context, state *types.AgentState, sessionID string,
	step types.AgentStep,
) {
	state.RoundSteps = append(state.RoundSteps, step)
	for _, call := range step.ToolCalls {
		e.eventBus.Emit(ctx, event.Event{
			ID:        call.ID + "-tool-hint",
			Type:      event.EventAgentToolCall,
			SessionID: sessionID,
			Data: event.AgentToolCallData{
				ToolCallID: call.ID,
				ToolName:   call.ExecutionName(),
				Arguments: agenttools.SanitizeToolCallArgsForClient(
					call.ExecutionName(), call.ExecutionArgs()),
				Iteration: step.Iteration,
				Hint:      formatToolHint(call.ExecutionName(), call.ExecutionArgs()),
			},
		})
		e.emitToolOutcome(ctx, call, step.Iteration, sessionID)
	}
}

// withTurnOpening keeps a mastery turn's opening with the turn's record: the
// status snapshot it opened on and the engine's rulings, on the first step —
// where the rulings already are when it made any. A later turn replays it, as
// DeepTutor's tutor reads every earlier snapshot and seed; kept nowhere, the
// next turn would know only what its own snapshot says now. A turn that
// recorded no step gets one to carry it.
func withTurnOpening(steps types.AgentSteps, opening *types.MasteryTurnOpening) types.AgentSteps {
	// An opening that says the status is unknown keeps nothing: none of it
	// was read, and the next turn reads the path again.
	if opening == nil || opening.Unavailable != "" || (opening.Snapshot == "" && opening.Seed == "") {
		return steps
	}
	for i := range steps {
		if steps[i].Opening != nil {
			return steps
		}
	}
	kept := &types.TurnOpening{Snapshot: opening.Snapshot, Ruling: opening.Seed}
	if len(steps) == 0 {
		return types.AgentSteps{{Iteration: 0, Timestamp: time.Now().UTC(), Opening: kept}}
	}
	keptSteps := append(types.AgentSteps(nil), steps...)
	keptSteps[0].Opening = kept
	return keptSteps
}

// isOpeningRuling reports a step that holds only what the engine recorded
// before the model was asked anything: rulings it made on the learner's card,
// or a snapshot a turn opened on when it ruled nothing. The turn's record,
// never the model's work, so it is not handed back as calls the model made.
func isOpeningRuling(step types.AgentStep) bool {
	if len(step.ToolCalls) == 0 {
		return step.Opening != nil
	}
	for _, call := range step.ToolCalls {
		if !types.IsMasteryToolCallID(call.ID) {
			return false
		}
	}
	return true
}

// finishAgentSpan records the final outcome of an agent execution onto the
// top-level Langfuse span. Extracted so the same payload is used for both
// success and error return paths in Execute().
func finishAgentSpan(span *langfuse.Span, state *types.AgentState, err error) {
	if span == nil {
		return
	}
	totalToolCalls := 0
	for _, step := range state.RoundSteps {
		totalToolCalls += len(step.ToolCalls)
	}
	output := map[string]interface{}{
		"rounds":           state.CurrentRound,
		"steps":            len(state.RoundSteps),
		"tool_calls":       totalToolCalls,
		"complete":         state.IsComplete,
		"final_answer_len": len(state.FinalAnswer),
		"final_answer":     truncateRunes(state.FinalAnswer, langfuseQueryPreview),
	}
	span.Finish(output, map[string]interface{}{
		"rounds":     state.CurrentRound,
		"steps":      len(state.RoundSteps),
		"tool_calls": totalToolCalls,
		"complete":   state.IsComplete,
	}, err)
}

// truncateRunes caps s to n runes and appends "…" when truncated. Identical
// in spirit to the helper in act.go, but kept locally so both files stay
// independent and the truncation budget can diverge if needed.
func truncateRunes(s string, n int) string {
	if n <= 0 || s == "" {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// withinIterationBudget reports whether another ReAct round is allowed.
// A negative MaxIterations is unlimited: the loop still stops on a natural
// finish, user cancel, empty-response retries, or a repeated-content stall.
func (e *AgentEngine) withinIterationBudget(round int) bool {
	if e.config == nil {
		return false
	}
	if e.config.UnlimitedIterations() {
		return true
	}
	return round < e.config.MaxIterations
}

// loopGuards is the per-turn state the ReAct loop uses to notice it is not
// making progress. The counters cover empty answers, repeated answers,
// completion-token cutoffs and tool calls that stop yielding new evidence.
// It also follows what became of a mastery quiz the turn selected.
type loopGuards struct {
	// emptyRetries counts nudges sent after a stop with no content.
	emptyRetries         int
	pendingRuntimeNotice string
	childAnswerRevised   bool
	// quizRequested is whether the model called mastery_quiz this turn, and
	// cardPosted whether a mastery card of its reached the learner. A question
	// is delivered by its card or not at all: with the first set and the second
	// not, a reply in prose is not an answer.
	quizRequested     bool
	cardPosted        bool
	quizDeliveryUrged bool
	// quizHeld is whether a question the tutor posed this turn was put back
	// for teaching: such a call selected nothing, and the tutor may end the
	// turn on the explanation alone.
	quizHeld bool
	// nextAction is what the route's next step asks for, nextObjective the
	// objective it names, and nextGate the gate that objective has to clear:
	// as the turn opened on them, and as the latest of the turn's mastery
	// results reported them. A step that asks for a question has a reply that
	// poses none sent back (see questionDue).
	nextAction    string
	nextObjective string
	nextGate      string
	// cardAnnounced is whether a round of the turn told the learner a card
	// was there and posted none.
	cardAnnounced bool
	// questionUrgedAgain is whether the turn was sent back a second time for
	// the question its route asks for (see roundSentBack).
	questionUrgedAgain bool
	// answerUrged is whether a round was already sent back for stating an
	// answer the learner has yet to earn (see answer_guard.go), and
	// languageUrged for its language (see answer_language.go). sendBacks
	// counts every round the turn sent back: see maxSendBacksPerTurn.
	answerUrged   bool
	languageUrged bool
	sendBacks     int
	// consecutiveSameContent counts plain rounds that repeated the previous
	// plain round verbatim, an identical lack of content included.
	consecutiveSameContent int
	// sawPlainRound records whether lastResponseContent holds a real
	// observation yet, so the first plain round of a turn is never counted as
	// a repeat of the zero value.
	sawPlainRound       bool
	lastResponseContent string
	// consecutiveLength counts rounds in a row that the provider cut off at
	// the completion-token cap.
	consecutiveLength int
	tools             toolLoopGuard
}

// noteMasteryDelivery records what a round's mastery calls came to: a quiz the
// model selected, and a card of its that reached the learner.
func (g *loopGuards) noteMasteryDelivery(calls []types.ToolCall) {
	for _, call := range calls {
		if agenttools.IsMasteryQuizTool(call.Name) {
			// A call put back for teaching selected no question: the tutor owes
			// no card and may end its turn with the explanation alone.
			if agenttools.IsTeachFirstRefusal(call.Result) {
				g.quizHeld = true
			} else {
				g.quizRequested = true
			}
		}
		if action, objective, gate := agenttools.NextStepOf(call.Name, call.Result); action != "" {
			g.nextAction, g.nextObjective, g.nextGate = action, objective, gate
		}
	}
	if masteryCardPosted(calls) {
		g.cardPosted = true
	}
}

// quizUndelivered reports whether the turn selected a mastery_quiz and has yet
// to put its question on the learner's card. Such a turn is not answered by
// prose: the learner answers the card, and there is none to answer.
func (g *loopGuards) quizUndelivered() bool {
	return g.quizRequested && !g.cardPosted
}

// questionDue reports whether the route asks the turn for a question it did
// not pose, read with text, the reply that would end the turn. Two ways:
// the next step is one that is worked by asking, and nothing holds a question
// back; or the step is to teach an objective first and the reply has taught it
// — teach, then ask — on a gate a question clears. A question put back for
// teaching owes no card on a step that asks for one: the tutor was told by the
// refusal. It is owed by the lesson that follows: a tutor that quizzed before
// teaching, was refused, taught, and then ended its turn leaves the learner
// reading "the check below" over no card. An objective that waits for a lesson
// the reply does not give owes none either, and nor does a gate an assessed
// explanation clears: that is asked for in the tutor's own words. turn is what
// the turn opened on; nil on a conversation that is on no route, where nothing
// asks.
func (g *loopGuards) questionDue(turn *types.MasteryTurnOpening, text string) bool {
	if turn == nil || g.cardPosted || g.nextObjective == "" {
		return false
	}
	if mastery.AsksForQuestion(g.nextAction) && !g.waitingForLesson(turn) {
		return !g.quizHeld
	}
	return g.taughtWaiting(turn, text)
}

// waitingForLesson reports whether the objective the route's next step names
// is one a question waits for the tutor to teach first.
func (g *loopGuards) waitingForLesson(turn *types.MasteryTurnOpening) bool {
	return turn != nil && turn.TeachFirst[g.nextObjective] != ""
}

// taughtWaiting reports whether text is the lesson of an objective a question
// waited for, on a gate a question clears: the objective is taught now, and
// the question that follows the lesson is what the turn owes — whether the
// step it was cut for was to teach it or to practise it.
func (g *loopGuards) taughtWaiting(turn *types.MasteryTurnOpening, text string) bool {
	return g.waitingForLesson(turn) && g.nextGate == "quantitative" && mastery.Teaches(text)
}

// questionOwed is the notice a finishing round is sent back with when the
// turn leaves the learner without a question it led them to expect, or "" when
// it leaves none. Four ways lead there, and all end in a learner reading an
// answer with nothing to answer on: the turn selected mastery_quiz and no card
// reached them; or — having selected nothing — the reply asks its question in
// prose (see mastery.PosesQuestionInProse); or it announces the card by how
// one is introduced (see mastery.AnnouncesQuestionCard): "here is the
// question:" over nothing; or the route itself asks for a question, and the
// reply gives none whatever it calls it (see questionDue). A card that was
// posted this turn settles all.
//
// The route's question comes first where it is owed. The two readings of a
// reply that says a question is coming each let it finish without one — right
// on a step that is worked by teaching, and wrong on one the route works by
// asking, where the learner is left to ask for the card a second time.
func (e *AgentEngine) questionOwed(response *types.ChatResponse, guards *loopGuards) string {
	if guards.cardPosted {
		return ""
	}
	if guards.quizUndelivered() {
		return quizUndeliveredNotice
	}
	text := agenttools.StripThinkBlocks(response.Content)
	if guards.questionDue(e.masteryTurn, text) {
		if mastery.AnnouncesQuestionCard(text) != mastery.NoCardAnnouncement {
			guards.cardAnnounced = true
		}
		return questionDueNotice(guards.nextAction, guards.taughtWaiting(e.masteryTurn, text))
	}
	if e.masteryTurn != nil && mastery.PosesQuestionInProse(text) {
		return proseQuestionNotice
	}
	if e.masteryTurn == nil && !e.masteryTutor() {
		return ""
	}
	if mastery.AnnouncesQuestionCard(text) != mastery.NoCardAnnouncement {
		guards.cardAnnounced = true
		if e.masteryTurn == nil && mastery.AnnouncesRouteCard(text) {
			return routeAnnouncedNotice
		}
		return cardAnnouncedNotice
	}
	return ""
}

// maxSendBacksPerTurn is how many rounds a turn may be sent back for what its
// reply left the learner without: each reason is said once, and a turn is not
// spent rewriting itself. The question a route asks for is said twice (see
// roundSentBack): a turn that ends without it costs the learner a turn of
// their own.
const maxSendBacksPerTurn = 2

// roundSentBack is the notice a finishing round is sent back with, and the
// guard that says it was; "" and nil when the round may stand as the turn's
// answer. What a reply owes the learner is read in the order of how much it
// leaves them with: an answer they have yet to earn, then a question with no
// card, then a reply in another language than theirs. Each is said once a turn
// — except the question a route asks for, which is said once more, in the
// notice that leaves one thing to do, when the reply sent back for it came
// back without the call.
func (e *AgentEngine) roundSentBack(response *types.ChatResponse, guards *loopGuards) (string, *bool) {
	if !guards.answerUrged {
		if notice := e.answerLeakNotice(response); notice != "" {
			return notice, &guards.answerUrged
		}
	}
	if !guards.quizDeliveryUrged {
		if owed := e.questionOwed(response, guards); owed != "" {
			return owed, &guards.quizDeliveryUrged
		}
	}
	if guards.quizDeliveryUrged && !guards.questionUrgedAgain &&
		e.questionOutstanding(guards, agenttools.StripThinkBlocks(response.Content)) {
		return questionDueLastNotice(guards.nextAction), &guards.questionUrgedAgain
	}
	if !guards.languageUrged {
		if notice := e.answerLanguageNotice(response); notice != "" {
			return notice, &guards.languageUrged
		}
	}
	return "", nil
}

// callsMasteryCard reports whether a reply asks for a mastery card.
func callsMasteryCard(response *types.ChatResponse) bool {
	for _, tc := range response.ToolCalls {
		if agenttools.IsMasteryCardTool(tc.Function.Name) {
			return true
		}
	}
	return false
}

// masteryCardPosted reports whether any of the calls put a mastery card in
// front of the learner: a call for one that succeeded.
func masteryCardPosted(calls []types.ToolCall) bool {
	for _, call := range calls {
		if agenttools.IsMasteryCardTool(call.Name) && call.Result != nil && call.Result.Success {
			return true
		}
	}
	return false
}

// publishProgress retracts the round's plain text from the answer area: text
// streamed live that the turn went on from was a preamble to further work, not
// the answer. The progress event carries the answer's own event id, which is
// how the stream handler and the client are told to relocate it, and the step
// keeps it as the same thing. Nothing is published for a round without text.
func (e *AgentEngine) publishProgress(
	ctx context.Context, state *types.AgentState, response *types.ChatResponse,
	step *types.AgentStep, sessionID string,
) {
	progress := agenttools.StripThinkBlocks(response.Content)
	if strings.TrimSpace(progress) == "" {
		return
	}
	// What states an answer the learner has yet to earn is not shown at all:
	// read here, it stays out of the progress and off the record of the step
	// (see answer_guard.go).
	if e.unearnedAnswer(progress) != "" {
		step.Thought = ""
		return
	}
	step.Progress = progress
	progressID := response.AnswerEventID
	if progressID == "" {
		progressID = generateEventID("collaboration-progress")
	}
	step.ProgressEventID = progressID
	_ = e.eventBus.Emit(ctx, event.Event{
		ID: progressID, Type: event.EventAgentProgress, SessionID: sessionID,
		Data: event.AgentProgressData{Content: progress, Iteration: state.CurrentRound},
	})
}

// closeAnswerStream emits the Done:true marker for an answer that is actually
// finishing. Loop-end inject skips this so the client does not drop isReplying
// while the engine continues. truncated rides along on the marker because an
// answer streamed live only finds out about the completion cap at the close.
func (e *AgentEngine) closeAnswerStream(ctx context.Context, sessionID, answerID string, truncated bool) {
	if e.eventBus == nil || answerID == "" {
		return
	}
	_ = e.eventBus.Emit(ctx, event.Event{
		ID:        answerID,
		Type:      event.EventAgentFinalAnswer,
		SessionID: sessionID,
		Data: event.AgentFinalAnswerData{
			Content:   "",
			Done:      true,
			Truncated: truncated,
		},
	})
}

// finishStalledTurn ends a turn that a guard stopped rather than the model.
// Whatever text the last round produced stands as the answer; when the round
// produced none, a fallback says why instead of completing with an empty
// message. The answer stream is closed here because no natural-stop path will
// reach it once the loop breaks.
func (e *AgentEngine) finishStalledTurn(
	ctx context.Context,
	state *types.AgentState,
	sessionID string,
	response *types.ChatResponse,
	truncated bool,
) {
	// Text that arrived alongside tool calls is a preamble — "let me look that
	// up" — from a round that meant to keep working. Presenting it as the final
	// answer would show an opening line and call the turn finished, so the
	// fallback speaks for it instead.
	answer := response.Content
	if len(response.ToolCalls) > 0 {
		answer = ""
	}
	answerID := ""
	if response.AnswerStreamed && answer != "" {
		answerID = response.AnswerEventID
	}
	// Text no stream carried is read for an answer the learner has yet to earn
	// before it is handed over (see answer_guard.go).
	if !response.AnswerStreamed {
		answer = e.readableText(answer)
	}
	if strings.TrimSpace(answer) == "" {
		answer = stalledAnswerFallback
		if truncated {
			answer = truncatedAnswerFallback
		}
		answerID = ""
	}
	// No answer stream reached the client for this text: the round never
	// streamed it, or it is the fallback just chosen. Emit it once so the turn
	// does not end on a Done marker for content the client never saw.
	if answerID == "" && e.eventBus != nil {
		answerID = generateEventID("answer")
		_ = e.eventBus.Emit(ctx, event.Event{
			ID:        answerID,
			Type:      event.EventAgentFinalAnswer,
			SessionID: sessionID,
			Data: event.AgentFinalAnswerData{
				Content:   answer,
				Done:      false,
				Truncated: truncated,
			},
		})
	}
	e.closeAnswerStream(ctx, sessionID, answerID, truncated)
	state.FinalAnswer = answer
	state.IsComplete = true
}

func (e *AgentEngine) maxIterationsDisplay() string {
	if e.config != nil && e.config.UnlimitedIterations() {
		return "unlimited"
	}
	n := 0
	if e.config != nil {
		n = e.config.MaxIterations
	}
	return fmt.Sprintf("%d", n)
}

// executeLoop executes the main ReAct loop
// All events are emitted through EventBus with the given sessionID
func (e *AgentEngine) executeLoop(
	ctx context.Context,
	state *types.AgentState,
	query string,
	messages []chat.Message,
	tools []chat.Tool,
	sessionID string,
	messageID string,
) (*types.AgentState, error) {
	if e.collaboration != nil {
		var stop func()
		ctx, stop = e.collaboration.Start(ctx)
		defer stop()
		e.bindCollaborationInput(sessionID, messageID)
	}
	startTime := time.Now()
	common.PipelineInfo(ctx, "Agent", "loop_start", map[string]interface{}{
		"max_iterations": e.config.MaxIterations,
	})

	// Guarantee exactly-one EventAgentComplete emission on every exit path
	// (normal finish, ctx cancel observed at the loop head, or iteration error
	// bubbling up while ctx was cancelled). The emission triggers
	// agent_stream_handler.handleComplete, which is where state.RoundSteps
	// (thinking + tool_call history) gets written onto assistantMessage.AgentSteps
	// so it can be persisted by the caller's defer. Use WithoutCancel so a
	// cancelled ctx does not short-circuit the emit on the stop path.
	completionEmitted := false
	emitCompletion := func() {
		if completionEmitted {
			return
		}
		completionEmitted = true
		e.emitCompletionEvent(context.WithoutCancel(ctx), state, sessionID, messageID, startTime)
	}
	defer emitCompletion()
	if e.collaboration != nil {
		defer func() {
			b := e.collaboration
			if b.Child == nil && ctx.Err() != nil && state.Suspended == nil {
				g, err := b.Runtime.Store.Read(context.WithoutCancel(ctx), b.Scope)
				if err == nil && g.Status == "active" && g.ParentWait != nil && g.ParentOwner == b.ParentOwner {
					state.Suspended = &types.PromptSuspension{
						PromptID: b.Scope.ID,
						Kind:     "collaboration_wait",
						Detached: true,
					}
				}
			}
			b.End(state.Suspended != nil)
		}()
	}

	if e.collaboration != nil && e.collaboration.Child == nil {
		if err := e.collaboration.Runtime.Store.Change(e.collaboration.Context(ctx),
			e.collaboration.Scope,
			func(g *collaboration.Group) error {
				if g.RootQuery == "" {
					g.RootQuery = string([]rune(query)[:min(len([]rune(query)), 16000)])
				}
				return nil
			}); err != nil {
			return state, err
		}
	}

	guards := e.turnGuards()
loop:
	for e.withinIterationBudget(state.CurrentRound) || e.allowSteerOverrun {
		e.allowSteerOverrun = false
		// Check for context cancellation (request timeout, user cancel, etc.)
		select {
		case <-ctx.Done():
			logger.Warnf(ctx, "[Agent] Context cancelled at round %d: %v",
				state.CurrentRound+1, ctx.Err())
			// Try to salvage existing results
			if totalTC := countTotalToolCalls(state.RoundSteps); totalTC > 0 {
				logger.Infof(ctx, "[Agent] Synthesizing final answer from %d existing tool results",
					totalTC)
				_ = e.streamFinalAnswerToEventBus(ctx, query, state, sessionID, messages)
				state.IsComplete = true
			}
			return state, ctx.Err()
		default:
		}

		// A slow startup, OAuth discovery or explicit refresh may have produced
		// new definitions since the previous response. Publish them only here,
		// after all previous tool calls have finished, and rebuild the wire list.
		if e.toolRegistry != nil {
			e.toolRegistry.RefreshMCPTools(ctx)
			tools = e.buildToolsForLLM()
		}

		// Each iteration runs inside an "agent.round.<N>" Langfuse span.
		// We execute the body in a closure so `defer span.Finish()` fires at
		// every exit path (break/continue/next) without having to sprinkle
		// manual finish calls throughout the many branches below.
		outcome, iterErr := e.runReActIteration(ctx, state, &messages, tools,
			sessionID, messageID, query, guards)
		if iterErr != nil {
			return state, iterErr
		}
		switch outcome {
		case iterOutcomeContinue:
			continue loop
		case iterOutcomeBreak:
			break loop
		case iterOutcomeNext:
			state.CurrentRound++
		}
	}

	// If loop finished without final answer, generate one — but skip this
	// when the context was cancelled (user pressed stop). In that case the
	// fallback LLM call would fail on the already-cancelled ctx and set
	// state.FinalAnswer to the generic "Sorry, I was unable to generate a
	// complete answer." message, which then leaks to the UI as the final
	// answer for a conversation the user deliberately stopped.
	// A suspended run has not finished either; it resumes once the user
	// answers, so no answer is synthesized for it.
	if !state.IsComplete && ctx.Err() == nil && state.Suspended == nil {
		if e.collaboration != nil && e.collaboration.Child == nil && e.collaborationOwnsFailure(ctx) {
			return state, fmt.Errorf("parent iteration budget exhausted; remaining delegated work was cancelled")
		}
		// A turn that ran out of rounds with its question never posted is not
		// summed up as though one had been: the synthesis is told what it must
		// not claim.
		var guidance []string
		if guards.quizUndelivered() {
			guidance = append(guidance, quizUndeliveredSynthesis)
		}
		if guards.cardAnnounced && !guards.quizUndelivered() {
			guidance = append(guidance, cardAnnouncedSynthesis)
		}
		if err := e.synthesizeFinalAnswer(ctx, query, state, sessionID, messages, guidance...); err != nil {
			return state, err
		}
	}

	return state, nil
}

// iterOutcome directs executeLoop's control flow after one ReAct iteration.
// Using a sentinel (rather than bare return values from runReActIteration)
// keeps the loop's break/continue/next branches explicit in one place.
type iterOutcome int

const (
	// iterOutcomeNext advances state.CurrentRound and loops again.
	iterOutcomeNext iterOutcome = iota
	// iterOutcomeContinue re-runs the loop without advancing the round
	// counter. Used by the empty-content retry path.
	iterOutcomeContinue
	// iterOutcomeBreak exits the loop (final answer, stuck loop, or end).
	iterOutcomeBreak
)

// deliverRoundInputs is shared by round start and the last check before
// stopping a tool loop. Input arriving during tool execution needs a turn too.
func (e *AgentEngine) deliverRoundInputs(
	ctx context.Context, state *types.AgentState, messages *[]chat.Message, sessionID, messageID string,
) (bool, error) {
	before := len(*messages)
	e.drainSteerMessages(ctx, state, messages, sessionID, messageID)
	if e.collaboration != nil {
		events, err := e.collaboration.Poll(ctx)
		if err != nil {
			return false, err
		}
		e.deliverCollaborationEvents(messages, events, len(state.RoundSteps), false)
		e.holdCollaborationAnswer, err = e.collaboration.PendingAnswer(ctx)
		if err != nil {
			return false, err
		}
	}
	e.injectBackground(ctx, state, messages, false)
	return len(*messages) > before, nil
}

// runReActIteration executes one ReAct step: think → analyze → act → observe.
// Extracted from executeLoop so the whole iteration body can live inside a
// single `defer span.Finish()` scope — otherwise we'd need to sprinkle
// manual finish calls across every break/continue/return branch.
//
// The mutable loop state (messages and the no-progress guards) is shared
// across iterations so each round can see what the previous ones did.
func (e *AgentEngine) runReActIteration(
	parentCtx context.Context,
	state *types.AgentState,
	messagesPtr *[]chat.Message,
	tools []chat.Tool,
	sessionID, assistantMessageID, query string,
	guards *loopGuards,
) (outcome iterOutcome, retErr error) {
	roundStart := time.Now()
	round := state.CurrentRound + 1

	// Open the round-level Langfuse span. Any chat/tool calls made inside
	// this iteration will attach under it via ctx, giving the UI a clean
	// trace → agent.execute → agent.round.N → (chat + tools) structure.
	ctx, roundSpan := langfuse.GetManager().StartSpan(parentCtx, langfuse.SpanOptions{
		Name: fmt.Sprintf("agent.round.%d", round),
		Input: map[string]interface{}{
			"round":          round,
			"message_count":  len(*messagesPtr),
			"max_iterations": e.config.MaxIterations,
		},
		Metadata: map[string]interface{}{
			"iteration":  state.CurrentRound,
			"round":      round,
			"session_id": sessionID,
		},
	})

	var (
		response      *types.ChatResponse
		toolCallCount int
	)
	defer func() {
		if roundSpan == nil {
			return
		}
		out := map[string]interface{}{
			"round":      round,
			"outcome":    outcome.String(),
			"tool_calls": toolCallCount,
		}
		if response != nil {
			out["has_tool_calls"] = len(response.ToolCalls) > 0
			out["finish_reason"] = response.FinishReason
			out["content_len"] = len(response.Content)
			if response.Usage.TotalTokens > 0 {
				out["prompt_tokens"] = response.Usage.PromptTokens
				out["completion_tokens"] = response.Usage.CompletionTokens
				out["total_tokens"] = response.Usage.TotalTokens
			}
		}
		out["duration_ms"] = time.Since(roundStart).Milliseconds()
		roundSpan.Finish(out, map[string]interface{}{
			"round":       round,
			"tool_calls":  toolCallCount,
			"outcome":     outcome.String(),
			"duration_ms": time.Since(roundStart).Milliseconds(),
		}, retErr)
	}()

	// Compact older history before the next assistant response when the
	// estimate is over the threshold. The trigger is estimateCurrentTokens —
	// usage+delta when a previous round reported one, otherwise the message
	// list alone. Tool schemas are not added here.
	currentTokens := e.estimateCurrentTokens(*messagesPtr)
	managed, changed := e.manageContextWindow(ctx, *messagesPtr, round, currentTokens)
	if changed {
		*messagesPtr = managed
		currentTokens = e.tokenEstimator.EstimateMessages(managed)
	}

	// Inject after compaction so new input stays in the protected tail. A
	// correction or newly delivered result also invalidates any pending hint.
	injected, err := e.deliverRoundInputs(ctx, state, messagesPtr, sessionID, assistantMessageID)
	if err != nil {
		return iterOutcomeBreak, err
	}
	if injected {
		guards.tools = toolLoopGuard{}
		if guards.pendingRuntimeNotice == repeatedToolRoundNotice {
			guards.pendingRuntimeNotice = ""
		}
	}
	if guards.childAnswerRevised {
		tools = nil
	}

	logger.Infof(ctx, "[Agent][Round-%d/%s] Starting: %d messages, %d tools, est_tokens=%d",
		round, e.maxIterationsDisplay(), len(*messagesPtr), len(tools), currentTokens)
	e.logContextPrediction(ctx, round, *messagesPtr, tools, currentTokens)
	common.PipelineInfo(ctx, "Agent", "round_start", map[string]interface{}{
		"iteration":      state.CurrentRound,
		"round":          round,
		"message_count":  len(*messagesPtr),
		"pending_tools":  len(tools),
		"max_iterations": e.config.MaxIterations,
	})

	// 1. Think: Call LLM with function calling (includes retry + graceful degradation)
	e.lastSentMsgCount = len(*messagesPtr)
	runtimeNotice := guards.pendingRuntimeNotice
	guards.pendingRuntimeNotice = ""
	resp, err := e.callLLMWithRetry(ctx, messagesPtr, tools, state, query, state.CurrentRound, sessionID, runtimeNotice)
	if err != nil {
		retErr = err
		return iterOutcomeNext, err
	}
	if resp == nil {
		return iterOutcomeBreak, nil
	}

	// The round's own token estimate can be wrong — history is estimated, not
	// counted — so a request that looked safe can still come back having hit
	// the window. Compacting and retrying once turns that into a recovered
	// round instead of a wasted one. Once per turn: if the retry overflows
	// too, the problem is not the history size.
	if !e.overflowRecovered && e.responseHitContextLimit(resp) {
		e.overflowRecovered = true
		logger.Warnf(ctx, "[Agent][Round-%d] Response hit the context window (finish=%s, "+
			"completion=%d of %d requested); compacting and retrying once",
			round, resp.FinishReason, resp.Usage.CompletionTokens, e.getCompletionTokenBudget())
		*messagesPtr = e.forceCompaction(ctx, *messagesPtr, round)
		e.lastSentMsgCount = len(*messagesPtr)
		resp, err = e.callLLMWithRetry(
			ctx,
			messagesPtr,
			tools,
			state,
			query,
			state.CurrentRound,
			sessionID,
			runtimeNotice,
		)
		if err != nil {
			retErr = err
			return iterOutcomeNext, err
		}
		if resp == nil {
			return iterOutcomeBreak, nil
		}
	}
	response = resp
	e.logContextDrift(ctx, round, currentTokens, response.Usage)
	// Calibration needs only a prompt count; some providers report no total.
	e.calibrateEstimator(ctx, round, *messagesPtr, tools, response.Usage, state)
	if response.Usage.TotalTokens > 0 {
		e.lastUsage = response.Usage
		state.TurnUsage.Accumulate(response.Usage)
		logger.Infof(ctx, "[Agent][Round-%d] Usage: prompt=%d, completion=%d, total=%d, "+
			"cache_read=%d, cache_write=%d, cache_hit_rate=%.1f%%, cache_status=%s",
			round, response.Usage.PromptTokens,
			response.Usage.CompletionTokens, response.Usage.TotalTokens,
			response.Usage.CacheReadTokens, response.Usage.CacheWriteTokens,
			response.Usage.PromptCacheHitRate(), response.Usage.CacheStatus)
	}

	// Every round in a row that the provider cut off at the completion cap.
	// A truncated *answer* already ends the turn in analyzeResponse, so a run
	// of these means the truncation keeps landing inside tool-call arguments:
	// act.go refuses the calls, the model is told to re-issue them, writes an
	// even longer call, and hits the cap again. Give up rather than spend the
	// whole round budget on it (#3446).
	if isLengthFinishReason(response.FinishReason) {
		guards.consecutiveLength++
		if guards.consecutiveLength >= maxConsecutiveLengthRounds {
			logger.Warnf(ctx, "[Agent][Round-%d] %d consecutive rounds cut off at the completion cap "+
				"(finish=%s, completion=%d of %d); stopping",
				round, guards.consecutiveLength, response.FinishReason,
				response.Usage.CompletionTokens, e.getCompletionTokenBudget())
			common.PipelineWarn(ctx, "Agent", "consecutive_length_stop", map[string]interface{}{
				"iteration":          state.CurrentRound,
				"round":              round,
				"consecutive_length": guards.consecutiveLength,
			})
			// Record the round the way every other round is recorded. The
			// refused tool calls are also what tells the UI that this round's
			// plain text was a preamble: without them the "let me look that
			// up" line stays sitting in the answer area, exactly as if it were
			// the answer.
			step := types.AgentStep{
				Iteration:        state.CurrentRound,
				Thought:          response.Content,
				ReasoningContent: response.ReasoningContent,
				ToolCalls:        make([]types.ToolCall, 0),
				Timestamp:        time.Now(),
				Truncated:        true,
			}
			if len(response.ToolCalls) > 0 {
				e.failTruncatedToolCalls(ctx, response, &step, state.CurrentRound, sessionID)
			}
			e.withholdStepText(&step, response.Content)
			state.RoundSteps = append(state.RoundSteps, step)
			if e.collaborationOwnsFailure(ctx) {
				return iterOutcomeBreak, fmt.Errorf("collaboration stopped after repeated output truncation")
			}
			e.finishStalledTurn(ctx, state, sessionID, response, true)
			return iterOutcomeBreak, nil
		}
	} else {
		guards.consecutiveLength = 0
	}

	// Detect stuck loops: a round with no tool calls that repeats the previous
	// such round is not making progress. An identical *lack* of content counts
	// — a model burning its whole budget on reasoning returns empty every
	// round, which used to land in the else branch and reset the counter, so
	// the guard could never fire on the one shape that needs it most (#3446).
	if len(response.ToolCalls) == 0 {
		guards.tools = toolLoopGuard{}
		if guards.sawPlainRound && response.Content == guards.lastResponseContent {
			guards.consecutiveSameContent++
		} else {
			guards.consecutiveSameContent = 0
		}
		guards.sawPlainRound = true
		guards.lastResponseContent = response.Content
		// A turn that still owes the learner its question is not closed here: this
		// path ends on the repeated words as they stand, and the learner would
		// read an introduction over no card with nothing said of it. The round
		// goes on to the answer's own closing, which says where the question is
		// (see settleQuestionDue) — and nothing sends it back again, its turn
		// having been spent.
		if guards.consecutiveSameContent >= maxRepeatedResponseRounds &&
			!e.questionOutstanding(guards, agenttools.StripThinkBlocks(response.Content)) {
			logger.Warnf(
				ctx,
				"[Agent][Round-%d] Detected stuck loop: same content repeated %d times (finish=%s), stopping",
				round,
				guards.consecutiveSameContent+1,
				response.FinishReason,
			)
			if e.collaborationOwnsFailure(ctx) {
				return iterOutcomeBreak, fmt.Errorf("collaboration stopped after repeated responses without progress")
			}
			e.finishStalledTurn(ctx, state, sessionID, response, false)
			return iterOutcomeBreak, nil
		}
	} else {
		guards.consecutiveSameContent = 0
		guards.sawPlainRound = false
		guards.lastResponseContent = ""
	}

	// Create agent step
	step := types.AgentStep{
		UserMessagesBefore:   state.PendingSteerMessages,
		BackgroundInjections: state.PendingBackground,
		Iteration:            state.CurrentRound,
		Thought:              response.Content,
		ReasoningContent:     response.ReasoningContent,
		ReplayModelKey:       response.ReplayModelKey,
		ReasoningSignature:   response.ReasoningSignature,
		ReasoningMetadata:    response.ReasoningMetadata,
		ToolCalls:            make([]types.ToolCall, 0),
		Timestamp:            time.Now(),
	}
	// The step is shown again when the conversation is reloaded: words that
	// state an answer the learner has yet to earn are kept nowhere (see
	// answer_guard.go).
	e.withholdStepText(&step, response.Content)
	state.PendingSteerMessages = nil
	state.PendingBackground = nil

	// If the request was cancelled while the LLM was streaming (e.g. the
	// user pressed "stop"), the stream driver still returns a usable
	// response (partial content / finish_reason="stop" / no tool calls).
	// Do NOT let analyzeResponse treat that partial thinking text as the
	// final answer — it would pollute Message.Content with mid-stream
	// thinking and show up as a duplicate card next to the intermediate-
	// steps tree. Preserve the partial thinking as an AgentStep and break
	// out of the loop without marking state.IsComplete. executeLoop's
	// deferred emitCompletionEvent will persist the step onto
	// Message.AgentSteps so it still appears in the tree on refresh.
	if ctx.Err() != nil {
		logger.Warnf(ctx, "[Agent][Round-%d] Context cancelled during LLM call; preserving partial step",
			round)
		if step.Thought != "" || len(step.ToolCalls) > 0 || len(step.UserMessagesBefore) > 0 ||
			len(step.BackgroundInjections) > 0 {
			e.withholdStepText(&step, response.Content)
			state.RoundSteps = append(state.RoundSteps, step)
		}
		return iterOutcomeBreak, nil
	}

	// A delegated deliverable must not silently become a partial success. Give
	// it one text-only revision using existing evidence; never re-run tools or
	// create an unbounded continuation loop. The last truncated step remains
	// explicit if the revision also hits its cap or no round remains.
	if e.collaboration != nil && e.collaboration.Child != nil &&
		isLengthFinishReason(response.FinishReason) && len(response.ToolCalls) == 0 &&
		strings.TrimSpace(
			response.Content,
		) != "" && !guards.childAnswerRevised && e.withinIterationBudget(state.CurrentRound+1) {
		guards.childAnswerRevised = true
		state.FinalAnswer = response.Content // retain the partial deliverable if recovery fails
		step.Truncated, step.IntermediateAnswer = true, true
		state.RoundSteps = append(state.RoundSteps, step)
		*messagesPtr = append(
			*messagesPtr,
			chat.Message{
				Role: "assistant", Content: response.Content,
				ReasoningContent:   response.ReasoningContent,
				ReplayModelKey:     response.ReplayModelKey,
				ReasoningSignature: response.ReasoningSignature,
				ReasoningMetadata:  response.ReasoningMetadata,
			},
			chat.Message{
				Role: "system",
				Content: "The delegated draft reached the output token limit and is incomplete. Produce " +
					"one shorter, self-contained final deliverable covering all requested sections " +
					"using the evidence already collected. Do not repeat tool calls or claim missing " +
					"sections are complete. Omit process narration and repeated source excerpts. If " +
					"evidence is missing, say so explicitly. This is the only revision attempt.",
			},
		)
		return iterOutcomeNext, nil
	}

	if guards.childAnswerRevised && len(response.ToolCalls) > 0 {
		return iterOutcomeBreak, fmt.Errorf("delegated answer revision requested tools despite text-only recovery")
	}

	// 2. Analyze: Check for stop conditions (natural stop with no tool calls).
	// An answer with terminal cards (page buttons, a posed mastery question)
	// stops like a plain answer once the cards are offered; if one fails, the
	// round goes on so the model can fix it. A mastery card ends the turn
	// however the reply was shaped: posted with no text beside it, or beside
	// tools that are not cards, the card is still what the turn was for.
	analyzed, buttonsRan, cardAnswer := response, false, false
	besideCard := false
	if answersWithTerminalCards(response) || callsMasteryCard(response) {
		if e.runRoundTools(ctx, state, response, &step, sessionID, assistantMessageID) {
			return iterOutcomeBreak, nil
		}
		buttonsRan = true
		guards.noteMasteryDelivery(step.ToolCalls)
		e.noteDesignedRoute(ctx, step.ToolCalls)
		e.notePosedQuestion(step.ToolCalls)
		if toolCallsSucceeded(step.ToolCalls) || masteryCardPosted(step.ToolCalls) {
			answer := *response
			answer.ToolCalls, answer.FinishReason = nil, "stop"
			if !answersWithTerminalCards(response) {
				// Nothing the tutor wrote beside the card is the answer: text
				// before a tool that is not a card was a preamble, which the
				// stream dropped when that tool was called. The turn ends on
				// an empty answer, and the card is what it shows.
				e.publishProgress(ctx, state, response, &step, sessionID)
				answer.Content, answer.AnswerStreamed, answer.AnswerEventID = "", false, ""
				cardAnswer = true
			} else {
				// The words beside the card are the turn's answer.
				besideCard = true
			}
			analyzed = &answer
		}
	}
	verdict := e.analyzeResponse(ctx, analyzed, step, state.CurrentRound, sessionID, roundStart)
	if cardAnswer {
		// The empty answer is the turn's real one, not the empty stop the loop
		// retries, and it is closed like any other, so the client ends its
		// turn over the card.
		verdict.emptyContent = false
		verdict.answerID = generateEventID("answer")
	}
	if verdict.isDone {
		// Guard against empty content: when the LLM stops naturally with no
		// content and no tool calls (e.g., thinking-only loop without KB),
		// Retry with a runtime notice, without inventing a user request to
		// finalize or preventing the next round from using tools/waiting.
		if verdict.emptyContent {
			guards.emptyRetries++
			if guards.emptyRetries <= maxEmptyResponseRetries {
				state.PendingSteerMessages = step.UserMessagesBefore
				state.PendingBackground = step.BackgroundInjections
				logger.Warnf(ctx, "[Agent][Round-%d] Empty content with stop - retrying (%d/%d)",
					round, guards.emptyRetries, maxEmptyResponseRetries)
				guards.pendingRuntimeNotice = emptyResponseRetryNotice
				return iterOutcomeContinue, nil
			}
			// A fallback answer cannot replace unreviewed child results or mark
			// an empty child deliverable as successful. Propagate a failure so
			// runtime cleanup/parent notification follows the normal error path.
			if e.collaborationOwnsFailure(ctx) {
				return iterOutcomeBreak, fmt.Errorf("collaboration stopped after repeated empty answers")
			}
			// Retries exhausted — use fallback message rather than empty answer.
			// analyzeResponse emitted nothing for the empty rounds (they were
			// retryable), so the fallback must be emitted here as the turn's
			// sole terminal answer event (#2906).
			logger.Warnf(ctx, "[Agent][Round-%d] Empty content after %d retries - using fallback",
				round, maxEmptyResponseRetries)
			fallback := stalledAnswerFallback
			answerID := generateEventID("answer")
			_ = e.eventBus.Emit(ctx, event.Event{
				ID:        answerID,
				Type:      event.EventAgentFinalAnswer,
				SessionID: sessionID,
				Data: event.AgentFinalAnswerData{
					Content: fallback,
					Done:    false,
				},
			})
			_ = e.eventBus.Emit(ctx, event.Event{
				ID:        answerID,
				Type:      event.EventAgentFinalAnswer,
				SessionID: sessionID,
				Data: event.AgentFinalAnswerData{
					Content: "",
					Done:    true,
				},
			})
			state.FinalAnswer = fallback
			state.IsComplete = true
			state.RoundSteps = append(state.RoundSteps, verdict.step)
			e.closeAnswerStream(ctx, sessionID, verdict.answerID, verdict.truncated)
			return iterOutcomeBreak, nil
		}
		// The turn leaves the learner without what its reply led them to
		// expect: a question with no card to answer on — it selected a
		// mastery_quiz that posted none, asked the question in the prose of
		// its reply, or only announced the card — or a reply in another
		// language than theirs. The round is sent back with that said
		// plainly, each for its reason once and twice at most in a turn. What
		// it wrote stays on the record as progress, not as a final answer.
		if owed, noted := e.roundSentBack(response, guards); owed != "" && guards.sendBacks < maxSendBacksPerTurn &&
			len(response.ToolCalls) == 0 && !verdict.truncated &&
			response.FinishReason != "content_filter" &&
			e.withinIterationBudget(state.CurrentRound+1) {
			*noted = true
			guards.sendBacks++
			if guards.taughtWaiting(e.masteryTurn, agenttools.StripThinkBlocks(response.Content)) {
				// A lesson sent back for the question that follows it: that
				// question is not put back for teaching (see letQuestionThrough),
				// and the lesson is kept to stand over the answer that follows.
				e.letQuestionThrough()
				e.keepLesson(response.Content, len(state.RoundSteps))
			}
			logger.Warnf(ctx, "[Agent][Round-%d] the reply did not deliver what it led the "+
				"learner to expect; sending the round back", round)
			e.publishProgress(ctx, state, response, &step, sessionID)
			state.RoundSteps = append(state.RoundSteps, step)
			*messagesPtr = e.appendToolResults(*messagesPtr, step)
			guards.pendingRuntimeNotice = owed
			return iterOutcomeNext, nil
		}
		// The round stands as the turn's answer, whatever else is said on it.
		// One that ended on its card, in another language than the learner's,
		// is closed by the card instead: it cannot be sent back for a rewrite.
		// It still states an answer the learner has yet to earn only when no
		// round was sent back for that again: what says it is taken out before
		// the answer reaches anyone (see answer_guard.go).
		e.settleCardLanguage(ctx, &verdict, response, state, sessionID, besideCard, step.ToolCalls)
		e.settleAnswerLeak(ctx, &verdict, response)
		// The round may have posed its question after its words were written:
		// what the record of the step keeps of them is read against the key
		// now that it is known (see notePosedQuestion).
		e.withholdStepText(&verdict.step, response.Content)
		// Loop-end inject: a user message queued while this finishing round
		// ran, or background work this run started that is still running,
		// keeps the agent going instead of emitting a final answer.
		// Content-filter stops are terminal and do not take this path.
		// Past MaxIterations only the first inject gets an extra round;
		// anything after that stays in the queue for a follow-up turn.
		if response.FinishReason != "content_filter" {
			nextRound := state.CurrentRound + 1
			canContinue := e.withinIterationBudget(nextRound) || e.steerOverruns < maxSteerOverruns
			if canContinue {
				if cardAnswer {
					// The turn said nothing after its card: the card's own
					// round is what the transcript keeps of it.
					*messagesPtr = e.appendToolResults(*messagesPtr, step)
				} else {
					*messagesPtr = append(*messagesPtr, chat.Message{
						Role:               "assistant",
						Content:            verdict.finalAnswer,
						ReasoningContent:   response.ReasoningContent,
						ReplayModelKey:     response.ReplayModelKey,
						ReasoningSignature: response.ReasoningSignature,
						ReasoningMetadata:  response.ReasoningMetadata,
					})
				}
				injected := e.drainSteerMessages(ctx, state, messagesPtr, sessionID, assistantMessageID)
				injected += e.injectBackground(ctx, state, messagesPtr, true)
				if injected > 0 {
					*messagesPtr = e.appendCollaborationDeliveryBoundary(*messagesPtr, verdict.finalAnswer)
					if !cardAnswer {
						verdict.step.IntermediateAnswer = true
					}
					state.RoundSteps = append(state.RoundSteps, verdict.step)
					if !e.withinIterationBudget(nextRound) {
						e.steerOverruns++
						e.allowSteerOverrun = true
					}
					// The answer is the learner's to read before the turn goes on.
					e.releaseHeldAnswer(ctx, &verdict, state, sessionID)
					return iterOutcomeNext, nil
				}
			}
		}
		if e.collaboration != nil && response.FinishReason != "content_filter" {
			if e.suspendable && e.collaboration.Child == nil {
				checkpoint := RunSnapshot{
					CollaborationDeliveries: e.progress.collaborationDeliveries,
					CollaborationCursor:     e.collaborationCursor(),
					MCPToolRefs:             e.toolRegistry.MCPExposureSnapshot(),
					Version:                 RunSnapshotVersion,
					CollaborationWait:       true,
					BetweenRounds:           true,
					Request:                 e.suspendRequest,
					Query:                   e.progress.query,
					ImageURLs:               e.progress.imageURLs,
					UserMessages:            e.progress.userMessages,
					CompletedSteps:          append([]types.AgentStep(nil), state.RoundSteps...),
					KnowledgeRefs:           state.KnowledgeRefs,
					CurrentRound:            state.CurrentRound + 1,
					TurnUsage:               state.TurnUsage,
				}
				intermediate := verdict.step
				intermediate.IntermediateAnswer = true
				checkpoint.CompletedSteps = append(checkpoint.CompletedSteps, intermediate)
				data, err := json.Marshal(checkpoint)
				if err != nil {
					return iterOutcomeBreak, err
				}
				if err = e.collaboration.SaveWait(ctx, data, time.Now().Add(time.Hour)); err != nil {
					return iterOutcomeBreak, err
				}
			}
			events, err := e.collaboration.BeforeFinish(ctx)
			inputReady := errors.Is(err, collaboration.ErrInput)
			if err != nil && !inputReady {
				return iterOutcomeBreak, err
			}
			if len(events) > 0 || inputReady {
				if err := e.collaboration.ClearWait(ctx); err != nil {
					return iterOutcomeBreak, err
				}
				if !e.withinIterationBudget(state.CurrentRound + 1) {
					if inputReady && e.steerOverruns < maxSteerOverruns {
						e.steerOverruns++
						e.allowSteerOverrun = true
					} else {
						return iterOutcomeBreak,
							fmt.Errorf("agent iteration budget exhausted with unprocessed collaboration events")
					}
				}
				*messagesPtr = e.appendCollaborationDeliveryBoundary(*messagesPtr, verdict.finalAnswer)
				e.deliverCollaborationEvents(messagesPtr, events, len(state.RoundSteps)+1, true)
				verdict.step.IntermediateAnswer = true
				state.RoundSteps = append(state.RoundSteps, verdict.step)
				e.releaseHeldAnswer(ctx, &verdict, state, sessionID)
				return iterOutcomeNext, nil
			}
		}
		// Nothing continues the turn from here: its answer is the one the
		// notices go on. A card the answer still says is there was not posted:
		// the answer says what became of it. A line that says the question is
		// not on a card yet is taken off an answer that posted one. A question
		// the route asked for and the reply never posed is said to be nowhere
		// yet. An assessment that recorded nothing says so in front of whatever
		// the tutor wrote about it.
		e.settleCardAnnouncement(ctx, &verdict, response, state, sessionID, cardAnswer || guards.cardPosted)
		e.takeBackPendingLine(ctx, &verdict, response, state, sessionID, guards.cardPosted)
		e.settleQuestionDue(ctx, &verdict, sessionID, guards)
		e.settleAssessmentNotice(ctx, &verdict, sessionID, cardAnswer)
		if e.holdCollaborationAnswer && response.FinishReason != "content_filter" {
			_ = e.eventBus.Emit(
				ctx,
				event.Event{
					ID: verdict.answerID, Type: event.EventAgentFinalAnswer, SessionID: sessionID,
					Data: event.AgentFinalAnswerData{Content: verdict.finalAnswer, Truncated: verdict.truncated},
				},
			)
		}
		e.releaseHeldAnswer(ctx, &verdict, state, sessionID)
		state.FinalAnswer = verdict.finalAnswer
		state.IsComplete = true
		if buttonsRan && !cardAnswer {
			// The text is the turn's answer; left on the step it would replay
			// twice in later turns and show again as a step on reload.
			verdict.step.Thought = ""
		}
		state.RoundSteps = append(state.RoundSteps, verdict.step)
		e.closeAnswerStream(ctx, sessionID, verdict.answerID, verdict.truncated)
		return iterOutcomeBreak, nil
	}

	// This round is non-terminal (it will execute tools and loop again). Any
	// plain assistant text streamed live to the answer area this round was a
	// preamble (e.g. "let me search the knowledge base…"), not the final
	// answer. No explicit retraction signal is emitted: the agent only ends by
	// stopping naturally with plain text and no tool calls, so the upcoming
	// tool-call events are themselves the authoritative "that wasn't the final
	// answer" marker. Both the stream handler and the UI treat any answer text
	// preceding a tool call in the same stream as a preamble and relocate it
	// into the steps tree. The preamble is still preserved as this round's
	// Thought.
	// A tool-bearing response is an intermediate user update. Publish it on its
	// own channel, never as reasoning or as part of the final deliverable.
	// Terminal cards that failed leave their answer text live, since the
	// stream handler and the client keep text before a page button or a posed
	// question; retract it the same way.
	if buttonsRan || e.collaboration != nil && e.collaboration.Child == nil {
		e.publishProgress(ctx, state, response, &step, sessionID)
	}

	// 3. Act: Execute tool calls
	if !buttonsRan {
		if e.runRoundTools(ctx, state, response, &step, sessionID, assistantMessageID) {
			return iterOutcomeBreak, nil
		}
		guards.noteMasteryDelivery(step.ToolCalls)
		e.noteDesignedRoute(ctx, step.ToolCalls)
		e.notePosedQuestion(step.ToolCalls)
	}
	toolCallCount = len(step.ToolCalls)

	// 4. Observe the complete batch, including the replies used for synthesis.
	state.RoundSteps = append(state.RoundSteps, step)
	start := len(*messagesPtr)
	*messagesPtr = e.appendToolResults(*messagesPtr, step)
	*messagesPtr = e.appendToolImages(ctx, *messagesPtr, step)
	if err := ctx.Err(); err != nil {
		return iterOutcomeBreak, err
	}
	notify, stop := guards.tools.observe(step.ToolCalls, (*messagesPtr)[start:], e.holdCollaborationAnswer)
	if notify {
		logger.Warnf(ctx, "[Agent][Round-%d] Repeated tool calls, asking the model to change approach", round)
		guards.pendingRuntimeNotice = repeatedToolRoundNotice
	}
	if stop != "" {
		injected, err := e.deliverRoundInputs(ctx, state, messagesPtr, sessionID, assistantMessageID)
		if err != nil {
			return iterOutcomeBreak, err
		}
		if injected {
			guards.tools = toolLoopGuard{}
			if !e.withinIterationBudget(state.CurrentRound+1) && e.steerOverruns < maxSteerOverruns {
				e.steerOverruns++
				e.allowSteerOverrun = true
			}
			return iterOutcomeNext, nil
		}
		if e.collaborationOwnsFailure(ctx) {
			return iterOutcomeBreak, fmt.Errorf("collaboration stopped after %s", stop)
		}
		// End tool use. executeLoop will synthesize once from the live transcript.
		state.ToolLoopStop = stop
		state.CurrentRound++
		return iterOutcomeBreak, nil
	}

	common.PipelineInfo(ctx, "Agent", "round_end", map[string]interface{}{
		"iteration":   state.CurrentRound,
		"round":       round,
		"tool_calls":  toolCallCount,
		"thought_len": len(step.Thought),
	})
	return iterOutcomeNext, nil
}

// runRoundTools executes the round's tool calls and reports whether the run
// suspended on a prompt.
func (e *AgentEngine) runRoundTools(
	ctx context.Context,
	state *types.AgentState,
	response *types.ChatResponse,
	step *types.AgentStep,
	sessionID, assistantMessageID string,
) bool {
	e.beginRound(*step, response.ToolCalls, replyTeaches(response))
	suspended := e.executeToolCalls(ctx, response, step, state.CurrentRound, sessionID, assistantMessageID)
	e.endRound()
	step.BackgroundSeenIDs = e.takeBackgroundSeen()
	if suspended == nil {
		return false
	}
	// The blocked call and the ones after it have not run, so the round is
	// not part of the transcript yet; it is completed on resume.
	logger.Infof(ctx, "[Agent][Round-%d] Suspended waiting on prompt %s",
		state.CurrentRound+1, suspended.PromptID)
	state.Suspended = suspended
	state.SuspendedStep = step
	return true
}

// answersWithTerminalCards reports whether a reply wrote its answer and only
// offers terminal cards beside it: page buttons or a posed mastery question.
// That is a final answer, not a step: the cards render under the text and
// their results tell the model nothing that continues the turn — posing a
// mastery question ends the turn by protocol, the learner's answer arriving
// as the next message. If one card tool fails, the round goes on so the
// model can fix the call.
func answersWithTerminalCards(response *types.ChatResponse) bool {
	if len(response.ToolCalls) == 0 || isLengthFinishReason(response.FinishReason) ||
		strings.TrimSpace(agenttools.StripThinkBlocks(response.Content)) == "" {
		return false
	}
	for _, tc := range response.ToolCalls {
		if !agenttools.IsTerminalCardTool(tc.Function.Name) {
			return false
		}
	}
	return true
}

func toolCallsSucceeded(calls []types.ToolCall) bool {
	for _, tc := range calls {
		if tc.Result == nil || !tc.Result.Success {
			return false
		}
	}
	return true
}

// String returns a stable label for Langfuse output payloads.
func (o iterOutcome) String() string {
	switch o {
	case iterOutcomeNext:
		return "next"
	case iterOutcomeContinue:
		return "continue"
	case iterOutcomeBreak:
		return "break"
	default:
		return "unknown"
	}
}

// ---------------------------------------------------------------------------
// Tool result image VLM description helpers
// ---------------------------------------------------------------------------

const (
	toolImageBriefPrompt = types.ImageReadBriefPrompt
	toolImageFullPrompt  = types.ImageReadFullPrompt
	toolImageFocusRunes  = types.ImageReadFocusRunes
)

func toolImagePrompt(detail, focus string) string { return types.ImageReadPrompt(detail, focus) }
func toolImagePrompts(result *types.ToolResult) []string {
	prompt := toolImagePrompt(result.ImageDetail, result.ImageFocus)
	prompts := make([]string, len(result.Images))
	for i := range prompts {
		prompts[i] = prompt
	}
	return prompts
}

const (
	toolImageDescribeConcurrency = 4
	toolImageDescribeTimeout     = 120 * time.Second
)

// DescribeDataURIImages turns user-uploaded data URIs into text with the
// configured VLM. A chat model that cannot see images uses this instead of
// dropping the upload. Uploads ask for a full read; tool results keep the
// prompt that came with the tool call.
func (e *AgentEngine) DescribeDataURIImages(ctx context.Context, imageDataURIs []string) []string {
	prompts := make([]string, len(imageDataURIs))
	for i := range prompts {
		prompts[i] = toolImageFullPrompt
	}
	return e.describeImages(ctx, imageDataURIs, prompts)
}

// describeImages asks the configured VLM to describe tool result images, a
// few at a time, each under its own timeout so a slow image cannot starve the
// rest. prompts is aligned with the images (nil means a brief description for
// each). The result is aligned with the input; an image that could not be
// described is left empty.
func (e *AgentEngine) describeImages(ctx context.Context, imageDataURIs, prompts []string) []string {
	descriptions := make([]string, len(imageDataURIs))
	if e.imageDescriber == nil {
		return descriptions
	}
	sem := e.imageDescribeSlots
	if sem == nil {
		sem = make(chan struct{}, toolImageDescribeConcurrency)
	}
	var wg sync.WaitGroup
	for i, dataURI := range imageDataURIs {
		if ctx.Err() == nil {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
			}
		}
		if ctx.Err() != nil {
			logger.Warnf(
				ctx,
				"[Agent] Context cancelled, skipping remaining %d tool result images",
				len(imageDataURIs)-i,
			)
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			imgBytes, err := decodeDataURIBytes(dataURI)
			if err != nil {
				logger.Warnf(ctx, "[Agent] Failed to decode tool result image %d: %v", i, err)
				return
			}
			imageCtx, cancel := context.WithTimeout(ctx, toolImageDescribeTimeout)
			defer cancel()
			prompt := toolImageBriefPrompt
			if i < len(prompts) {
				prompt = prompts[i]
			}
			desc, err := e.imageDescriber(imageCtx, imgBytes, prompt)
			if err != nil {
				logger.Warnf(ctx, "[Agent] VLM analysis failed for tool result image %d: %v", i, err)
				return
			}
			descriptions[i] = strings.TrimSpace(desc)
		}()
	}
	wg.Wait()
	return descriptions
}

// decodeDataURIBytes extracts raw bytes from a "data:mime;base64,..." URI.
// Retries with RawStdEncoding when standard base64 decoding fails (some MCP
// servers omit trailing '=' padding).
func decodeDataURIBytes(dataURI string) ([]byte, error) {
	if !strings.HasPrefix(dataURI, "data:") {
		return nil, fmt.Errorf("not a data URI")
	}
	idx := strings.Index(dataURI, ";base64,")
	if idx < 0 {
		return nil, fmt.Errorf("unsupported data URI encoding (expected base64)")
	}
	raw := dataURI[idx+8:]
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		// Retry without padding — some MCP servers omit trailing '='
		decoded, err = base64.RawStdEncoding.DecodeString(raw)
	}
	return decoded, err
}
