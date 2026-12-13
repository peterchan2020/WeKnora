package service

// Designing a route inside the conversation: from what the turn bound, for the
// session the turn is on — a new draft, a revision of a draft, a fresh route
// beside one being studied — and what the learner's card asks of it.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// uploadedRoute is a reply to a design from material with no theme to place.
const uploadedRoute = `{"description":"From the notes to mastery.","modules":[
	{"name":"Reading","objective":"Read the notes and tell the definitions apart",
	 "knowledge_points":[{"name":"Definitions","type":"memory"},{"name":"Worked examples","type":"procedure"}]},
	{"name":"Practice","objective":"Solve the problems the notes set",
	 "knowledge_points":[{"name":"Problems","type":"procedure"}]}]}`

// revisedRoute is designedRoute with a module of practice questions added.
const revisedRoute = `{"description":"From vectors to spectra, with practice.","modules":[
	{"name":"Vectors","objective":"Read a vector space and name a basis","themes":["Vector spaces"],
	 "knowledge_points":[{"name":"Basis","type":"memory"},{"name":"Dimension","type":"concept"}]},
	{"name":"Maps","objective":"Compute the kernel of a linear map","themes":["Linear maps"],
	 "knowledge_points":[{"name":"Kernel","type":"procedure"}]},
	{"name":"Analysis","objective":"Explain continuity through limits","themes":["Limits"],
	 "knowledge_points":[{"name":"Continuity","type":"concept"}]},
	{"name":"Practice","objective":"Solve exercises across all three",
	 "knowledge_points":[{"name":"Exercises","type":"procedure"}]}]}`

// theBase is a turn that bound the fixture's one knowledge base, whole.
func theBase() *types.MasteryMaterials {
	return &types.MasteryMaterials{KnowledgeBaseIDs: []string{"kb-1"}}
}

// A route is read off what the turn uploaded, put in front of the learner as a
// draft the session is bound to, and what the uploads said stays on the path.
func TestMasteryServiceDesignPathReadsTheUploads(t *testing.T) {
	f := newBuildFixture(t)
	f.model.replies = []string{uploadedRoute}
	ctx := context.Background()
	// A file longer than what one design is shown of it.
	notes := strings.Repeat("Eigenvalues are the roots of the characteristic polynomial. ", 400)

	design, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Master the notes",
		Materials: &types.MasteryMaterials{
			Attachments: []types.MasteryText{{Name: " notes.pdf ", Content: notes}},
			Images: []types.MasteryImage{{
				Name: "Image", Content: "A diagram of a basis.", URL: "data:image/png;base64,AAAA",
			}},
		},
	})
	require.NoError(t, err)
	require.Len(t, f.model.requests, 1, "an image a vision model already read is not read again")
	shown := f.model.requests[0].messages[1].Content
	require.Contains(t, shown, `"documents":["notes.pdf"]`)
	require.Contains(t, shown, `"excerpts":[{"title":"notes.pdf","text":"Eigenvalues are the roots`)
	require.Contains(t, shown, `{"title":"Image","text":"A diagram of a basis."}`)
	require.Contains(t, shown, `"name":"notes.pdf / Image"`, "with no base, the material goes by what it is")
	require.NotContains(t, shown, `"themes"`)

	view := design.MasteryPathView
	require.Equal(t, "path-1", view.ID)
	require.Equal(t, types.MasteryPathDraft, view.Status)
	require.Empty(t, view.KnowledgeBaseID, "a route from files alone is on no base")
	require.Equal(t, []types.MasterySource{
		{Kind: types.MasterySourceAttachment, Label: "notes.pdf"},
		{Kind: types.MasterySourceImage, Label: "Image"},
	}, view.Sources)

	// The session is on the new draft, under the learner's own name.
	binding, err := f.service.SessionPath(ctx, 7, "s1")
	require.NoError(t, err)
	require.NotNil(t, binding)
	require.Equal(t, [5]string{"s1", "7", "learner", "path-1", types.MasteryPathSessionModeStudy}, [5]string{
		binding.SessionID, fmt.Sprint(binding.TenantID), binding.UserID, binding.PathID, binding.Mode,
	})
	// Its turns retrieve from nothing: an upload is not a base to search.
	scope, bound, err := f.service.SessionSources(ctx, 7, "s1")
	require.NoError(t, err)
	require.True(t, bound)
	require.True(t, scope.Empty())

	// An upload is gone by the next turn, so what it said stays on the path,
	// spread over the whole of the file.
	stored, err := f.service.GetPath(ctx, 7, "learner", "path-1")
	require.NoError(t, err)
	passages := stored.PassageList()
	require.Len(t, passages, 7, "six of the file, one of the image")
	var read strings.Builder
	for _, passage := range passages[:6] {
		require.Equal(t, "notes.pdf", passage.Name)
		require.LessOrEqual(t, len([]rune(passage.Content)), masteryAttachmentExcerptRunes)
		read.WriteString(passage.Content)
	}
	trimmed := strings.TrimSpace(notes)
	require.True(t, strings.HasPrefix(read.String(), trimmed[:60]), "the file's opening is shown")
	require.Contains(t, read.String(), trimmed[len(trimmed)-60:], "and so is its end")
	require.Equal(t, types.MasteryText{Name: "Image", Content: "A diagram of a basis."}, passages[6])
}

