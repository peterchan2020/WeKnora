package service

// The automation that runs a mastery path's reviews: made to stand as the
// path's next review asks, and found again from the conversation of its run.

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/automation"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func reviewPtr[T any](value T) *T { return &value }

// reviewPatch is what a path's review automation is asked to be: a run at due.
func reviewPatch(at time.Time) *types.AutomationPatch {
	return &types.AutomationPatch{
		Name:        reviewPtr("精通之路复习 · 线性代数"),
		Description: reviewPtr("路线《线性代数》的间隔复习"),
		Instruction: reviewPtr("发起复习"),
		Trigger: &types.AutomationTrigger{
			Type: types.AutomationTriggerOnce, At: at.Format(time.RFC3339),
		},
		SessionMode:     reviewPtr(types.AutomationSessionPersistent),
		NotifyOnSuccess: reviewPtr(true),
	}
}

// A path's review automation is created when it is first asked for, left
// alone while it already stands as asked, moved when the next review falls due
// at another time, and stopped when the path has no review to run. One path's
// automation is not another's.
func TestSyncMasteryReviewCreatesMovesAndStopsTheAutomation(t *testing.T) {
	f := newAutomationFixture(t)
	ctx := context.Background()
	due := f.now.Add(2 * time.Hour)

	a, err := f.svc.SyncMasteryReview(ctx, automationTenant, "u", "path-1", reviewPatch(due))
	require.NoError(t, err)
	require.Equal(t, "path-1", a.MasteryPathID)
	require.Equal(t, "u", a.OwnerUserID)
	require.Equal(t, automationTenant, a.TenantID)
	require.True(t, a.Enabled)
	require.Equal(t, types.AutomationSessionPersistent, a.SessionMode)
	require.NotNil(t, a.NextRunAt)
	require.Equal(t, due.UTC(), a.NextRunAt.UTC())

	// The same ask writes nothing.
	again, err := f.svc.SyncMasteryReview(ctx, automationTenant, "u", "path-1", reviewPatch(due))
	require.NoError(t, err)
	require.Equal(t, a.ID, again.ID)
	require.Equal(t, a.Version, again.Version, "an automation that already stood as asked was written again")

	// The next review falls due later: the automation moves.
	later := due.Add(24 * time.Hour)
	moved, err := f.svc.SyncMasteryReview(ctx, automationTenant, "u", "path-1", reviewPatch(later))
	require.NoError(t, err)
	require.Equal(t, a.ID, moved.ID)
	require.Greater(t, moved.Version, a.Version)
	require.Equal(t, later.UTC(), moved.NextRunAt.UTC())
	require.Equal(t, types.AutomationTriggerOnce, moved.Trigger.Type)

	// No review to run: it is stopped, and started again when there is one.
	stopped, err := f.svc.SyncMasteryReview(ctx, automationTenant, "u", "path-1", nil)
	require.NoError(t, err)
	require.False(t, stopped.Enabled)
	require.Nil(t, stopped.NextRunAt)
	require.Equal(t, masteryReviewPaused, stopped.PausedReason)
	unchanged, err := f.svc.SyncMasteryReview(ctx, automationTenant, "u", "path-1", nil)
	require.NoError(t, err)
	require.Equal(t, stopped.Version, unchanged.Version, "a stopped automation was stopped again")
	restarted, err := f.svc.SyncMasteryReview(ctx, automationTenant, "u", "path-1", reviewPatch(later))
	require.NoError(t, err)
	require.True(t, restarted.Enabled)
	require.Equal(t, later.UTC(), restarted.NextRunAt.UTC())
	require.Empty(t, restarted.PausedReason)

	// Another path, and another learner, have automations of their own.
	_, err = f.svc.SyncMasteryReview(ctx, automationTenant, "u", "path-2", reviewPatch(due))
	require.NoError(t, err)
	_, err = f.svc.SyncMasteryReview(ctx, automationTenant, "other", "path-1", reviewPatch(due))
	require.NoError(t, err)
	var reviews int64
	require.NoError(t, f.db.Model(&types.Automation{}).Where("mastery_path_id <> ''").Count(&reviews).Error)
	require.Equal(t, int64(3), reviews)
}

