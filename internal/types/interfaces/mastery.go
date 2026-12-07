package interfaces

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// ErrMasteryPathRevision is the fallback fence: the path changed under a unit
// of work that did not hold its row lock. Nothing of that work was kept.
var ErrMasteryPathRevision = errors.New("mastery path changed while it was being updated")

// MasteryPathTx is one unit of work over a mastery path, and the engine's
// view of it: the path's aggregate and its question rows commit together or
// not at all.
type MasteryPathTx interface {
	// The question lifecycle runs on the engine's transaction.
	mastery.InteractionTx
	// Path is the path row as this unit of work sees it. A change to its
	// name, goal or status is committed with everything else it changed.
	Path() *types.MasteryPath
}

// MasteryPathRepository stores mastery paths, the chat sessions bound to them
// and the questions posed on them. Implementations are tenant-aware: every
// query carries the tenant, so a user only ever reaches their own paths.
type MasteryPathRepository interface {
	// CreatePath stores a new path under the id and revision it carries.
	CreatePath(ctx context.Context, path *types.MasteryPath) error
	// GetPath reads a path by id. It is gorm.ErrRecordNotFound when there is none.
	GetPath(ctx context.Context, tenantID uint64, pathID string) (*types.MasteryPath, error)
	// ListPaths reads a user's paths, newest first.
	ListPaths(ctx context.Context, tenantID uint64, userID string) ([]*types.MasteryPath, error)
	// Mutate runs fn over one path under its lock and commits what fn changed
	// with one revision bump. When fn returns an error nothing is kept. A
	// unit of work that ran without the lock (a writer that slipped past it)
	// fails with ErrMasteryPathRevision rather than overwriting.
	Mutate(ctx context.Context, tenantID uint64, pathID string, fn func(tx MasteryPathTx) error) error
	// LoadState reads the path's aggregate without taking a lock.
	LoadState(ctx context.Context, tenantID uint64, pathID string) (*mastery.LearningProgress, error)
	// BindSession binds a chat session to a path, replacing any binding it had.
	BindSession(ctx context.Context, binding *types.MasteryPathSession) error
	// GetSessionBinding reads a session's binding within the tenant: nil (not
	// an error) when the session is on no path there.
	GetSessionBinding(ctx context.Context, tenantID uint64, sessionID string,
	) (*types.MasteryPathSession, error)
	// UnbindSession detaches a session from its path, and reports whether it was bound.
	UnbindSession(ctx context.Context, tenantID uint64, sessionID string) (bool, error)
}

// MasteryService is what the rest of WeKnora does with mastery paths: a
// learner's paths and the chat sessions bound to them, and the unit of work
// the tutor's tools and a chat turn run on a path. A path is its owner's:
// whoever else asks for it is told it does not exist.
type MasteryService interface {
	// CreatePath starts a path as a draft: a goal, no outline, no progress.
	CreatePath(ctx context.Context, tenantID uint64, userID, knowledgeBaseID, name, goal string,
	) (*types.MasteryPath, error)
	// GetPath reads one of the user's paths.
	GetPath(ctx context.Context, tenantID uint64, userID, pathID string) (*types.MasteryPath, error)
	// ListPaths reads the user's paths, newest first.
	ListPaths(ctx context.Context, tenantID uint64, userID string) ([]*types.MasteryPath, error)
	// ActivatePath makes a path that has an outline studiable.
	ActivatePath(ctx context.Context, tenantID uint64, userID, pathID string) (*types.MasteryPath, error)
	// ArchivePath stops a path posing questions; its progress stays.
	ArchivePath(ctx context.Context, tenantID uint64, userID, pathID string) (*types.MasteryPath, error)
	// StartSession opens a chat session on an active path, the tutor and the
	// path's knowledge base selected, and binds it to the path.
	StartSession(ctx context.Context, tenantID uint64, userID, pathID string) (*types.Session, error)
	// SessionPath is the path a chat session of the tenant is bound to: nil
	// when it is on no path.
	SessionPath(ctx context.Context, tenantID uint64, sessionID string) (*types.MasteryPathSession, error)
	// UnbindSession detaches a chat session from its path, and reports whether
	// it was bound.
	UnbindSession(ctx context.Context, tenantID uint64, sessionID string) (bool, error)
	// Mutate runs one unit of work over a path; see MasteryPathRepository.
	Mutate(ctx context.Context, tenantID uint64, pathID string, fn func(tx MasteryPathTx) error) error
	// LoadState reads a path's aggregate without taking a lock.
	LoadState(ctx context.Context, tenantID uint64, pathID string) (*mastery.LearningProgress, error)
	// Now is the clock the engine's timestamps come from.
	Now() float64
}
