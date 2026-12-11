package mastery

/*
Community detection and landmark selection over a wiki link graph: the
skeleton a mastery path outline is built from. Grouping the concept-page link
graph the way the graph view groups it gives candidate modules for free,
without a model.

Ported from this repository's frontend,
frontend/src/views/knowledge/wiki/wikiGraphLayout.ts (graphCommunities,
graphLandmarkTitle, selectGraphAnchors), so a path groups pages exactly the
way the graph view names their themes. The port follows the JavaScript
operation for operation, its number semantics included, because the same
graph has to partition the same way on both sides.
*/

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// GraphCommunities runs a deterministic multi-level Louvain over an
// undirected, unweighted graph and returns a community index per node.
// Neighbors must be passed in a stable order: ties are resolved by index.
func GraphCommunities(neighbors [][]int) []int {
	count := len(neighbors)
	membership := make([]int, count)
	// Level graph: weighted adjacency between super-nodes plus the weight of
	// edges already collapsed inside each super-node.
	weights := make([]map[int]float64, count)
	for i, list := range neighbors {
		weights[i] = map[int]float64{}
		for _, j := range list {
			weights[i][j]++
		}
		membership[i] = i
	}
	inner := make([]float64, count)
	for {
		size := len(weights)
		degree := make([]float64, size)
		total := 0.0
		for i, row := range weights {
			sum := 0.0
			for _, w := range row {
				sum += w
			}
			degree[i] = sum + 2*inner[i]
			total += degree[i]
		}
		if total == 0 {
			break
		}
		community := make([]int, size)
		for i := range community {
			community[i] = i
		}
		tot := append([]float64{}, degree...)
		movedAny := false
		for pass := 0; pass < 32; pass++ {
			moved := false
			for i := 0; i < size; i++ {
				own := community[i]
				links := map[int]float64{}
				for j, w := range weights[i] {
					links[community[j]] += w
				}
				tot[own] -= degree[i]
				best := own
				bestGain := links[own] - tot[own]*degree[i]/total
				for _, c := range sortedNumberKeys(links) {
					gain := links[c] - tot[c]*degree[i]/total
					if gain > bestGain+1e-9 {
						best = c
						bestGain = gain
					}
				}
				tot[best] += degree[i]
				if best != own {
					community[i] = best
					moved = true
					movedAny = true
				}
			}
			if !moved {
				break
			}
		}
		if !movedAny {
			break
		}
		renumber := map[int]int{}
		for _, c := range community {
			if _, seen := renumber[c]; !seen {
				renumber[c] = len(renumber)
			}
		}
		next := make([]map[int]float64, len(renumber))
		for i := range next {
			next[i] = map[int]float64{}
		}
		nextInner := make([]float64, len(renumber))
		for i := 0; i < size; i++ {
			ci := renumber[community[i]]
			nextInner[ci] += inner[i]
			for j, w := range weights[i] {
				cj := renumber[community[j]]
				// Each undirected edge appears in both rows; count it once
				// inside.
				if ci == cj {
					nextInner[ci] += w / 2
				} else {
					next[ci][cj] += w
				}
			}
		}
		for k := range membership {
			membership[k] = renumber[community[membership[k]]]
		}
		weights, inner = next, nextInner
		if len(renumber) == size {
			break
		}
	}
	return membership
}

func sortedNumberKeys(table map[int]float64) []int {
	keys := make([]int, 0, len(table))
	for key := range table {
		keys = append(keys, key)
	}
	sort.Ints(keys)
	return keys
}

// jsSpace is JavaScript's \s (and trim()) whitespace: WhiteSpace plus the
// line terminators, in the code point class a Go regexp accepts.
const jsSpace = `\t\n\x0b\x0c\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

var (
	summarySuffixPattern = regexp.MustCompile(`(?i)[` + jsSpace + `]*-[` + jsSpace + `]*Summary$`)
	fileSuffixPattern    = regexp.MustCompile(
		`(?i)\.(pdf|docx?|pptx?|xlsx?|csv|md|txt|html?|json|ya?ml|xml|png|jpe?g)$`)
	copyNumberSuffixPattern = regexp.MustCompile(`[` + jsSpace + `]*[(（][0-9]+[)）]$`)
	readableTitlePattern    = regexp.MustCompile(`(?i)[\x{4e00}-\x{9fff}]{2}|[a-z]{3}`)
	// nameStopperPattern is what a title comparison ignores: whitespace,
	// quotes, brackets and the middle dots.
	nameStopperPattern = regexp.MustCompile(
		`[` + jsSpace + `《》“”"'‘’（）()·・]`)
)

