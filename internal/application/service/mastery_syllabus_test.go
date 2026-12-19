package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// syllabusReply is a syllabus distilled off the web for a goal.
const syllabusReply = `{"core":["Eigenvalues and eigenvectors","Diagonalisation"],"general":["Vector spaces","Linear maps"],` +
	`"edge":["Derivatives"]}`

// weighReply is what the pages of the algebra material weigh against it: the
// way to the eigenvalues at the core, the rest of the wiki at its edge.
const weighReply = `{"weights":{"algebra-4":1,"algebra-1":0.9,"algebra-2":0.6,"algebra-0":0.6,` +
	`"calculus-0":0,"calculus-1":0.1,"calculus-2":0.2}}`

// shownSlug is a page as a weighing's prompt shows it.
var shownSlug = regexp.MustCompile(`"slug":"([^"]+)"`)

// weightsOf weighs every page a weighing's prompt showed alike: weights that
// turn no order, where what was asked — not what they say — is what a test
// reads.
func weightsOf(prompt string) string {
	weights := []string{}
	for _, shown := range shownSlug.FindAllStringSubmatch(prompt, -1) {
		weights = append(weights, fmt.Sprintf(`"%s":0.5`, shown[1]))
	}
	return `{"weights":{` + strings.Join(weights, ",") + `}}`
}

// fakeSyllabusSearch is a design's web search: it finds one page for whatever
// is asked — or fails, or finds nothing — and keeps what it was asked.
type fakeSyllabusSearch struct {
	mu       sync.Mutex
	queries  []string
	failure  error
	findless bool
}

func (s *fakeSyllabusSearch) ask(_ context.Context, query string, _ int) ([]*types.WebSearchResult, error) {
	s.mu.Lock()
	s.queries = append(s.queries, query)
	s.mu.Unlock()
	if s.failure != nil {
		return nil, s.failure
	}
	if s.findless {
		return nil, nil
	}
	return []*types.WebSearchResult{
		{Title: "Linear algebra: a study route", Snippet: "Core: eigenvalues, diagonalisation"},
	}, nil
}

// asked is what the search was asked, sorted.
func (s *fakeSyllabusSearch) asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	queries := append([]string{}, s.queries...)
	sort.Strings(queries)
	return queries
}

// syllabusModel has the fixture's model answer a design by what it is asked:
// the pages the goal is met by (the first ten of a line material), the syllabus
// distilled off the findings, the weights of the pages shown, and the route's
// name.
func syllabusModel(f *buildFixture) {
	f.model.answer = func(prompt string) string {
		switch {
		case strings.Contains(prompt, "<findings>"):
			return syllabusReply
		case strings.Contains(prompt, `{"weights"`):
			return weightsOf(prompt)
		case strings.Contains(prompt, "<route>"):
			return `{"name":"The route","description":"Where it goes."}`
		default:
			return openingTargets()
		}
	}
}

// algebraSyllabusModel is syllabusModel on the algebra material, whose goal is
// met by the eigenvalues and whose pages weigh as weighReply says.
func algebraSyllabusModel(f *buildFixture) {
	syllabusModel(f)
	answer := f.model.answer
	f.model.answer = func(prompt string) string {
		switch {
		case strings.Contains(prompt, `{"weights"`):
			return weighReply
		case strings.Contains(prompt, "<findings>"), strings.Contains(prompt, "<route>"):
			return answer(prompt)
		default:
			return chosenTargets
		}
	}
}

// syllabusAsks is how many of the model's requests distilled a syllabus, and
// how many weighed pages.
func syllabusAsks(f *buildFixture) (syllabus, weighing int) {
	for _, prompt := range promptOf(f) {
		switch {
		case strings.Contains(prompt, "<findings>"):
			syllabus++
		case strings.Contains(prompt, `{"weights"`):
			weighing++
		}
	}
	return syllabus, weighing
}

// promptOf is the first message of each of the model's requests.
func promptOf(f *buildFixture) []string {
	prompts := []string{}
	for _, request := range f.model.requests {
		prompts = append(prompts, request.messages[0].Content)
	}
	return prompts
}

