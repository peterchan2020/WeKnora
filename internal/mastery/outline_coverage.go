package mastery

/*
What a designed route left out of the learner's documents, and the material a
design could not read.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/learning/topic_generation.py (_coverage_report,
_covered_documents) and the degraded source its grounding returns
(ground_topic_sources: available = False, unavailable_during_generation).

Copyright The DeepTutor Authors (HKUDS)

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

import "strings"

// OutlineSource is one material as a route is told which documents it must
// account for: the name the learner knows it by, and the documents it holds
// as the model was handed them, in the order it was handed them.
type OutlineSource struct {
	Label     string   `json:"label,omitempty"`
	Documents []string `json:"documents,omitempty"`
}

// OutlineUnavailable is a material that could not be read for a design. The
// route was designed without what it holds, so neither the learner nor the
// tutor may take it to be built from that material — as upstream's sources
// marked unavailable when the topic was created.
type OutlineUnavailable struct {
	Kind   string `json:"kind,omitempty"`
	ID     string `json:"id,omitempty"`
	Label  string `json:"label"`
	Reason string `json:"reason,omitempty"`
}

// Why a material reads as unavailable, as upstream's grounding reports it.
const (
	// OutlineUnreadableReason is a material retrieval failed on.
	OutlineUnreadableReason = "the material could not be read for this design"
	// OutlineUnretrievedReason is a knowledge base that holds neither a
	// document nor a passage a route could be read off.
	OutlineUnretrievedReason = "the knowledge base returned no retrievable context"
)

// OutlineMissingDocument is one document the route gave no module to.
type OutlineMissingDocument struct {
	Label    string `json:"label"`
	Document string `json:"document"`
}

// OutlineCoverage is what the route left out, per selected source. Matching is
// on the document names the model was handed, in both directions: a model
// that answers "lecture03.pdf" for a document listed as
// "slides/lecture03.pdf" has covered it, and saying otherwise would send the
// learner a route regenerated for nothing. Missing is empty when the model
// named no material at all: claiming every document was missed is worse than
// admitting the route did not say. Reported says which of the two it is.
type OutlineCoverage struct {
	Documents int                      `json:"documents"`
	Covered   int                      `json:"covered"`
	Missing   []OutlineMissingDocument `json:"missing"`
	Reported  bool                     `json:"reported"`
}

// OutlineCoverageReport is what the modules of a reply left out of the
// sources' documents, as DeepTutor's _coverage_report reads them. sources
// stand in the order the model was handed them.
func OutlineCoverageReport(sources []OutlineSource, rawModules []any) OutlineCoverage {
	covered := CoveredDocuments(rawModules)
	folded := make([]string, 0, len(covered))
	for _, name := range covered {
		folded = append(folded, PyFold(name))
	}
	missing := []OutlineMissingDocument{}
	total := 0
	for _, source := range sources {
		for _, name := range source.Documents {
			total++
			needle := PyFold(name)
			if nameMatchesAny(needle, folded) {
				continue
			}
			missing = append(missing, OutlineMissingDocument{Label: source.Label, Document: name})
		}
	}
	// The count is taken over every document left out, as upstream takes it: a
	// route that named no material covers none, though it is not said to have
	// missed each one.
	coveredCount := maxInt(0, total-len(missing))
	if len(covered) == 0 {
		missing = []OutlineMissingDocument{}
	}
	return OutlineCoverage{
		Documents: total, Covered: coveredCount,
		Missing: missing, Reported: len(covered) > 0,
	}
}

// nameMatchesAny reports whether either name contains the other, both folded.
func nameMatchesAny(needle string, folded []string) bool {
	for _, item := range folded {
		if strings.Contains(needle, item) || strings.Contains(item, needle) {
			return true
		}
	}
	return false
}

// CoveredDocuments is which documents the model says its regions are built
// from: the "materials" of each module of its reply, a bare string counting
// as a list of one, and anything that is not a list as nothing. Not kept with
// the route — it answers a question that only exists while the route is on
// the learner's card: did it account for everything they selected?
func CoveredDocuments(rawModules []any) []string {
	seen := map[string]bool{}
	covered := []string{}
	add := func(material any) {
		name := PyStrip(pyTruthyDefault(material, ""))
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		covered = append(covered, name)
	}
	for _, raw := range rawModules {
		module, isObject := raw.(map[string]any)
		if !isObject {
			continue
		}
		switch materials := module["materials"].(type) {
		case string:
			add(materials)
		case []any:
			for _, material := range materials {
				add(material)
			}
		case []string:
			// Not what a decoded reply holds, but what a caller may pass.
			for _, material := range materials {
				add(material)
			}
		}
	}
	return covered
}
