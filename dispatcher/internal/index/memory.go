package index

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"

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
	sections []section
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

	m.mu.Lock()
	m.sections = sections
	m.mu.Unlock()
	return nil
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
	sections := m.sections
	m.mu.RUnlock()
	if len(sections) == 0 {
		return nil, nil
	}

	queryTerms := make(map[string]struct{}, len(queryTokens))
	for _, token := range queryTokens {
		queryTerms[token] = struct{}{}
	}

	termFreqs := make([]map[string]int, len(sections))
	lengths := make([]int, len(sections))
	totalLength := 0
	for i, candidate := range sections {
		words := strings.Fields(strings.ToLower(candidate.title + " " + candidate.text))
		lengths[i] = len(words)
		totalLength += len(words)
		termFreqs[i] = make(map[string]int, len(words))
		for _, word := range words {
			termFreqs[i][word]++
		}
	}
	if totalLength == 0 {
		return nil, nil
	}

	df := make(map[string]int, len(queryTerms))
	for _, frequencies := range termFreqs {
		for term := range queryTerms {
			if frequencies[term] > 0 {
				df[term]++
			}
		}
	}

	n := float64(len(sections))
	averageLength := float64(totalLength) / n
	matches := make([]model.Match, 0, len(sections))
	for i, candidate := range sections {
		score := 0.0
		for term := range queryTerms {
			tf := float64(termFreqs[i][term])
			if tf == 0 {
				continue
			}
			idf := math.Log(1 + (n-float64(df[term])+0.5)/(float64(df[term])+0.5))
			score += idf * tf * 2.2 / (tf + 1.2*(0.25+0.75*float64(lengths[i])/averageLength))
		}
		if score == 0 {
			continue
		}
		matches = append(matches, model.Match{
			InstanceName: candidate.instanceName,
			SectionTitle: candidate.title,
			SectionText:  candidate.text,
			Score:        score,
		})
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
