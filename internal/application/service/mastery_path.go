package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Sentinel errors so the handler can map cleanly to HTTP status codes
// without leaking GORM internals. A path of another user of the tenant is
// reported as not found: whether it exists is not the caller's to learn.
var (
	ErrMasteryPathNotFound          = errors.New("mastery path not found")
	ErrMasteryGoalRequired          = errors.New("mastery path goal is required")
	ErrMasteryKnowledgeBaseRequired = errors.New("mastery path knowledge base is required")
	ErrMasteryPathNoOutline         = errors.New("mastery path has no outline yet")
	ErrMasteryPathNotActive         = errors.New("mastery path is not active")
	// ErrMasteryPathNotDraft is a route revised or confirmed on a path that is
	// not a draft: what is being studied keeps the route it was started on.
	ErrMasteryPathNotDraft = errors.New("mastery path is not a draft")
	// ErrMasteryKnowledgeBaseNotFound is a knowledge base a path cannot be
	// built on. Another tenant's is reported the same way: whether it exists
	// is not the caller's to learn.
	ErrMasteryKnowledgeBaseNotFound = errors.New("mastery path knowledge base is not found")
)

// masteryPathNameMaxLen is the width of the path's name column.
const masteryPathNameMaxLen = 255

type masteryService struct {
	paths          interfaces.MasteryPathRepository
	sessions       interfaces.SessionRepository
	models         interfaces.ModelService
	knowledgeBases interfaces.KnowledgeBaseService
	// wikiPages and knowledge are what a route is read off: the concept
	// pages of a knowledge base, and the documents it holds.
	wikiPages interfaces.WikiPageService
	knowledge interfaces.KnowledgeService
	// learning is the learning graph of a knowledge base's wiki: the route a
	// wiki teaches is cut from it, page by page.
	learning interfaces.WikiLearningGraphService
	// reviews are the automations that run the reviews a path's spaced
	// repetition schedules; nil where none are attached (see mastery_review.go).
	reviews masteryReviewAutomations
	// now is the engine's clock, in seconds; a test pins it.
	now   func() float64
	wall  func() time.Time
	newID func() string
	// leases is where the turns of this service hold their paths; nil keeps
	// them with every other (see mastery_lease.go).
	leases *masteryPathLeases
	// syllabi are the syllabuses looked up on the web for the goals of routes
	// and the weights of the pages against them, kept per knowledge base and
	// goal (see mastery_syllabus.go).
	syllabi *syllabusCache
}

// NewMasteryService keeps the paths, the sessions bound to them, the model
// that judges their answers and designs their routes, and the knowledge bases
// they draw on together. The session is written through the repository
// rather than the session service, which depends on the agent service the
// tutor's tools sit under.
func NewMasteryService(paths interfaces.MasteryPathRepository,
	sessions interfaces.SessionRepository, models interfaces.ModelService,
	knowledgeBases interfaces.KnowledgeBaseService, wikiPages interfaces.WikiPageService,
	knowledge interfaces.KnowledgeService, learning interfaces.WikiLearningGraphService,
) interfaces.MasteryService {
	return &masteryService{
		paths: paths, sessions: sessions, models: models, knowledgeBases: knowledgeBases,
		wikiPages: wikiPages, knowledge: knowledge, learning: learning,
		now:   func() float64 { return float64(time.Now().UnixNano()) / 1e9 },
		wall:  time.Now,
		newID: uuid.NewString,

		syllabi: &syllabusCache{},
	}
}

// cutRunes shortens text to limit runes, the width a column counts.
func cutRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return strings.TrimSpace(string(runes[:limit]))
}

// CreatePath starts a path as a draft on a knowledge base: its goal, an empty
// aggregate under the path's own id, and nothing to teach until an outline is
// built on it.
func (s *masteryService) CreatePath(ctx context.Context, tenantID uint64, userID,
	knowledgeBaseID, name, goal string,
) (*types.MasteryPath, error) {
	knowledgeBaseID = strings.TrimSpace(knowledgeBaseID)
	if knowledgeBaseID == "" {
		return nil, ErrMasteryKnowledgeBaseRequired
	}
	materials := &designMaterials{Sources: []types.MasterySource{
		{Kind: types.MasterySourceKnowledgeBase, ID: knowledgeBaseID},
	}}
	return s.createPath(ctx, tenantID, userID, materials, name, goal, nil, s.newID, routeLineage{})
}