// Where the turn's web search is on, the first design for a goal looks its
// syllabus up once — three searches, distilled by the model — weighs the pages
// against it, and the route is cut by the weights. What was looked up is kept:
// the route that goes on from the first reads it, and so does a design made
// with the search off, with nothing looked up and nothing weighed again.
func TestMasteryServiceDesignPathWeighsTheRouteAgainstASyllabus(t *testing.T) {
	f := newBuildFixture(t)
	f.withLearning(lineLearning(60))
	syllabusModel(f)
	ctx := englishContext()
	search := &fakeSyllabusSearch{}
	models := types.MasteryModels{Search: search.ask}

	first, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "the whole book", Materials: theBase(), Models: models,
	})
	require.NoError(t, err)
	require.Equal(t, 60, first.Learning.Weighed, "every page that can be learned was weighed")
	require.Len(t, f.model.requests, 4, "the pages, the syllabus, the weights, the name")
	syllabus, weighing := syllabusAsks(f)
	require.Equal(t, 1, syllabus, "the syllabus is distilled once")
	require.Equal(t, 1, weighing, "and the pages weighed once")
	require.Equal(t, []string{"the whole book study roadmap key topics", "the whole book syllabus exam outline",
		"the whole book 学习路线 考纲"}, search.asked())
	for _, shown := range []string{"Linear algebra: a study route", "<goal>the whole book</goal>"} {
		require.Contains(t, f.model.requests[1].messages[0].Content, shown, "the syllabus is distilled off what was found")
	}
	weighed := f.model.requests[2].messages[0].Content
	require.Contains(t, weighed, `"slug":"p000"`, "the pages are weighed by slug")
	require.Contains(t, weighed, "Eigenvalues and eigenvectors", "against the syllabus")

	// The route that goes on from the first is cut by the same weights, without
	// a search, and with no call of the model but for its name.
	second, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Continue: true, Models: models})
	require.NoError(t, err)
	require.Equal(t, lineSlugs(20, 20), taughtPages(second))
	require.Equal(t, 40, second.Learning.Weighed, "what is left to learn is weighed by what was kept")
	require.Len(t, search.asked(), 3, "nothing is looked up again")
	syllabus, weighing = syllabusAsks(f)
	require.Equal(t, 1, syllabus)
	require.Equal(t, 1, weighing)
	require.Len(t, f.model.requests, 5, "only the route's name is asked")

	// With the search off, what was kept still weighs: a design from the start
	// is cut by it, looking nothing up.
	third, err := f.service.DesignPath(ctx, 7, "learner", "s2", types.MasteryDesignRequest{
		Goal: "the whole book", Materials: theBase(),
	})
	require.NoError(t, err)
	require.Equal(t, 60, third.Learning.Weighed)
	require.Equal(t, taughtPages(first), taughtPages(third), "cut by the same weights")
	require.Len(t, search.asked(), 3, "the search is off: nothing is looked up")
	syllabus, weighing = syllabusAsks(f)
	require.Equal(t, 1, syllabus)
	require.Equal(t, 1, weighing)

	// Another goal is another syllabus: looked up for its own part, and by the
	// search where it is on.
	f.model.answer = func(prompt string) string {
		if strings.Contains(prompt, `{"weights"`) {
			return weightsOf(prompt)
		}
		if !strings.Contains(prompt, "<findings>") && !strings.Contains(prompt, "<route>") {
			return `{"targets":["p000","p001","p002","p003","p004"]}`
		}
		return syllabusModelReply(prompt)
	}
	_, err = f.service.DesignPath(ctx, 7, "learner", "s3", types.MasteryDesignRequest{
		Goal: "the opening pages", Materials: theBase(), Models: models,
	})
	require.NoError(t, err)
	require.Len(t, search.asked(), 6, "another goal has its syllabus looked up")
	syllabus, weighing = syllabusAsks(f)
	require.Equal(t, 2, syllabus)
	require.Equal(t, 2, weighing)
}

