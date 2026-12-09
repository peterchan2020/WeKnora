package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Mastery path storage. A path is one aggregate: its document and the
// question rows posed on it commit together, under the path row's lock on
// PostgreSQL and, where that lock was not taken, under the revision the unit
// of work read.

type masteryPathRepository struct {
	db *gorm.DB
	// clock is the engine's clock, in seconds; a test pins it.
	clock func() float64
}

// NewMasteryPathRepository constructs the GORM-backed implementation.
func NewMasteryPathRepository(db *gorm.DB) interfaces.MasteryPathRepository {
	return &masteryPathRepository{db: db, clock: wallClock}
}

func wallClock() float64 {
	return float64(time.Now().UnixNano()) / 1e9
}

// clockTime is an engine timestamp as the column value beside it.
func clockTime(seconds float64) time.Time {
	whole := math.Floor(seconds)
	return time.Unix(int64(whole), int64((seconds-whole)*1e9)).UTC()
}

// errMasteryState is a path or a row whose document does not decode.
var errMasteryState = errors.New("mastery state does not decode")

func decodeState(row *types.MasteryPath) (*mastery.LearningProgress, error) {
	progress := &mastery.LearningProgress{}
	if err := json.Unmarshal([]byte(row.State), progress); err != nil {
		return nil, fmt.Errorf("%w: path %s: %w", errMasteryState, row.ID, err)
	}
	if progress.BookID != row.ID {
		return nil, fmt.Errorf("%w: path %s holds the state of %s", errMasteryState, row.ID, progress.BookID)
	}
	return progress, nil
}

func decodeInteraction(doc string) (*mastery.Interaction, error) {
	interaction := &mastery.Interaction{}
	if err := json.Unmarshal([]byte(doc), interaction); err != nil {
		return nil, fmt.Errorf("%w: interaction: %w", errMasteryState, err)
	}
	return interaction, nil
}

func decodePendingExplanations(row *types.MasteryPath) ([]*mastery.PendingClarification, error) {
	records := []*mastery.PendingClarification{}
	if strings.TrimSpace(row.PendingExplanations) == "" {
		return records, nil
	}
	if err := json.Unmarshal([]byte(row.PendingExplanations), &records); err != nil {
		return nil, fmt.Errorf("%w: path %s: pending explanations: %w", errMasteryState, row.ID, err)
	}
	return records, nil
}

// ── paths ───────────────────────────────────────────────────────────────────

// CreatePath stores a new path under the id and revision it carries.
func (r *masteryPathRepository) CreatePath(ctx context.Context, path *types.MasteryPath) error {
	if path.PendingExplanations == "" {
		path.PendingExplanations = "[]"
	}
	if path.Sources == "" {
		// Only a caller that set none: SetSources writes "[]" for a path
		// designed from nothing, which is not the same case.
		path.SetSources(path.SourceList())
	}
	return r.db.WithContext(ctx).Create(path).Error
}

func (r *masteryPathRepository) GetPath(ctx context.Context, tenantID uint64, pathID string,
) (*types.MasteryPath, error) {
	var row types.MasteryPath
	if err := r.db.WithContext(ctx).Where("id = ? AND tenant_id = ?", pathID, tenantID).
		First(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *masteryPathRepository) ListPaths(ctx context.Context, tenantID uint64, userID string,
) ([]*types.MasteryPath, error) {
	var rows []*types.MasteryPath
	err := r.db.WithContext(ctx).Where("tenant_id = ? AND user_id = ?", tenantID, userID).
		Order("created_at DESC").Find(&rows).Error
	return rows, err
}

func (r *masteryPathRepository) LoadState(ctx context.Context, tenantID uint64, pathID string,
) (*mastery.LearningProgress, error) {
	row, err := r.GetPath(ctx, tenantID, pathID)
	if err != nil {
		return nil, err
	}
	return decodeState(row)
}

func (r *masteryPathRepository) Mutate(ctx context.Context, tenantID uint64, pathID string,
	fn func(tx interfaces.MasteryPathTx) error,
) error {
	return r.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		row := &types.MasteryPath{}
		query := db.Where("id = ? AND tenant_id = ?", pathID, tenantID)
		if db.Dialector.Name() != "sqlite" {
			// PostgreSQL holds the row until the unit of work commits. SQLite
			// has no such lock: a writer whose read was overtaken is refused
			// by the database itself, and the revision fences what slips past
			// that.
			query = query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := query.First(row).Error; err != nil {
			return err
		}
		progress, err := decodeState(row)
		if err != nil {
			return err
		}
		pending, err := decodePendingExplanations(row)
		if err != nil {
			return err
		}
		tx := &masteryTx{
			db: db, path: row, progress: progress, pending: pending,
			revision: row.Revision, now: r.clock(),
		}
		if err := fn(tx); err != nil {
			return err
		}
		// A read the engine's transaction cannot report failed on: nothing
		// built on it may commit.
		if tx.failure != nil {
			return tx.failure
		}
		return tx.commit()
	})
}

