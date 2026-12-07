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
)

// masteryPathNameMaxLen is the width of the path's name column.
const masteryPathNameMaxLen = 255

type masteryService struct {
	paths          interfaces.MasteryPathRepository
	sessions       interfaces.SessionRepository
	models         interfaces.ModelService
	knowledgeBases interfaces.KnowledgeBaseService
	// now is the engine's clock, in seconds; a test pins it.
	now   func() float64
	wall  func() time.Time
	newID func() string
}

// NewMasteryService keeps the paths, the sessions bound to them, the model
// that judges their answers and the knowledge bases they draw on together.
// The session is written through the repository rather than the session
// service, which depends on the agent service the tutor's tools sit under.
func NewMasteryService(paths interfaces.MasteryPathRepository,
	sessions interfaces.SessionRepository, models interfaces.ModelService,
	knowledgeBases interfaces.KnowledgeBaseService,
) interfaces.MasteryService {
	return &masteryService{
		paths: paths, sessions: sessions, models: models, knowledgeBases: knowledgeBases,
		now:   func() float64 { return float64(time.Now().UnixNano()) / 1e9 },
		wall:  time.Now,
		newID: uuid.NewString,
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

// CreatePath starts a path as a draft: its goal, an empty aggregate under the
// path's own id, and nothing to teach until an outline is built on it.
func (s *masteryService) CreatePath(ctx context.Context, tenantID uint64, userID,
	knowledgeBaseID, name, goal string,
) (*types.MasteryPath, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return nil, ErrMasteryGoalRequired
	}
	knowledgeBaseID = strings.TrimSpace(knowledgeBaseID)
	if knowledgeBaseID == "" {
		return nil, ErrMasteryKnowledgeBaseRequired
	}
	name = cutRunes(strings.TrimSpace(name), masteryPathNameMaxLen)
	if name == "" {
		name = cutRunes(goal, masteryPathNameMaxLen)
	}

	id := s.newID()
	progress := mastery.NewLearningProgress(id, s.now())
	progress.Name = name
	state, err := json.Marshal(progress)
	if err != nil {
		return nil, err
	}
	stamp := s.wall()
	path := &types.MasteryPath{
		ID: id, TenantID: tenantID, UserID: userID, KnowledgeBaseID: knowledgeBaseID,
		Name: name, Goal: goal, Status: types.MasteryPathDraft, State: string(state),
		CreatedAt: stamp, UpdatedAt: stamp,
	}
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

// ArchivePath stops a path posing questions. Its progress stays, so coming
// back to it later picks up where it left off.
func (s *masteryService) ArchivePath(ctx context.Context, tenantID uint64, userID, pathID string,
) (*types.MasteryPath, error) {
	return s.setPathStatus(ctx, tenantID, userID, pathID, types.MasteryPathArchived,
		func(interfaces.MasteryPathTx) error { return nil })
}

// StartSession opens a chat session on an active path and binds it to the
// path. The session is an ordinary chat that reopens on the tutor and the
// path's knowledge base. Should the binding then fail, the session stays as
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
	session := &types.Session{
		TenantID: tenantID,
		UserID:   userID,
		Title:    path.Name,
		LastRequestState: &types.SessionLastRequestState{
			AgentID:          types.BuiltinMasteryTutorID,
			AgentEnabled:     true,
			KnowledgeBaseIDs: []string{path.KnowledgeBaseID},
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

// SessionKnowledgeBase is the knowledge base of the path a chat session is
// bound to: what a tutor's turn on that session teaches from. Empty when the
// session is on no path, or the binding outlived its path.
func (s *masteryService) SessionKnowledgeBase(ctx context.Context, tenantID uint64, sessionID string,
) (string, error) {
	binding, err := s.paths.GetSessionBinding(ctx, tenantID, sessionID)
	if err != nil || binding == nil {
		return "", err
	}
	path, err := s.paths.GetPath(ctx, tenantID, binding.PathID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return path.KnowledgeBaseID, nil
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