// isJSSpace reports whether r is in JavaScript's whitespace set.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x00a0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// GraphLandmarkTitle is a page's landmark caption: summary pages carry their
// source file name, and a "… - Summary", a file extension or a trailing copy
// number is noise.
func GraphLandmarkTitle(title string) string {
	name := summarySuffixPattern.ReplaceAllString(title, "")
	name = fileSuffixPattern.ReplaceAllString(name, "")
	name = copyNumberSuffixPattern.ReplaceAllString(name, "")
	name = strings.TrimFunc(name, isJSSpace)
	if name != "" {
		return name
	}
	return title
}

// GraphPage is what landmark selection reads from a page.
type GraphPage struct {
	PageType string
	Title    string
}

// anchorTypeQuality is how well a page type's title reads as the name of a
// region. A summary is named after its source file, which usually names the
// document well, so it only yields near-ties to entities and concepts. Index
// pages are navigation, and a poor name for a region even when they link to
// all of it.
var anchorTypeQuality = map[string]float64{
	"entity": 1.15, "concept": 1, "synthesis": 0.8, "comparison": 0.8, "summary": 0.9, "index": 0.2,
}

// GraphTheme is one community of a link graph.
type GraphTheme struct {
	// Slugs are the theme's pages, in the component's sorted order.
	Slugs []string
	// Ranked holds the same slugs, best landmark first: the page that lives
	// in the theme and is most linked inside it, weighing how well its title
	// reads as a name.
	Ranked []string
}

// graphIndex is a component once indexed: slugs sorted, neighbors as indices,
// and each page's quality as a name.
type graphIndex struct {
	order     []string
	neighbors [][]int
	quality   []float64
}

// indexGraph sorts the slugs the way JavaScript's default sort does (by UTF-16
// code unit) and maps adjacency onto indices. An adjacency list is a set on
// the JavaScript side, so repeats and self-links are dropped here.
func indexGraph(slugs []string, adjacency map[string][]string, pages map[string]GraphPage) graphIndex {
	unique := map[string]bool{}
	for _, slug := range slugs {
		unique[slug] = true
	}
	order := make([]string, 0, len(unique))
	for slug := range unique {
		order = append(order, slug)
	}
	sort.Slice(order, func(i, j int) bool { return utf16Less(order[i], order[j]) })
	index := make(map[string]int, len(order))
	for i, slug := range order {
		index[slug] = i
	}
	neighbors := make([][]int, len(order))
	for i, slug := range order {
		seen := map[int]bool{}
		list := []int{}
		for _, neighbor := range adjacency[slug] {
			j, linked := index[neighbor]
			if linked && neighbor != slug && !seen[j] {
				seen[j] = true
				list = append(list, j)
			}
		}
		sort.Ints(list)
		neighbors[i] = list
	}
	quality := make([]float64, len(order))
	for i, slug := range order {
		quality[i] = graphQuality(pages[slug])
	}
	return graphIndex{order: order, neighbors: neighbors, quality: quality}
}

// utf16Less orders strings by their UTF-16 code units, the order a
// JavaScript default sort produces.
func utf16Less(a, b string) bool {
	left, right := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(left) && i < len(right); i++ {
		if left[i] != right[i] {
			return left[i] < right[i]
		}
	}
	return len(left) < len(right)
}

func graphQuality(page GraphPage) float64 {
	title := GraphLandmarkTitle(page.Title)
	// An identifier such as an arXiv file name ("2412.18925v1") has no word
	// to read.
	readable := 0.3
	if readableTitlePattern.MatchString(title) {
		readable = 1
	}
	typeQuality, known := anchorTypeQuality[page.PageType]
	if !known {
		typeQuality = 1
	}
	lengthFactor := 1.0
	if len(utf16.Encode([]rune(title))) > 18 {
		lengthFactor = 0.6
	}
	return typeQuality * lengthFactor * readable
}

// graphTheme is the working form of a community while it is being named.
type graphTheme struct {
	members map[int]bool
	ranked  []int
}

func (t graphTheme) size() int { return len(t.ranked) }

