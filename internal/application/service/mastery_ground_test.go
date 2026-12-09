package service

// What a design could not read, what its route left out, and having the files
// it left out covered — as DeepTutor marks a source unavailable from
// generation, and reports a draft's coverage.

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// coveringRoute is a reply whose two regions say which file each is built
// from, and between them place every theme.
const coveringRoute = `{"description":"From vectors to spectra.","modules":[
	{"name":"Vectors","objective":"Read a vector space and name a basis","themes":["Vector spaces"],
	 "materials":["Lecture 1"],
	 "knowledge_points":[{"name":"Basis","type":"memory"},{"name":"Dimension","type":"concept"}]},
	{"name":"Analysis","objective":"Explain continuity through limits","themes":["Limits"],
	 "materials":["Lecture 2"],
	 "knowledge_points":[{"name":"Continuity","type":"concept"}]}]}`

// lecturesRoute is coveringRoute with one region, built from the first file.
const lecturesRoute = `{"description":"Vectors only.","modules":[
	{"name":"Vectors","objective":"Read a vector space","themes":["Vector spaces","Limits"],
	 "materials":["Lecture 1"],
	 "knowledge_points":[{"name":"Basis","type":"memory"}]}]}`

// missingDocuments is the files a design's route left out, by name.
func missingDocuments(design *types.MasteryPathDesign) []string {
	names := []string{}
	if design.Coverage != nil {
		for _, missing := range design.Coverage.Missing {
			names = append(names, missing.Document)
		}
	}
	return names
}

// englishContext is a request whose reader writes English.
func englishContext() context.Context {
	return context.WithValue(context.Background(), types.LanguageContextKey, "en-US")
}

// A route says which files its regions are built from, and what it left out is
// reported — against the files the model was shown. One that says nothing of
// the kind has told nothing: no file is called missed.
func TestMasteryServiceDesignPathReportsWhatTheRouteLeftOut(t *testing.T) {
	f := newBuildFixture(t)
	ctx := englishContext()
	design := func(session string) *types.MasteryPathDesign {
		t.Helper()
		design, err := f.service.DesignPath(ctx, 7, "learner", session, types.MasteryDesignRequest{
			Goal: "Diagonalise a matrix", Materials: theBase(),
		})
		require.NoError(t, err)
		return design
	}

	f.model.replies = []string{coveringRoute}
	require.Equal(t, &types.MasteryCoverage{
		Documents: 2, Covered: 2, Reported: true, Missing: []types.MasteryMissingDocument{},
	}, design("s1").Coverage)
	require.Len(t, f.model.requests, 1, "a route that leaves nothing out is not asked again")

	// The second file has no region.
	f.model.requests, f.model.replies = nil, []string{lecturesRoute}
	require.Equal(t, &types.MasteryCoverage{
		Documents: 2, Covered: 1, Reported: true,
		Missing: []types.MasteryMissingDocument{{Label: "Linear algebra notes", Document: "Lecture 2"}},
	}, design("s2").Coverage)
	require.Len(t, f.model.requests, 1, "a file left out is reported, not asked for again: the card offers it")

	// A route that names no material at all.
	f.model.requests, f.model.replies = nil, []string{designedRoute}
	require.Equal(t, &types.MasteryCoverage{
		Documents: 2, Reported: false, Missing: []types.MasteryMissingDocument{},
	}, design("s3").Coverage)

	// A route from files alone accounts for those files, each by its name.
	f.model.requests, f.model.replies = nil, []string{lecturesRoute}
	uploaded, err := f.service.DesignPath(ctx, 7, "learner", "s4", types.MasteryDesignRequest{
		Goal: "Master the notes",
		Materials: &types.MasteryMaterials{
			Attachments: []types.MasteryText{{Name: "Lecture 1", Content: "Vectors"}, {Name: "Lecture 2", Content: "Limits"}},
		},
	})
	require.NoError(t, err)
	require.Equal(t, &types.MasteryCoverage{
		Documents: 2, Covered: 1, Reported: true,
		Missing: []types.MasteryMissingDocument{{Label: "Lecture 2", Document: "Lecture 2"}},
	}, uploaded.Coverage)
}

