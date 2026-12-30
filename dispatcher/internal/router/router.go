package router

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"blume-mcp/dispatcher/internal/model"
	"golang.org/x/text/unicode/norm"
)

// Searcher provides section matches to the router.
type Searcher interface {
	Search(context.Context, string, int) ([]model.Match, error)
}

// Router combines catalog metadata and indexed section relevance.
type Router struct {
	searcher       Searcher
	instances      []model.Instance
	metadata       []model.Instance
	minScore       float64
	ambiguityDelta float64
}

// New creates a router over an immutable instance snapshot.
func New(searcher Searcher, instances []model.Instance, minScore, ambiguityDelta float64) *Router {
	cloned := append([]model.Instance(nil), instances...)
	for i := range cloned {
		cloned[i].Aliases = append([]string(nil), cloned[i].Aliases...)
	}
	metadata := append([]model.Instance(nil), cloned...)
	for i := range metadata {
		item := &metadata[i]
		item.Name = normalize(item.Name)
		item.Title = normalize(item.Title)
		item.Description = normalize(item.Description)
		item.Aliases = append([]string(nil), item.Aliases...)
		for j := range item.Aliases {
			item.Aliases[j] = normalize(item.Aliases[j])
		}
	}
	return &Router{searcher: searcher, instances: cloned, metadata: metadata, minScore: minScore, ambiguityDelta: ambiguityDelta}
}

// Route returns the highest-scoring MCP candidates.
func (r *Router) Route(ctx context.Context, query string, topK int) ([]model.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	query = normalize(query)
	if query == "" || topK <= 0 {
		return nil, nil
	}

	matches, err := r.searcher.Search(ctx, query, int(^uint(0)>>1))
	if err != nil {
		return nil, fmt.Errorf("search index: %w", err)
	}
	sectionScores := make(map[string]topScores)
	for _, match := range matches {
		scores := sectionScores[match.InstanceName]
		scores.add(match.Score)
		sectionScores[match.InstanceName] = scores
	}

	priorities := make(map[string]int, len(r.instances))
	candidates := make([]model.Candidate, 0, len(r.instances))
	for i, instance := range r.instances {
		score, signals := metadataScore(query, r.metadata[i])
		if scores := sectionScores[instance.Name]; scores.count > 0 {
			for _, sectionScore := range scores.values[:scores.count] {
				score += sectionScore
			}
			signals = append(signals, "llms sections")
		}
		if score < r.minScore {
			continue
		}
		priorities[instance.Name] = instance.Priority
		candidates = append(candidates, model.Candidate{
			Name:   instance.Name,
			Score:  score,
			Reason: strings.Join(signals, ", "),
			MCPURL: instance.PublicMCPURL,
		})
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		if priorities[candidates[i].Name] != priorities[candidates[j].Name] {
			return priorities[candidates[i].Name] > priorities[candidates[j].Name]
		}
		return candidates[i].Name < candidates[j].Name
	})

	limit := topK
	if topK == 1 && len(candidates) > 1 && candidates[0].Score-candidates[1].Score < r.ambiguityDelta {
		limit = 2
	}
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates, nil
}

type topScores struct {
	values [3]float64
	count  int
}

func (s *topScores) add(score float64) {
	pos := 0
	for pos < s.count && score <= s.values[pos] {
		pos++
	}
	if pos == len(s.values) {
		return
	}
	if s.count < len(s.values) {
		s.count++
	}
	copy(s.values[pos+1:s.count], s.values[pos:s.count-1])
	s.values[pos] = score
}
func normalize(value string) string {
	return strings.Join(strings.Fields(strings.ToLower(norm.NFKC.String(value))), " ")
}

func metadataScore(query string, instance model.Instance) (float64, []string) {
	score := 0.0
	var signals []string
	if boost := fieldScore(query, instance.Name, 3, 1.5); boost > 0 {
		score += boost
		signals = append(signals, "name")
	}
	if boost := fieldScore(query, instance.Title, 2.5, 1.25); boost > 0 {
		score += boost
		signals = append(signals, "title")
	}
	aliasScore := 0.0
	for _, alias := range instance.Aliases {
		if boost := fieldScore(query, alias, 3, 1.5); boost > aliasScore {
			aliasScore = boost
		}
	}
	if aliasScore > 0 {
		score += aliasScore
		signals = append(signals, "alias")
	}
	if boost := fieldScore(query, instance.Description, 2, 0.5); boost > 0 {
		score += boost
		signals = append(signals, "description")
	}
	return score, signals
}

func fieldScore(query, value string, exact, partial float64) float64 {
	if value == "" {
		return 0
	}
	if value == query {
		return exact
	}
	if strings.Contains(value, query) {
		return partial
	}
	return 0
}
