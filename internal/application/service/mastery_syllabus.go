package service

// The pages of a route are weighed against the syllabus of its goal where the
// learner's web search is on. What the web says of the goal — its study
// routes, syllabuses and exam outlines — is distilled once into a syllabus, the
// pages the goal turns on are weighed against it by the model, and both are
// kept in this process for a month, per tenant, knowledge base and goal: the
// routes designed on from the first one, and the ones changed in place, are cut
// by the same weights, and only a page not weighed yet is put to the model
// again. Where the search is off nothing is looked up — what was looked up
// before still weighs — and where looking up fails the route is cut by the
// graph alone, as it was before there were syllabuses.

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// masterySyllabusPurpose and masteryWeighPurpose name the calls where model
	// usage is recorded: a syllabus distilled, and pages weighed against one.
	masterySyllabusPurpose = "mastery_syllabus"
	masteryWeighPurpose    = "mastery_weigh"
	// masterySyllabusResults is how many results each of the searches for a
	// syllabus takes.
	masterySyllabusResults = 6
	// masterySyllabusFor is how long what was looked up stands; after it, the
	// next design with the search on looks the syllabus up again.
	masterySyllabusFor = 30 * 24 * time.Hour
	// masterySyllabusBudget bounds the looking-up and the weighing of one
	// design in all, that a slow provider holds no route back for good.
	masterySyllabusBudget = 3 * time.Minute
)

// masteryPurposeAsk is how a design's model is asked for one reply, recorded
// under the purpose named (see masteryAsk).
type masteryPurposeAsk func(ctx context.Context, purpose, prompt string) (string, error)

// masteryAsk is how the replies that plan a route are asked of the model that
// designs routes — as the agent set its calls, else as shipped: which pages the
// goal is met by, the route's name, and, where the search is on, the syllabus
// of the goal and the weights of the pages against it.
func masteryAsk(model chat.Chat, models types.MasteryModels) masteryPurposeAsk {
	call := models.OutlineCall(masteryOutlineCall)
	return func(ctx context.Context, purpose, prompt string) (string, error) {
		return completeJSON(ctx, model, purpose, call, []chat.Message{{Role: "user", Content: prompt}})
	}
}

// syllabusKept is what was looked up and weighed for the pages of one
// knowledge base for one goal. The designs for that goal take turns at it: the
// first looks it up, and the rest read what it kept.
type syllabusKept struct {
	lock     sync.Mutex
	syllabus mastery.Syllabus
	weights  map[string]float64
	at       time.Time
}

// syllabusCache keeps what was looked up, per tenant and knowledge base, under
// each goal's two keys (see syllabusGoalKey and syllabusTargetsKey), which lead
// to one entry; an entry is made the first time one is asked for.
type syllabusCache struct {
	mu      sync.Mutex
	entries map[string]*syllabusKept
}

// kept is what is kept for a goal — under the goal's own key, else, where
// nothing is, under the key of the pages the goal is met by: another wording of
// it, looked up before — and is to be kept under both from now on. The designs
// for one goal take turns at what they get here.
func (c *syllabusCache) kept(byGoal, byTargets string) *syllabusKept {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*syllabusKept{}
	}
	kept := c.entries[byGoal]
	if kept == nil && byTargets != "" {
		kept = c.entries[byTargets]
	}
	if kept == nil {
		kept = &syllabusKept{}
	}
	c.entries[byGoal] = kept
	if byTargets != "" {
		c.entries[byTargets] = kept
	}
	return kept
}

// syllabusGoalKey is what a goal is kept under in a knowledge base: by its own
// words, read alike whatever their case or spacing. The tutor words a goal
// anew for each conversation, so this alone does not know a goal met before.
func syllabusGoalKey(scope, goal string) string {
	goal = strings.ToLower(strings.Join(strings.Fields(goal), " "))
	return scope + ":g:" + syllabusDigest(goal)
}

// syllabusTargetsKey is what a goal is kept under by the pages it is met by:
// the same pages met, in the same knowledge base, are the same goal to weigh
// for, however worded. Empty where no page is named.
func syllabusTargetsKey(scope string, targets []string) string {
	if len(targets) == 0 {
		return ""
	}
	named := append([]string{}, targets...)
	sort.Strings(named)
	return scope + ":t:" + syllabusDigest(strings.Join(named, "\x00"))
}