// An image no vision model has described is shown to the model that designs
// the route, when that one can see; one nobody can read leaves the route
// refused as unreadable rather than invented.
func TestMasteryServiceDesignPathShowsAnUnreadImageToItsModel(t *testing.T) {
	f := newBuildFixture(t)
	f.models.vision = true
	f.model.replies = []string{"A 2x2 matrix with its determinant annotated.", uploadedRoute}
	ctx := context.Background()
	only := &types.MasteryMaterials{Images: []types.MasteryImage{{Name: "Image", URL: "data:image/png;base64,AAAA"}}}

	design, err := f.service.DesignPath(ctx, 7, "learner", "s1",
		types.MasteryDesignRequest{Goal: "Master this", Materials: only})
	require.NoError(t, err)
	require.Len(t, f.model.requests, 2)
	require.Equal(t, []string{"data:image/png;base64,AAAA"}, f.model.requests[0].messages[0].Images)
	require.Contains(t, f.model.requests[1].messages[1].Content,
		`{"title":"Image","text":"A 2x2 matrix with its determinant annotated."}`)
	// The turn's own material is left as it was: what was read is the design's.
	require.Empty(t, only.Images[0].Content)
	require.Equal(t, []types.MasterySource{{Kind: types.MasterySourceImage, Label: "Image"}}, design.Sources)

	// A model that cannot see leaves the image unread, and says so by refusal.
	f.models.vision = false
	_, err = f.service.DesignPath(ctx, 7, "learner", "s2", types.MasteryDesignRequest{
		Goal: "Master this", Materials: only,
	})
	require.ErrorIs(t, err, interfaces.ErrMasterySourcesUnreadable)
	require.Len(t, f.model.requests, 2, "nothing is asked of a model that cannot read the image")
}

// With nothing a route can be read off, nothing is designed — nor asked of a
// model. A knowledge base or document that is not the tenant's own is not
// found, whoever asks.
func TestMasteryServiceDesignPathRefusesWhatItCannotReadFrom(t *testing.T) {
	f := newBuildFixture(t)
	ctx := context.Background()
	design := func(materials *types.MasteryMaterials) error {
		_, err := f.service.DesignPath(ctx, 7, "learner", "s1",
			types.MasteryDesignRequest{Goal: "Diagonalise a matrix", Materials: materials})
		return err
	}

	require.ErrorIs(t, design(nil), interfaces.ErrMasterySourcesRequired)
	// An upload that said nothing: an empty file, an image nobody could read.
	require.ErrorIs(t, design(&types.MasteryMaterials{
		Attachments: []types.MasteryText{{Name: "empty.txt"}},
	}), interfaces.ErrMasterySourcesUnreadable)
	require.Empty(t, f.model.requests, "nothing is asked of a model with nothing to design from")

	f.base.missing = true
	require.ErrorIs(t, design(theBase()), interfaces.ErrMasterySourceNotFound)
	f.base.missing, f.base.base.TenantID = false, 9
	require.ErrorIs(t, design(theBase()), interfaces.ErrMasterySourceNotFound, "the base is another tenant's")
	f.base.base.TenantID = 7
	require.ErrorIs(t, design(&types.MasteryMaterials{KnowledgeIDs: []string{"doc-missing"}}),
		interfaces.ErrMasterySourceNotFound)
	require.Empty(t, f.model.requests)

	// A first design is named by its goal.
	_, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Materials: theBase()})
	require.ErrorIs(t, err, ErrMasteryGoalRequired)

	binding, err := f.service.SessionPath(ctx, 7, "s1")
	require.NoError(t, err)
	require.Nil(t, binding, "nothing is left on the session")
	paths, err := f.service.ListPaths(ctx, 7, "learner")
	require.NoError(t, err)
	require.Empty(t, paths)
}

