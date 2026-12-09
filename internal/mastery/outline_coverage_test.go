package mastery

// What a route left out of the learner's documents, read off the materials
// its regions say they are built from — DeepTutor's coverage report — and
// what a design is told about the documents to place and the material it
// could not read.

import (
	"fmt"
	"strings"
	"testing"
)

// Matching is on the names the model was handed, in both directions and
// without regard to case; anything that is not a list of names is nothing.
func TestOutlineCoverageReadsTheModulesMaterials(t *testing.T) {
	sources := []OutlineSource{
		{Label: "Linear algebra", Documents: []string{"slides/lecture03.pdf", "Notes.pdf"}},
		{Label: "homework.docx", Documents: []string{"homework.docx"}},
	}
	modules := []any{
		map[string]any{"name": "A", "materials": []any{"Lecture03.PDF", "  ", nil, "notes.pdf"}},
		map[string]any{"name": "B", "materials": "notes.pdf"},
		"not a module",
		map[string]any{"name": "C", "materials": map[string]any{"x": "Notes.pdf"}},
	}
	if got, want := fmt.Sprint(CoveredDocuments(modules)), "[Lecture03.PDF notes.pdf]"; got != want {
		t.Errorf("covered %s, want %s", got, want)
	}
	report := OutlineCoverageReport(sources, modules)
	want := OutlineCoverage{
		Documents: 3, Covered: 2, Reported: true,
		Missing: []OutlineMissingDocument{{Label: "homework.docx", Document: "homework.docx"}},
	}
	if fmt.Sprint(report) != fmt.Sprint(want) {
		t.Errorf("report %+v, want %+v", report, want)
	}

	// A model that named no material at all reported nothing: every document
	// is counted, and none is called missed.
	silent := OutlineCoverageReport(sources, []any{map[string]any{"name": "A"}, "not a module"})
	if silent.Documents != 3 || silent.Covered != 0 || silent.Reported || len(silent.Missing) != 0 ||
		silent.Missing == nil {
		t.Errorf("a route that did not say: %+v", silent)
	}
	// With no document handed, the route still said what it is built from.
	if empty := OutlineCoverageReport(nil, modules); fmt.Sprint(empty) !=
		fmt.Sprint(OutlineCoverage{Reported: true, Missing: []OutlineMissingDocument{}}) {
		t.Errorf("no documents handed: %+v", empty)
	}
}

// The design carries its coverage, of the documents it was shown: a route
// that names no material says it did not, and never calls every document
// missed.
func TestDesignOutlineCarriesItsCoverage(t *testing.T) {
	script := &outlineScript{replies: []string{route("A route.",
		module("Vectors", "Vector spaces", "Basis"), module("Maps", "Linear maps", "Kernel"),
		module("Spectra", "Eigenvalues", "Trace"))}}
	request := outlineRequest(script)
	request.Materials.Sources = []OutlineSource{{Label: "Linear algebra", Documents: []string{"Lecture 1"}}}
	design, err := DesignOutline(t.Context(), "path-1", request)
	if err != nil {
		t.Fatalf("DesignOutline: %v", err)
	}
	if design.Coverage == nil || design.Coverage.Documents != 1 || design.Coverage.Reported ||
		len(design.Coverage.Missing) != 0 {
		t.Errorf("coverage %+v", design.Coverage)
	}
	if !strings.Contains(script.exchanges[0].User, `"materials":["document name"]`) {
		t.Errorf("the request does not show the materials entry: %q", script.exchanges[0].User)
	}
	for _, said := range []string{`Give every module a "materials" list`, `copied verbatim from this list`} {
		if !strings.Contains(script.exchanges[0].System, said) {
			t.Errorf("the instruction does not say %q", said)
		}
	}

	// A route whose regions account for the document covers it.
	vectors := map[string]any{
		"name": "Vectors", "objective": "Read vectors", "materials": []any{"lecture 1"},
		"knowledge_points": []any{map[string]any{"name": "Basis", "type": "concept"}},
	}
	script = &outlineScript{replies: []string{routeOf(vectors,
		module("Maps", "Linear maps", "Kernel"), module("Spectra", "Eigenvalues", "Trace"),
	)}}
	request.Ask = script.ask
	placed, err := DesignOutline(t.Context(), "path-1", request)
	if err != nil {
		t.Fatalf("DesignOutline: %v", err)
	}
	if placed.Coverage == nil || placed.Coverage.Covered != 1 || !placed.Coverage.Reported ||
		len(placed.Coverage.Missing) != 0 {
		t.Errorf("coverage %+v", placed.Coverage)
	}

	// A route handed no document accounts for none.
	request.Materials = OutlineMaterials{KnowledgeBaseName: "Linear algebra", Themes: outlineThemes}
	script = &outlineScript{replies: []string{route("A route.",
		module("Vectors", "Vector spaces", "Basis"), module("Maps", "Linear maps", "Kernel"),
		module("Spectra", "Eigenvalues", "Trace"))}}
	request.Ask = script.ask
	bare, err := DesignOutline(t.Context(), "path-1", request)
	if err != nil {
		t.Fatalf("DesignOutline: %v", err)
	}
	if bare.Coverage != nil {
		t.Errorf("no documents, no coverage: %+v", bare.Coverage)
	}
	if strings.Contains(script.exchanges[0].User, `"materials":[`) {
		t.Error("with no document to account for, the example asks for no materials")
	}
}

