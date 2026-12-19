package service

// The reviews a path's spaced repetition schedules are run by an automation of
// WeKnora's own: when a turn leaves a path with reviews to come, the
// automation that runs them is made to stand as the next review asks — it
// fires when the earliest of them falls due, once — and the run poses them in
// the tutor's conversation on the path, which the learner comes to answer in as
// on any other. Each review is reminded of once as it falls due, and a review
// left unanswered is not reminded of again until the next point of its curve:
// never minutes after the reminder before it.

import (
	"context"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// masteryReviewAutomations is what the mastery service needs of the
// automations that run its reviews. A build without them schedules none.
type masteryReviewAutomations interface {
	// SyncMasteryReview makes the automation that runs a path's reviews stand
	// as p asks, or stops it when p is nil.
	SyncMasteryReview(ctx context.Context, tenantID uint64, userID, pathID string,
		p *types.AutomationPatch) (*types.Automation, error)
	// MasteryReview is the automation that runs a path's reviews, nil for none.
	MasteryReview(ctx context.Context, tenantID uint64, userID, pathID string) (*types.Automation, error)
	// MasteryReviewOfSession is the review automation whose run, or persistent
	// conversation, is sessionID; nil for a session of no such automation.
	MasteryReviewOfSession(ctx context.Context, tenantID uint64, sessionID string) (*types.Automation, error)
}

// AttachMasteryReviewAutomations gives the mastery service the automations
// that run its reviews, and the automations the mastery service, which opens
// the conversations reviews are posed in. It is called once the automation
// service exists — which is built after the mastery service — and is what
// turns the reviews on.
func AttachMasteryReviewAutomations(mastery interfaces.MasteryService, automations *AutomationService) {
	if service, ok := mastery.(*masteryService); ok && automations != nil {
		service.reviews = automations
		automations.paths = service
	}
}

// stopReviews stops the automation that runs a path's reviews: a path that no
// longer poses questions has none to run.
func (s *masteryService) stopReviews(ctx context.Context, tenantID uint64, userID, pathID string) {
	if s.reviews == nil {
		return
	}
	if _, err := s.reviews.SyncMasteryReview(ctx, tenantID, userID, pathID, nil); err != nil {
		logger.Warnf(ctx, "[Mastery] the review automation of path %s could not be stopped: %v", pathID, err)
	}
}

// masteryReviewLead is how far from now a review may fall due and still be
// run: an automation fires at a time, and a time already past is none.
const masteryReviewLead = 5 * time.Minute

// masteryReviewReminded is how close to a reminder a review may fall due and
// still be taken as posed by it: a review falls due to the second, and a run
// is armed by the second.
const masteryReviewReminded = time.Minute

// syncReviews makes the automation that runs a path's reviews stand as the
// path's next review asks (nextReviewReminder). A path with nothing to review
// has its automation stopped. What the plan asks is read again at every turn's
// end, so the automation follows the plan as it changes.
func (s *masteryService) syncReviews(ctx context.Context, tenantID uint64, binding *types.MasteryPathSession) {
	if s.reviews == nil || binding == nil {
		return
	}
	progress, err := s.paths.LoadState(ctx, tenantID, binding.PathID)
	if err != nil || progress == nil {
		if err != nil {
			logger.Warnf(ctx, "[Mastery] the review plan of path %s could not be read: %v", binding.PathID, err)
		}
		return
	}
	tasks := mastery.ReviewableTasks(progress)
	if len(tasks) == 0 {
		if _, err := s.reviews.SyncMasteryReview(ctx, tenantID, binding.UserID, binding.PathID, nil); err != nil {
			logger.Warnf(ctx, "[Mastery] the review automation of path %s could not be stopped: %v",
				binding.PathID, err)
		}
		return
	}
	now := s.wall().UTC()
	at, more := nextReviewReminder(tasks, mastery.SchedulerForProgress(progress),
		s.remindedOfReviews(ctx, tenantID, binding), masteryReviewReminded)
	if !more {
		if _, err := s.reviews.SyncMasteryReview(ctx, tenantID, binding.UserID, binding.PathID, nil); err != nil {
			logger.Warnf(ctx, "[Mastery] the review automation of path %s could not be stopped: %v",
				binding.PathID, err)
		}
		return
	}
	due := at
	if soonest := now.Add(masteryReviewLead); due.Before(soonest) {
		due = soonest
	}
	path, err := s.paths.GetPath(ctx, tenantID, binding.PathID)
	if err != nil || path == nil {
		if err != nil {
			logger.Warnf(ctx, "[Mastery] path %s could not be read for its review automation: %v",
				binding.PathID, err)
		}
		return
	}
	if _, err := s.reviews.SyncMasteryReview(ctx, tenantID, binding.UserID, binding.PathID,
		masteryReviewPatch(path, due)); err != nil {
		logger.Warnf(ctx, "[Mastery] the review automation of path %s could not be set: %v", binding.PathID, err)
	}
}

// remindedOfReviews is when the learner of a path was last reminded of its
// reviews: the moment the automation that runs them last went through, and
// the turn of ctx where that turn is a run of the automation — the reminder
// itself, whatever is due as the turn ends having just been posed. Zero where
// they never were.
func (s *masteryService) remindedOfReviews(
	ctx context.Context, tenantID uint64, binding *types.MasteryPathSession,
) time.Time {
	a, err := s.reviews.MasteryReview(ctx, tenantID, binding.UserID, binding.PathID)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the review automation of path %s could not be read: %v", binding.PathID, err)
		return time.Time{}
	}
	if a == nil {
		return time.Time{}
	}
	var reminded time.Time
	if a.LastSuccessAt != nil {
		reminded = *a.LastSuccessAt
	}
	if activity := types.ModelActivityFromContext(ctx); activity.AutomationID != "" &&
		activity.AutomationID == a.ID {
		reminded = s.wall().UTC()
	}
	return reminded
}