// ── sessions ────────────────────────────────────────────────────────────────

func (r *masteryPathRepository) BindSession(ctx context.Context, binding *types.MasteryPathSession) error {
	if binding.Mode == "" {
		binding.Mode = types.MasteryPathSessionModeStudy
	}
	now := time.Now()
	if binding.CreatedAt.IsZero() {
		binding.CreatedAt = now
	}
	binding.UpdatedAt = now
	return r.db.WithContext(ctx).Save(binding).Error
}

// GetSessionBinding is nil, not an error, for a session on no path of the tenant.
func (r *masteryPathRepository) GetSessionBinding(ctx context.Context, tenantID uint64, sessionID string,
) (*types.MasteryPathSession, error) {
	var row types.MasteryPathSession
	err := r.db.WithContext(ctx).Where("session_id = ? AND tenant_id = ?", sessionID, tenantID).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *masteryPathRepository) UnbindSession(ctx context.Context, tenantID uint64, sessionID string,
) (bool, error) {
	result := r.db.WithContext(ctx).Where("session_id = ? AND tenant_id = ?", sessionID, tenantID).
		Delete(&types.MasteryPathSession{})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// FindInteractions reads questions by id across one learner's paths. The
// learner is named because a question's id is its own per path: the lookup
// runs on the (path, question) key over the learner's paths instead of
// scanning every question the tenant holds.
func (r *masteryPathRepository) FindInteractions(ctx context.Context, tenantID uint64, userID string,
	ids []string,
) ([]*mastery.Interaction, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	paths := r.db.WithContext(ctx).Model(&types.MasteryPath{}).Select("id").
		Where("tenant_id = ? AND user_id = ?", tenantID, userID)
	var rows []types.MasteryInteraction
	if err := r.db.WithContext(ctx).
		Where("path_id IN (?) AND interaction_id IN ?", paths, ids).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*mastery.Interaction, 0, len(rows))
	for _, row := range rows {
		interaction, err := decodeInteraction(row.Doc)
		if err != nil {
			return nil, err
		}
		out = append(out, interaction)
	}
	return out, nil
}

// ── the transaction ─────────────────────────────────────────────────────────

// masteryTx is one unit of work over a path, and the engine's view of it.
type masteryTx struct {
	db       *gorm.DB
	path     *types.MasteryPath
	progress *mastery.LearningProgress
	// pending are the explanations clarification requests wait for, and
	// pendingSet whether this unit of work replaced them.
	pending    []*mastery.PendingClarification
	pendingSet bool
	// revision is the revision the path was read at.
	revision int64
	now      float64
	changed  bool
	// failure holds a storage error met on a read the engine's transaction
	// cannot return one from.
	failure error
}

var _ interfaces.MasteryPathTx = (*masteryTx)(nil)

func (t *masteryTx) Path() *types.MasteryPath            { return t.path }
func (t *masteryTx) Progress() *mastery.LearningProgress { return t.progress }
func (t *masteryTx) Now() float64                        { return t.now }
func (t *masteryTx) Touch()                              { t.changed = true }

func (t *masteryTx) PendingExplanations() []*mastery.PendingClarification {
	return t.pending
}

func (t *masteryTx) SetPendingExplanations(records []*mastery.PendingClarification) {
	t.pending, t.pendingSet = records, true
}

// Emit marks the path changed, and cancels the clarifications an event that
// moves the path on leaves behind. The upstream store also appends the event
// to a log its recovery and its live outline read; nothing subscribes to it
// here, so the payload is not kept.
func (t *masteryTx) Emit(eventType string, payload map[string]any, sessionID, turnID string) {
	mastery.EmitEvent(t, eventType, payload, sessionID, turnID)
}