// A path's review automation makes up a run whose time passed while the
// application was down — a review falls due once, and its one reminder is not
// to be lost to a restart — and one that stood from before, asked to skip, is
// brought to by the next ask.
func TestMasteryReviewMakesUpARunARestartMadeItMiss(t *testing.T) {
	f := newAutomationFixture(t)
	ask := masteryReviewPatch(&types.MasteryPath{Name: "线性代数"}, f.now.Add(time.Hour))
	review, err := f.svc.SyncMasteryReview(f.ctx, automationTenant, "u", "path-1", ask)
	require.NoError(t, err)
	require.Equal(t, types.AutomationPolicyRunOnce, review.MisfirePolicy)

	require.NoError(t, f.db.Model(&types.Automation{}).Where("id = ?", review.ID).
		Update("misfire_policy", types.AutomationPolicySkip).Error)
	brought, err := f.svc.SyncMasteryReview(f.ctx, automationTenant, "u", "path-1", ask)
	require.NoError(t, err)
	require.Equal(t, types.AutomationPolicyRunOnce, brought.MisfirePolicy)
	require.Greater(t, brought.Version, review.Version, "an automation asked to skip was left to skip")
	// Standing as asked again, the same ask writes nothing.
	again, err := f.svc.SyncMasteryReview(f.ctx, automationTenant, "u", "path-1", ask)
	require.NoError(t, err)
	require.Equal(t, brought.Version, again.Version)

	f.now = f.reload(t, review.ID).NextRunAt.Add(3 * time.Hour)
	require.NoError(t, f.svc.claimDue(f.ctx, f.now))
	runs := f.runs(t, review.ID)
	require.Len(t, runs, 1)
	require.Equal(t, types.AutomationRunMisfire, runs[0].TriggerKind)
}

// The automation of a review's conversation is found by the conversation of
// its run or by its persistent one — and no other automation's conversation is
// taken for one.
func TestMasteryReviewOfSessionFindsTheAutomationOfAReviewsConversation(t *testing.T) {
	f := newAutomationFixture(t)
	ctx := f.ctx
	due := f.now.Add(time.Hour)
	review, err := f.svc.SyncMasteryReview(ctx, automationTenant, "u", "path-1", reviewPatch(due))
	require.NoError(t, err)
	plain, err := f.svc.Create(ctx, &types.AutomationPatch{
		Name: reviewPtr("plain"), Instruction: reviewPtr("do something"),
		Trigger: &types.AutomationTrigger{Type: types.AutomationTriggerOnce, At: due.Format(time.RFC3339)},
	})
	require.NoError(t, err)

	run := func(id, automationID, sessionID string) {
		require.NoError(t, f.db.Create(&types.AutomationRun{
			ID: id, AutomationID: automationID, TenantID: automationTenant, SessionID: sessionID,
			ScheduledAt: f.now, TriggerKind: types.AutomationRunManual, Status: types.AutomationRunSucceeded,
		}).Error)
	}
	run("run-1", review.ID, "session-run")
	run("run-2", plain.ID, "session-plain")
	require.NoError(t, f.db.Model(&types.Automation{}).Where("id = ?", review.ID).
		Update("persistent_session_id", "session-persistent").Error)

	for _, sessionID := range []string{"session-run", "session-persistent"} {
		found, err := f.svc.MasteryReviewOfSession(ctx, automationTenant, sessionID)
		require.NoError(t, err, sessionID)
		require.NotNil(t, found, sessionID)
		require.Equal(t, review.ID, found.ID, sessionID)
	}
	for _, sessionID := range []string{"session-plain", "session-unknown", ""} {
		found, err := f.svc.MasteryReviewOfSession(ctx, automationTenant, sessionID)
		require.NoError(t, err, sessionID)
		require.Nil(t, found, sessionID)
	}
	// Another tenant's conversation is not this tenant's.
	found, err := f.svc.MasteryReviewOfSession(ctx, automationTenant+1, "session-run")
	require.NoError(t, err)
	require.Nil(t, found)
}

