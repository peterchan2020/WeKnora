// Graph-layout cases for internal/mastery to replay its Go port against.
//
// The functions here are the frontend's own, imported as they ship, so what
// this prints is what the wiki graph computes. generate_cases.py runs it and
// stores the output as a fixture; on its own:
//
//     npx tsx internal/mastery/testdata/graph_communities_cases.ts
import { graphCommunities, graphLandmarkTitle, selectGraphAnchors } from '../../../frontend/src/views/knowledge/wiki/wikiGraphLayout.ts'

type Case = Record<string, unknown>

// A seeded PRNG, so every run prints the same graphs.
function mulberry32(seed: number): () => number {
  let a = seed >>> 0
  return () => {
    a = (a + 0x6d2b79f5) >>> 0
    let t = a
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

const TYPES = ['concept', 'entity', 'summary', 'index', 'synthesis', 'comparison', 'overview', undefined]
const TITLES = [
  'Carry', 'Addition - Summary', '报告.pdf', '第三代社保卡', '北京市第三代社保卡 (2)', '2412.18925v1',
  'A rather long title that runs well past eighteen characters', '《进位加法》', 'Index', '', 'x',
  'Notes—Summary', 'chapter1.MD', 'theme“引号”', 'Subtraction - summary', 'Addition', 'subtraction',
]

function slug(i: number): string { return `page-${String(i).padStart(3, '0')}` }

// Edges as an undirected pair list; the shapes below decide which exist.
type Edge = [number, number]

function planted(n: number, clusters: number, inside: number, across: number, seed: number): Edge[] {
  const random = mulberry32(seed)
  const edges: Edge[] = []
  const group = (i: number) => (clusters ? i % clusters : 0)
  for (let i = 0; i < n; i++) {
    for (let j = i + 1; j < n; j++) {
      const threshold = group(i) === group(j) ? inside : across
      if (random() < threshold) edges.push([i, j])
    }
  }
  return edges
}

function ring(n: number): Edge[] {
  const edges: Edge[] = []
  for (let i = 0; i < n; i++) edges.push([i, (i + 1) % n])
  return edges
}

function grid(rows: number, columns: number): Edge[] {
  const edges: Edge[] = []
  for (let r = 0; r < rows; r++) {
    for (let c = 0; c < columns; c++) {
      const i = r * columns + c
      if (c + 1 < columns) edges.push([i, i + 1])
      if (r + 1 < rows) edges.push([i, i + columns])
    }
  }
  return edges
}

function chain(...parts: Edge[][]): Edge[] { return parts.flat() }

function anchorsCase(name: string, n: number, edges: Edge[], seed: number, shuffleSlugs = true): Case {
  const random = mulberry32(seed ^ 0x9e3779b9)
  const adjacency: Record<string, string[]> = {}
  for (const [a, b] of edges) {
    ;(adjacency[slug(a)] ??= []).push(slug(b))
    ;(adjacency[slug(b)] ??= []).push(slug(a))
  }
  // A neighbor the page list does not hold is ignored, as is a self link.
  if (n) {
    adjacency[slug(0)] = [...(adjacency[slug(0)] ?? []), 'page-999', slug(0)]
    adjacency['page-999'] = [slug(n - 1)]
  }
  const pages: Record<string, { page_type?: string; title?: string }> = {}
  for (let i = 0; i < n; i++) {
    pages[slug(i)] = { page_type: TYPES[Math.floor(random() * TYPES.length)], title: TITLES[Math.floor(random() * TITLES.length)] }
  }
  const slugs = Array.from({ length: n }, (_, i) => slug(i))
  if (shuffleSlugs) {
    // Unsorted, with a repeat: order and duplicates are the caller's to make.
    slugs.sort(() => random() - 0.5)
    if (n) slugs.push(slug(0), slug(n - 1))
  }
  return { name, slugs, adjacency, pages, anchors: selectGraphAnchors(slugs, new Map(Object.entries(adjacency).map(([s, list]) => [s, new Set(list)])), new Map(Object.entries(pages))) }
}

// Documents around a subject, with a page most of them share.
function documentsCase(name: string, documents: number, subjects: number, shared: boolean): Case {
  const n = documents + subjects + (shared ? 1 : 0)
  const edges: Edge[] = []
  const pages: Record<string, { page_type?: string; title?: string }> = {}
  for (let d = 0; d < documents; d++) {
    pages[slug(d)] = { page_type: 'summary', title: `doc${d}.pdf` }
    for (let s = 0; s < subjects; s++) if ((d + s) % 3) edges.push([d, documents + s])
    if (shared) edges.push([d, n - 1])
  }
  if (shared) pages[slug(n - 1)] = { page_type: 'concept', title: 'Shared subject' }
  for (let s = 0; s < subjects; s++) pages[slug(documents + s)] ??= { page_type: 'entity', title: `Subject ${s}` }
  const adjacency: Record<string, string[]> = {}
  for (const [a, b] of edges) {
    ;(adjacency[slug(a)] ??= []).push(slug(b))
    ;(adjacency[slug(b)] ??= []).push(slug(a))
  }
  const slugs = Array.from({ length: n }, (_, i) => slug(i))
  return { name, slugs, adjacency, pages, anchors: selectGraphAnchors(slugs, new Map(Object.entries(adjacency).map(([s, list]) => [s, new Set(list)])), new Map(Object.entries(pages))) }
}

function neighborLists(n: number, edges: Edge[], repeat: number): number[][] {
  const lists: number[][] = Array.from({ length: n }, () => [])
  for (const [a, b] of edges) {
    lists[b]!.push(a)
    // A repeated entry is a heavier edge, whichever side repeats it.
    for (let k = 0; k < (a % 3 === 0 ? repeat : 1); k++) lists[a]!.push(b)
  }
  return lists
}

// Sizes around the thresholds that decide how many landmarks a component
// gets (16, 50, 100 and 200 pages), plus the tiny graphs every shape degenerates
// into.
const sizes = [0, 1, 2, 3, 5, 8, 15, 16, 17, 40, 49, 50, 99, 100, 180, 260]
const anchorCases: Case[] = []
const communityCases: Case[] = []
sizes.forEach((n, index) => {
  const seed = 1000 + index * 7919
  // A planted partition stays readable at any size; the other shapes are
  // sampled where their size band starts.
  const large = n > 50
  const shapes: [string, Edge[]][] = [
    ['planted', planted(n, n > 12 ? 5 : 2, large ? 0.08 : 0.3, large ? 0.01 : 0.03, seed)],
  ]
  if (n <= 17) shapes.push(['sparse', planted(n, n > 20 ? 4 : 1, 0.12, 0.01, seed + 1)])
  if ([8, 40, 100].includes(n)) shapes.push(['dense', planted(n, 0, n > 60 ? 0.05 : 0.3, 0, seed + 2)])
  if ([3, 16, 50].includes(n)) shapes.push(['ring', ring(n)])
  if ([16, 100].includes(n)) shapes.push(['grid', grid(4, Math.floor(n / 4))])
  if ([50, 100].includes(n)) shapes.push(['chain', chain(planted(12, 1, 0.5, 0, seed + 3), ring(8), planted(n - 20, 2, 0.2, 0, seed + 4), [[11, 12], [19, 20]])])
  for (const [shape, edges] of shapes) {
    const name = `${shape}-${n}`
    anchorCases.push(anchorsCase(name, n, edges, seed, index % 2 === 0))
    // graphCommunities itself: the node list is the caller's, repeats and all.
    const neighbors = neighborLists(n, edges, index % 3)
    communityCases.push({ name, neighbors, result: graphCommunities(neighbors) })
  }
})
anchorCases.push(documentsCase('documents-shared', 4, 6, true))
anchorCases.push(documentsCase('documents-unshared', 3, 9, false))
anchorCases.push(documentsCase('documents-two', 2, 20, true))
anchorCases.push(documentsCase('documents-many', 7, 12, true))
communityCases.push(
  { name: 'repeats', neighbors: [[1, 1, 2], [0, 0, 2], [0, 1, 1, 1], []], result: graphCommunities([[1, 1, 2], [0, 0, 2], [0, 1, 1, 1], []]) },
  { name: 'two-triangles', neighbors: [[1, 2], [0, 2], [0, 1], [4, 5], [3, 5], [3, 4]], result: graphCommunities([[1, 2], [0, 2], [0, 1], [4, 5], [3, 5], [3, 4]]) },
  { name: 'barbell', neighbors: [[1, 2, 3], [0, 2, 3], [0, 1, 3], [0, 1, 2, 4], [3, 5, 6, 7], [4, 6, 7], [4, 5, 7], [4, 5, 6]], result: graphCommunities([[1, 2, 3], [0, 2, 3], [0, 1, 3], [0, 1, 2, 4], [3, 5, 6, 7], [4, 6, 7], [4, 5, 7], [4, 5, 6]]) },
)

const landmarks = [
  'Carry', 'Addition - Summary', 'addition-summary', 'Report - SUMMARY', '报告.pdf', 'notes.docx', 'slides.pptx',
  'book.xlsx', 'data.csv', 'readme.md', 'plain.txt', 'page.html', 'feed.json', 'conf.yaml', 'feed.xml',
  'figure.png', 'photo.jpeg', 'theme (2)', 'theme（12）', 'theme (x)', '  Padded  ', '', '   ', '- Summary',
  '.pdf', 'a.b.pdf', 'A - Summary - Summary', '2412.18925v1', 'Summary', 'x - summary.pdf',
].map(title => ({ title, result: graphLandmarkTitle(title) }))

process.stdout.write(JSON.stringify({ anchors: anchorCases, communities: communityCases, landmarks }))
