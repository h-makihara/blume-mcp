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
	minScore       float64
	ambiguityDelta float64
}

// New creates a router over an immutable instance snapshot.
func New(searcher Searcher, instances []model.Instance, minScore, ambiguityDelta float64) *Router {
	cloned := append([]model.Instance(nil), instances...)
	for i := range cloned {
		cloned[i].Aliases = append([]string(nil), cloned[i].Aliases...)
	}
	return &Router{searcher: searcher, instances: cloned, minScore: minScore, ambiguityDelta: ambiguityDelta}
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
	sectionScores := make(map[string][]float64)
	for _, match := range matches {
		sectionScores[match.InstanceName] = append(sectionScores[match.InstanceName], match.Score)
	}

	priorities := make(map[string]int, len(r.instances))
	candidates := make([]model.Candidate, 0, len(r.instances))
	for _, instance := range r.instances {
		score, signals := metadataScore(query, instance)
		if scores := sectionScores[instance.Name]; len(scores) > 0 {
			sort.Slice(scores, func(i, j int) bool { return scores[i] > scores[j] })
			if len(scores) > 3 {
				scores = scores[:3]
			}
			for _, sectionScore := range scores {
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
	value = normalize(value)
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