// syllabusDigest is text as a key's short stand-in.
func syllabusDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return fmt.Sprintf("%x", sum[:8])
}

// syllabusWeigher is how a route cut from a knowledge base's learning graph has
// its pages weighed against the syllabus of its goal (mastery.GraphPlanRequest.
// Weigh): the pages the goal is met by and the scope are named by slug, and the
// weights come back by slug — nil, with no error, where there is no syllabus to
// weigh by. pages are the graph's pages by slug; ask the design's model; search
// the run's web search, nil where it is off. What fails is logged and weighs
// nothing.
func (s *masteryService) syllabusWeigher(ctx context.Context, base *types.KnowledgeBase, goal, language string,
	pages map[string]*mastery.LearningPage, ask masteryPurposeAsk, search types.MasterySearch,
) func(targets, scope []string) map[string]float64 {
	if s.syllabi == nil || base == nil || ask == nil {
		return nil
	}
	of := fmt.Sprintf("%d:%s", base.TenantID, base.ID)
	byGoal := syllabusGoalKey(of, goal)
	return func(targets, scope []string) map[string]float64 {
		kept := s.syllabi.kept(byGoal, syllabusTargetsKey(of, targets))
		shown := make([]mastery.TriagePage, 0, len(scope))
		for _, slug := range scope {
			if page := pages[slug]; page != nil {
				shown = append(shown, mastery.TriagePage{Slug: page.Slug, Title: page.Title, Summary: page.Summary})
			}
		}
		weights, err := kept.weigh(ctx, s.wall(), language, goal, shown, ask, search)
		if err != nil {
			logger.Warnf(ctx, "[Mastery] the pages of knowledge base %s were not weighed against a syllabus, "+
				"so the route is cut by the graph alone: %v", base.ID, err)
			return nil
		}
		return weights
	}
}

// weigh is the weights of pages — of one knowledge base, for one goal — against
// its syllabus, as kept from the designs before. Where nothing is kept, or what
// is has stood its month, the syllabus is looked up now and the pages weighed,
// the searches run at once; where it is kept, only the pages not weighed yet —
// a document added since — are put to the model again, and should that come to
// nothing, by what was kept. With the search off nothing is looked up: what is
// kept weighs as it is, and the rest has no weight. An error only where a
// syllabus was to be looked up and nothing came of it; then nothing is kept.
func (k *syllabusKept) weigh(ctx context.Context, now time.Time, language, goal string, pages []mastery.TriagePage,
	ask masteryPurposeAsk, search types.MasterySearch,
) (map[string]float64, error) {
	k.lock.Lock()
	defer k.lock.Unlock()
	if search != nil && (k.syllabus.Topics() == 0 || now.Sub(k.at) > masterySyllabusFor) {
		if err := k.lookUp(ctx, now, language, goal, pages, ask, search); err != nil {
			return nil, err
		}
	} else if missing := unweighed(pages, k.weights); len(missing) > 0 && search != nil {
		if weighed, err := weighPagesAgainst(ctx, language, goal, k.syllabus, missing, ask); err == nil {
			for slug, weight := range weighed {
				k.weights[slug] = weight
			}
		} else {
			// The pages weighed before still weigh; the new ones wait for the
			// next design.
			logger.Warnf(ctx, "[Mastery] %d new pages were not weighed against the syllabus kept: %v", len(missing), err)
		}
	}
	weights := map[string]float64{}
	for _, page := range pages {
		if weight, kept := k.weights[page.Slug]; kept {
			weights[page.Slug] = weight
		}
	}
	return weights, nil
}