// storedReviewSessions is the mastery service's session store, kept in the
// automations' database, so that a run reads back the conversation the path
// opened.
type storedReviewSessions struct {
	interfaces.SessionRepository
	db *gorm.DB
}

func (f *storedReviewSessions) Create(ctx context.Context, session *types.Session) (*types.Session, error) {
	if err := f.db.WithContext(ctx).Create(session).Error; err != nil {
		return nil, err
	}
	return session, nil
}

// reviewPaths gives the automations the mastery service, with a path of the
// automation's owner on one knowledge base — active, so that its tutor's
// conversation can be opened.
func reviewPaths(t *testing.T, f *automationFixture) *masteryServiceFixture {
	t.Helper()
	mastery := newMasteryServiceFixture(t)
	ctx := context.Background()
	path := mastery.create(ctx, "u", "线性代数", "带我逐章读这本书")
	mastery.outline(ctx, path.ID)
	_, err := mastery.service.ActivatePath(ctx, automationTenant, "u", path.ID)
	require.NoError(t, err)
	mastery.service.(*masteryService).sessions = &storedReviewSessions{db: f.db}
	f.svc.paths = mastery.service
	return mastery
}

// A path's review is posed by the mastery tutor — the one agent that can pose
// questions — in the tutor's conversation on the path: an ordinary chat of the
// learner's, on the path's knowledge bases and bound to it, which they answer
// in as in any other, titled for the reviews. The conversation is the
// automation's from then on, and the next review is posed in it too. An
// automation of no path still opens a conversation of its own, run by the
// assistant.
func TestMasteryReviewRunsAsTheTutorInThePathsConversation(t *testing.T) {
	f := newAutomationFixture(t)
	mastery := reviewPaths(t, f)
	plain := f.create(t, types.AutomationPatch{})
	review, err := f.svc.SyncMasteryReview(f.ctx, automationTenant, "u", "path-1",
		reviewPatch(f.now.Add(time.Hour)))
	require.NoError(t, err)

	run, err := f.svc.RunNow(f.ctx, review.ID)
	require.NoError(t, err)
	done := f.settleRun(t, run.ID)
	require.Equal(t, types.AutomationRunSucceeded, done.Status)
	call := f.sessions.last()
	require.Equal(t, types.BuiltinMasteryTutorID, call.req.CustomAgent.ID)
	require.Equal(t, f.agents.tutor, call.req.CustomAgent)
	// The tutor is not told that nobody is watching, which has it sum the
	// review up instead of posing it.
	require.Equal(t, automation.ReviewRunNote(review.Name, run.ScheduledAt, time.UTC), call.req.RunNote)
	require.Equal(t, types.GrantScope{
		Scope: types.AgentGrantScopeAutomation, ScopeID: review.ID,
		BindingHash: automationBinding(f.agents.tutor, &types.Tenant{ID: automationTenant}, types.TenantRoleContributor),
	}, call.standing)

	var session types.Session
	require.NoError(t, f.db.Where("id = ?", done.SessionID).First(&session).Error)
	require.Empty(t, session.Kind, "a conversation of the automation's, which takes no answer")
	require.Equal(t, "精通之路复习 · 线性代数", session.Title)
	require.Equal(t, "u", session.UserID)
	require.Equal(t, types.BuiltinMasteryTutorID, session.LastRequestState.AgentID)
	require.True(t, session.LastRequestState.AgentEnabled)
	require.Equal(t, []string{"kb-1"}, session.LastRequestState.KnowledgeBaseIDs)
	binding, err := mastery.service.SessionPath(context.Background(), automationTenant, session.ID)
	require.NoError(t, err)
	require.NotNil(t, binding, "the review's conversation is on no path")
	require.Equal(t, "path-1", binding.PathID)
	require.Equal(t, session.ID, f.reload(t, review.ID).PersistentSessionID)

	// The next review is posed in the same conversation.
	f.now = f.now.Add(time.Minute)
	again, err := f.svc.RunNow(f.ctx, review.ID)
	require.NoError(t, err)
	require.Equal(t, done.SessionID, f.settleRun(t, again.ID).SessionID)
	var conversations int64
	require.NoError(t, f.db.Model(&types.Session{}).Count(&conversations).Error)
	require.Equal(t, int64(1), conversations)

	// An automation of no path opens a conversation of its own.
	run, err = f.svc.RunNow(f.ctx, plain.ID)
	require.NoError(t, err)
	done = f.settleRun(t, run.ID)
	require.Equal(t, types.AutomationRunSucceeded, done.Status)
	require.Contains(t, f.sessions.last().req.RunNote, "No user is watching")
	require.Equal(t, types.BuiltinWeKnoraAssistantID, f.sessions.last().req.CustomAgent.ID)
	var own types.Session
	require.NoError(t, f.db.Where("id = ?", done.SessionID).First(&own).Error)
	require.Equal(t, types.SessionKindAutomation, own.Kind)
	require.Equal(t, types.BuiltinWeKnoraAssistantID, own.LastRequestState.AgentID)
	require.Empty(t, own.LastRequestState.KnowledgeBaseIDs)
}