// graphThemes splits the component into communities, largest first, and
// ranks each one's pages as its landmark: a theme is named by a page that
// lives in it, and links elsewhere still count for some prominence.
func graphThemes(graph graphIndex) []graphTheme {
	membership := GraphCommunities(graph.neighbors)
	groups := map[int][]int{}
	var order []int
	for i, community := range membership {
		if _, seen := groups[community]; !seen {
			order = append(order, community)
		}
		groups[community] = append(groups[community], i)
	}
	themes := make([]graphTheme, 0, len(order))
	for _, community := range order {
		group := groups[community]
		inside := map[int]bool{}
		for _, i := range group {
			inside[i] = true
		}
		score := func(i int) float64 {
			links := 0
			for _, j := range graph.neighbors[i] {
				if inside[j] {
					links++
				}
			}
			return (float64(links) + 0.5*float64(len(graph.neighbors[i])-links) + 1) * graph.quality[i]
		}
		ranked := append([]int{}, group...)
		sort.SliceStable(ranked, func(a, b int) bool {
			x, y := ranked[a], ranked[b]
			if sx, sy := score(x), score(y); sx != sy {
				return sx > sy
			}
			if dx, dy := len(graph.neighbors[x]), len(graph.neighbors[y]); dx != dy {
				return dx > dy
			}
			return x < y
		})
		themes = append(themes, graphTheme{members: inside, ranked: ranked})
	}
	sort.SliceStable(themes, func(a, b int) bool {
		if themes[a].size() != themes[b].size() {
			return themes[a].size() > themes[b].size()
		}
		return themes[a].ranked[0] < themes[b].ranked[0]
	})
	return themes
}

// GraphThemes groups a link graph the way the graph view does and returns its
// themes, largest first, each with its pages ranked best landmark first.
func GraphThemes(slugs []string, adjacency map[string][]string, pages map[string]GraphPage) []GraphTheme {
	graph := indexGraph(slugs, adjacency, pages)
	themes := graphThemes(graph)
	out := make([]GraphTheme, 0, len(themes))
	for _, theme := range themes {
		ranked := make([]string, 0, len(theme.ranked))
		for _, i := range theme.ranked {
			ranked = append(ranked, graph.order[i])
		}
		slugs := make([]string, 0, len(theme.ranked))
		for i, slug := range graph.order {
			if theme.members[i] {
				slugs = append(slugs, slug)
			}
		}
		out = append(out, GraphTheme{Slugs: slugs, Ranked: ranked})
	}
	return out
}

