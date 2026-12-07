package mastery

/*
Customizable review interval strategies for mastery paths: a strategy
template names one interval sequence per knowledge type, where every review
round carries its own interval in days. Four preset templates ship with the
engine; each mastery path binds the strategy it schedules with.

The binding on LearningProgress is a frozen snapshot of the template, so
editing or deleting a template never rewrites the scheduling of paths that
already chose it.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), file
deeptutor/learning/review_strategy.py, commit a3bbcc70b (v1.7.5). The store
lookup (scheduler_for_path) stays out: it belongs to the storage layer this
package deliberately does not touch.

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

var presetDescriptions = map[string]string{
	"preset-daily-long-term": "Steady long-term learning: expanding intervals " +
		"from a same-day first round up to two months.",
	"preset-exam-cramming": "Exam sprint: dense short intervals and a high " +
		"recall target, front-loading repetition into the days before the exam.",
	"preset-language": "Language subjects: vocabulary-grade repetition for " +
		"memory with moderately tight concept rounds.",
	"preset-science": "Science subjects: longer reasoning-friendly intervals " +
		"once an objective is understood.",
}

// dailyLongTermIntervals is the historical fixed template; paths without a
// binding behave exactly like it, which is the compatibility guarantee.
func dailyLongTermIntervals() map[KnowledgeType][]int {
	intervals := make(map[KnowledgeType][]int, len(DefaultIntervalSequences))
	for kt, rounds := range DefaultIntervalSequences {
		days := make([]int, len(rounds))
		for i, day := range rounds {
			days[i] = int(day)
		}
		intervals[kt] = days
	}
	return intervals
}

func preset(templateID, name string, desiredRetention float64,
	intervals map[KnowledgeType][]int, now float64,
) *ReviewStrategyTemplate {
	retention := desiredRetention
	return &ReviewStrategyTemplate{
		TemplateID:       templateID,
		Name:             name,
		Desc:             presetDescriptions[templateID],
		Builtin:          true,
		DesiredRetention: &retention,
		Intervals:        intervals,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
}

// builtinTemplateIDs lists the preset ids in their stable listing order.
var builtinTemplateIDs = []string{
	"preset-daily-long-term", "preset-exam-cramming", "preset-language", "preset-science",
}

// BuiltinTemplates returns the four shipped strategy templates, keyed by
// template id. They are built on every call and stamped with now, as the
// upstream defaults stamp them with the call time.
func BuiltinTemplates(now float64) map[string]*ReviewStrategyTemplate {
	return map[string]*ReviewStrategyTemplate{
		"preset-daily-long-term": preset("preset-daily-long-term", "Daily Long-term Learning",
			0.9, dailyLongTermIntervals(), now),
		"preset-exam-cramming": preset("preset-exam-cramming", "Exam Cramming", 0.95,
			map[KnowledgeType][]int{
				KnowledgeMemory:    {0, 1, 1, 2, 3, 4, 7},
				KnowledgeConcept:   {1, 2, 3, 5, 7},
				KnowledgeProcedure: {1, 2, 3, 5},
				KnowledgeDesign:    {3, 7, 14},
			}, now),
		"preset-language": preset("preset-language", "Language Subjects", 0.9,
			map[KnowledgeType][]int{
				KnowledgeMemory:    {0, 1, 2, 4, 7, 15, 30},
				KnowledgeConcept:   {2, 4, 8, 15},
				KnowledgeProcedure: {2, 4, 8},
				KnowledgeDesign:    {10, 21},
			}, now),
		"preset-science": preset("preset-science", "Science Subjects", 0.85,
			map[KnowledgeType][]int{
				KnowledgeMemory:    {1, 3, 7, 14, 30, 60, 120},
				KnowledgeConcept:   {5, 12, 25, 50},
				KnowledgeProcedure: {5, 12, 25},
				KnowledgeDesign:    {21, 45},
			}, now),
	}
}

// BuiltinTemplateIDs lists preset ids in their stable listing order (custom
// strategies list after them).
func BuiltinTemplateIDs() []string {
	return append([]string(nil), builtinTemplateIDs...)
}

// SchedulerForProgress returns the scheduler a path schedules with: its bound
// strategy or the default.
func SchedulerForProgress(progress *LearningProgress) *SpacedRepetitionScheduler {
	if progress.ReviewStrategy == nil {
		return NewScheduler()
	}
	sequences := make(map[KnowledgeType][]int, len(progress.ReviewStrategy.Intervals))
	for kt, rounds := range progress.ReviewStrategy.Intervals {
		sequences[kt] = rounds
	}
	return newScheduler(defaultDesiredRetention, sequences)
}