// nextReviewReminder is when the reviews of a path are next to be run — the
// earliest over tasks of when each is — and false where none is again. A
// review is run as it falls due. One that fell due by reminded — the moment
// the learner was last reminded, zero where they never were, and within is
// how close to it — was posed by that run and is not run again for its own
// sake: left unanswered, it is next run at the point after it on its curve
// (mastery.NextReviewPoint), and nowhere once its curve is run through. So
// two reminders never come closer together than the curve's own rounds.
func nextReviewReminder(tasks []*mastery.ReviewTask, scheduler *mastery.SpacedRepetitionScheduler,
	reminded time.Time, within time.Duration,
) (time.Time, bool) {
	var next time.Time
	for _, task := range tasks {
		due := time.Unix(int64(task.DueAt), 0).UTC()
		if !reminded.IsZero() && !due.After(reminded.Add(within)) {
			point, ok := mastery.NextReviewPoint(task, scheduler, float64(reminded.Add(within).Unix()))
			if !ok {
				continue
			}
			due = time.Unix(int64(point), 0).UTC()
		}
		if next.IsZero() || due.Before(next) {
			next = due
		}
	}
	return next, !next.IsZero()
}

// masteryReviewPatch is what a path's review automation is to be: a run at
// due, in one conversation that stays the learner's, which starts the review
// and leaves the answering to them. A run whose time passed while the
// application was down is run when it is back, not skipped: a review falls
// due once, and its one reminder is not to be lost to a restart.
func masteryReviewPatch(path *types.MasteryPath, due time.Time) *types.AutomationPatch {
	name := cutRunes("精通之路复习 · "+path.Name, 100)
	description := fmt.Sprintf("路线《%s》的间隔复习：知识点到期时，由助手发起复习。", path.Name)
	instruction := fmt.Sprintf("现在是「精通之路」路线《%s》的复习时间。本轮的 mastery_status 已经读好，其中列着到期的复习项："+
		"如果有，用 mastery_quiz 向学习者提出其中最先到期的一道，并在引导语里说明共有多少项到期、这是第几项；提出这一题后本轮就结束。"+
		"不要替学习者作答，也不要评分——学习者会稍后来这个对话里作答。如果没有任何到期任务，只需简短说明。", path.Name)
	trigger := types.AutomationTrigger{
		Type: types.AutomationTriggerOnce, At: due.Format(time.RFC3339),
		// The page that lists the automation says when it fires in the
		// trigger's zone, and reads no zone as UTC.
		Timezone: reviewTriggerZone(),
	}
	mode, notify := types.AutomationSessionPersistent, true
	misfire := types.AutomationPolicyRunOnce
	return &types.AutomationPatch{
		Name: &name, Description: &description, Instruction: &instruction,
		Trigger: &trigger, SessionMode: &mode, NotifyOnSuccess: &notify, MisfirePolicy: &misfire,
	}
}

// reviewTriggerZone is the zone a review automation's time is read in: the
// deployment's own, where the system names it — a container given TZ has —
// and none, which reads as UTC, where the system says no more of it than that
// it is local.
func reviewTriggerZone() string {
	zone := time.Local.String()
	if zone == "" || zone == "Local" {
		return ""
	}
	return zone
}

// reviewBinding binds the conversation of a review automation's run to the
// path the automation reviews, and returns the binding. A run's conversation
// is opened on the path, but the learner may have detached it since — and
// without a path the tutor has nothing to review. nil for a session of no
// review automation, or one whose path is not its owner's.
func (s *masteryService) reviewBinding(
	ctx context.Context, tenantID uint64, sessionID string,
) *types.MasteryPathSession {
	if s.reviews == nil {
		return nil
	}
	automation, err := s.reviews.MasteryReviewOfSession(ctx, tenantID, sessionID)
	if err != nil || automation == nil || automation.MasteryPathID == "" {
		return nil
	}
	path, err := s.paths.GetPath(ctx, tenantID, automation.MasteryPathID)
	if err != nil || path == nil || path.UserID != automation.OwnerUserID {
		return nil
	}
	// The conversation is the automation's owner's, as the path is.
	if session, err := s.sessions.GetByID(ctx, tenantID, sessionID); err != nil ||
		session == nil || session.UserID != automation.OwnerUserID {
		return nil
	}
	binding := &types.MasteryPathSession{
		SessionID: sessionID, TenantID: tenantID, UserID: automation.OwnerUserID, PathID: path.ID,
	}
	if err := s.paths.BindSession(ctx, binding); err != nil {
		logger.Warnf(ctx, "[Mastery] the conversation of a review could not be bound to path %s: %v", path.ID, err)
		return nil
	}
	return binding
}