func (t *masteryTx) commit() error {
	if !t.changed && !t.pendingSet {
		return nil
	}
	updates := map[string]any{}
	if t.pendingSet {
		if t.pending == nil {
			t.pending = []*mastery.PendingClarification{}
		}
		encoded, err := json.Marshal(t.pending)
		if err != nil {
			return err
		}
		updates["pending_explanations"] = string(encoded)
	}
	revision := t.revision
	if t.changed {
		revision++
		t.progress.Version = int(revision)
		t.progress.UpdatedAt = t.now
		state, err := json.Marshal(t.progress)
		if err != nil {
			return err
		}
		updates["state"] = string(state)
		updates["revision"] = revision
		updates["updated_at"] = clockTime(t.now)
		updates["name"], updates["goal"], updates["status"] = t.path.Name, t.path.Goal, t.path.Status
		updates["description"] = t.path.Description
		updates["sources"], updates["knowledge_base_id"] = t.path.Sources, t.path.KnowledgeBaseID
		updates["passages"] = t.path.Passages
		t.path.State = string(state)
	}
	// Both kinds of change commit under the revision the path was read at: a
	// clarification kept alone bumps no revision, but still must not land on a
	// path that moved. The commit writes what the unit of work laid down and
	// nothing gorm would add: left to itself it stamps the update time on a
	// clarification alone, which changes nothing on the path.
	result := t.db.Model(&types.MasteryPath{}).
		Where("id = ? AND tenant_id = ? AND revision = ?", t.path.ID, t.path.TenantID, t.revision).
		UpdateColumns(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return interfaces.ErrMasteryPathRevision
	}
	t.revision, t.path.Revision = revision, revision
	t.path.UpdatedAt = clockTime(t.now)
	if encoded, ok := updates["pending_explanations"].(string); ok {
		t.path.PendingExplanations = encoded
	}
	return nil
}

// GetInteraction is the question of that id on this path. Another path's
// question of the same name is not it: ids are the tutor's own per path.
func (t *masteryTx) GetInteraction(interactionID string) *mastery.Interaction {
	var row types.MasteryInteraction
	err := t.db.Where("path_id = ? AND interaction_id = ?", t.path.ID, interactionID).
		First(&row).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.failure = err
		}
		return nil
	}
	return t.decoded(row.Doc)
}

// ActiveInteraction is the path's open question, the latest one posed. The
// open-question index allows only one.
func (t *masteryTx) ActiveInteraction() *mastery.Interaction {
	var row types.MasteryInteraction
	err := t.db.Where("path_id = ? AND status IN ?", t.path.ID, mastery.InteractionActive).
		Order("created_at DESC").First(&row).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.failure = err
		}
		return nil
	}
	return t.decoded(row.Doc)
}

func (t *masteryTx) decoded(doc string) *mastery.Interaction {
	interaction, err := decodeInteraction(doc)
	if err != nil {
		t.failure = err
		return nil
	}
	return interaction
}

// PutInteraction stores a copy of the interaction and stamps its update time.
// A row is never handed back and changed in place: what the engine holds and
// what is stored only meet here.
func (t *masteryTx) PutInteraction(interaction *mastery.Interaction) error {
	if interaction.PathID != t.path.ID {
		return errors.New("interaction path_id does not match transaction path")
	}
	data, err := json.Marshal(interaction)
	if err != nil {
		return err
	}
	stored, err := decodeInteraction(string(data))
	if err != nil {
		return err
	}
	stored.UpdatedAt = t.now
	if data, err = json.Marshal(stored); err != nil {
		return err
	}
	doc := string(data)
	status := string(stored.Status)
	key := []any{t.path.ID, stored.InteractionID}

	var current types.MasteryInteraction
	err = t.db.Where("path_id = ? AND interaction_id = ?", key...).First(&current).Error
	switch {
	case err == nil:
		if !mastery.CanTransition(mastery.InteractionStatus(current.Status), stored.Status) {
			return &mastery.TransitionError{
				From: mastery.InteractionStatus(current.Status), To: stored.Status,
			}
		}
		err = t.db.Model(&types.MasteryInteraction{}).
			Where("path_id = ? AND interaction_id = ?", key...).
			Updates(map[string]any{
				"status": status, "session_id": stored.SessionID,
				"doc": doc, "updated_at": clockTime(t.now),
			}).Error
	case errors.Is(err, gorm.ErrRecordNotFound):
		err = t.db.Create(&types.MasteryInteraction{
			PathID:        t.path.ID,
			InteractionID: stored.InteractionID,
			TenantID:      t.path.TenantID,
			Status:        status,
			SessionID:     stored.SessionID,
			CreatedAt:     clockTime(stored.CreatedAt),
			Doc:           doc,
			UpdatedAt:     clockTime(t.now),
		}).Error
	}
	if err != nil {
		return err
	}
	t.changed = true
	return nil
}

func (t *masteryTx) AbandonActiveInteractions() (int, error) {
	var rows []types.MasteryInteraction
	if err := t.db.Where("path_id = ? AND status IN ?", t.path.ID, mastery.InteractionActive).
		Find(&rows).Error; err != nil {
		return 0, err
	}
	for _, row := range rows {
		interaction, err := decodeInteraction(row.Doc)
		if err != nil {
			return 0, err
		}
		interaction.Status = mastery.InteractionAbandoned
		if err := t.PutInteraction(interaction); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}
