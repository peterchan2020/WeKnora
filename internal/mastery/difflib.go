package mastery

/*
Go implementation of the Ratcliff/Obershelp "gestalt pattern matching" idea
behind Python's difflib.SequenceMatcher: repeatedly find the longest matching
block (longest contiguous run of equal runes) in a region, then recurse on the
pieces to its left and right, and report 2*M/T where M is the total length of
all matched blocks and T the combined length. Written from the algorithm
description in the difflib documentation and checked against CPython's
find_longest_match step by step, including the two extension loops that
recover the popular runes autojunk removes from the index; equality with the
reference is locked by golden vectors in testdata/golden.

The engine uses this for short-answer fuzzy grading (deeptutor/learning/
grading.py calls difflib.SequenceMatcher(None, a, b).ratio()), so this file
covers the None-junk case with autojunk enabled, over Unicode runes.

Ported for DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5).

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

// matchingBlock is one (aStart, bStart, size) triple of equal runes.
type matchingBlock struct {
	aStart int
	bStart int
	size   int
}

// sequenceMatcher mirrors difflib.SequenceMatcher(None, a, b) with autojunk
// enabled, over runes.
type sequenceMatcher struct {
	a []rune
	b []rune
	// b2j maps each b rune to its ascending indices; popular runes are
	// removed when autojunk applies (len(b) >= 200 and >1% occurrence).
	b2j map[rune][]int
}

func newSequenceMatcher(a, b []rune) *sequenceMatcher {
	m := &sequenceMatcher{a: a, b: b}
	m.buildIndex()
	return m
}

const autojunkThreshold = 200

func (m *sequenceMatcher) buildIndex() {
	m.b2j = make(map[rune][]int)
	for j, r := range m.b {
		m.b2j[r] = append(m.b2j[r], j)
	}
	n := len(m.b)
	if n < autojunkThreshold {
		return
	}
	ntest := n/100 + 1
	popular := make(map[rune]bool)
	for r, indices := range m.b2j {
		if len(indices) > ntest {
			popular[r] = true
		}
	}
	for r := range popular {
		delete(m.b2j, r)
	}
}

// findLongestMatch returns the longest block a[alo:ahi] == b[blo:bhi], tied
// candidates resolved to the earliest a position then earliest b position,
// matching the documented iteration order of the reference algorithm.
func (m *sequenceMatcher) findLongestMatch(alo, ahi, blo, bhi int) matchingBlock {
	besti, bestj, bestsize := alo, blo, 0
	j2len := make(map[int]int)
	for i := alo; i < ahi; i++ {
		newj2len := make(map[int]int)
		for _, j := range m.b2j[m.a[i]] {
			if j < blo {
				continue
			}
			if j >= bhi {
				break
			}
			k := j2len[j-1] + 1
			newj2len[j] = k
			if k > bestsize {
				besti, bestj, bestsize = i-k+1, j-k+1, k
			}
		}
		j2len = newj2len
	}
	// Extend the best by non-junk runes on each end. Popular runes are not in
	// b2j once autojunk applies (len(b) >= 200), which starves the loop above
	// of exactly the runs they form; without this step two nearly identical
	// long strings over a small alphabet score 0.
	for besti > alo && bestj > blo && m.a[besti-1] == m.b[bestj-1] {
		besti, bestj, bestsize = besti-1, bestj-1, bestsize+1
	}
	for besti+bestsize < ahi && bestj+bestsize < bhi &&
		m.a[besti+bestsize] == m.b[bestj+bestsize] {
		bestsize++
	}
	return matchingBlock{aStart: besti, bStart: bestj, size: bestsize}
}

// matchingBlocks finds all matching blocks, sorted, adjacent runs collapsed,
// and terminated by the zero-size sentinel block, as the reference does.
func (m *sequenceMatcher) matchingBlocks() []matchingBlock {
	type region struct{ alo, ahi, blo, bhi int }
	queue := []region{{0, len(m.a), 0, len(m.b)}}
	var blocks []matchingBlock
	for len(queue) > 0 {
		r := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		block := m.findLongestMatch(r.alo, r.ahi, r.blo, r.bhi)
		if block.size == 0 {
			continue
		}
		blocks = append(blocks, block)
		if r.alo < block.aStart && r.blo < block.bStart {
			queue = append(queue, region{r.alo, block.aStart, r.blo, block.bStart})
		}
		if block.aStart+block.size < r.ahi && block.bStart+block.size < r.bhi {
			queue = append(queue, region{
				block.aStart + block.size, r.ahi,
				block.bStart + block.size, r.bhi,
			})
		}
	}
	sortMatchingBlocks(blocks)
	var collapsed []matchingBlock
	i1, j1, k1 := 0, 0, 0
	for _, block := range blocks {
		if i1+k1 == block.aStart && j1+k1 == block.bStart {
			k1 += block.size
			continue
		}
		if k1 > 0 {
			collapsed = append(collapsed, matchingBlock{i1, j1, k1})
		}
		i1, j1, k1 = block.aStart, block.bStart, block.size
	}
	if k1 > 0 {
		collapsed = append(collapsed, matchingBlock{i1, j1, k1})
	}
	collapsed = append(collapsed, matchingBlock{len(m.a), len(m.b), 0})
	return collapsed
}

func sortMatchingBlocks(blocks []matchingBlock) {
	// Insertion sort by (aStart, bStart, size): the block lists are small and
	// this keeps the port free of sort-interface boilerplate.
	for i := 1; i < len(blocks); i++ {
		for j := i; j > 0 && lessBlocks(blocks[j], blocks[j-1]); j-- {
			blocks[j], blocks[j-1] = blocks[j-1], blocks[j]
		}
	}
}

func lessBlocks(a, b matchingBlock) bool {
	if a.aStart != b.aStart {
		return a.aStart < b.aStart
	}
	if a.bStart != b.bStart {
		return a.bStart < b.bStart
	}
	return a.size < b.size
}

// ratio returns SequenceMatcher(None, a, b).ratio(): 2*M/T, or 1.0 when both
// sequences are empty.
func (m *sequenceMatcher) ratio() float64 {
	matches := 0
	for _, block := range m.matchingBlocks() {
		matches += block.size
	}
	total := len(m.a) + len(m.b)
	if total == 0 {
		return 1.0
	}
	if matches == 0 {
		return 0.0
	}
	return 2.0 * float64(matches) / float64(total)
}

// SimilarityRatio returns difflib.SequenceMatcher(None, a, b).ratio() for the
// two strings compared rune by rune.
func SimilarityRatio(a, b string) float64 {
	return newSequenceMatcher([]rune(a), []rune(b)).ratio()
}