// SelectGraphAnchors names a connected component and its distinct themes.
// The first landmark is the component's most prominent readable page, even
// when it bridges every theme. Communities are the themes; each contributes
// at most one landmark. Themes mostly linked to an existing landmark, and
// pages that repeat one, get no extra name. Later picks favor larger themes
// far from earlier labels so names spread instead of stacking up. A component
// built from several documents also names the page most of them share.
func SelectGraphAnchors(slugs []string, adjacency map[string][]string, pages map[string]GraphPage) []string {
	if len(slugs) == 0 {
		return []string{}
	}
	graph := indexGraph(slugs, adjacency, pages)
	order, neighbors := graph.order, graph.neighbors
	themes := graphThemes(graph)

	best := func(group []int, score func(int) float64) int {
		top := group[0]
		for _, i := range group[1:] {
			a, b := score(i), score(top)
			if a > b+1e-9 || (math.Abs(a-b) <= 1e-9 && len(neighbors[i]) > len(neighbors[top])) {
				top = i
			}
		}
		return top
	}
	all := make([]int, len(order))
	for i := range all {
		all[i] = i
	}
	name := best(all, func(i int) float64 { return float64(len(neighbors[i])+1) * graph.quality[i] })
	home := -1
	for index, theme := range themes {
		if theme.members[name] {
			home = index
			break
		}
	}
	// Fragments of a theme are not themes of their own.
	minimum := math.Max(3, float64(themes[0].size())*0.3)
	var candidates []int
	for index, theme := range themes {
		if index != home && float64(theme.size()) >= minimum {
			candidates = append(candidates, index)
		}
	}
	// A second name for something already labeled: nearly the same
	// neighborhood (an author next to their paper) or a title that contains
	// the other ("北京市第三代社保卡" next to "第三代社保卡").
	closed := func(i int) map[int]bool {
		set := map[int]bool{i: true}
		for _, j := range neighbors[i] {
			set[j] = true
		}
		return set
	}
	normalized := func(i int) string {
		title := jsLowerCase(GraphLandmarkTitle(pages[order[i]].Title))
		return nameStopperPattern.ReplaceAllString(title, "")
	}
	redundant := func(i int, chosen []int) bool {
		for _, s := range chosen {
			a, b := closed(i), closed(s)
			shared := 0
			for x := range a {
				if b[x] {
					shared++
				}
			}
			if float64(shared)/float64(len(a)+len(b)-shared) >= 0.5 {
				return true
			}
			x, y := normalized(i), normalized(s)
			if x != "" && y != "" && (strings.Contains(x, y) || strings.Contains(y, x)) {
				return true
			}
		}
		return false
	}
	budget := 5
	switch size := len(order); {
	case size < 16:
		budget = 1
	case size < 50:
		budget = 2
	case size < 100:
		budget = 3
	case size < 200:
		budget = 4
	}
	bfs := func(start int) []float64 {
		distance := make([]float64, len(order))
		for i := range distance {
			distance[i] = math.Inf(1)
		}
		distance[start] = 0
		queue := []int{start}
		for head := 0; head < len(queue); head++ {
			for _, j := range neighbors[queue[head]] {
				if !math.IsInf(distance[j], 1) {
					continue
				}
				distance[j] = distance[queue[head]] + 1
				queue = append(queue, j)
			}
		}
		return distance
	}
	// Labels count as fully separated once they are a fair share of the
	// component's diameter apart; closer than that, a larger theme still wins.
	nearest := bfs(name)
	far := name
	for i, d := range nearest {
		if !math.IsInf(d, 1) && d > nearest[far] {
			far = i
		}
	}
	diameter := math.Inf(-1)
	for _, d := range bfs(far) {
		if !math.IsInf(d, 1) && d > diameter {
			diameter = d
		}
	}
	reach := math.Max(2, diameter/float64(budget))
	selected := []int{name}
	for len(selected) < budget && len(candidates) > 0 {
		pick, pickLabel, bestScore := -1, -1, -1.0
		var kept []int
		for _, index := range candidates {
			theme := themes[index]
			// Most of the theme already hangs off an existing label (one
			// document around its subject): another name would only be a
			// detail page.
			covered := false
			for _, s := range selected {
				linked := 0
				for _, j := range neighbors[s] {
					if theme.members[j] {
						linked++
					}
				}
				if linked*2 >= theme.size() {
					covered = true
					break
				}
			}
			label := -1
			if !covered {
				for _, i := range theme.ranked {
					if !redundant(i, selected) {
						label = i
						break
					}
				}
			}
			if label == -1 {
				continue
			}
			kept = append(kept, index)
			score := math.Sqrt(float64(theme.size())) * math.Min(nearest[label], reach) / reach
			if score > bestScore+1e-9 || (math.Abs(score-bestScore) <= 1e-9 && pick != -1 &&
				nearest[label] > nearest[pickLabel]) {
				pick, pickLabel, bestScore = index, label, score
			}
		}
		candidates = kept
		if pick == -1 {
			break
		}
		for i, index := range candidates {
			if index == pick {
				candidates = append(candidates[:i], candidates[i+1:]...)
				break
			}
		}
		selected = append(selected, pickLabel)
		for i, d := range bfs(pickLabel) {
			nearest[i] = math.Min(nearest[i], d)
		}
	}

	// Themes mostly follow documents, so their names say which documents are
	// here but not why they belong together. A page shared by most of them
	// says that; it is added unless a label already is one.
	documents := map[int]bool{}
	for i, slug := range order {
		if pages[slug].PageType == "summary" {
			documents[i] = true
		}
	}
	if len(documents) >= 2 {
		spans := func(i int) int {
			if documents[i] {
				return 0
			}
			count := 0
			for _, j := range neighbors[i] {
				if documents[j] {
					count++
				}
			}
			return count
		}
		needed := int(math.Max(2, math.Ceil(float64(len(documents))*2/3)))
		named := false
		for _, s := range selected {
			if spans(s) >= needed {
				named = true
				break
			}
		}
		if !named {
			weakest := len(neighbors[selected[0]])
			for _, s := range selected {
				if len(neighbors[s]) < weakest {
					weakest = len(neighbors[s])
				}
			}
			prominence := func(i int) float64 { return float64(len(neighbors[i])+1) * graph.quality[i] }
			bridge := -1
			for i := range order {
				if spans(i) < needed || float64(len(neighbors[i])) < float64(weakest)*0.6 ||
					redundant(i, selected) {
					continue
				}
				if bridge == -1 || spans(i) > spans(bridge) ||
					(spans(i) == spans(bridge) && prominence(i) > prominence(bridge)+1e-9) {
					bridge = i
				}
			}
			if bridge != -1 {
				selected = append(selected, bridge)
			}
		}
	}
	out := make([]string, 0, len(selected))
	for _, i := range selected {
		out = append(out, order[i])
	}
	return out
}

// jsLowerCase is JavaScript's toLowerCase: the Unicode lowercase mapping with
// its unconditional specials, and no final-sigma rule — a capital sigma lowers
// to σ wherever it stands.
func jsLowerCase(text string) string {
	return cases.Lower(language.Und).String(strings.ReplaceAll(text, "Σ", "σ"))
}
