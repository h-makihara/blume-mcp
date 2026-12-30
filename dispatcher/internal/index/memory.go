package index

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"

	"blume-mcp/dispatcher/internal/model"
)

type section struct {
	instanceName string
	title        string
	text         string
}

// MemoryIndex stores an immutable section snapshot in memory.
type MemoryIndex struct {
	mu       sync.RWMutex
	snapshot *sectionSnapshot
}

type posting struct {
	index int
	tf    float64
}
type sectionSnapshot struct {
	sections []section
	weights  []float64
	postings map[string][]posting
}

// NewMemoryIndex returns an empty index.
func NewMemoryIndex() *MemoryIndex { return &MemoryIndex{} }

// Replace atomically replaces all indexed sections.
func (m *MemoryIndex) Replace(ctx context.Context, generation string, docs []model.Document) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	var sections []section
	for _, doc := range docs {
		sections = append(sections, parseSections(doc)...)
	}

	snapshot, err := buildSectionSnapshot(ctx, sections, maxIndexTerms, maxIndexPostings, maxIndexTermBytes)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	m.snapshot = snapshot
	m.mu.Unlock()
	return nil
}

// Bound the additional immutable index, including simultaneous old/new generations.
// Oversized vocabularies still use exact BM25 with query-only term scans.
const (
	maxIndexTerms     = 50000
	maxIndexPostings  = 250000
	maxIndexTermBytes = 4 * 1024 * 1024
)