// The files a previous route left out can be asked for by name: the design is
// told to give each of them a region, and nothing else of the list.
func TestMasteryServiceDesignPathIsToldWhichFilesToCover(t *testing.T) {
	f := newBuildFixture(t)
	f.model.replies = []string{coveringRoute}
	_, err := f.service.DesignPath(englishContext(), 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(), MustCover: []string{" Lecture 2 ", " "},
	})
	require.NoError(t, err)
	require.Contains(t, f.model.requests[0].messages[1].Content,
		"The previous route left these documents out. This one must give every single one of them a place:\n"+
			"- Lecture 2\n")
}

// A base retrieval cannot answer for is marked unavailable and left out of the
// design — its documents included, so the route cannot claim to be built from
// them — and the learner's other material is still designed from. The learner
// and the tutor are told, as upstream keeps a source it could not ground, and
// told until the route is designed again.
func TestMasteryServiceDesignPathMarksABaseItCouldNotRead(t *testing.T) {
	f := newBuildFixture(t)
	ctx := englishContext()
	f.model.replies = []string{coveringRoute, coveringRoute}
	f.base.others = map[string]*types.KnowledgeBase{
		"kb-2": {
			ID: "kb-2", TenantID: 7, Name: "Problem sets",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
		},
	}
	f.base.down = map[string]bool{"kb-1": true}
	f.library.byBase = map[string][]*types.Knowledge{
		"kb-2": {{ID: "set-1", Title: "Problem set 1", EnableStatus: "enabled"}},
	}

	design, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal:      "Diagonalise a matrix",
		Materials: &types.MasteryMaterials{KnowledgeBaseIDs: []string{"kb-1", "kb-2"}},
	})
	require.NoError(t, err, "one unreadable base does not discard the other")
	unreadable := types.MasterySource{
		Kind: types.MasterySourceKnowledgeBase, ID: "kb-1", Label: "Linear algebra notes",
		Unavailable: true, UnavailableReason: mastery.OutlineUnreadableReason,
	}
	require.Equal(t, []types.MasterySource{unreadable}, design.UnavailableSources)
	require.Equal(t, []types.MasterySource{unreadable,
		{Kind: types.MasterySourceKnowledgeBase, ID: "kb-2", Label: "Problem sets"},
	}, design.Sources)
	shown, told := f.model.requests[0].messages[1].Content, f.model.requests[0].messages[0].Content
	require.Contains(t, shown, `"documents":["Problem set 1"]`)
	require.Contains(t, shown, `"name":"Problem sets"`, "the route is named after what it is built from")
	require.NotContains(t, shown, "Linear algebra notes", "nothing of the base is handed to the route")
	require.NotContains(t, shown, `"documents":["Lecture 1"`)
	require.Contains(t, told, "These materials could not be read for this design, so the route cannot be built "+
		"from what they hold: Linear algebra notes. Do not describe or invent their contents.")
	require.Equal(t, &types.MasteryCoverage{
		Documents: 1, Reported: true,
		Missing: []types.MasteryMissingDocument{{Label: "Problem sets", Document: "Problem set 1"}},
	}, design.Coverage, "a base that could not be read has no files to account for")

	// What a status read says of it — to the tutor, and to the learner.
	outcome, err := f.service.Status(ctx, 7, design.ID, mastery.StatusOptions{Now: f.service.Now()})
	require.NoError(t, err)
	status := payloadOf(t, outcome, "mastery_status")
	require.Equal(t, []map[string]any{{
		"id": "kb-1", "kind": "knowledge_base", "label": "Linear algebra notes", "available": false,
		"unavailable_reason": mastery.OutlineUnreadableReason,
	}, {
		"id": "kb-2", "kind": "knowledge_base", "label": "Problem sets", "available": true,
	}}, status["sources"])

	// Retrieval answers again, and the route is designed again: nothing is
	// marked, in the design or in a status read.
	f.base.down = nil
	design, err = f.service.DesignPath(ctx, 7, "learner", "s1",
		types.MasteryDesignRequest{Instructions: "More practice"})
	require.NoError(t, err)
	require.Empty(t, design.UnavailableSources)
	require.False(t, design.Sources[0].Unavailable)
	outcome, err = f.service.Status(ctx, 7, design.ID, mastery.StatusOptions{Now: f.service.Now()})
	require.NoError(t, err)
	status = payloadOf(t, outcome, "mastery_status")
	require.Equal(t, []map[string]any{{
		"id": "kb-1", "kind": "knowledge_base", "label": "Linear algebra notes", "available": true,
	}, {
		"id": "kb-2", "kind": "knowledge_base", "label": "Problem sets", "available": true,
	}}, status["sources"])
}