// lookUp is a goal's syllabus read off the web and its pages weighed, and both
// kept as of now. A search that fails is one fewer finding; nothing found, a
// syllabus that cannot be read, or a weighing that comes to nothing, is an
// error.
func (k *syllabusKept) lookUp(ctx context.Context, now time.Time, language, goal string, pages []mastery.TriagePage,
	ask masteryPurposeAsk, search types.MasterySearch,
) error {
	ctx, cancel := context.WithTimeout(ctx, masterySyllabusBudget)
	defer cancel()
	queries := mastery.SyllabusQueries(language, goal)
	if len(queries) == 0 {
		return errors.New("the goal says nothing to look up")
	}
	found := make([][]mastery.SyllabusResult, len(queries))
	failed := make([]error, len(queries))
	var waiting sync.WaitGroup
	for index, query := range queries {
		waiting.Add(1)
		go func(index int, query string) {
			defer waiting.Done()
			results, err := search(ctx, query, masterySyllabusResults)
			if err != nil {
				failed[index] = err
				return
			}
			for _, result := range results {
				if result != nil {
					found[index] = append(found[index], mastery.SyllabusResult{Title: result.Title, Snippet: result.Snippet})
				}
			}
		}(index, query)
	}
	waiting.Wait()
	findings := []mastery.SyllabusFinding{}
	for _, results := range found {
		findings = append(findings, mastery.SyllabusFindings(results)...)
	}
	if len(findings) == 0 {
		if failed[0] != nil {
			return fmt.Errorf("nothing was found on the web: %w", failed[0])
		}
		return errors.New("nothing was found on the web")
	}
	reply, err := ask(ctx, masterySyllabusPurpose, mastery.SyllabusPrompt(language, goal, findings))
	if err != nil {
		return err
	}
	syllabus := mastery.ReadSyllabus(reply)
	if syllabus.Topics() == 0 {
		return errors.New("no syllabus could be read off what was found")
	}
	weights, err := weighPagesAgainst(ctx, language, goal, syllabus, pages, ask)
	if err != nil {
		return err
	}
	k.syllabus, k.weights, k.at = syllabus, weights, now
	return nil
}

// weighPagesAgainst is pages weighed against a syllabus by the model, a batch
// of mastery.SyllabusWeighPages at a time, all asked at once. A batch the model
// fails on weighs nothing — its pages are asked again by the next design — and
// only where every batch does is it an error.
func weighPagesAgainst(ctx context.Context, language, goal string, syllabus mastery.Syllabus,
	pages []mastery.TriagePage, ask masteryPurposeAsk,
) (map[string]float64, error) {
	if len(pages) == 0 {
		return map[string]float64{}, nil
	}
	known := map[string]bool{}
	for _, page := range pages {
		known[page.Slug] = true
	}
	batches := [][]mastery.TriagePage{}
	for start := 0; start < len(pages); start += mastery.SyllabusWeighPages {
		batches = append(batches, pages[start:min(start+mastery.SyllabusWeighPages, len(pages))])
	}
	replies := make([]map[string]float64, len(batches))
	failed := make([]error, len(batches))
	var waiting sync.WaitGroup
	for index, batch := range batches {
		waiting.Add(1)
		go func(index int, batch []mastery.TriagePage) {
			defer waiting.Done()
			reply, err := ask(ctx, masteryWeighPurpose, mastery.WeighPrompt(language, goal, syllabus, batch))
			if err != nil {
				failed[index] = err
				return
			}
			replies[index] = mastery.ReadWeights(reply, known)
		}(index, batch)
	}
	waiting.Wait()
	weights := map[string]float64{}
	for index, reply := range replies {
		if reply == nil {
			if failed[index] != nil {
				logger.Warnf(ctx, "[Mastery] %d pages were not weighed against the syllabus: %v", len(batches[index]), failed[index])
			}
			continue
		}
		for slug, weight := range reply {
			weights[slug] = weight
		}
	}
	if len(weights) == 0 {
		if failed[0] != nil {
			return nil, fmt.Errorf("the pages were not weighed: %w", failed[0])
		}
		return nil, errors.New("the pages were not weighed")
	}
	return weights, nil
}

// unweighed is the pages that have no weight kept.
func unweighed(pages []mastery.TriagePage, weights map[string]float64) []mastery.TriagePage {
	missing := []mastery.TriagePage{}
	for _, page := range pages {
		if _, kept := weights[page.Slug]; !kept {
			missing = append(missing, page)
		}
	}
	return missing
}
