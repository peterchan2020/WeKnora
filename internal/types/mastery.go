package types

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// A path's standing. A draft has no outline yet; an active one is being
// studied; an archived one keeps its progress but poses no more questions.
const (
	MasteryPathDraft    = "draft"
	MasteryPathActive   = "active"
	MasteryPathArchived = "archived"
)

// The kinds of material a route is designed from.
const (
	// MasterySourceKnowledgeBase is a knowledge base the learner bound whole.
	MasterySourceKnowledgeBase = "knowledge_base"
	// MasterySourceKnowledge is one document of a knowledge base.
	MasterySourceKnowledge = "knowledge"
	// MasterySourceAttachment is a file uploaded to the conversation.
	MasterySourceAttachment = "attachment"
	// MasterySourceImage is an image uploaded to the conversation.
	MasterySourceImage = "image"
)

// MasteryMaxCoverDocuments is how many left-out documents a design is told to
// cover by name, as upstream's must_cover is bounded.
const MasteryMaxCoverDocuments = 40

// What the learner did on a route's card.
const (
	// MasteryPathActionStart starts the route the card showed.
	MasteryPathActionStart = "start"
	// MasteryPathActionRedesign designs the route the card showed again.
	MasteryPathActionRedesign = "redesign"
	// MasteryPathActionCover designs the route the card showed again, so that
	// the documents it left out are given a place.
	MasteryPathActionCover = "cover"
	// MasteryPathActionContinue designs the route that goes on from where the
	// one the card showed ends, as a route of its own: what that one covered
	// is left as it is.
	MasteryPathActionContinue = "continue"
)

// MasterySource is one of the materials a path was designed from, named as
// the learner bound it to the conversation. An upload has no id to re-read
// later: what it said is kept in the path's passages.
type MasterySource struct {
	Kind  string `json:"kind"`
	ID    string `json:"id,omitempty"`
	Label string `json:"label"`
	// KnowledgeBaseID is the base a single document belongs to, so a turn on
	// the path is scoped to it the way a turn that @-mentioned the document is.
	KnowledgeBaseID string `json:"knowledge_base_id,omitempty"`
	// Unavailable says the material could not be read when the route was last
	// designed, so the route is not built from what it holds. It is kept for
	// as long as the path keeps the source — upstream's
	// unavailable_during_generation — and read again at the next design.
	Unavailable bool `json:"unavailable,omitempty"`
	// UnavailableReason is why it could not be read, as the design was told.
	UnavailableReason string `json:"unavailable_reason,omitempty"`
}

// MasteryScope is the retrieval scope a path pins its sessions to.
type MasteryScope struct {
	KnowledgeBaseIDs []string `json:"knowledge_base_ids,omitempty"`
	KnowledgeIDs     []string `json:"knowledge_ids,omitempty"`
}

// Empty reports whether the scope names nothing.
func (s MasteryScope) Empty() bool {
	return len(s.KnowledgeBaseIDs) == 0 && len(s.KnowledgeIDs) == 0
}

// MasteryText is an uploaded file as a route reads it.
type MasteryText struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// MasteryImage is an image the learner sent, as a route reads it: what a
// vision model said of it, and — while none has — the image itself, for the
// design's own model to look at when it can see.
type MasteryImage struct {
	Name    string `json:"name"`
	Content string `json:"content,omitempty"`
	// URL is where the image can be fetched for this turn only: it is never
	// kept on a path.
	URL string `json:"-"`
}

// MasteryMaterials is what one turn bound to the conversation: the knowledge
// bases and documents named with @, and the text of the files and images sent
// along. A route is designed from it, and from nothing the learner did not
// bind.
type MasteryMaterials struct {
	KnowledgeBaseIDs []string
	KnowledgeIDs     []string
	Attachments      []MasteryText
	Images           []MasteryImage
}

// Empty reports whether the turn bound nothing a route could be read off.
func (m *MasteryMaterials) Empty() bool {
	return m == nil || (len(m.KnowledgeBaseIDs) == 0 && len(m.KnowledgeIDs) == 0 &&
		len(m.Attachments) == 0 && len(m.Images) == 0)
}