// Where the workspace has no tutor that can pose questions, a path's review
// automation is not made, and one that stands is paused when its run comes
// rather than run by the assistant.
func TestMasteryReviewIsNotRunWithoutATutorThatPosesQuestions(t *testing.T) {
	f := newAutomationFixture(t)
	reviewPaths(t, f)
	due := f.now.Add(time.Hour)
	review, err := f.svc.SyncMasteryReview(f.ctx, automationTenant, "u", "path-1", reviewPatch(due))
	require.NoError(t, err)

	// A tutor without the question tool is no tutor for a review.
	f.agents.tutor = &types.CustomAgent{
		ID: types.BuiltinMasteryTutorID, IsBuiltin: true,
		Config: types.CustomAgentConfig{AgentMode: types.AgentModeSmartReasoning, AllowedTools: []string{"x"}},
	}
	_, err = f.svc.SyncMasteryReview(f.ctx, automationTenant, "u", "path-2", reviewPatch(due))
	require.ErrorContains(t, err, "the mastery tutor is unavailable in this workspace")
	require.Empty(t, f.runs(t, review.ID), "a review was asked for without a tutor")

	// One that already stands fails its run, and is paused for it.
	f.agents.tutor = nil
	run, err := f.svc.RunNow(f.ctx, review.ID)
	require.NoError(t, err)
	done := f.settleRun(t, run.ID)
	require.Equal(t, types.AutomationRunFailed, done.Status)
	require.Contains(t, done.Error, "the mastery tutor is unavailable in this workspace")
	require.Empty(t, f.sessions.calls, "the review was run by another agent")
	stored := f.reload(t, review.ID)
	require.False(t, stored.Enabled)
	require.Contains(t, stored.PausedReason, "the mastery tutor is unavailable in this workspace")

	// With the tutor back, the review is made to stand again.
	f.agents.tutor = &types.CustomAgent{
		ID: types.BuiltinMasteryTutorID, IsBuiltin: true,
		Config: types.CustomAgentConfig{AgentMode: types.AgentModeSmartReasoning, AllowedTools: []string{tools.ToolMasteryQuiz}},
	}
	restored, err := f.svc.SyncMasteryReview(f.ctx, automationTenant, "u", "path-1", reviewPatch(due))
	require.NoError(t, err)
	require.True(t, restored.Enabled)
}