// A goal worded another way, but met by the same pages, is the goal whose
// syllabus was looked up: the tutor words a goal anew for each conversation,
// and nothing is looked up or weighed again for it. A goal met by other pages
// is looked up for its own part — and known by those pages from then on.
func TestMasteryServiceDesignPathKnowsAGoalByThePagesItIsMetBy(t *testing.T) {
	f := newBuildFixture(t)
	f.withLearning(lineLearning(60))
	syllabusModel(f)
	ctx := englishContext()
	search := &fakeSyllabusSearch{}
	models := types.MasteryModels{Search: search.ask}
	asAsked := f.model.answer
	design := func(session, goal string, answer func(string) string) *types.MasteryPathDesign {
		f.model.answer = answer
		design, err := f.service.DesignPath(ctx, 7, "learner", session, types.MasteryDesignRequest{
			Goal: goal, Materials: theBase(), Models: models,
		})
		require.NoError(t, err)
		return design
	}

	design("s1", "the whole book", asAsked)
	require.Len(t, search.asked(), 3)

	design("s2", " The  whole BOOK, please — design me a route ", asAsked)
	require.Len(t, search.asked(), 3, "another wording of the goal is looked up again")
	syllabus, weighing := syllabusAsks(f)
	require.Equal(t, 1, syllabus)
	require.Equal(t, 1, weighing)

	closing := func(prompt string) string {
		if !strings.Contains(prompt, "<findings>") && !strings.Contains(prompt, "<route>") &&
			!strings.Contains(prompt, `{"weights"`) {
			return `{"targets":["p040","p041","p042"]}`
		}
		return asAsked(prompt)
	}
	design("s3", "the last pages", closing)
	require.Len(t, search.asked(), 6, "a goal met by other pages is looked up for its own part")
	syllabus, weighing = syllabusAsks(f)
	require.Equal(t, 2, syllabus)
	require.Equal(t, 2, weighing)

	design("s4", "the closing pages", closing)
	require.Len(t, search.asked(), 6, "known by the pages it is met by")
	syllabus, _ = syllabusAsks(f)
	require.Equal(t, 2, syllabus)
}

// syllabusModelReply is what syllabusModel says of a syllabus or a name.
func syllabusModelReply(prompt string) string {
	if strings.Contains(prompt, "<findings>") {
		return syllabusReply
	}
	return `{"name":"The route","description":"Where it goes."}`
}

// A page the wiki gained since the goal's syllabus was looked up is the only
// one put to the model again, weighed against the syllabus kept.
func TestMasteryServiceDesignPathWeighsOnlyThePagesNotWeighedYet(t *testing.T) {
	f := newBuildFixture(t)
	learning := f.withLearning(algebraGraph())
	learning.found = []string{"algebra-4"}
	algebraSyllabusModel(f)
	ctx := englishContext()
	search := &fakeSyllabusSearch{}
	models := types.MasteryModels{Search: search.ask}
	_, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(), Models: models,
	})
	require.NoError(t, err)
	require.Len(t, f.model.requests, 4)

	learning.graph.Pages = append(learning.graph.Pages, &mastery.LearningPage{
		Slug: "algebra-5", Title: "Jordan form", Order: 8, Version: 1, Teachable: true,
		Ideas: []mastery.LearningIdea{{ID: "k1", Name: "Generalised eigenvectors", Type: mastery.KnowledgeConcept}},
	})
	// What the new page weighs is the model's to say of it; the prompt is what
	// the test reads.
	answer := f.model.answer
	f.model.answer = func(prompt string) string {
		if strings.Contains(prompt, `{"weights"`) {
			return weightsOf(prompt)
		}
		return answer(prompt)
	}
	design, err := f.service.DesignPath(ctx, 7, "learner", "s2", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(), Models: models,
	})
	require.NoError(t, err)
	require.Equal(t, 8, design.Learning.Weighed, "the pages weighed before, and the new one")
	syllabus, weighing := syllabusAsks(f)
	require.Equal(t, 1, syllabus, "the syllabus kept is the one weighed by")
	require.Equal(t, 2, weighing, "the new page is weighed")
	last := promptOf(f)[5]
	require.Contains(t, last, `"slug":"algebra-5"`)
	require.Equal(t, 1, strings.Count(last, `"slug":"`), "and only the new page is put to the model: %s", last)
	require.Len(t, search.asked(), 3, "nothing is looked up again")

	// Where the model says nothing of a page newer still, the pages weighed
	// before still weigh, and the new one is put to the model again by the next
	// design.
	algebraSyllabusModel(f)
	learning.graph.Pages = append(learning.graph.Pages, &mastery.LearningPage{
		Slug: "algebra-6", Title: "Spectral theorem", Order: 9, Version: 1, Teachable: true,
		Ideas: []mastery.LearningIdea{{ID: "k1", Name: "Orthogonal diagonalisation", Type: mastery.KnowledgeConcept}},
	})
	design, err = f.service.DesignPath(ctx, 7, "learner", "s3", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(), Models: models,
	})
	require.NoError(t, err)
	require.Equal(t, 8, design.Learning.Weighed, "weighed by what was kept")
	_, weighing = syllabusAsks(f)
	require.Equal(t, 3, weighing)
}

