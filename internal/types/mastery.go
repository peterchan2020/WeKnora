package types

import "time"

// A path's standing. A draft has no outline yet; an active one is being
// studied; an archived one keeps its progress but poses no more questions.
const (
	MasteryPathDraft    = "draft"
	MasteryPathActive   = "active"
	MasteryPathArchived = "archived"
)

// MasteryPathSessionModeStudy is the only mode a session is bound in: a
// sitting that teaches and examines the path.
const MasteryPathSessionModeStudy = "study"

// MasteryPath is one learner's route through a knowledge base, with their
// progress on it. The route and the progress travel as one document, State:
// the mastery engine's LearningProgress as JSON. It is read and written whole
// under the row lock, so nothing queries inside it. See migration 000143.
type MasteryPath struct {
	ID              string `json:"id"              gorm:"primaryKey;type:varchar(36)"`
	TenantID        uint64 `json:"tenant_id"       gorm:"not null"`
	UserID          string `json:"user_id"         gorm:"type:varchar(64);not null"`
	KnowledgeBaseID string `json:"knowledge_base_id" gorm:"type:varchar(64);not null"`
	Name            string `json:"name"            gorm:"type:varchar(255);not null;default:''"`
	Goal            string `json:"goal"            gorm:"type:text;not null;default:''"`
	// Description is the route's one-sentence summary, as it was designed.
	Description string `json:"description"     gorm:"type:text;not null;default:''"`
	Status      string `json:"status"          gorm:"type:varchar(16);not null"`
	// Revision is the fence when a unit of work ran without the row lock: a
	// commit carries the revision it read, and fails if the path moved.
	Revision int64  `json:"-" gorm:"not null;default:0"`
	State    string `json:"-" gorm:"type:text;not null"`
	// PendingExplanations is the engine's JSON list of the explanations its
	// clarification requests are still waiting to have completed.
	PendingExplanations string    `json:"-"          gorm:"type:text;not null;default:'[]'"`
	CreatedAt           time.Time `json:"created_at" gorm:"not null;default:CURRENT_TIMESTAMP"`
	UpdatedAt           time.Time `json:"updated_at" gorm:"not null;default:CURRENT_TIMESTAMP"`
}

// TableName pins the table to the migration's exact name.
func (MasteryPath) TableName() string { return "mastery_paths" }

// MasteryPathSession binds a chat session to the path it studies. The
// binding is how a turn finds its path: the caller names the session, never
// the path.
type MasteryPathSession struct {
	SessionID string    `json:"session_id" gorm:"primaryKey;type:varchar(36)"`
	TenantID  uint64    `json:"tenant_id"  gorm:"not null"`
	UserID    string    `json:"user_id"    gorm:"type:varchar(64);not null"`
	PathID    string    `json:"path_id"    gorm:"type:varchar(36);not null"`
	Mode      string    `json:"mode"       gorm:"type:varchar(16);not null;default:'study'"`
	CreatedAt time.Time `json:"created_at" gorm:"not null;default:CURRENT_TIMESTAMP"`
	UpdatedAt time.Time `json:"updated_at" gorm:"not null;default:CURRENT_TIMESTAMP"`
}

// TableName pins the table to the migration's exact name.
func (MasteryPathSession) TableName() string { return "mastery_path_sessions" }

// MasteryInteraction is one question posed on a path, with the answer key
// and, once the learner has replied, the verdict. Doc is the engine's
// Interaction as JSON, timestamps included: it round-trips the engine's
// numbers exactly, which the columns need not. The status and session
// columns are what is looked up. A question's id is the tutor's own naming,
// unique within its path only: the two are the key together. One path holds
// one open question: the partial unique index idx_mastery_interactions_open
// in migrations 000143 / 000056 refuses a second.
type MasteryInteraction struct {
	PathID        string    `json:"path_id"        gorm:"primaryKey;type:varchar(36)"`
	InteractionID string    `json:"interaction_id" gorm:"primaryKey;type:varchar(64)"`
	TenantID      uint64    `json:"tenant_id"      gorm:"not null"`
	Status        string    `json:"status"         gorm:"type:varchar(16);not null"`
	SessionID     string    `json:"session_id"     gorm:"type:varchar(64);not null;default:''"`
	CreatedAt     time.Time `json:"created_at"     gorm:"not null"`
	Doc           string    `json:"doc"            gorm:"type:text;not null"`
	UpdatedAt     time.Time `json:"updated_at"     gorm:"not null"`
}

// TableName pins the table to the migration's exact name.
func (MasteryInteraction) TableName() string { return "mastery_interactions" }

// MasteryObjectiveView is one objective of a path's outline.
type MasteryObjectiveView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// MasteryModuleView is one module of a path's outline.
type MasteryModuleView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Order     int    `json:"order"`
	Objective string `json:"objective"`
	// KnowledgePoints are the module's objectives, in the order they are met.
	KnowledgePoints []MasteryObjectiveView `json:"knowledge_points"`
}

// MasteryPathView is a path as the learner reads it: the row, with the
// outline its aggregate holds. It carries nothing of the learner's progress.
type MasteryPathView struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Goal            string              `json:"goal"`
	Description     string              `json:"description"`
	Status          string              `json:"status"`
	KnowledgeBaseID string              `json:"knowledge_base_id"`
	Modules         []MasteryModuleView `json:"modules"`
	Revision        int64               `json:"revision"`
	CreatedAt       time.Time           `json:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at"`
}

// MasteryPathDesign is a path as designing it left the draft: the path with
// its outline, and what the design could not place.
type MasteryPathDesign struct {
	*MasteryPathView
	// UnplacedThemes are the concept-page themes of the knowledge base that
	// no module says it is built from: every one of them when the route was
	// designed from the goal and the excerpts alone.
	UnplacedThemes []string `json:"unplaced_themes"`
}