// The documents a learner named one by one are the material: searched on their
// own, in the base each belongs to, and nothing else of that base.
func TestMasteryServiceDesignPathReadsTheNamedDocuments(t *testing.T) {
	f := newBuildFixture(t)
	f.model.replies = []string{uploadedRoute}
	f.library.named = []*types.Knowledge{
		{ID: "doc-1", Title: "Lecture 1", KnowledgeBaseID: "kb-1"},
		{ID: "doc-2", FileName: "Lecture 2.pdf", KnowledgeBaseID: "kb-1"},
	}
	ctx := context.Background()

	design, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: &types.MasteryMaterials{KnowledgeIDs: []string{"doc-1", "doc-2"}},
	})
	require.NoError(t, err)
	shown := f.model.requests[0].messages[1].Content
	require.Contains(t, shown, `"documents":["Lecture 1","Lecture 2.pdf"]`,
		"a document goes by its title, else its file")
	require.NotContains(t, shown, "Half parsed", "the base's own library is not the material")
	require.NotContains(t, shown, `"landmark"`, "nor are its concept pages")
	require.Len(t, f.base.searches, 1)
	require.Equal(t, []string{"doc-1", "doc-2"}, f.base.searches[0].KnowledgeIDs)
	require.Equal(t, masteryOutlinePassages, f.base.searches[0].MatchCount)

	require.Equal(t, []types.MasterySource{
		{Kind: types.MasterySourceKnowledge, ID: "doc-1", Label: "Lecture 1", KnowledgeBaseID: "kb-1"},
		{Kind: types.MasterySourceKnowledge, ID: "doc-2", Label: "Lecture 2.pdf", KnowledgeBaseID: "kb-1"},
	}, design.Sources)
	// The session's turns are scoped the way a turn that @-mentioned them is.
	scope, bound, err := f.service.SessionSources(ctx, 7, "s1")
	require.NoError(t, err)
	require.True(t, bound)
	require.Equal(t, types.MasteryScope{
		KnowledgeBaseIDs: []string{"kb-1"}, KnowledgeIDs: []string{"doc-1", "doc-2"},
	}, scope)
}