// MasteryPathAction is what the learner did on a route's card. It rides with
// the next turn the way a card's answer does, and the engine does it before
// the tutor is asked anything.
type MasteryPathAction struct {
	Action string `json:"action"`
	// PathID is the route the card showed. A session that has moved to another
	// path ignores the action rather than acting on the wrong route.
	PathID string `json:"path_id,omitempty"`
	// Documents are the files the learner asked to see covered, when Action is
	// MasteryPathActionCover: the ones the route on their card left out.
	Documents []string `json:"documents,omitempty"`
}

// Normalize is the action as the engine takes it, or nil when it names none.
func (a *MasteryPathAction) Normalize() *MasteryPathAction {
	if a == nil {
		return nil
	}
	action := &MasteryPathAction{Action: strings.TrimSpace(a.Action), PathID: strings.TrimSpace(a.PathID)}
	switch action.Action {
	case MasteryPathActionStart, MasteryPathActionRedesign, MasteryPathActionContinue:
	case MasteryPathActionCover:
		// Asking for files to be covered names them: an action that names
		// none asks nothing. The first forty are taken, as a design is told.
		action.Documents = MasteryCoverDocuments(a.Documents)
		if len(action.Documents) == 0 {
			return nil
		}
	default:
		return nil
	}
	return action
}

// MasteryCoverDocuments is the list of documents a design is told to cover:
// each name as written, without the blank ones, forty at most.
func MasteryCoverDocuments(documents []string) []string {
	kept := make([]string, 0, min(len(documents), MasteryMaxCoverDocuments))
	for _, raw := range documents {
		if name := strings.TrimSpace(raw); name != "" {
			kept = append(kept, name)
			if len(kept) == MasteryMaxCoverDocuments {
				break
			}
		}
	}
	return kept
}

// MasteryConfig is the model calls a mastery tutor makes beside the one it
// answers with, as its agent holds them: the route designed from the material,
// the ruling on an answer a stored key cannot settle, and the reading of an
// image put before a design. Whatever is left unset is as shipped — a model
// follows the one tutoring the turn, a temperature or a token ceiling takes
// the built-in value — so an agent saved before these existed, or one that
// never opened the section, runs exactly as it did.
type MasteryConfig struct {
	// OutlineModelID designs a route. Empty follows the model tutoring the turn.
	OutlineModelID string `yaml:"outline_model_id,omitempty" json:"outline_model_id,omitempty"`
	// JudgeModelID rules on an answer a stored key cannot settle. Empty follows
	// the model tutoring the turn.
	JudgeModelID string `yaml:"judge_model_id,omitempty" json:"judge_model_id,omitempty"`
	// OutlineTemperature and OutlineMaxTokens are how a route is asked of its
	// model; JudgeTemperature and JudgeMaxTokens, how a ruling is; and
	// ImageTemperature and ImageMaxTokens, how an image is read for a design.
	// A temperature is nil and a ceiling is 0 when the built-in value stands.
	OutlineTemperature *float64 `yaml:"outline_temperature,omitempty" json:"outline_temperature,omitempty"`
	OutlineMaxTokens   int      `yaml:"outline_max_tokens,omitempty" json:"outline_max_tokens,omitempty"`
	JudgeTemperature   *float64 `yaml:"judge_temperature,omitempty" json:"judge_temperature,omitempty"`
	JudgeMaxTokens     int      `yaml:"judge_max_tokens,omitempty" json:"judge_max_tokens,omitempty"`
	ImageTemperature   *float64 `yaml:"image_temperature,omitempty" json:"image_temperature,omitempty"`
	ImageMaxTokens     int      `yaml:"image_max_tokens,omitempty" json:"image_max_tokens,omitempty"`
}

// The bounds of one call's token ceiling: enough for a reply to be a reply,
// and no more than any model answers in.
const (
	MasteryMinCallTokens = 256
	MasteryMaxCallTokens = 131072
)