// createPath is CreatePath with the materials the route is designed from, and
// a route that goes in with the path, so that a draft is created with its
// outline or not at all. newID names the path, and is asked only once there is
// a path to name: a route has to be designed before then, under the id it will
// be filed at. lineage is where the route stands to the routes before it.
func (s *masteryService) createPath(ctx context.Context, tenantID uint64, userID string,
	materials *designMaterials, name, goal string, outline *mastery.DesignedOutline,
	newID func() string, lineage routeLineage,
) (*types.MasteryPath, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return nil, ErrMasteryGoalRequired
	}
	if materials == nil || len(materials.Sources) == 0 {
		return nil, interfaces.ErrMasterySourcesRequired
	}
	name = cutRunes(strings.TrimSpace(name), masteryPathNameMaxLen)
	if name == "" {
		// Unnamed by the learner: the goal's own opening clause, so the
		// card shows the sentence they wrote and not a paragraph of it.
		name = cutRunes(mastery.ProvisionalName(goal), masteryPathNameMaxLen)
	}
	if name == "" {
		name = cutRunes(goal, masteryPathNameMaxLen)
	}

	id := newID()
	progress := mastery.NewLearningProgress(id, s.now())
	progress.Name = name
	// Where the route stands to the routes before it, as its design left them:
	// a route that goes on from another keeps what those covered, for the route
	// that goes on from it in turn.
	progress.ContinuedFrom, progress.CoveredBefore = lineage.continuedFrom, lineage.coveredBefore
	// What its routes were cut for, on a route cut from a learning graph: the
	// route designed on from this one is the next stretch of the same program.
	progress.RoutePlan = lineage.plan
	// What the learner wrote when they asked for the route, when the route was
	// cut from a problem and their attempt at it: the path keeps it, as a route
	// designed again from a card's button is cut from the same words. Their
	// language is read off their own words before the goal, which is the
	// tutor's summary of them.
	written := goal
	if outline != nil && outline.Opening != "" {
		progress.Opening = outline.Opening
		written = outline.Opening + "\n" + goal
	}
	// A route is taught before it is quizzed, unless the learner asked to be
	// tested: nobody is asked how they want to be taught, so it is read off
	// their goal.
	progress.SetTeachingStrategyFrom(goal)
	// The route's language is the learner's own, read off what they wrote.
	progress.SetLearnerLanguageFrom(written)
	description := ""
	if outline != nil {
		// The path opens on the first of its modules, as a route installed
		// on a path that had none does.
		mastery.ReplaceModules(progress, outline.Modules)
		progress.CurrentModuleID, progress.CurrentKpIndex = outline.Modules[0].ID, 0
		description = outline.Description
		// A route cut from a problem holds its answer back until the learner
		// has worked it out themselves.
		mastery.KeepWorkedAnswers(progress, written, outline.Analysis)
		// On a route cut from a learning graph an objective's prerequisites
		// are its gates; the engine reads them off the objectives themselves.
		progress.PrerequisiteGating = outline.Learning != nil
	}
	state, err := json.Marshal(progress)
	if err != nil {
		return nil, err
	}
	stamp := s.wall()
	path := &types.MasteryPath{
		ID: id, TenantID: tenantID, UserID: userID,
		Name: name, Goal: goal, Description: description,
		Status: types.MasteryPathDraft, State: string(state),
		CreatedAt: stamp, UpdatedAt: stamp,
	}
	path.SetSources(materials.Sources)
	path.SetPassages(materials.Passages)
	if err := s.paths.CreatePath(ctx, path); err != nil {
		return nil, err
	}
	return path, nil
}

// GetPath reads one of the user's paths.
func (s *masteryService) GetPath(ctx context.Context, tenantID uint64, userID, pathID string,
) (*types.MasteryPath, error) {
	path, err := s.paths.GetPath(ctx, tenantID, pathID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && path.UserID != userID) {
		return nil, ErrMasteryPathNotFound
	}
	if err != nil {
		return nil, err
	}
	return path, nil
}

// ListPaths reads the user's paths, newest first.
func (s *masteryService) ListPaths(ctx context.Context, tenantID uint64, userID string,
) ([]*types.MasteryPath, error) {
	return s.paths.ListPaths(ctx, tenantID, userID)
}