// A change the learner asked for on a route still on their card replaces that
// draft's route: the same path, read again from its own sources since the turn
// bound none, and shown the route it is changing.
func TestMasteryServiceDesignPathRevisesADraftInPlace(t *testing.T) {
	f := newBuildFixture(t)
	ctx := context.Background()
	f.model.replies = []string{designedRoute}
	first, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(),
	})
	require.NoError(t, err)

	// The model answers each request with the next scripted reply.
	f.model.replies = append(f.model.replies, revisedRoute)
	second, err := f.service.DesignPath(ctx, 7, "learner", "s1",
		types.MasteryDesignRequest{Instructions: " Add practice questions "})
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID, "a revision is the same draft")
	require.Equal(t, "Diagonalise a matrix", second.Goal, "a revision keeps the goal")
	require.Equal(t, first.Name, second.Name, "and the name")
	require.Equal(t, types.MasteryPathDraft, second.Status)
	require.Greater(t, second.Revision, first.Revision)
	require.Len(t, second.Modules, 4)
	require.Equal(t, first.Sources, second.Sources)
	asked := f.model.requests[1].messages[1].Content
	require.Contains(t, asked, "<previous_route>")
	require.Contains(t, asked, `"name":"Vectors"`)
	require.Contains(t, asked, "<route_revision>")
	require.Contains(t, asked, "Add practice questions")
	require.Contains(t, asked, `"name":"Linear algebra notes"`, "the path's own sources are read again")
	require.Len(t, f.base.searches, 2)
	paths, err := f.service.ListPaths(ctx, 7, "learner")
	require.NoError(t, err)
	require.Len(t, paths, 1, "a revision is not another path")

	// A route the learner wants designed again is replaced the same way, as
	// never designed before: shown no previous route.
	f.model.replies = append(f.model.replies, designedRoute)
	again, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Restart: true})
	require.NoError(t, err)
	require.Equal(t, first.ID, again.ID)
	require.Len(t, again.Modules, 3)
	require.NotContains(t, f.model.requests[2].messages[1].Content, "<previous_route>")

	// No id is spent on a route that stays where it was.
	f.model.replies = append(f.model.replies, designedRoute)
	next, err := f.service.DesignPath(ctx, 7, "learner", "s2", types.MasteryDesignRequest{
		Goal: "Another goal", Materials: theBase(),
	})
	require.NoError(t, err)
	require.Equal(t, "path-2", next.ID)
}

// A route being studied is never touched. What is designed for its session is
// a new draft beside it, which the session moves to; the path studied keeps
// its route and its standing.
func TestMasteryServiceDesignPathLeavesAStudiedPathAlone(t *testing.T) {
	f := newBuildFixture(t)
	ctx := context.Background()
	f.model.replies = []string{designedRoute}
	_, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(),
	})
	require.NoError(t, err)
	started, err := f.service.ConfirmPath(ctx, 7, "learner", "s1")
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathActive, started.Status)

	f.model.replies = append(f.model.replies, revisedRoute)
	next, err := f.service.DesignPath(ctx, 7, "learner", "s1",
		types.MasteryDesignRequest{Instructions: "Add practice questions"})
	require.NoError(t, err)
	require.Equal(t, "path-2", next.ID)
	require.Equal(t, types.MasteryPathDraft, next.Status)
	require.Len(t, next.Modules, 4)
	require.Contains(t, f.model.requests[1].messages[1].Content, "<previous_route>",
		"what is designed for a studied path revises the route it studied")

	binding, err := f.service.SessionPath(ctx, 7, "s1")
	require.NoError(t, err)
	require.Equal(t, "path-2", binding.PathID, "the session moves to the new route")
	studied, err := f.service.GetPath(ctx, 7, "learner", "path-1")
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathActive, studied.Status)
	require.Len(t, studied.SourceList(), 1)
	kept, err := f.service.DescribePath(ctx, 7, "learner", "path-1")
	require.NoError(t, err)
	require.Len(t, kept.Modules, 3)
}

// analysedRoute is a reply to a design of a problem the learner tried: the
// answer the model worked out, what it read of the attempt, and objectives cut
// from its own solution.
const analysedRoute = `{"worked_answer":"540 eggs","learner_attempt":"wrong",
 "misconception":"Added the hens that left, where they were to be taken away.",
 "description":"From counting what changed to the eggs of a day.",
 "modules":[
  {"name":"Count what left","objective":"Take the hens that left from the flock",
   "materials":["hens-problem.md"],
   "knowledge_points":[{"name":"Subtract the hens that left, not add them","type":"procedure",
    "evidence":"flawed","error":"added them"}]},
  {"name":"Count the eggs","objective":"Multiply the flock by the eggs of each hen",
   "materials":["hens-problem.md"],
   "knowledge_points":[{"name":"Multiply the flock by the eggs of each hen","type":"procedure","evidence":"unshown"}]}]}`