// A base with nothing a route could be read off — no document, no passage, no
// concept page — is unavailable too: with nothing else bound there is no
// design; beside a file that said something, the route is read off the file.
// An upload that said nothing is as unreadable, and is not handed over by name.
func TestMasteryServiceDesignPathMarksWhatSaidNothing(t *testing.T) {
	f := newBuildFixture(t)
	ctx := englishContext()
	f.model.replies = []string{uploadedRoute}
	f.library.documents, f.base.results, f.wiki.graph = nil, nil, nil

	_, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(),
	})
	require.ErrorIs(t, err, interfaces.ErrMasterySourcesUnreadable)
	require.Empty(t, f.model.requests, "nothing is asked of a model with nothing to design from")

	design, err := f.service.DesignPath(ctx, 7, "learner", "s2", types.MasteryDesignRequest{
		Goal: "Master the notes",
		Materials: &types.MasteryMaterials{
			KnowledgeBaseIDs: []string{"kb-1"},
			Attachments:      []types.MasteryText{{Name: "notes.pdf", Content: "Eigenvalues"}, {Name: "empty.txt"}},
			Images:           []types.MasteryImage{{Name: "Scan", URL: "data:image/png;base64,AAAA"}},
		},
	})
	require.NoError(t, err)
	require.Equal(t, []types.MasterySource{
		{Kind: types.MasterySourceKnowledgeBase, ID: "kb-1", Label: "Linear algebra notes",
			Unavailable: true, UnavailableReason: mastery.OutlineUnretrievedReason},
		{Kind: types.MasterySourceAttachment, Label: "empty.txt",
			Unavailable: true, UnavailableReason: mastery.OutlineUnreadableReason},
		{Kind: types.MasterySourceImage, Label: "Scan",
			Unavailable: true, UnavailableReason: mastery.OutlineUnreadableReason},
	}, design.UnavailableSources)
	shown, told := f.model.requests[0].messages[1].Content, f.model.requests[0].messages[0].Content
	require.Contains(t, shown, `"documents":["notes.pdf"]`, "the file that said something is the material")
	require.NotContains(t, shown, "empty.txt", "one that said nothing is not handed over by name")
	require.Contains(t, told, "could not be read for this design, so the route cannot be built from what they "+
		"hold: Linear algebra notes; empty.txt; Scan.")
	require.Equal(t, &types.MasteryCoverage{
		Documents: 1, Reported: false, Missing: []types.MasteryMissingDocument{},
	}, design.Coverage)
}

