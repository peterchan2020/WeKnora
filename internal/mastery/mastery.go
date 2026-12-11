package mastery

/*
Mastery scoring policy — intentionally simple and swappable.

ComputeMastery maps a knowledge point's attempt history to a 0..1 mastery
score. The current policy is a recency-weighted accuracy with a low-confidence
cap: a single lucky answer cannot "master" a point — mastery is capped until
there is enough evidence.

This is the one place the pedagogy math lives.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), file
deeptutor/learning/mastery.py, commit a3bbcc70b (v1.7.5).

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

// recencyWeights holds the weights for the most recent attempts
// (oldest -> newest). Newer attempts count more, so recovery after early
// mistakes is rewarded.
var recencyWeights = []float64{0.5, 0.7, 0.85, 0.95, 1.0}

// confidenceCap holds the ceilings until enough attempts accumulate, so one
// or two correct answers cannot declare a point "mastered".
var confidenceCap = map[int]float64{1: 0.5, 2: 0.8}

// ComputeMastery returns a 0..1 mastery score from a knowledge point's
// attempt outcomes. Each entry is per-attempt correctness or bounded partial
// credit, chronologically.
func ComputeMastery(correctness []float64) float64 {
	if len(correctness) == 0 {
		return 0.0
	}
	recent := correctness
	if len(recent) > len(recencyWeights) {
		recent = recent[len(recent)-len(recencyWeights):]
	}
	weights := recencyWeights[len(recencyWeights)-len(recent):]
	clamped := 0.0
	weightSum := 0.0
	for i, weight := range weights {
		value := recent[i]
		if value < 0.0 {
			value = 0.0
		}
		if value > 1.0 {
			value = 1.0
		}
		clamped += weight * value
		weightSum += weight
	}
	score := clamped / weightSum
	limit, ok := confidenceCap[len(recent)]
	if !ok {
		limit = 1.0
	}
	if score > limit {
		return limit
	}
	return score
}