// setPathStatus moves a path the user owns to a status, once ready allows it.
func (s *masteryService) setPathStatus(ctx context.Context, tenantID uint64, userID, pathID,
	status string, ready func(tx interfaces.MasteryPathTx) error,
) (*types.MasteryPath, error) {
	if _, err := s.GetPath(ctx, tenantID, userID, pathID); err != nil {
		return nil, err
	}
	err := s.paths.Mutate(ctx, tenantID, pathID, func(tx interfaces.MasteryPathTx) error {
		if err := ready(tx); err != nil {
			return err
		}
		tx.Path().Status = status
		tx.Touch()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.paths.GetPath(ctx, tenantID, pathID)
}

// ActivatePath makes a path studiable. A path with nothing to teach cannot
// be studied: the outline is what the tutor poses questions from.
func (s *masteryService) ActivatePath(ctx context.Context, tenantID uint64, userID, pathID string,
) (*types.MasteryPath, error) {
	return s.setPathStatus(ctx, tenantID, userID, pathID, types.MasteryPathActive,
		func(tx interfaces.MasteryPathTx) error {
			if !mastery.HasObjectives(tx.Progress()) {
				return ErrMasteryPathNoOutline
			}
			return nil
		})
}

// ArchivePath stops a path posing questions — and its reviews, which are
// questions put by its automation. Its progress stays, so coming back to it
// later picks up where it left off.
func (s *masteryService) ArchivePath(ctx context.Context, tenantID uint64, userID, pathID string,
) (*types.MasteryPath, error) {
	path, err := s.setPathStatus(ctx, tenantID, userID, pathID, types.MasteryPathArchived,
		func(interfaces.MasteryPathTx) error { return nil })
	if err != nil {
		return nil, err
	}
	s.stopReviews(ctx, tenantID, userID, path.ID)
	return path, nil
}

// StartSession opens a chat session on an active path and binds it to the
// path. The session is an ordinary chat that reopens on the tutor and the
// path's knowledge bases. Should the binding then fail, the session stays as
// an ordinary chat on no path.
func (s *masteryService) StartSession(ctx context.Context, tenantID uint64, userID, pathID string,
) (*types.Session, error) {
	path, err := s.GetPath(ctx, tenantID, userID, pathID)
	if err != nil {
		return nil, err
	}
	if path.Status != types.MasteryPathActive {
		return nil, ErrMasteryPathNotActive
	}
	bases := path.Scope().KnowledgeBaseIDs
	if bases == nil {
		bases = []string{}
	}
	session := &types.Session{
		TenantID: tenantID,
		UserID:   userID,
		Title:    path.Name,
		LastRequestState: &types.SessionLastRequestState{
			AgentID:          types.BuiltinMasteryTutorID,
			AgentEnabled:     true,
			KnowledgeBaseIDs: bases,
		},
	}
	types.StampSessionOwnerSource(ctx, session)
	session, err = s.sessions.Create(ctx, session)
	if err != nil {
		return nil, err
	}
	err = s.paths.BindSession(ctx, &types.MasteryPathSession{
		SessionID: session.ID, TenantID: tenantID, UserID: userID, PathID: path.ID,
	})
	if err != nil {
		return nil, err
	}
	return session, nil
}

// SessionPath is the path a chat session of the tenant is bound to.
func (s *masteryService) SessionPath(ctx context.Context, tenantID uint64, sessionID string,
) (*types.MasteryPathSession, error) {
	return s.paths.GetSessionBinding(ctx, tenantID, sessionID)
}

// SessionSources is what a tutor's turn on a bound session teaches from: the
// knowledge bases and the documents of the path it is bound to. bound is false
// when the session is on no path, or the binding outlived its path; it is true
// for a route designed from uploads alone, whose scope is empty.
func (s *masteryService) SessionSources(ctx context.Context, tenantID uint64, sessionID string,
) (scope types.MasteryScope, bound bool, err error,
) {
	binding, err := s.paths.GetSessionBinding(ctx, tenantID, sessionID)
	if err != nil || binding == nil {
		return types.MasteryScope{}, false, err
	}
	path, err := s.paths.GetPath(ctx, tenantID, binding.PathID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return types.MasteryScope{}, false, nil
	}
	if err != nil {
		return types.MasteryScope{}, false, err
	}
	return path.Scope(), true, nil
}

// UnbindSession detaches a chat session from its path.
func (s *masteryService) UnbindSession(ctx context.Context, tenantID uint64, sessionID string,
) (bool, error) {
	return s.paths.UnbindSession(ctx, tenantID, sessionID)
}

func (s *masteryService) Mutate(ctx context.Context, tenantID uint64, pathID string,
	fn func(tx interfaces.MasteryPathTx) error,
) error {
	return s.paths.Mutate(ctx, tenantID, pathID, fn)
}

func (s *masteryService) LoadState(ctx context.Context, tenantID uint64, pathID string,
) (*mastery.LearningProgress, error) {
	return s.paths.LoadState(ctx, tenantID, pathID)
}

func (s *masteryService) Now() float64 { return s.now() }
