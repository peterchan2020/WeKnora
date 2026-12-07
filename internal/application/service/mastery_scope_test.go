package service

// What a turn on a mastery path carries as its own: the knowledge base of the
// path, and the tutor's prompt read in the learner's language.

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// fakeMasteryScope is the mastery service as far as a turn's knowledge scope
// goes: the knowledge base of the path the session is bound to.
type fakeMasteryScope struct {
	interfaces.MasteryService
	knowledgeBase string
	err           error
	asked         string
}

func (f *fakeMasteryScope) SessionKnowledgeBase(_ context.Context, _ uint64, sessionID string,
) (string, error) {
	f.asked = sessionID
	return f.knowledgeBase, f.err
}

func tutorAgent(allowed ...string) *types.CustomAgent {
	agent := &types.CustomAgent{
		ID: types.BuiltinMasteryTutorID, TenantID: 100, IsBuiltin: true,
		Config: types.CustomAgentConfig{
			AgentMode: types.AgentModeSmartReasoning, KBSelectionMode: "selected",
			SystemPromptID: "mastery_tutor", WebSearchProviderID: "provider",
		},
	}
	agent.Config.AllowedTools = append([]string{
		tools.ToolMasteryStatus, tools.ToolMasteryQuiz, tools.ToolMasteryGrade, tools.ToolMasteryAssess,
		tools.ToolMasterySkipQuestion, tools.ToolMasteryDeferObjective, tools.ToolSearchKnowledge,
	}, allowed...)
	return agent
}

// A session opened on a mastery path is bound to the path's knowledge base.
// When the request names no source of its own the run is scoped to that one
// base, whatever the agent's selection mode would have chosen: the tutor
// teaches from the path's materials and from nowhere else.
func TestAMasterySessionIsScopedToThePathsKnowledgeBase(t *testing.T) {
	build := func(mastery interfaces.MasteryService, req *types.QARequest) *types.AgentConfig {
		svc := newTagTargetSessionService()
		svc.masteryService = mastery
		cfg, err := svc.buildAgentConfig(tagTargetContext(), req, &types.Tenant{ID: 100}, 100)
		require.NoError(t, err)
		return cfg
	}
	onPath := &fakeMasteryScope{knowledgeBase: "doc-kb"}
	req := &types.QARequest{Session: &types.Session{ID: "session-1", TenantID: 100}, CustomAgent: tutorAgent()}

	cfg := build(onPath, req)
	require.Equal(t, []string{"doc-kb"}, cfg.KnowledgeBases)
	require.Len(t, cfg.SearchTargets, 1)
	require.Equal(t, "doc-kb", cfg.SearchTargets[0].KnowledgeBaseID)
	require.Equal(t, "session-1", onPath.asked)

	// A request that picks its sources keeps them: an explicit choice is the
	// learner's, not the path's to overrule.
	cfg = build(onPath, &types.QARequest{
		Session: &types.Session{ID: "session-1", TenantID: 100}, CustomAgent: tutorAgent(),
		KnowledgeBaseIDs: []string{"faq-kb"},
	})
	require.Equal(t, []string{"faq-kb"}, cfg.KnowledgeBases)
	cfg = build(onPath, &types.QARequest{
		Session: &types.Session{ID: "session-1", TenantID: 100}, CustomAgent: tutorAgent(),
		TagScopes: []types.TagScope{{KnowledgeBaseID: "doc-kb", TagIDs: []string{"tag-a"}}},
	})
	require.Empty(t, cfg.KnowledgeBases, "a tag-scoped request is a request that picked its sources")

	// Off a path the agent's own selection decides, as it always did.
	own := tutorAgent()
	own.Config.KnowledgeBases = []string{"faq-kb"}
	cfg = build(&fakeMasteryScope{}, &types.QARequest{
		Session: &types.Session{ID: "session-1", TenantID: 100}, CustomAgent: own,
	})
	require.Equal(t, []string{"faq-kb"}, cfg.KnowledgeBases)

	// A path that cannot be read never sinks the turn: the scope stays what
	// the agent resolved, and the tutor's tools say what the path refuses.
	cfg = build(&fakeMasteryScope{knowledgeBase: "doc-kb", err: errors.New("the store is down")}, req)
	require.Empty(t, cfg.KnowledgeBases)

	// No mastery service, as in a build without the tutor.
	cfg = build(nil, req)
	require.Empty(t, cfg.KnowledgeBases)
}

// The tutor's prompt is read in the learner's language when its template has
// one, and a run that can pose mastery questions states once how the status
// snapshot is read: the guidance the snapshot leaves out is filled in.
func TestTheTutorsPromptIsReadInTheLearnersLanguage(t *testing.T) {
	svc := newTagTargetSessionService()
	svc.cfg = &config.Config{PromptTemplates: &config.PromptTemplatesConfig{
		AgentSystemPrompt: []config.PromptTemplate{{
			ID: "mastery_tutor", Content: "Teach in English. {working_brief} {open_question}",
			I18n: map[string]config.PromptTemplateI18n{
				"zh-CN": {Content: "用中文教。{working_brief}"},
			},
		}},
	}}
	inLanguage := func(language string) *types.AgentConfig {
		ctx := context.WithValue(tagTargetContext(), types.LanguageContextKey, language)
		cfg, err := svc.buildAgentConfig(ctx, &types.QARequest{
			Session: &types.Session{ID: "session-1", TenantID: 100}, CustomAgent: tutorAgent(),
		}, &types.Tenant{ID: 100}, 100)
		require.NoError(t, err)
		return cfg
	}

	cfg := inLanguage("zh-CN")
	require.True(t, cfg.UseCustomSystemPrompt)
	require.Equal(t, "用中文教。"+mastery.WorkingBriefInstruction, cfg.SystemPrompt)
	cfg = inLanguage("en-US")
	require.Equal(t, "Teach in English. "+mastery.WorkingBriefInstruction+" "+mastery.OpenQuestionInstruction,
		cfg.SystemPrompt)

	other := tutorAgent()
	other.ID, other.IsBuiltin = "agent-plain", false
	other.Config.AllowedTools = []string{tools.ToolSearchKnowledge}
	byLanguage, err := svc.buildAgentConfig(
		context.WithValue(tagTargetContext(), types.LanguageContextKey, "en-US"),
		&types.QARequest{Session: &types.Session{ID: "session-1", TenantID: 100}, CustomAgent: other},
		&types.Tenant{ID: 100}, 100)
	require.NoError(t, err)
	require.Equal(t, "Teach in English. {working_brief} {open_question}", byLanguage.SystemPrompt)
}