func scanWords(s section, visit func(string)) {
	text := strings.ToLower(s.title + " " + s.text)
	start := -1
	for i, r := range text {
		if unicode.IsSpace(r) {
			if start >= 0 {
				visit(text[start:i])
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		visit(text[start:])
	}
}

func buildSectionSnapshot(ctx context.Context, sections []section, maxTerms, maxPostings, maxTermBytes int) (*sectionSnapshot, error) {
	snapshot := &sectionSnapshot{sections: sections, weights: make([]float64, len(sections)), postings: make(map[string][]posting)}
	total, postingCount, termBytes := 0, 0, 0
	for i, candidate := range sections {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		length := 0
		scanWords(candidate, func(term string) {
			length++
			if snapshot.postings == nil {
				return
			}
			list, exists := snapshot.postings[term]
			if exists && len(list) > 0 && list[len(list)-1].index == i {
				list[len(list)-1].tf++
				return
			}
			if postingCount >= maxPostings || (!exists && (len(snapshot.postings) >= maxTerms || len(term) > maxTermBytes-termBytes)) {
				snapshot.postings = nil // discard partial index, retain all length statistics
				return
			}
			if !exists {
				termBytes += len(term)
			}
			snapshot.postings[strings.Clone(term)] = append(list, posting{i, 1}) // own the map key
			postingCount++
		})
		total += length
		snapshot.weights[i] = float64(length)
	}
	if total > 0 {
		average := float64(total) / float64(len(sections))
		for i, length := range snapshot.weights {
			snapshot.weights[i] = 1.2 * (0.25 + 0.75*length/average)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return snapshot, nil
}

// fallbackScores visits the corpus twice, retaining only query-term statistics.
// Its cost scales with corpus tokens rather than multiplying by query terms.
func (s *sectionSnapshot) fallbackScores(ctx context.Context, terms []string) ([]float64, error) {
	indices := make(map[string]int, len(terms))
	for i, term := range terms {
		indices[term] = i
	}
	frequencies := make([]int, len(terms))
	df := make([]int, len(terms))
	matched := make([]int, 0, len(terms))
	visitSection := func(candidate section) {
		matched = matched[:0]
		scanWords(candidate, func(word string) {
			if index, exists := indices[word]; exists {
				if frequencies[index] == 0 {
					matched = append(matched, index)
				}
				frequencies[index]++
			}
		})
	}
	reset := func() {
		for _, index := range matched {
			frequencies[index] = 0
		}
	}
	for _, candidate := range s.sections {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		visitSection(candidate)
		for _, index := range matched {
			df[index]++
		}
		reset()
	}
	idfs := make([]float64, len(terms))
	haveMatch := false
	n := float64(len(s.sections))
	for i, frequency := range df {
		if frequency > 0 {
			haveMatch = true
			d := float64(frequency)
			idfs[i] = math.Log(1 + (n-d+0.5)/(d+0.5))
		}
	}
	if !haveMatch {
		return nil, nil
	}
	scores := make([]float64, len(s.sections))
	for i, candidate := range s.sections {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		visitSection(candidate)
		sort.Ints(matched) // same term accumulation order as the indexed path
		for _, index := range matched {
			tf := float64(frequencies[index])
			scores[i] += idfs[index] * tf * 2.2 / (tf + s.weights[i])
		}
		reset()
	}
	return scores, ctx.Err()
}

// Search returns sections ranked by BM25 relevance.
func (m *MemoryIndex) Search(ctx context.Context, query string, limit int) ([]model.Match, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	queryTokens := strings.Fields(strings.ToLower(query))
	if limit <= 0 || len(queryTokens) == 0 {
		return nil, nil
	}

	m.mu.RLock()
	snapshot := m.snapshot
	m.mu.RUnlock()
	if snapshot == nil || len(snapshot.sections) == 0 {
		return nil, nil
	}

	sort.Strings(queryTokens)
	terms := queryTokens[:0]
	for _, term := range queryTokens {
		if len(terms) == 0 || terms[len(terms)-1] != term {
			terms = append(terms, term)
		}
	}
	var scores []float64
	if snapshot.postings == nil {
		var err error
		scores, err = snapshot.fallbackScores(ctx, terms)
		if err != nil {
			return nil, err
		}
	} else {
		n := float64(len(snapshot.sections))
		for _, term := range terms {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			postings := snapshot.postings[term]
			if len(postings) == 0 {
				continue
			}
			if scores == nil {
				scores = make([]float64, len(snapshot.sections))
			}
			df := float64(len(postings))
			idf := math.Log(1 + (n-df+0.5)/(df+0.5))
			for _, p := range postings {
				scores[p.index] += idf * p.tf * 2.2 / (p.tf + snapshot.weights[p.index])
			}
		}
	}
	if scores == nil {
		return nil, nil
	}
	matches := make([]model.Match, 0, len(snapshot.sections))
	for i, score := range scores {
		if score == 0 {
			continue
		}
		candidate := snapshot.sections[i]
		matches = append(matches, model.Match{InstanceName: candidate.instanceName, SectionTitle: candidate.title, SectionText: candidate.text, Score: score})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		if matches[i].InstanceName != matches[j].InstanceName {
			return matches[i].InstanceName < matches[j].InstanceName
		}
		if matches[i].SectionTitle != matches[j].SectionTitle {
			return matches[i].SectionTitle < matches[j].SectionTitle
		}
		return matches[i].SectionText < matches[j].SectionText
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	return matches, nil
}

func parseSections(doc model.Document) []section {
	var sections []section
	var title string
	var body []string
	haveSection := false

	flush := func() {
		text := strings.Join(body, "\n")
		if haveSection && (title != "" || strings.TrimSpace(text) != "") {
			sections = append(sections, section{
				instanceName: doc.InstanceName,
				title:        title,
				text:         text,
			})
		}
	}

	for _, line := range strings.Split(string(doc.Content), "\n") {
		if heading, ok := markdownHeading(line); ok {
			flush()
			title = heading
			body = nil
			haveSection = true
			continue
		}
		body = append(body, line)
		if strings.TrimSpace(line) != "" {
			haveSection = true
		}
	}
	flush()
	return sections
}

func markdownHeading(line string) (string, bool) {
	end := 0
	for end < len(line) && line[end] == '#' {
		end++
	}
	if end == 0 || end == len(line) || line[end] != ' ' {
		return "", false
	}
	return strings.TrimSpace(line[end+1:]), true
}
