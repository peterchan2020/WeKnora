package service

// The mastery service over the real repository and a session store that
// only records what it is asked to create.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const masteryServiceNow = 1_800_000_000.5

// fakeMasterySessions is the session store: it numbers the sessions it is
// asked to create, or refuses them.
type fakeMasterySessions struct {
	interfaces.SessionRepository
	created []*types.Session
	refuse  error
}

func (f *fakeMasterySessions) Create(_ context.Context, session *types.Session,
) (*types.Session, error) {
	if f.refuse != nil {
		return nil, f.refuse
	}
	session.ID = fmt.Sprintf("session-%d", len(f.created)+1)
	f.created = append(f.created, session)
	return session, nil
}

type masteryServiceFixture struct {
	t        *testing.T
	service  interfaces.MasteryService
	sessions *fakeMasterySessions
	models   *fakeMasteryModels
}

func newMasteryServiceFixture(t *testing.T) *masteryServiceFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "mastery.db")+
		"?_busy_timeout=5000&_journal_mode=WAL"), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(
		&types.MasteryPath{}, &types.MasteryPathSession{}, &types.MasteryInteraction{}))

	sessions := &fakeMasterySessions{}
	models := &fakeMasteryModels{}
	service := NewMasteryService(repository.NewMasteryPathRepository(db), sessions, models,
		&fakeMasteryKnowledgeBases{}, nil, nil, nil).(*masteryService)
	service.now = func() float64 { return masteryServiceNow }
	// The wall clock moves a second a look, so paths are told apart by when
	// they were made, as real ones are.
	base, ticks := time.Unix(1_800_000_000, 0).UTC(), 0
	service.wall = func() time.Time {
		ticks++
		return base.Add(time.Duration(ticks) * time.Second)
	}
	ids := 0
	service.newID = func() string { ids++; return fmt.Sprintf("path-%d", ids) }
	return &masteryServiceFixture{
		t: t, service: service, sessions: sessions, models: models,
	}
}

// create starts a draft path on the knowledge base.
func (f *masteryServiceFixture) create(ctx context.Context, user, name, goal string) *types.MasteryPath {
	f.t.Helper()
	path, err := f.service.CreatePath(ctx, 7, user, "kb-1", name, goal)
	require.NoError(f.t, err)
	return path
}

// outline gives a path one module with one objective, as building it would.
func (f *masteryServiceFixture) outline(ctx context.Context, pathID string) {
	f.t.Helper()
	require.NoError(f.t, f.service.Mutate(ctx, 7, pathID, func(tx interfaces.MasteryPathTx) error {
		tx.Progress().Modules = []*mastery.LearningModule{{
			ID: "m1", Name: "Foundations", PassThreshold: 0.7,
			KnowledgePoints: []*mastery.KnowledgePoint{{
				ID: "kp-1", Name: "Facts", Type: mastery.KnowledgeMemory, ModuleID: "m1",
			}},
		}}
		tx.Touch()
		return nil
	}))
}

// activate builds the outline into the path and activates it.
func (f *masteryServiceFixture) activate(ctx context.Context, pathID string) {
	f.t.Helper()
	f.outline(ctx, pathID)
	_, err := f.service.ActivatePath(ctx, 7, "learner", pathID)
	require.NoError(f.t, err)
}