// Validate rejects a setting no model call could be made with: a temperature
// outside 0 to 2, or a token ceiling too small to answer in or too large to be
// one. The unset values pass.
func (c *MasteryConfig) Validate() error {
	if c == nil {
		return nil
	}
	temperatures := []struct {
		name  string
		value *float64
	}{
		{"outline_temperature", c.OutlineTemperature},
		{"judge_temperature", c.JudgeTemperature},
		{"image_temperature", c.ImageTemperature},
	}
	for _, each := range temperatures {
		if each.value != nil && (math.IsNaN(*each.value) || *each.value < 0 || *each.value > 2) {
			return fmt.Errorf("%s must be between 0 and 2", each.name)
		}
	}
	ceilings := []struct {
		name  string
		value int
	}{
		{"outline_max_tokens", c.OutlineMaxTokens},
		{"judge_max_tokens", c.JudgeMaxTokens},
		{"image_max_tokens", c.ImageMaxTokens},
	}
	for _, each := range ceilings {
		if each.value != 0 && (each.value < MasteryMinCallTokens || each.value > MasteryMaxCallTokens) {
			return fmt.Errorf("%s must be between %d and %d", each.name, MasteryMinCallTokens, MasteryMaxCallTokens)
		}
	}
	return nil
}

// MasteryModels is how the model calls of a mastery turn reach a model. Chat is
// the model tutoring the turn; Settings is what its agent holds, nil for an
// agent that holds nothing. A call made with neither — a route drafted over
// REST, from no conversation — falls back to the workspace's utility model.
// Search looks the syllabus of a route's goal up on the web, where the turn's
// web search is on; nil where it is off.
type MasteryModels struct {
	Chat     string
	Settings *MasteryConfig
	Search   MasterySearch
}

// MasterySearch is one web search: what the web has on a query, the max results
// most. It is how the pages of a route are weighed against the syllabus of its
// goal (see mastery.Syllabus); nil is nowhere to look, and the route is cut by
// its knowledge base's graph alone.
type MasterySearch func(ctx context.Context, query string, max int) ([]*WebSearchResult, error)

// Outline is the model that designs a route, and reads an image for it: the
// agent's own choice, else the tutor's model.
func (m MasteryModels) Outline() string {
	if m.Settings != nil && strings.TrimSpace(m.Settings.OutlineModelID) != "" {
		return strings.TrimSpace(m.Settings.OutlineModelID)
	}
	return m.Chat
}

// Judge is the model that rules on an answer a stored key cannot settle: the
// agent's own choice, else the tutor's model.
func (m MasteryModels) Judge() string {
	if m.Settings != nil && strings.TrimSpace(m.Settings.JudgeModelID) != "" {
		return strings.TrimSpace(m.Settings.JudgeModelID)
	}
	return m.Chat
}

// MasteryCall is how one model call is made: its temperature, and the most it
// may answer in tokens.
type MasteryCall struct {
	Temperature float64
	MaxTokens   int
}

// OutlineCall is how a route is asked of its model: as the agent set it, else
// as shipped.
func (m MasteryModels) OutlineCall(shipped MasteryCall) MasteryCall {
	if m.Settings == nil {
		return shipped
	}
	return masteryCallAs(shipped, m.Settings.OutlineTemperature, m.Settings.OutlineMaxTokens)
}

// JudgeCall is how a ruling is asked of its model: as the agent set it, else
// as shipped.
func (m MasteryModels) JudgeCall(shipped MasteryCall) MasteryCall {
	if m.Settings == nil {
		return shipped
	}
	return masteryCallAs(shipped, m.Settings.JudgeTemperature, m.Settings.JudgeMaxTokens)
}

// ImageCall is how an image is read for a design: as the agent set it, else as
// shipped.
func (m MasteryModels) ImageCall(shipped MasteryCall) MasteryCall {
	if m.Settings == nil {
		return shipped
	}
	return masteryCallAs(shipped, m.Settings.ImageTemperature, m.Settings.ImageMaxTokens)
}

// masteryCallAs is the shipped call with whatever the agent set put over it.
func masteryCallAs(shipped MasteryCall, temperature *float64, maxTokens int) MasteryCall {
	call := shipped
	if temperature != nil {
		call.Temperature = *temperature
	}
	if maxTokens > 0 {
		call.MaxTokens = maxTokens
	}
	return call
}