// Where nothing comes of looking up — the search fails, finds nothing, or no
// syllabus can be read off what it found — the route is cut by the graph alone,
// as it would have been with the search off, and nothing is kept: the next
// design looks the syllabus up again.
func TestMasteryServiceDesignPathWeighsNothingWhereLookingUpFails(t *testing.T) {
	for name, fail := range map[string]func(*fakeSyllabusSearch, *buildFixture){
		"the search fails": func(search *fakeSyllabusSearch, _ *buildFixture) {
			search.failure = errors.New("the provider is down")
		},
		"nothing is found": func(search *fakeSyllabusSearch, _ *buildFixture) { search.findless = true },
		"no syllabus is read": func(_ *fakeSyllabusSearch, f *buildFixture) {
			algebraSyllabusModel(f)
			answer := f.model.answer
			f.model.answer = func(prompt string) string {
				if strings.Contains(prompt, "<findings>") {
					return `{"core":[],"general":[],"edge":[]}`
				}
				return answer(prompt)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			plain := newBuildFixture(t)
			learning := plain.withLearning(algebraGraph())
			learning.found = []string{"algebra-4"}
			plain.model.replies = []string{chosenTargets, algebraNaming}
			want, err := plain.service.DesignPath(englishContext(), 7, "learner", "s1", types.MasteryDesignRequest{
				Goal: "Diagonalise a matrix", Materials: theBase(),
			})
			require.NoError(t, err)

			f := newBuildFixture(t)
			learning = f.withLearning(algebraGraph())
			learning.found = []string{"algebra-4"}
			search := &fakeSyllabusSearch{}
			if f.model.answer == nil {
				algebraSyllabusModel(f)
			}
			fail(search, f)
			design, err := f.service.DesignPath(englishContext(), 7, "learner", "s1", types.MasteryDesignRequest{
				Goal: "Diagonalise a matrix", Materials: theBase(), Models: types.MasteryModels{Search: search.ask},
			})
			require.NoError(t, err, "a route is designed all the same")
			require.Equal(t, 0, design.Learning.Weighed)
			require.Equal(t, modulePages(want.Modules), modulePages(design.Modules), "cut by the graph alone")
			if syllabus, _ := syllabusAsks(f); name != "no syllabus is read" {
				require.Equal(t, 0, syllabus, "the findings are not put to the model")
			}
			_, weighing := syllabusAsks(f)
			require.Equal(t, 0, weighing, "nothing is weighed")

			// Nothing was kept: with the web answering, the syllabus is looked up
			// again and the pages weighed.
			f.model.answer = nil
			algebraSyllabusModel(f)
			search.failure, search.findless = nil, false
			before, _ := syllabusAsks(f)
			_, err = f.service.DesignPath(englishContext(), 7, "learner", "s2", types.MasteryDesignRequest{
				Goal: "Diagonalise a matrix", Materials: theBase(), Models: types.MasteryModels{Search: search.ask},
			})
			require.NoError(t, err)
			syllabus, weighing := syllabusAsks(f)
			require.Equal(t, before+1, syllabus, "the syllabus is looked up again")
			require.Equal(t, 1, weighing, "and the pages weighed")
		})
	}
}