// A route cut from a problem is cut from the learner's own words. The tutor's
// goal is its summary of them, and can keep no trace of the attempt; so the
// design is shown what the learner wrote, and the path keeps it — a route
// designed again from a card's button brings no message of its own.
func TestMasteryServiceDesignPathIsCutFromTheLearnersOwnWords(t *testing.T) {
	f := newBuildFixture(t)
	ctx := englishContext()
	f.model.replies = []string{analysedRoute}
	const ownWords = "I tried this problem on my own and got 588 eggs. Here is my work: 10 - 2 = 8, " +
		"8 + 7 = 15, 15 × 36 = 540."
	problem := &types.MasteryMaterials{Attachments: []types.MasteryText{{
		Name: "hens-problem.md", Content: "A farmer has 10 hens, each laying 36 eggs a day. 2 are sold and 7 bought.",
	}}}

	design, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "The learner wants to master multi-step word problems.", Materials: problem, LearnerMessage: ownWords,
	})
	require.NoError(t, err)
	require.Len(t, f.model.requests, 1)
	told, shown := f.model.requests[0].messages[0].Content, f.model.requests[0].messages[1].Content
	require.Contains(t, told, "read the learner's attempt", "a problem the learner tried is analysed, not laid out")
	require.Contains(t, shown, "What the learner wrote: "+ownWords)
	require.NotContains(t, shown, "multi-step word problems", "the tutor's summary is not what is read")
	require.Len(t, design.Modules, 2)

	// The route's card says what the design read of the learner's attempt.
	card, err := f.service.DescribePath(ctx, 7, "learner", design.ID)
	require.NoError(t, err)
	var read []string
	for _, module := range card.Modules {
		for _, point := range module.KnowledgePoints {
			read = append(read, point.Evidence+" "+point.Requirement)
		}
	}
	require.Equal(t, []string{"flawed ", "unshown understand"}, read)

	stored, err := f.service.LoadState(ctx, 7, design.ID)
	require.NoError(t, err)
	require.Equal(t, ownWords, stored.Opening)
	require.Equal(t, []string{"540 eggs"}, stored.WorkedAnswers, "the answer is held back until the learner works it out")
	require.False(t, stored.AnswerEarned)
	require.Equal(t, "en", stored.LearnerLanguage)

	// Designed again from the card: the request carries no message, and the
	// route is still cut from the words the path kept.
	f.model.replies = append(f.model.replies, analysedRoute)
	again, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Restart: true})
	require.NoError(t, err)
	require.Equal(t, design.ID, again.ID, "a draft has its route replaced in place")
	require.Contains(t, f.model.requests[1].messages[0].Content, "read the learner's attempt")
	require.Contains(t, f.model.requests[1].messages[1].Content, "What the learner wrote: "+ownWords)
	stored, err = f.service.LoadState(ctx, 7, design.ID)
	require.NoError(t, err)
	require.Equal(t, ownWords, stored.Opening)
	require.Equal(t, []string{"540 eggs"}, stored.WorkedAnswers)
}

// Confirming is what the card's start does: the draft the session is on
// becomes studiable, and pressing it again starts nothing twice.
func TestMasteryServiceConfirmPathStartsTheDraftOnce(t *testing.T) {
	f := newBuildFixture(t)
	ctx := context.Background()
	f.model.replies = []string{designedRoute}
	_, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(),
	})
	require.NoError(t, err)

	_, err = f.service.ConfirmPath(ctx, 7, "other-learner", "s1")
	require.NoError(t, err, "a session confirms its own route, whoever is named as its learner")
	path, err := f.service.GetPath(ctx, 7, "learner", "path-1")
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathActive, path.Status)
	revision := path.Revision

	again, err := f.service.ConfirmPath(ctx, 7, "learner", "s1")
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathActive, again.Status)
	require.Equal(t, revision, again.Revision, "a route being studied is confirmed harmlessly")

	_, err = f.service.ConfirmPath(ctx, 7, "learner", "session-ordinary")
	require.ErrorIs(t, err, ErrMasteryPathNotFound)
}