// MasteryDesignRequest is one route design asked of the mastery service.
type MasteryDesignRequest struct {
	// Goal is what the learner wants to master, in their own words. It names
	// a route designed for a session on no path.
	Goal string
	// LearnerMessage is what the learner wrote in the turn that asked for the
	// route, when the turn is their own words. The tutor's goal is its summary
	// of that; a route cut from a problem is cut from the attempt itself, which
	// only the message carries. Empty from a card's button.
	LearnerMessage string
	// Name is what the learner called the path; empty derives it from the goal.
	Name string
	// Instructions is what the learner asked to change on the route their
	// session is on, as they wrote it.
	Instructions string
	// Restart designs the route again from its goal and materials, as it was
	// never designed before.
	Restart bool
	// MustCover names documents a previous route left out, which this one has
	// to give a region to: that route's coverage, sent when the learner asks
	// for them to be covered. Forty at most are named.
	MustCover []string
	// Continue designs a new route that goes on from where the route the
	// session is on ends: the pages that route and the routes before it
	// covered are left out, and the route is designed from what comes after
	// them. That route stands as it is.
	Continue bool
	// NotRequired names wiki pages the learner said they do not need, by title
	// or by slug: no route goes on to them, and the route designed shows them
	// as not required.
	NotRequired []string
	// Materials is what the turn bound. A revision of a route the session is
	// already on falls back to that route's own sources when it bound nothing.
	Materials *MasteryMaterials
	// Models is how the design's model calls reach a model, as the tutoring
	// agent holds them. The zero value designs with the workspace's utility
	// model, as shipped.
	Models MasteryModels
}

// MasteryPathSessionModeStudy is the only mode a session is bound in: a
// sitting that teaches and examines the path.
const MasteryPathSessionModeStudy = "study"

// MasteryPath is one learner's route through material they bound, with their
// progress on it. The route and the progress travel as one document, State:
// the mastery engine's LearningProgress as JSON. It is read and written whole
// under the row lock, so nothing queries inside it. See migration 000143.
type MasteryPath struct {
	ID       string `json:"id"              gorm:"primaryKey;type:varchar(36)"`
	TenantID uint64 `json:"tenant_id"       gorm:"not null"`
	UserID   string `json:"user_id"         gorm:"type:varchar(64);not null"`
	// KnowledgeBaseID is the first knowledge base among Sources, "" for a path
	// designed from files alone: what readers that know of a single base see.
	KnowledgeBaseID string `json:"knowledge_base_id" gorm:"type:varchar(64);not null;default:''"`
	// Sources is the materials the route was designed from, as JSON. See
	// migration 000144.
	Sources string `json:"-" gorm:"type:text;not null;default:'[]'"`
	// Passages is what the uploads among them said when the route was designed,
	// as JSON. An upload is a temporary document and is gone days later; a
	// route revised or designed again then is still read off them.
	Passages string `json:"-"               gorm:"type:text;not null;default:'[]'"`
	Name     string `json:"name"            gorm:"type:varchar(255);not null;default:''"`
	Goal     string `json:"goal"            gorm:"type:text;not null;default:''"`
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

// SourceList is the path's sources. A row that predates them is read as the
// one knowledge base it was built on; one whose list does not decode likewise.
func (p *MasteryPath) SourceList() []MasterySource {
	list := []MasterySource{}
	if strings.TrimSpace(p.Sources) != "" {
		decoded := []MasterySource{}
		if json.Unmarshal([]byte(p.Sources), &decoded) == nil {
			list = decoded
		}
	}
	if len(list) == 0 && p.KnowledgeBaseID != "" {
		list = append(list, MasterySource{Kind: MasterySourceKnowledgeBase, ID: p.KnowledgeBaseID})
	}
	return list
}

// SetSources records the path's sources, and the first knowledge base among
// them where there is one.
func (p *MasteryPath) SetSources(list []MasterySource) {
	if list == nil {
		list = []MasterySource{}
	}
	encoded, err := json.Marshal(list)
	if err != nil {
		return
	}
	p.Sources, p.KnowledgeBaseID = string(encoded), ""
	for _, source := range list {
		if source.Kind == MasterySourceKnowledgeBase {
			p.KnowledgeBaseID = source.ID
			break
		}
	}
}

// PassageList is what the uploads said when the route was designed. A list
// that does not decode is read as none.
func (p *MasteryPath) PassageList() []MasteryText {
	passages := []MasteryText{}
	if strings.TrimSpace(p.Passages) != "" {
		_ = json.Unmarshal([]byte(p.Passages), &passages)
	}
	return passages
}

// SetPassages records what the uploads said when the route was designed.
func (p *MasteryPath) SetPassages(passages []MasteryText) {
	if passages == nil {
		passages = []MasteryText{}
	}
	encoded, err := json.Marshal(passages)
	if err != nil {
		return
	}
	p.Passages = string(encoded)
}

// Scope is what a turn on the path's session is narrowed to: its knowledge
// bases and its documents. Uploaded material is left out: it has expired
// long before the path is studied.
func (p *MasteryPath) Scope() MasteryScope {
	scope := MasteryScope{}
	for _, source := range p.SourceList() {
		switch source.Kind {
		case MasterySourceKnowledgeBase:
			scope.KnowledgeBaseIDs = append(scope.KnowledgeBaseIDs, source.ID)
		case MasterySourceKnowledge:
			scope.KnowledgeIDs = append(scope.KnowledgeIDs, source.ID)
			if base := source.KnowledgeBaseID; base != "" && !slices.Contains(scope.KnowledgeBaseIDs, base) {
				scope.KnowledgeBaseIDs = append(scope.KnowledgeBaseIDs, base)
			}
		}
	}
	return scope
}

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

// MasteryObjectivePage is the wiki page an objective teaches, and the idea of
// it the objective is.
type MasteryObjectivePage struct {
	Slug  string `json:"slug"`
	Title string `json:"title,omitempty"`
	Idea  string `json:"idea,omitempty"`
}

// MasteryObjectiveView is one objective of a path's outline.
type MasteryObjectiveView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// Requirement is how well the learner has to know the objective, as its
	// route classified it: "understand", "familiar" or "none". Absent for one
	// that asks for mastery, as every objective did before requirements.
	Requirement string `json:"requirement,omitempty"`
	// Evidence is what the route's design read of the learner's own attempt on
	// the objective: "flawed", "unshown" or "correct". Absent on a route that
	// read no attempt.
	Evidence string `json:"evidence,omitempty"`
	// Page is the wiki page the objective teaches, on a route cut from a
	// knowledge base's learning graph.
	Page *MasteryObjectivePage `json:"page,omitempty"`
	// Prerequisites are the ids of the objectives this one needs first.
	Prerequisites []string `json:"prerequisites,omitempty"`
}