func TestMasteryServiceCreatePathStartsADraft(t *testing.T) {
	f := newMasteryServiceFixture(t)
	ctx := context.Background()

	_, err := f.service.CreatePath(ctx, 7, "learner", "kb-1", "", "  ")
	require.ErrorIs(t, err, ErrMasteryGoalRequired)
	_, err = f.service.CreatePath(ctx, 7, "learner", "  ", "", "Diagonalise a matrix")
	require.ErrorIs(t, err, ErrMasteryKnowledgeBaseRequired)
	paths, err := f.service.ListPaths(ctx, 7, "learner")
	require.NoError(t, err)
	require.Empty(t, paths, "no path came of either")

	path := f.create(ctx, "learner", "", "  Diagonalise a matrix  ")
	require.Equal(t, "path-1", path.ID)
	require.Equal(t, types.MasteryPathDraft, path.Status)
	require.Equal(t, "Diagonalise a matrix", path.Goal)
	require.Equal(t, path.Goal, path.Name, "an unnamed path is named after its goal")
	require.Equal(t, path.CreatedAt, path.UpdatedAt)

	// The aggregate is empty and is the path's own: the engine reads the
	// path id as the book it is working on.
	progress, err := f.service.LoadState(ctx, 7, path.ID)
	require.NoError(t, err)
	require.Equal(t, path.ID, progress.BookID)
	require.Equal(t, path.Name, progress.Name)
	require.Empty(t, progress.Modules)
	require.False(t, mastery.HasObjectives(progress))
	require.Equal(t, masteryServiceNow, progress.CreatedAt)
	require.Equal(t, masteryServiceNow, f.service.Now())

	// A name longer than its column is cut to the column, in characters;
	// the goal is kept whole.
	long := f.create(ctx, "learner", strings.Repeat("名", 300), "keep practising")
	require.Equal(t, strings.Repeat("名", masteryPathNameMaxLen), long.Name)
	require.Equal(t, "keep practising", long.Goal)
}

func TestMasteryServicePathsAreTheirOwners(t *testing.T) {
	f := newMasteryServiceFixture(t)
	ctx := context.Background()
	mine := f.create(ctx, "learner", "", "first")
	second := f.create(ctx, "learner", "", "second")
	theirs := f.create(ctx, "someone-else", "", "theirs")

	got, err := f.service.GetPath(ctx, 7, "learner", mine.ID)
	require.NoError(t, err)
	require.Equal(t, mine.ID, got.ID)
	for name, call := range map[string]func() (*types.MasteryPath, error){
		"another user": func() (*types.MasteryPath, error) {
			return f.service.GetPath(ctx, 7, "someone-else", mine.ID)
		},
		"another tenant": func() (*types.MasteryPath, error) {
			return f.service.GetPath(ctx, 8, "learner", mine.ID)
		},
		"no such path": func() (*types.MasteryPath, error) {
			return f.service.GetPath(ctx, 7, "learner", "path-missing")
		},
	} {
		_, err := call()
		require.ErrorIs(t, err, ErrMasteryPathNotFound, name)
	}

	own, err := f.service.ListPaths(ctx, 7, "learner")
	require.NoError(t, err)
	require.Len(t, own, 2)
	require.Equal(t, second.ID, own[0].ID, "newest first")
	require.Equal(t, mine.ID, own[1].ID)
	others, err := f.service.ListPaths(ctx, 7, "someone-else")
	require.NoError(t, err)
	require.Len(t, others, 1)
	require.Equal(t, theirs.ID, others[0].ID)
}

func TestMasteryServiceActivateNeedsAnOutline(t *testing.T) {
	f := newMasteryServiceFixture(t)
	ctx := context.Background()
	path := f.create(ctx, "learner", "", "Diagonalise a matrix")

	_, err := f.service.ActivatePath(ctx, 7, "learner", path.ID)
	require.ErrorIs(t, err, ErrMasteryPathNoOutline)
	kept, err := f.service.GetPath(ctx, 7, "learner", path.ID)
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathDraft, kept.Status)
	require.EqualValues(t, 0, kept.Revision, "a refused activation changes nothing")

	f.outline(ctx, path.ID)
	active, err := f.service.ActivatePath(ctx, 7, "learner", path.ID)
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathActive, active.Status)
	require.EqualValues(t, 2, active.Revision, "the outline, then the activation")

	// Archiving keeps the outline, so the path can be come back to.
	archived, err := f.service.ArchivePath(ctx, 7, "learner", path.ID)
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathArchived, archived.Status)
	progress, err := f.service.LoadState(ctx, 7, path.ID)
	require.NoError(t, err)
	require.True(t, mastery.HasObjectives(progress))
	again, err := f.service.ActivatePath(ctx, 7, "learner", path.ID)
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathActive, again.Status)

	_, err = f.service.ActivatePath(ctx, 7, "someone-else", path.ID)
	require.ErrorIs(t, err, ErrMasteryPathNotFound)
	_, err = f.service.ArchivePath(ctx, 7, "someone-else", path.ID)
	require.ErrorIs(t, err, ErrMasteryPathNotFound)
	kept, err = f.service.GetPath(ctx, 7, "learner", path.ID)
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathActive, kept.Status)
}