// A draft is a route on the learner's card and nothing studied: its status says
// so, with the route itself, and nothing on it can be posed, graded, assessed
// or moved until it is confirmed.
func TestMasteryServiceDraftIsNotStudied(t *testing.T) {
	f := newBuildFixture(t)
	ctx := context.Background()
	f.model.replies = []string{uploadedRoute}
	design, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Master the notes",
		Materials: &types.MasteryMaterials{
			Attachments: []types.MasteryText{{Name: "notes.pdf", Content: "Eigenvalues come first."}},
		},
	})
	require.NoError(t, err)

	outcome, err := f.service.Status(ctx, 7, design.ID, mastery.StatusOptions{SessionID: "s1"})
	require.NoError(t, err)
	require.True(t, outcome.Success)
	status := payloadOf(t, outcome, "mastery_status")
	require.Equal(t, "draft", status["status"])
	require.Equal(t, design.Goal, status["goal"])
	require.Equal(t, []map[string]any{
		{"id": "", "kind": "attachment", "label": "notes.pdf", "available": false},
	}, status["sources"], "an upload is not there to be read again: what it said is in the route")
	require.Equal(t, map[string]any{
		"action": mastery.RouteActionAwaitingConfirmation,
		"reason": "The route is on the learner's card. Nothing is studied until they confirm it there.",
	}, status["next"])
	route, ok := status["route"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, route, 2)
	require.Equal(t, "Read the notes and tell the definitions apart", route[0]["objective"])
	points, ok := route[0]["knowledge_points"].([]map[string]any)
	require.True(t, ok)
	// The design said no requirement of its objectives: each asks for the
	// default, and the route it is shown on the card says so.
	require.Equal(t, []map[string]any{{"name": "Definitions", "requirement": "understand", "type": "memory"}},
		points[:1])
	require.NotContains(t, status, "map", "nothing has been studied, so there is no map")
	require.NotContains(t, status, "learning_stages")

	for name, act := range map[string]func() (*mastery.ToolOutcome, error){
		tools.ToolMasteryQuiz: func() (*mastery.ToolOutcome, error) {
			return f.service.Pose(ctx, 7, design.ID, mastery.ToolArgs{})
		},
		tools.ToolMasteryGrade: func() (*mastery.ToolOutcome, error) {
			return f.service.Grade(ctx, 7, design.ID, mastery.ToolArgs{}, types.MasteryModels{})
		},
		tools.ToolMasteryAssess: func() (*mastery.ToolOutcome, error) {
			return f.service.Assess(ctx, 7, design.ID, mastery.ToolArgs{}, types.MasteryModels{})
		},
		tools.ToolMasterySkipQuestion: func() (*mastery.ToolOutcome, error) {
			return f.service.Skip(ctx, 7, design.ID)
		},
		tools.ToolMasteryDeferObjective: func() (*mastery.ToolOutcome, error) {
			return f.service.Defer(ctx, 7, design.ID, mastery.ToolArgs{})
		},
		tools.ToolMasteryRepairQuestion: func() (*mastery.ToolOutcome, error) {
			return f.service.Repair(ctx, 7, design.ID, mastery.ToolArgs{}, types.MasteryModels{})
		},
	} {
		refused, err := act()
		require.NoError(t, err, name)
		require.False(t, refused.Success, name)
		require.Equal(t, mastery.DraftRefusalMessage(name), refused.Content, name)
		require.Empty(t, refused.Metadata, "%s draws no card", name)
	}
}

