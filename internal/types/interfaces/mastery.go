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
	// DraftPath builds a path on a knowledge base around a goal and returns
	// the draft with its outline. The route is designed from what the base
	// holds, read in the language of the request.
	DraftPath(ctx context.Context, tenantID uint64, userID, knowledgeBaseID, name, goal string,
	) (*types.MasteryPathDesign, error)
	// DescribePath reads one of the user's paths with its outline.
	DescribePath(ctx context.Context, tenantID uint64, userID, pathID string) (*types.MasteryPathView, error)
	// DescribePaths reads the user's paths with their outlines, newest first.
	DescribePaths(ctx context.Context, tenantID uint64, userID string) ([]*types.MasteryPathView, error)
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
	// SessionKnowledgeBase is the knowledge base of the path a chat session is
	// bound to, "" when the session is on no path or the path is gone.
	SessionKnowledgeBase(ctx context.Context, tenantID uint64, sessionID string) (string, error)
	// UnbindSession detaches a chat session from its path, and reports whether
	// it was bound.
	UnbindSession(ctx context.Context, tenantID uint64, sessionID string) (bool, error)
	// Mutate runs one unit of work over a path; see MasteryPathRepository.
	Mutate(ctx context.Context, tenantID uint64, pathID string, fn func(tx MasteryPathTx) error) error
	// LoadState reads a path's aggregate without taking a lock.
	LoadState(ctx context.Context, tenantID uint64, pathID string) (*mastery.LearningProgress, error)
	// Status is mastery_status: the path's map, the objective to work on now
	// and the question the learner has open — the working brief when asked
	// for.
	Status(ctx context.Context, tenantID uint64, pathID string, options mastery.StatusOptions,
	) (*mastery.ToolOutcome, error)
	// Pose is mastery_quiz: one question and its answer key are registered
	// with the server, and the question is put in front of the learner on
	// its card. What the call cannot register is a failed outcome, never an
	// error.
	Pose(ctx context.Context, tenantID uint64, pathID string, args mastery.ToolArgs,
	) (*mastery.ToolOutcome, error)
	// Grade is mastery_grade: the learner's answer to the open question — or
	// the one the call names — is ruled on, exactly where the stored key
	// settles it and by the judge otherwise. modelID is the chat model that
	// judges; empty is the workspace's utility model.
	Grade(ctx context.Context, tenantID uint64, pathID string, args mastery.ToolArgs, modelID string,
	) (*mastery.ToolOutcome, error)
	// Assess is mastery_assess: the learner's explanation of a concept-type
	// objective goes to the judge, and a final verdict is recorded on its
	// gate.
	Assess(ctx context.Context, tenantID uint64, pathID string, args mastery.ToolArgs, modelID string,
	) (*mastery.ToolOutcome, error)
	// Skip is mastery_skip_question: the open question is abandoned without an
	// attempt or mastery credit.
	Skip(ctx context.Context, tenantID uint64, pathID string) (*mastery.ToolOutcome, error)
	// Defer is mastery_defer_objective: an objective is left for later,
	// without being marked mastered.
	Defer(ctx context.Context, tenantID uint64, pathID string, args mastery.ToolArgs,
	) (*mastery.ToolOutcome, error)
	// OpenTurn is what a turn on a mastery path opens with: the status as the
	// turn reads it, and the engine's rulings on the card the learner answered
	// or declined, made before the tutor is asked anything. nil when the
	// session is on no path of the tenant.
	OpenTurn(ctx context.Context, tenantID uint64, sessionID, turnID string,
		answer *types.MasteryCardAnswer, skip *types.MasteryCardSkip, modelID string,
	) (*types.MasteryTurnOpening, error)
	// Now is the clock the engine's timestamps come from.
	Now() float64
}