func TestMasteryServiceStartSessionBindsThePath(t *testing.T) {
	f := newMasteryServiceFixture(t)
	ctx := context.Background()
	path := f.create(ctx, "learner", "", "Diagonalise a matrix")

	_, err := f.service.StartSession(ctx, 7, "learner", path.ID)
	require.ErrorIs(t, err, ErrMasteryPathNotActive)
	require.Empty(t, f.sessions.created)

	f.activate(ctx, path.ID)
	session, err := f.service.StartSession(ctx, 7, "learner", path.ID)
	require.NoError(t, err)
	require.Equal(t, "session-1", session.ID)
	require.Len(t, f.sessions.created, 1)
	require.Equal(t, path.Name, session.Title)
	// The chat reopens on the tutor and the path's knowledge base.
	require.NotNil(t, session.LastRequestState)
	require.Equal(t, types.BuiltinMasteryTutorID, session.LastRequestState.AgentID)
	require.True(t, session.LastRequestState.AgentEnabled)
	require.Equal(t, []string{"kb-1"}, session.LastRequestState.KnowledgeBaseIDs)

	binding, err := f.service.SessionPath(ctx, 7, session.ID)
	require.NoError(t, err)
	require.NotNil(t, binding)
	require.Equal(t, path.ID, binding.PathID)
	require.Equal(t, "learner", binding.UserID)
	require.Equal(t, types.MasteryPathSessionModeStudy, binding.Mode)
	// An ordinary chat, or a session of another tenant, is on no path here.
	binding, err = f.service.SessionPath(ctx, 7, "session-ordinary")
	require.NoError(t, err)
	require.Nil(t, binding)
	binding, err = f.service.SessionPath(ctx, 8, session.ID)
	require.NoError(t, err)
	require.Nil(t, binding)

	detached, err := f.service.UnbindSession(ctx, 7, session.ID)
	require.NoError(t, err)
	require.True(t, detached)
	binding, err = f.service.SessionPath(ctx, 7, session.ID)
	require.NoError(t, err)
	require.Nil(t, binding)
	detached, err = f.service.UnbindSession(ctx, 7, session.ID)
	require.NoError(t, err)
	require.False(t, detached)

	// A second sitting is another session on the same path.
	_, err = f.service.StartSession(ctx, 7, "learner", path.ID)
	require.NoError(t, err)
	binding, err = f.service.SessionPath(ctx, 7, "session-2")
	require.NoError(t, err)
	require.Equal(t, path.ID, binding.PathID)

	// Someone who does not own the path opens nothing on it.
	_, err = f.service.StartSession(ctx, 7, "someone-else", path.ID)
	require.ErrorIs(t, err, ErrMasteryPathNotFound)
	require.Len(t, f.sessions.created, 2)
}

func TestMasteryServiceStartSessionWhenTheStoreRefuses(t *testing.T) {
	f := newMasteryServiceFixture(t)
	ctx := context.Background()
	path := f.create(ctx, "learner", "", "Diagonalise a matrix")
	f.activate(ctx, path.ID)

	f.sessions.refuse = errors.New("sessions are read-only today")
	_, err := f.service.StartSession(ctx, 7, "learner", path.ID)
	require.EqualError(t, err, "sessions are read-only today")
	require.Empty(t, f.sessions.created)
	binding, err := f.service.SessionPath(ctx, 7, "session-1")
	require.NoError(t, err)
	require.Nil(t, binding, "no session, no binding")

	// The path is as it was: active, with its outline.
	kept, err := f.service.GetPath(ctx, 7, "learner", path.ID)
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathActive, kept.Status)
	var state map[string]any
	require.NoError(t, json.Unmarshal([]byte(kept.State), &state))
	require.Equal(t, path.ID, state["book_id"])
}