// Coverage counts the documents the model was shown: of more than it can be
// shown, the rest are not called missed.
func TestOutlineCoverageCountsTheDocumentsShown(t *testing.T) {
	materials := OutlineMaterials{}
	for i := 0; i < 70; i++ {
		name := fmt.Sprintf("Lecture %02d", i)
		materials.Documents = append(materials.Documents, name)
		label := "Linear algebra"
		if i >= 65 {
			label = "Notes"
		}
		materials.Sources = append(materials.Sources, OutlineSource{Label: label, Documents: []string{name}})
	}
	shown := boundedSources(materials)
	total := 0
	for _, source := range shown {
		total += len(source.Documents)
		if source.Label == "Notes" {
			t.Errorf("a source past the cut is not shown: %+v", source)
		}
	}
	if total != OutlineMaxDocuments || len(shown) != OutlineMaxDocuments {
		t.Errorf("%d documents of %d sources shown", total, len(shown))
	}
	report := OutlineCoverageReport(shown, []any{map[string]any{"materials": []string{"Lecture 01"}}})
	if report.Documents != OutlineMaxDocuments || report.Covered != 1 || len(report.Missing) != OutlineMaxDocuments-1 {
		t.Errorf("report %+v", report)
	}
}

// The documents a previous route left out are named for this one to place, as
// DeepTutor's must_cover block, before the reply is asked for; forty at most.
func TestOutlineMustCoverNamesTheDocumentsLeftOut(t *testing.T) {
	if outlineMustCover("en-US", nil) != "" || outlineMustCover("en-US", []string{" "}) != "" {
		t.Error("nothing to cover, nothing said")
	}
	block := outlineMustCover("en-US", []string{" Notes.pdf ", "Scans"})
	if block != "\nThe previous route left these documents out. This one must give every "+
		"single one of them a place:\n- Notes.pdf\n- Scans\n" {
		t.Errorf("block %q", block)
	}
	if zh := outlineMustCover("zh-CN", []string{"笔记.pdf"}); !strings.HasPrefix(zh,
		"\n上一版路线漏掉了下面这些文件，这一版必须为每一个都安排位置：\n- 笔记.pdf\n") {
		t.Errorf("Chinese block %q", zh)
	}
	names := make([]string, 45)
	for i := range names {
		names[i] = fmt.Sprintf("doc-%02d", i)
	}
	if lines := strings.Count(outlineMustCover("en-US", names), "\n- "); lines != 40 {
		t.Errorf("%d documents named, want 40", lines)
	}

	script := &outlineScript{replies: []string{route("A route.",
		module("Vectors", "Vector spaces", "Basis"), module("Maps", "Linear maps", "Kernel"),
		module("Spectra", "Eigenvalues", "Trace"))}}
	request := outlineRequest(script)
	request.MustCover = []string{"Notes.pdf"}
	_, err := DesignOutline(t.Context(), "path-1", request)
	if err != nil {
		t.Fatalf("DesignOutline: %v", err)
	}
	user := script.exchanges[0].User
	if want := "Learner destination: Diagonalise a matrix\n\nThe previous route left these documents out. " +
		"This one must give every single one of them a place:\n- Notes.pdf\nReturn: {"; !strings.Contains(user, want) {
		t.Errorf("the request does not carry the block where it was asked for: %q", user)
	}
	if strings.Count(user, "</learning_materials>") != 1 {
		t.Error("the materials envelope is closed exactly once")
	}
}

