package service

// The reviews a path schedules are run by an automation of WeKnora's own: what
// the automation is made to be as a turn ends, and how the conversation of a
// review comes to be on the path it reviews.

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// reviewNow is the fixture's clock in whole seconds.
const reviewNow = 1_800_000_000

// reviewSync is one ask to make a path's review automation stand as told.
type reviewSync struct {
	tenantID     uint64
	userID, path string
	patch        *types.AutomationPatch
}

// fakeReviewAutomations is the automation service as far as reviews go: it
// keeps what it was asked, and answers which automation a conversation is of.
type fakeReviewAutomations struct {
	syncs     []reviewSync
	bySession map[string]*types.Automation
	err       error
}

func (f *fakeReviewAutomations) SyncMasteryReview(
	_ context.Context, tenantID uint64, userID, pathID string, p *types.AutomationPatch,
) (*types.Automation, error) {
	f.syncs = append(f.syncs, reviewSync{tenantID: tenantID, userID: userID, path: pathID, patch: p})
	return &types.Automation{
		ID: "review-automation", TenantID: tenantID, OwnerUserID: userID, MasteryPathID: pathID,
	}, f.err
}

func (f *fakeReviewAutomations) MasteryReviewOfSession(
	_ context.Context, _ uint64, sessionID string,
) (*types.Automation, error) {
	return f.bySession[sessionID], f.err
}

// reviewSessions is the session store a review's conversation is read from.
type reviewSessions struct {
	interfaces.SessionRepository
	byID map[string]*types.Session
}

func (f *reviewSessions) GetByID(_ context.Context, _ uint64, id string) (*types.Session, error) {
	return f.byID[id], nil
}

// reviewFixture is an active path of one objective the learner has claimed to
// know, with the reviews it has scheduled — one per due time given — and the
// automations that run them.
func reviewFixture(t *testing.T, name string, due ...float64) (*masteryServiceFixture, *fakeReviewAutomations) {
	t.Helper()
	f := newMasteryServiceFixture(t)
	ctx := context.Background()
	path := f.create(ctx, "learner", name, "带我逐章读这本书")
	require.NoError(t, f.service.Mutate(ctx, 7, path.ID, func(tx interfaces.MasteryPathTx) error {
		progress := tx.Progress()
		progress.Modules = []*mastery.LearningModule{{
			ID: "m1", Name: "Preface", PassThreshold: 0.7,
			KnowledgePoints: []*mastery.KnowledgePoint{
				routePoint("kp-1", mastery.KnowledgeMemory, mastery.RequirementMaster),
			},
		}}
		progress.KnowledgeTypes["kp-1"] = mastery.KnowledgeMemory
		progress.LearnerMasteryOverrides = map[string]*mastery.LearnerMasteryOverride{
			"kp-1": {KnowledgePointID: "kp-1", CreatedAt: masteryServiceNow},
		}
		progress.ReviewQueue = nil
		for index, at := range due {
			progress.ReviewQueue = append(progress.ReviewQueue, &mastery.ReviewTask{
				ID: fmt.Sprintf("r%d", index+1), KnowledgePointID: "kp-1",
				KnowledgeType: mastery.KnowledgeMemory, DueAt: at, Priority: 1,
				State: &mastery.RepetitionState{NextReviewAt: at},
			})
		}
		tx.Touch()
		return nil
	}))
	_, err := f.service.ActivatePath(ctx, 7, "learner", path.ID)
	require.NoError(t, err)
	service := f.service.(*masteryService)
	require.NoError(t, service.paths.BindSession(ctx, &types.MasteryPathSession{
		SessionID: "s1", TenantID: 7, UserID: "learner", PathID: path.ID,
	}))
	automations := &fakeReviewAutomations{bySession: map[string]*types.Automation{}}
	service.reviews = automations
	service.sessions = &reviewSessions{byID: map[string]*types.Session{}}
	return f, automations
}

// triggerAt is when a patch's trigger fires.
func triggerAt(t *testing.T, patch *types.AutomationPatch) time.Time {
	t.Helper()
	require.NotNil(t, patch)
	require.NotNil(t, patch.Trigger)
	require.Equal(t, types.AutomationTriggerOnce, patch.Trigger.Type)
	at, err := time.Parse(time.RFC3339, patch.Trigger.At)
	require.NoError(t, err)
	return at.UTC()
}