// MasteryPageRef names a wiki page a route was cut from.
type MasteryPageRef struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
}

// MasteryModuleView is one module of a path's outline.
type MasteryModuleView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Order     int    `json:"order"`
	Objective string `json:"objective"`
	// Layer is how many generations of prerequisites stand before the module's
	// pages, on a route cut from a learning graph.
	Layer int `json:"layer,omitempty"`
	// Stage is the milestone the module is a series of, on a large route
	// planned by milestones, and StageGoal what the learner can do once that
	// milestone is done; empty on every other route.
	Stage     string `json:"stage,omitempty"`
	StageGoal string `json:"stage_goal,omitempty"`
	// Pages are the wiki pages the module teaches, on a route cut from a
	// learning graph.
	Pages           []MasteryPageRef       `json:"pages,omitempty"`
	KnowledgePoints []MasteryObjectiveView `json:"knowledge_points"`
}

// MasteryPathView is a path as the learner reads it: the row, with the
// outline its aggregate holds. It carries nothing of the learner's progress.
type MasteryPathView struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Goal            string `json:"goal"`
	Description     string `json:"description"`
	Status          string `json:"status"`
	KnowledgeBaseID string `json:"knowledge_base_id"`
	// Sources is what the route was designed from, as the learner bound it.
	Sources   []MasterySource     `json:"sources"`
	Modules   []MasteryModuleView `json:"modules"`
	Revision  int64               `json:"revision"`
	CreatedAt time.Time           `json:"created_at"`
	UpdatedAt time.Time           `json:"updated_at"`
}