// What the learner does on a route's card is done before the tutor is asked
// anything, and published as the tool result it is: the card shows it at once.
func TestMasteryOpenTurnActsOnTheRouteCard(t *testing.T) {
	f := newBuildFixture(t)
	ctx := context.Background()
	f.model.replies = []string{designedRoute}
	design, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(),
	})
	require.NoError(t, err)

	// A blank action is no action.
	opening, err := f.service.OpenTurn(ctx, 7, "s1", "turn-0", nil, nil, types.MasteryModels{},
		&types.MasteryPathAction{Action: " "})
	require.NoError(t, err)
	require.Empty(t, opening.Steps)
	require.Contains(t, opening.Snapshot, `"status":"draft"`)

	// The card of a route the session is not on is told so, not acted on.
	opening, err = f.service.OpenTurn(ctx, 7, "s1", "turn-1", nil, nil, types.MasteryModels{},
		&types.MasteryPathAction{Action: types.MasteryPathActionStart, PathID: "path-other"})
	require.NoError(t, err)
	call := theRuling(t, opening)
	require.Equal(t, tools.ToolMasteryConfirmPath, call.Name)
	require.Equal(t, masteryRouteCallID("turn-1"), call.ID)
	require.False(t, call.Result.Success)
	require.Equal(t, map[string]any{
		"display_type":          mastery.DisplayTypeMasteryRoute,
		mastery.RouteFailureKey: map[string]any{"reason": mastery.DesignStaleRoute},
	}, call.Result.Data)
	require.Equal(t, mastery.ActionFailedSeed, opening.Seed)
	require.Contains(t, opening.Snapshot, `"status":"draft"`, "nothing changed")

	// Designed again at the learner's request: the new route is on its card.
	f.model.replies = append(f.model.replies, designedRoute)
	opening, err = f.service.OpenTurn(ctx, 7, "s1", "turn-2", nil, nil, types.MasteryModels{},
		&types.MasteryPathAction{Action: types.MasteryPathActionRedesign, PathID: design.ID})
	require.NoError(t, err)
	call = theRuling(t, opening)
	require.Equal(t, tools.ToolMasteryDesignPath, call.Name)
	require.Equal(t, map[string]any{"action": "redesign", "restart": true, "path_id": "path-1"}, call.Args)
	require.True(t, call.Result.Success)
	require.Equal(t, mastery.DisplayTypeMasteryRoute, call.Result.Data["display_type"])
	card, ok := call.Result.Data[mastery.RouteCardKey].(*types.MasteryPathDesign)
	require.True(t, ok)
	require.Equal(t, design.ID, card.ID)
	require.Greater(t, card.Revision, design.Revision)
	require.Equal(t, mastery.RedesignSeed, opening.Seed)
	require.Contains(t, opening.Snapshot, `"status":"draft"`)

	// A design that fails on the card is published as failed, with its reason.
	f.model.fail = errors.New("connection reset")
	opening, err = f.service.OpenTurn(ctx, 7, "s1", "turn-2b", nil, nil, types.MasteryModels{},
		&types.MasteryPathAction{Action: types.MasteryPathActionRedesign, PathID: design.ID})
	require.NoError(t, err)
	call = theRuling(t, opening)
	require.False(t, call.Result.Success)
	require.Equal(t, mastery.DesignUnavailable, call.Result.Data[mastery.RouteFailureKey].(map[string]any)["reason"])
	require.Equal(t, mastery.ActionFailedSeed, opening.Seed)
	f.model.fail = nil

	// Started from the card: the tutor is told to begin the first objective.
	opening, err = f.service.OpenTurn(ctx, 7, "s1", "turn-3", nil, nil, types.MasteryModels{},
		&types.MasteryPathAction{Action: types.MasteryPathActionStart, PathID: " path-1 "})
	require.NoError(t, err)
	call = theRuling(t, opening)
	require.Equal(t, tools.ToolMasteryConfirmPath, call.Name)
	require.Equal(t, map[string]any{"action": "start", "path_id": "path-1"}, call.Args)
	require.True(t, call.Result.Success)
	started, err := f.service.GetPath(ctx, 7, "learner", "path-1")
	require.NoError(t, err)
	require.Equal(t, mastery.ConfirmPayload("path-1", started.Revision), call.Result.Data[tools.ToolMasteryConfirmPath])
	require.Equal(t, mastery.ConfirmSeed, opening.Seed)
	require.True(t, opening.FromCard, "the card started the route: the tutor designs nothing in this turn")
	require.NotContains(t, opening.Snapshot, `"status":"draft"`)
	require.Len(t, f.model.requests, 2, "starting a route asks nothing of a model")
}