// A turn that leaves a path with reviews to come makes its automation fire
// when the earliest of them falls due, in one conversation that stays the
// learner's, and tells them when it has run.
func TestMasteryReviewsFollowThePlanAtTheEndOfATurn(t *testing.T) {
	f, automations := reviewFixture(t, "线性代数", masteryServiceNow+7200, masteryServiceNow+3600)
	ctx := context.Background()
	path := f.path(t)

	_, err := f.service.CloseTurn(ctx, 7, "s1", "turn-1", false)
	require.NoError(t, err)
	require.Len(t, automations.syncs, 1)
	sync := automations.syncs[0]
	require.Equal(t, uint64(7), sync.tenantID)
	require.Equal(t, "learner", sync.userID)
	require.Equal(t, path.ID, sync.path)
	require.Equal(t, time.Unix(reviewNow+3600, 0).UTC(), triggerAt(t, sync.patch))
	require.Equal(t, types.AutomationSessionPersistent, *sync.patch.SessionMode)
	require.True(t, *sync.patch.NotifyOnSuccess)
	require.Contains(t, *sync.patch.Name, "线性代数")
	require.Contains(t, *sync.patch.Instruction, "线性代数")
	require.Contains(t, *sync.patch.Instruction, "mastery_quiz")
	require.LessOrEqual(t, len([]rune(*sync.patch.Name)), 100)
}

// The time a review automation fires is read in the deployment's zone, where
// the system names it, so that the page listing it says the hour on the
// learner's clock; where the system says no more than "local", the time is
// left to be read as UTC.
func TestMasteryReviewTimeIsReadInTheDeploymentsZone(t *testing.T) {
	defer func(local *time.Location) { time.Local = local }(time.Local)
	time.Local = time.FixedZone("Asia/Shanghai", 8*3600)
	f, automations := reviewFixture(t, "线性代数", masteryServiceNow+3600)
	_, err := f.service.CloseTurn(context.Background(), 7, "s1", "turn-1", false)
	require.NoError(t, err)
	require.Len(t, automations.syncs, 1)
	trigger := automations.syncs[0].patch.Trigger
	require.Equal(t, "Asia/Shanghai", trigger.Timezone)
	at, err := time.Parse(time.RFC3339, trigger.At)
	require.NoError(t, err)
	require.Equal(t, time.Unix(reviewNow+3600, 0).UTC(), at.UTC())

	time.Local = time.FixedZone("Local", 0)
	require.Equal(t, "", reviewTriggerZone(), "a zone the system does not name")
}

// A review already due, or overdue, is run as soon as an automation can fire.
func TestMasteryReviewsRunAnOverdueReviewAtOnce(t *testing.T) {
	f, automations := reviewFixture(t, "线性代数", masteryServiceNow-100)
	_, err := f.service.CloseTurn(context.Background(), 7, "s1", "turn-1", false)
	require.NoError(t, err)
	require.Len(t, automations.syncs, 1)
	now := time.Unix(reviewNow, 0).UTC()
	at := triggerAt(t, automations.syncs[0].patch)
	require.False(t, at.Before(now.Add(masteryReviewLead-time.Second)), "fired before a run could be had: %s", at)
	require.True(t, at.Before(now.Add(masteryReviewLead+time.Minute)), "fired long after it was due: %s", at)
}

// A path with nothing to review has its automation stopped.
func TestMasteryReviewsStopWhenNothingIsScheduled(t *testing.T) {
	f, automations := reviewFixture(t, "线性代数")
	_, err := f.service.CloseTurn(context.Background(), 7, "s1", "turn-1", false)
	require.NoError(t, err)
	require.Len(t, automations.syncs, 1)
	require.Nil(t, automations.syncs[0].patch, "an automation was asked to run with nothing to review")
}

// A path whose reviews are not run by any automation — a build without them —
// asks for nothing.
func TestMasteryReviewsAreNotScheduledWithoutAutomations(t *testing.T) {
	f, automations := reviewFixture(t, "线性代数", masteryServiceNow+3600)
	f.service.(*masteryService).reviews = nil
	_, err := f.service.CloseTurn(context.Background(), 7, "s1", "turn-1", false)
	require.NoError(t, err)
	require.Empty(t, automations.syncs)
}