// MasteryPathDesign is a path as designing it left the draft: the path with
// its outline, and what the design could not place or read.
type MasteryPathDesign struct {
	*MasteryPathView
	// UnplacedThemes are the concept-page themes of the knowledge base that
	// no module says it is built from: every one of them when the route was
	// designed from the goal and the excerpts alone.
	UnplacedThemes []string `json:"unplaced_themes"`
	// DiscardedModules are the regions of the route's reply that could not be
	// used — a route is drafted forgivingly, so one malformed region costs
	// that region alone, and is named here.
	DiscardedModules []MasteryDiscardedModule `json:"discarded_modules"`
	// Coverage is which of the documents the route was shown it gave no
	// region to. Nil when it was shown none.
	Coverage *MasteryCoverage `json:"coverage,omitempty"`
	// UnavailableSources are the materials that could not be read for the
	// design: the route is not built from what they hold.
	UnavailableSources []MasterySource `json:"unavailable_sources"`
	// Learning is how the route was cut from a knowledge base's learning
	// graph: the pages it is for, the ground each page stands on and the
	// relations between them. Nil for a route a model designed.
	Learning *MasteryLearningRoute `json:"learning,omitempty"`
	// LearningGraph says the knowledge base's learning graph was not up to
	// date with its pages when the route was designed — empty when it was, or
	// when the route does not come from a wiki: MasteryLearningGraphStale or
	// MasteryLearningGraphPending.
	LearningGraph string `json:"learning_graph,omitempty"`
	// Continuation says the route goes on from one the learner already has:
	// which, and what its pages left out. Nil on every other route.
	Continuation *MasteryContinuation `json:"continuation,omitempty"`
}

// MasteryContinuation is a route's standing to the route it goes on from.
type MasteryContinuation struct {
	// FromPathID and FromName are that route.
	FromPathID string `json:"from_path_id"`
	FromName   string `json:"from_name"`
	// CoveredPages is how many wiki pages the routes before this one already
	// put on a route, and this one leaves out.
	CoveredPages int `json:"covered_pages"`
}

// How a knowledge base's learning graph stood when a route was designed from
// its wiki, when that bears on the route.
const (
	// MasteryLearningGraphStale: the route was cut from a graph built before
	// the wiki's pages changed; the graph is brought up to date in the
	// background.
	MasteryLearningGraphStale = "stale"
	// MasteryLearningGraphPending: no graph had been built yet, so the route
	// was designed from the wiki's skeleton; the graph is being built in the
	// background.
	MasteryLearningGraphPending = "pending"
)

// MasteryLearningRoute is a route as it was cut from a learning graph.
type MasteryLearningRoute struct {
	// Targets are the pages the learner asked to learn.
	Targets []MasteryPageRef `json:"targets"`
	// Layers is, for each page on the route, how many generations of
	// prerequisites stand before it.
	Layers map[string]int `json:"layers"`
	// Relations are the requires edges between the route's pages, each with
	// the reason it was held to. A relation reads source needs target first.
	Relations []MasteryPageRelation `json:"relations"`
	// Omitted are pages the targets need first that the route had no room for,
	// weakest first.
	Omitted []MasteryPageRef `json:"omitted"`
	// LeadsTo is the page the path this route is a stretch of leads to, and
	// Stops the stops of the mainline the route reaches, in their order: where
	// the route is going. Empty where it leads to no page.
	LeadsTo string           `json:"leads_to,omitempty"`
	Stops   []MasteryPageRef `json:"stops,omitempty"`
	// LeftOut are the pages the learner said they do not need, which the route
	// shows at its end as not required.
	LeftOut []MasteryPageRef `json:"left_out,omitempty"`
	// Weighed is how many pages the route's path was ordered by a syllabus of
	// the goal weighs — looked up on the web where the learner's search is on;
	// 0 where the graph alone ordered it.
	Weighed int `json:"weighed,omitempty"`
}

// MasteryPageRelation is one requires edge of a route, between wiki pages.
type MasteryPageRelation struct {
	Source    string `json:"source"`
	Target    string `json:"target"`
	Rationale string `json:"rationale,omitempty"`
}

// MasteryDiscardedModule is one region of a designed route that could not be
// used. Index is where it stood in the model's reply, counted from one.
type MasteryDiscardedModule struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}

// MasteryCoverage is what a designed route left out of the documents it was
// shown, per material — upstream's coverage report.
type MasteryCoverage struct {
	// Documents is how many the route was shown.
	Documents int `json:"documents"`
	// Covered is how many of them a region says it is built from.
	Covered int `json:"covered"`
	// Missing is each one left out, by the material that holds it. Empty when
	// the route named no material at all: claiming every document was missed
	// is worse than admitting the route did not say.
	Missing []MasteryMissingDocument `json:"missing"`
	// Reported says whether the route said what its regions are built from.
	Reported bool `json:"reported"`
}

// MasteryMissingDocument is one document a route gave no region to.
type MasteryMissingDocument struct {
	Label    string `json:"label"`
	Document string `json:"document"`
}