// A session on no path that is handed a card's action is told the route is
// gone, and that is all its turn opens with.
func TestMasteryOpenTurnAnswersACardOffAPath(t *testing.T) {
	f := newJudgeFixture(t)
	opening, err := f.service.OpenTurn(f.ctx, 7, "session-ordinary", "turn-1", nil, nil, types.MasteryModels{},
		&types.MasteryPathAction{Action: types.MasteryPathActionStart, PathID: "path-gone"})
	require.NoError(t, err)
	call := theRuling(t, opening)
	require.False(t, call.Result.Success)
	require.Equal(t, mastery.DesignStaleRoute,
		call.Result.Data[mastery.RouteFailureKey].(map[string]any)["reason"])
	require.Equal(t, mastery.ActionFailedSeed, opening.Seed)
	require.Empty(t, opening.Snapshot, "there is no path to read the status of")
}

// A file is cut into passages spread from its first to its last, and what fits
// is cut consecutively; the engine's bounds are split evenly between files.
func TestMasteryPassages(t *testing.T) {
	line := strings.Repeat("x", 99) + "\n"
	// Forty lines fit in two passages of 3000, cut between lines.
	passage := spreadPassages(strings.Repeat(line, 40), 6, 3000)
	require.Equal(t, []string{
		strings.Repeat(line, 29) + strings.TrimSuffix(line, "\n"),
		strings.TrimSuffix(strings.Repeat(line, 10), "\n"),
	}, passage)
	// Sixty lines do not fit in three of 1500: the first, the last, and one
	// evenly between.
	long := strings.Repeat(line, 60)
	spread := spreadPassages(long, 3, 1500)
	require.Len(t, spread, 3)
	require.True(t, strings.HasPrefix(long, spread[0]), "the first passage opens the text")
	require.True(t, strings.Contains(long, spread[1]), "the middle one is out of the text")
	require.True(t, strings.HasSuffix(strings.TrimSuffix(long, "\n"), spread[2]), "the last one ends it")
	for _, text := range spread {
		require.LessOrEqual(t, len([]rune(text)), 1500)
	}

	require.Equal(t, []string{"aa\nbb"}, spreadPassages("  aa\nbb  ", 6, 3000), "what fits is one passage")
	require.Equal(t, []string{"a", "b", "c"}, spreadPassages("abc", 6, 1))
	require.Equal(t, []string{"a"}, spreadPassages("abc", 1, 1))
	require.Nil(t, spreadPassages("   ", 6, 3000))
	require.Nil(t, spreadPassages("abc", 0, 1))

	// Two files share the engine's sixteen excerpts and 24000 runes: six
	// passages of 2000 each, from the first of the file to its last.
	cut := cutPassages([]types.MasteryText{
		{Name: "a.pdf", Content: strings.Repeat("a", 15000)},
		{Name: "b.pdf", Content: strings.Repeat("b", 15000)},
	})
	require.Len(t, cut, 12)
	var ofA []types.MasteryText
	for index, passage := range cut {
		require.Equal(t, []string{"a.pdf", "b.pdf"}[min(index/6, 1)], passage.Name)
		if passage.Name == "a.pdf" {
			ofA = append(ofA, passage)
		}
	}
	require.Len(t, ofA, 6)
	require.Equal(t, strings.Repeat("a", 2000), ofA[0].Content)
	require.Equal(t, strings.Repeat("a", 2000), ofA[5].Content, "the file's end is reached")
	// A file that said nothing gets no passage, and nothing at all is nothing.
	require.Empty(t, cutPassages([]types.MasteryText{{Name: "c.pdf"}}))
	require.Nil(t, cutPassages(nil))

	// An upload is known by its name: the same file, kept as passages and
	// bound again, is one.
	require.Equal(t, []types.MasteryText{
		{Name: "a.pdf", Content: "first\n\nsecond\n\nthird"}, {Name: "", Content: "unnamed"},
	}, joinUploads([]types.MasteryText{
		{Name: " a.pdf ", Content: "first"},
		{Name: "", Content: "unnamed"},
		{Name: "a.pdf", Content: "second"},
		{Name: "a.pdf", Content: " "},
		{Name: "a.pdf", Content: "third"},
	}))
}