// Material that could not be read is named as such, so the route does not
// pretend to be built from it, and travels with the design to be said.
func TestOutlineUnavailableNamesWhatCouldNotBeRead(t *testing.T) {
	unavailable := []OutlineUnavailable{
		{Kind: "knowledge_base", ID: "kb-1", Label: "Scans", Reason: OutlineUnreadableReason},
		{Label: " "},
	}
	if outlineUnavailable("en-US", nil) != "" || outlineUnavailable("en-US", unavailable[1:]) != "" {
		t.Error("nothing unreadable, nothing said")
	}
	if said := outlineUnavailable("en-US", unavailable); !strings.HasPrefix(said,
		"\nThese materials could not be read for this design, so the route cannot be built "+
			"from what they hold: Scans. Do not describe or invent their contents.") {
		t.Errorf("English %q", said)
	}
	if said := outlineUnavailable("zh-CN", unavailable); !strings.HasPrefix(said,
		"\n下面这些材料这次读不到，路线无法依据它们的内容来设计：Scans。不要描述或虚构它们的内容。") {
		t.Errorf("Chinese %q", said)
	}

	script := &outlineScript{replies: []string{route("A route.",
		module("Vectors", "Vector spaces", "Basis"), module("Maps", "Linear maps", "Kernel"),
		module("Spectra", "Eigenvalues", "Trace"))}}
	request := outlineRequest(script)
	request.Materials.Unavailable = unavailable
	design, err := DesignOutline(t.Context(), "path-1", request)
	if err != nil {
		t.Fatalf("DesignOutline: %v", err)
	}
	if !strings.Contains(script.exchanges[0].System, "could not be read for this design") {
		t.Error("the instruction does not name the material it could not read")
	}
	if fmt.Sprint(design.Unavailable) != fmt.Sprint(unavailable) {
		t.Errorf("the design does not carry what could not be read: %+v", design.Unavailable)
	}
}

// What a retry is asked to put right names both the themes without a module
// and the regions that could not be used.
func TestOutlineRepairNamesEverythingLeftOut(t *testing.T) {
	design := &DesignedOutline{
		UnplacedThemes: []string{"Eigenvalues"},
		Discarded:      []DiscardedModule{{Index: 2, Reason: "module name is missing"}},
	}
	if said := outlineRepair("zh-CN", design); !strings.Contains(said, "路线没有为下面这些主题安排位置") ||
		!strings.Contains(said, "路线里下面这些区域没法用，已经不在路线里：region 2: module name is missing。") ||
		strings.Count(said, "\n") != 1 {
		t.Errorf("Chinese repair %q", said)
	}
	if said := outlineRepair("en-US", design); !strings.Contains(said,
		"These regions of the route could not be used, and are not in it: region 2: module name is missing.") {
		t.Errorf("English repair %q", said)
	}
	if outlineRepair("en-US", &DesignedOutline{}) != "" {
		t.Error("nothing left out, nothing to repair")
	}
}