// Documents named one by one whose base retrieval cannot answer are as
// unreadable: the route is not handed them by name alone, and with nothing
// else bound there is no design.
func TestMasteryServiceDesignPathMarksTheDocumentsItCouldNotRead(t *testing.T) {
	f := newBuildFixture(t)
	ctx := englishContext()
	f.model.replies = []string{uploadedRoute}
	f.library.named = []*types.Knowledge{
		{ID: "doc-1", Title: "Lecture 1", KnowledgeBaseID: "kb-1"},
		{ID: "doc-2", Title: "Lecture 2", KnowledgeBaseID: "kb-1"},
	}
	f.base.down = map[string]bool{"kb-1": true}
	named := &types.MasteryMaterials{KnowledgeIDs: []string{"doc-1", "doc-2"}}

	_, err := f.service.DesignPath(ctx, 7, "learner", "s1",
		types.MasteryDesignRequest{Goal: "Diagonalise a matrix", Materials: named})
	require.ErrorIs(t, err, interfaces.ErrMasterySourcesUnreadable)
	require.Empty(t, f.model.requests)

	design, err := f.service.DesignPath(ctx, 7, "learner", "s2", types.MasteryDesignRequest{
		Goal: "Master the notes",
		Materials: &types.MasteryMaterials{
			KnowledgeIDs: named.KnowledgeIDs,
			Attachments:  []types.MasteryText{{Name: "notes.pdf", Content: "Eigenvalues"}},
		},
	})
	require.NoError(t, err)
	require.Equal(t, []types.MasterySource{
		{Kind: types.MasterySourceKnowledge, ID: "doc-1", Label: "Lecture 1", KnowledgeBaseID: "kb-1",
			Unavailable: true, UnavailableReason: mastery.OutlineUnreadableReason},
		{Kind: types.MasterySourceKnowledge, ID: "doc-2", Label: "Lecture 2", KnowledgeBaseID: "kb-1",
			Unavailable: true, UnavailableReason: mastery.OutlineUnreadableReason},
	}, design.UnavailableSources)
	require.Contains(t, f.model.requests[0].messages[1].Content, `"documents":["notes.pdf"]`)
	require.NotContains(t, f.model.requests[0].messages[1].Content, "Lecture",
		"a document nothing was read of is not handed over by name")
}

// What the learner asks of a route's card for the files it left out is done
// before the tutor is asked anything, with the card's own names: the route is
// designed again with them in mind, on the same draft. A route being studied
// is not covered — its progress is kept.
func TestMasteryOpenTurnCoversTheFilesLeftOut(t *testing.T) {
	f := newBuildFixture(t)
	ctx := englishContext()
	f.model.replies = []string{lecturesRoute}
	design, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(),
	})
	require.NoError(t, err)
	require.Equal(t, []string{"Lecture 2"}, missingDocuments(design))
	cover := func(turn string, documents []string) *types.MasteryTurnOpening {
		t.Helper()
		opening, err := f.service.OpenTurn(ctx, 7, "s1", turn, nil, nil, types.MasteryModels{},
			&types.MasteryPathAction{Action: types.MasteryPathActionCover, PathID: design.ID, Documents: documents})
		require.NoError(t, err)
		return opening
	}

	// An action that names no file asks nothing.
	require.Empty(t, cover("turn-1", []string{" "}).Steps)

	f.model.replies = append(f.model.replies, coveringRoute)
	opening := cover("turn-2", []string{" Lecture 2 ", " "})
	call := theRuling(t, opening)
	require.Equal(t, mastery.CoverSeed, opening.Seed, "the tutor is told the card awaits confirmation")
	require.Equal(t, tools.ToolMasteryDesignPath, call.Name)
	require.Equal(t, map[string]any{"action": "cover", "must_cover": []string{"Lecture 2"}, "path_id": "path-1"},
		call.Args)
	require.True(t, call.Result.Success)
	card, ok := call.Result.Data[mastery.RouteCardKey].(*types.MasteryPathDesign)
	require.True(t, ok)
	require.Equal(t, design.ID, card.ID, "the same draft, its route replaced")
	require.Greater(t, card.Revision, design.Revision)
	require.Empty(t, missingDocuments(card), "the file left out has its region now")
	asked := f.model.requests[len(f.model.requests)-1].messages[1].Content
	require.Contains(t, asked, "- Lecture 2\n")
	require.NotContains(t, asked, "<previous_route>", "a cover is a fresh design, told what to place")

	_, err = f.service.ConfirmPath(ctx, 7, "learner", "s1")
	require.NoError(t, err)
	askedBefore := len(f.model.requests)
	call = theRuling(t, cover("turn-3", []string{"Lecture 2"}))
	require.False(t, call.Result.Success)
	require.Equal(t, mastery.RouteActionFailed,
		call.Result.Data[mastery.RouteFailureKey].(map[string]any)["reason"])
	require.Len(t, f.model.requests, askedBefore, "a route being studied is not designed again")
}
