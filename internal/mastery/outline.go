package mastery

/*
Outline validation: the route a model proposes, normalized into modules and
knowledge points, and the objective graph checked for consistency.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/learning/topic_generation.py (materialize_modules,
_module_objective, _new_entity_id, module_limit_for) and
deeptutor/learning/objective_relations.py (validate_objective_relations).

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

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"unicode/utf8"
)

// Regions in a generated route when the material does not argue for more,
// the ceiling however much material there is (past it a route stops being a
// route and becomes a table of contents), and the waypoints one region may
// hold.
const (
	DefaultModuleLimit     = 8
	MaxModuleLimit         = 20
	MaxObjectivesPerModule = 7
	// MaxModuleObjectiveRunes is one sentence: long enough to state a
	// purpose, short enough that a whole outline's worth still fits.
	MaxModuleObjectiveRunes = 300
)

// MaxNameRunes bounds a region's or a waypoint's name.
const MaxNameRunes = 200

var moduleObjectiveKeys = []string{"objective", "goal", "purpose", "summary", "description"}

// OutlineError is an invalid route: something a strict caller has to be told
// rather than having a region or waypoint quietly dropped.
type OutlineError struct {
	Message string
	// Discarded are the regions a forgiving pass left out before the route
	// came to nothing. Not part of the message — which is upstream's own —
	// but what a retry is told besides it.
	Discarded []DiscardedModule
}

func (e *OutlineError) Error() string { return e.Message }

// RelationError reports a mutation that would leave an invalid objective
// graph. Relations are structural metadata: they do not gate learning yet,
// but every writer must leave them internally consistent.
type RelationError struct {
	Message string
}

func (e *RelationError) Error() string { return e.Message }

// DiscardedModule records a draft region the forgiving pass left out.
type DiscardedModule struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}

// MaterializeOptions is how a raw route is validated and which identities
// its entities take.
type MaterializeOptions struct {
	// Strict makes every malformed item an error, so saving can never report
	// success after silently dropping a region or waypoint. A draft is
	// forgiving instead: model JSON can hold one malformed item among useful
	// content.
	Strict bool
	// ExistingModuleIDs and ExistingObjectiveIDs are the ids already belonging
	// to this topic; a raw entity may keep one. nil means the caller tracks
	// none, in which case new entities take positional ids.
	ExistingModuleIDs      []string
	ExistingObjectiveIDs   []string
	ExistingObjectiveCount map[string]int
	// Discarded collects what the forgiving pass left out.
	Discarded *[]DiscardedModule
	// ModuleLimit is how many regions this material justifies; 0 is the
	// default.
	ModuleLimit int
	// NewID allocates a collision-proof id for a new entity in an existing
	// topic (see NewEntityID). Only read when existing ids are tracked.
	NewID func(prefix string, reserved map[string]bool) string
}

// MaterializeModules validates and normalizes a route while keeping existing
// entity identity. Position is presentation state, not identity: existing ids
// are accepted only when the caller proves they belong to this topic, and
// every new entity gets a collision-proof id so a deleted objective's
// evidence can never be reused.
func MaterializeModules(pathID string, rawModules []any, options MaterializeOptions) ([]*LearningModule, error) {
	limit := options.ModuleLimit
	if limit == 0 {
		limit = DefaultModuleLimit
	}
	capacity := maxInt(1, minInt(limit, MaxModuleLimit))
	if options.Strict && len(rawModules) > capacity {
		return nil, &OutlineError{Message: fmt.Sprintf(
			"A route may have at most %d regions; this one has %d", capacity, len(rawModules))}
	}
	allowedModules := stringSet(options.ExistingModuleIDs)
	allowedObjectives := stringSet(options.ExistingObjectiveIDs)
	reservedModules := stringSet(options.ExistingModuleIDs)
	reservedObjectives := stringSet(options.ExistingObjectiveIDs)
	usedModules := map[string]bool{}
	usedObjectives := map[string]bool{}
	modules := []*LearningModule{}

	recordDiscard := func(index int, reason string) {
		if options.Discarded != nil {
			*options.Discarded = append(*options.Discarded, DiscardedModule{Index: index + 1, Reason: reason})
		}
	}
	for index, raw := range rawModules {
		if index >= capacity {
			break
		}
		rawModule, isObject := raw.(map[string]any)
		if !isObject {
			if options.Strict {
				return nil, &OutlineError{Message: fmt.Sprintf("Route region %d is invalid", index+1)}
			}
			recordDiscard(index, "module is not an object")
			continue
		}
		moduleName := clampRunes(PyStrip(pyStr(rawModule["name"])), MaxNameRunes)
		if moduleName == "" {
			if options.Strict {
				return nil, &OutlineError{Message: fmt.Sprintf("Route region %d needs a name", index+1)}
			}
			recordDiscard(index, "module name is missing")
			continue
		}
		moduleObjective := moduleObjectiveText(rawModule)
		requestedModuleID := PyStrip(pyStr(rawModule["id"]))
		var moduleID string
		switch {
		case allowedModules[requestedModuleID] && !usedModules[requestedModuleID]:
			moduleID = requestedModuleID
			usedModules[moduleID] = true
		case options.ExistingModuleIDs == nil:
			moduleID = fmt.Sprintf("%s_m%d", pathID, index)
			reservedModules[moduleID] = true
		default:
			moduleID = allocateEntityID(fmt.Sprintf("%s_m", pathID), reservedModules, options.NewID)
		}
		rawPoints, isList := rawModule["knowledge_points"].([]any)
		if !isList {
			if options.Strict {
				return nil, &OutlineError{Message: fmt.Sprintf(
					"Route region %d needs at least one waypoint", index+1)}
			}
			recordDiscard(index, "knowledge_points is not a list")
			continue
		}
		if options.Strict && len(rawPoints) == 0 {
			return nil, &OutlineError{Message: fmt.Sprintf("Route region %d needs at least one waypoint", index+1)}
		}
		objectiveLimit := MaxObjectivesPerModule
		if allowedModules[moduleID] && options.ExistingObjectiveCount != nil {
			objectiveLimit = maxInt(objectiveLimit, options.ExistingObjectiveCount[moduleID])
		}
		if options.Strict && len(rawPoints) > objectiveLimit {
			return nil, &OutlineError{Message: fmt.Sprintf(
				"Route region %d may have at most %d waypoints; it has %d",
				index+1, objectiveLimit, len(rawPoints))}
		}
		knowledgePoints := []*KnowledgePoint{}
		for kpIndex, rawKP := range rawPoints {
			if kpIndex >= objectiveLimit {
				break
			}
			rawPoint, isObject := rawKP.(map[string]any)
			if !isObject {
				if options.Strict {
					return nil, &OutlineError{Message: fmt.Sprintf(
						"Route region %d waypoint %d is invalid", index+1, kpIndex+1)}
				}
				continue
			}
			name := clampRunes(PyStrip(pyStr(rawPoint["name"])), MaxNameRunes)
			if utf8.RuneCountInString(name) < 2 {
				if options.Strict {
					return nil, &OutlineError{Message: fmt.Sprintf(
						"Route region %d waypoint %d needs a name", index+1, kpIndex+1)}
				}
				continue
			}
			kpType := PyLower(PyStrip(pyTruthyDefault(rawPoint["type"], "concept")))
			if !allowedKnowledgeType(kpType) {
				if options.Strict {
					return nil, &OutlineError{Message: fmt.Sprintf(
						"Route region %d waypoint %d has an invalid type", index+1, kpIndex+1)}
				}
				kpType = "concept"
			}
			// What the objective asks of the learner, when the design said it:
			// a point that did not is left as it was, and the design reads the
			// default into it afterwards (see WithDefaultRequirements). One
			// classified by a word that names no requirement is malformed.
			requirement, known := ReadRequirement(rawPoint)
			if !isClassified(rawPoint) {
				requirement = ""
			} else if !known {
				if options.Strict {
					return nil, &OutlineError{Message: fmt.Sprintf(
						"Route region %d waypoint %d has an invalid requirement", index+1, kpIndex+1)}
				}
				requirement = DefaultRequirement
			}
			requestedObjectiveID := PyStrip(pyStr(rawPoint["id"]))
			var objectiveID string
			switch {
			case allowedObjectives[requestedObjectiveID] && !usedObjectives[requestedObjectiveID]:
				objectiveID = requestedObjectiveID
				usedObjectives[objectiveID] = true
			case options.ExistingObjectiveIDs == nil:
				objectiveID = fmt.Sprintf("%s_kp%d", moduleID, kpIndex)
				reservedObjectives[objectiveID] = true
			default:
				objectiveID = allocateEntityID(fmt.Sprintf("%s_kp", moduleID), reservedObjectives, options.NewID)
			}
			// What a question on this objective comes to, and what makes an
			// answer right, are the server's alone (see route_guard.go): read
			// off the design when it kept them, and kept off every text the
			// learner reads.
			knowledgePoints = append(knowledgePoints, &KnowledgePoint{
				ID: objectiveID, Name: name, Type: KnowledgeType(kpType), ModuleID: moduleID,
				PrerequisiteIDs: []string{}, TopicSourceIDs: []string{}, RequiredVisualTasks: []string{},
				MasteryRequirement: requirement,
				KeyAnswer:          clampRunes(PyStrip(pyStr(rawPoint["key_answer"])), KeyAnswerRunes),
				GradingBasis:       clampRunes(PyStrip(pyStr(rawPoint["grading_basis"])), GradingBasisRunes),
			})
		}
		if len(knowledgePoints) > 0 {
			module := NewLearningModule(moduleID, moduleName, len(modules))
			module.Objective = moduleObjective
			module.KnowledgePoints = knowledgePoints
			modules = append(modules, module)
		} else if options.Strict {
			return nil, &OutlineError{Message: fmt.Sprintf("Route region %d needs at least one waypoint", index+1)}
		} else {
			recordDiscard(index, "module has no usable waypoints")
		}
	}
	if !options.Strict && len(rawModules) > capacity {
		for index := capacity; index < len(rawModules); index++ {
			recordDiscard(index, "module limit exceeded")
		}
	}
	if len(modules) == 0 {
		return nil, &OutlineError{Message: "The generated route contains no usable objectives"}
	}
	return modules, nil
}

// pyTruthyDefault is str(value or fallback): a falsy value gives the fallback.
func pyTruthyDefault(value any, fallback string) string {
	if !pyTruthy(value) {
		return fallback
	}
	return pyStr(value)
}

// ModuleLimitFor is how many regions a material can justify: one region per
// document is the ceiling, bounded by MaxModuleLimit, and never fewer than
// the default.
func ModuleLimitFor(documents int) int {
	return maxInt(DefaultModuleLimit, minInt(MaxModuleLimit, documents))
}

// moduleObjectiveText is the one-sentence purpose a module was designed
// around, if it has one. Never an error: an outline without objectives is
// the pre-existing shape.
func moduleObjectiveText(rawModule map[string]any) string {
	for _, key := range moduleObjectiveKeys {
		if value, isText := rawModule[key].(string); isText && PyStrip(value) != "" {
			return clampRunes(PyStrip(value), MaxModuleObjectiveRunes)
		}
	}
	return ""
}

// NewEntityID allocates a durable id that cannot inherit evidence from a
// deleted row: random, and retried while the prefix's reserved set holds it.
func NewEntityID(prefix string, reserved map[string]bool) string {
	for {
		var bytes [6]byte
		if _, err := rand.Read(bytes[:]); err != nil {
			panic("mastery: crypto/rand is unavailable: " + err.Error())
		}
		candidate := prefix + "_" + hex.EncodeToString(bytes[:])
		if !reserved[candidate] {
			reserved[candidate] = true
			return candidate
		}
	}
}

// allocateEntityID is NewEntityID, or the caller's own allocator when the
// route has to be reproducible.
func allocateEntityID(prefix string, reserved map[string]bool,
	custom func(prefix string, reserved map[string]bool) string,
) string {
	if custom != nil {
		return custom(prefix, reserved)
	}
	return NewEntityID(prefix, reserved)
}

func allowedKnowledgeType(value string) bool {
	switch KnowledgeType(value) {
	case KnowledgeMemory, KnowledgeConcept, KnowledgeProcedure, KnowledgeDesign:
		return true
	}
	return false
}

func stringSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		set[value] = true
	}
	return set
}

// NormalizeRefs deduplicates and trims a list of references, keeping order.
func NormalizeRefs(values []string) []string {
	refs := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		ref := PyStrip(value)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		refs = append(refs, ref)
	}
	return refs
}

// ValidateObjectiveRelations leaves the objective graph internally
// consistent: unique ids, prerequisites and topic sources that exist, no
// self-prerequisite, and no cycle. The prerequisite and source id lists are
// normalized in place. sourceIDs are the path's non-goal sources.
func ValidateObjectiveRelations(modules []*LearningModule, sourceIDs []string) error {
	points := []*KnowledgePoint{}
	for _, module := range modules {
		points = append(points, module.KnowledgePoints...)
	}
	pointIDs := map[string]bool{}
	for _, point := range points {
		pointIDs[point.ID] = true
	}
	if len(pointIDs) != len(points) {
		return &RelationError{Message: "Knowledge point ids must be unique within a mastery path"}
	}
	sources := stringSet(sourceIDs)
	names := map[string]string{}
	for _, point := range points {
		names[point.ID] = point.Name
	}

	graph := map[string][]string{}
	order := []string{}
	for _, point := range points {
		point.PrerequisiteIDs = NormalizeRefs(point.PrerequisiteIDs)
		graph[point.ID] = point.PrerequisiteIDs
		order = append(order, point.ID)
		point.TopicSourceIDs = NormalizeRefs(point.TopicSourceIDs)
		for _, ref := range point.TopicSourceIDs {
			if !sources[ref] {
				return &RelationError{Message: fmt.Sprintf(
					"Objective %s references unknown or goal topic source %s",
					pyReprOf(names[point.ID]), pyReprOf(ref))}
			}
		}
	}
	for _, pointID := range order {
		for _, prerequisite := range graph[pointID] {
			if prerequisite == pointID {
				return &RelationError{Message: fmt.Sprintf(
					"Objective %s cannot be its own prerequisite", pyReprOf(names[pointID]))}
			}
			if _, known := graph[prerequisite]; !known {
				return &RelationError{Message: fmt.Sprintf(
					"Objective %s has unknown prerequisite %s", pyReprOf(names[pointID]), pyReprOf(prerequisite))}
			}
		}
	}

	visiting := map[string]bool{}
	visited := map[string]bool{}
	var path []string
	var visit func(pointID string) error
	visit = func(pointID string) error {
		if visited[pointID] {
			return nil
		}
		if visiting[pointID] {
			cycleStart := 0
			for i, id := range path {
				if id == pointID {
					cycleStart = i
					break
				}
			}
			cycle := append(append([]string{}, path[cycleStart:]...), pointID)
			return &RelationError{Message: "Prerequisite cycle: " + joinStrings(cycle, " -> ")}
		}
		visiting[pointID] = true
		path = append(path, pointID)
		for _, prerequisite := range graph[pointID] {
			if err := visit(prerequisite); err != nil {
				return err
			}
		}
		path = path[:len(path)-1]
		delete(visiting, pointID)
		visited[pointID] = true
		return nil
	}
	for _, pointID := range order {
		if err := visit(pointID); err != nil {
			return err
		}
	}
	return nil
}

func joinStrings(values []string, separator string) string {
	out := ""
	for i, value := range values {
		if i > 0 {
			out += separator
		}
		out += value
	}
	return out
}