// The conversation a review automation's run opens is bound to the path the
// automation reviews, so that the tutor works on it as on any other.
func TestMasteryReviewConversationIsBoundToThePathItReviews(t *testing.T) {
	f, automations := reviewFixture(t, "线性代数", masteryServiceNow+3600)
	ctx := context.Background()
	service := f.service.(*masteryService)
	path := f.path(t)
	service.sessions.(*reviewSessions).byID["run-1"] = &types.Session{ID: "run-1", TenantID: 7, UserID: "learner"}
	automations.bySession["run-1"] = &types.Automation{
		ID: "a1", TenantID: 7, OwnerUserID: "learner", MasteryPathID: path.ID,
	}

	opening, err := f.service.OpenTurn(ctx, 7, "run-1", "turn-1", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.NotNil(t, opening, "the review's turn opened on no path")
	binding, err := service.paths.GetSessionBinding(ctx, 7, "run-1")
	require.NoError(t, err)
	require.NotNil(t, binding)
	require.Equal(t, path.ID, binding.PathID)
	require.Equal(t, "learner", binding.UserID)
}

// Nothing is bound that is not a review's conversation of the path's owner: a
// conversation of no review automation, one of another learner, and one that
// reviews a path of somebody else.
func TestMasteryReviewConversationOfAnotherIsBoundToNothing(t *testing.T) {
	f, automations := reviewFixture(t, "线性代数", masteryServiceNow+3600)
	ctx := context.Background()
	service := f.service.(*masteryService)
	path := f.path(t)
	other := f.create(ctx, "other", "别人的路线", "别人的目标")
	sessions := service.sessions.(*reviewSessions)
	sessions.byID["run-1"] = &types.Session{ID: "run-1", TenantID: 7, UserID: "learner"}
	sessions.byID["run-2"] = &types.Session{ID: "run-2", TenantID: 7, UserID: "someone-else"}
	automations.bySession["run-1"] = &types.Automation{
		ID: "a1", TenantID: 7, OwnerUserID: "learner", MasteryPathID: other.ID,
	}
	automations.bySession["run-2"] = &types.Automation{
		ID: "a2", TenantID: 7, OwnerUserID: "learner", MasteryPathID: path.ID,
	}

	for _, sessionID := range []string{"run-1", "run-2", "run-3", ""} {
		require.Nil(t, service.reviewBinding(ctx, 7, sessionID), sessionID)
		binding, err := service.paths.GetSessionBinding(ctx, 7, sessionID)
		require.NoError(t, err)
		require.Nil(t, binding, sessionID)
	}
	// A conversation already on a path of its own is left on it.
	require.NoError(t, service.paths.BindSession(ctx, &types.MasteryPathSession{
		SessionID: "s1", TenantID: 7, UserID: "learner", PathID: path.ID,
	}))
	opening, err := f.service.OpenTurn(ctx, 7, "s1", "turn-1", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.NotNil(t, opening)
}

// Archiving a path stops its reviews with it: the automation that runs them
// is stopped, and nothing is written where it already was. Another learner's
// path is not archived, and asks for nothing.
func TestMasteryReviewsStopWhenThePathIsArchived(t *testing.T) {
	f, automations := reviewFixture(t, "线性代数", masteryServiceNow+3600)
	ctx := context.Background()
	path := f.path(t)

	archived, err := f.service.ArchivePath(ctx, 7, "learner", path.ID)
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathArchived, archived.Status)
	require.Len(t, automations.syncs, 1)
	require.Equal(t, path.ID, automations.syncs[0].path)
	require.Equal(t, "learner", automations.syncs[0].userID)
	require.Nil(t, automations.syncs[0].patch, "the reviews of an archived path were asked to run")

	_, err = f.service.ArchivePath(ctx, 7, "someone-else", path.ID)
	require.Error(t, err)
	require.Len(t, automations.syncs, 1)
}

// A build without automations archives a path all the same.
func TestMasteryPathIsArchivedWithoutAutomations(t *testing.T) {
	f, _ := reviewFixture(t, "线性代数", masteryServiceNow+3600)
	f.service.(*masteryService).reviews = nil
	archived, err := f.service.ArchivePath(context.Background(), 7, "learner", f.path(t).ID)
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathArchived, archived.Status)
}

// Wiring the two services turns the reviews on in both directions: the path
// schedules through the automations, and an automation opens the tutor's
// conversation on the path.
func TestAttachMasteryReviewAutomationsWiresBothWays(t *testing.T) {
	mastery := newMasteryServiceFixture(t)
	automations := newAutomationFixture(t)

	AttachMasteryReviewAutomations(mastery.service, automations.svc)
	require.Same(t, automations.svc, mastery.service.(*masteryService).reviews)
	require.Same(t, mastery.service.(*masteryService), automations.svc.paths)
}
