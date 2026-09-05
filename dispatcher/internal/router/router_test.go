package router

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"blume-mcp/dispatcher/internal/index"
	"blume-mcp/dispatcher/internal/model"
)

type fakeSearcher struct {
	matches []model.Match
	err     error
	query   string
}

func (f *fakeSearcher) Search(_ context.Context, query string, _ int) ([]model.Match, error) {
	f.query = query
	return append([]model.Match(nil), f.matches...), f.err
}

func TestRouteMetadata(t *testing.T) {
	instances := []model.Instance{
		{Name: "agent", Title: "Assistant", Description: "Authentication guide", Aliases: []string{"エージェント"}, MCPURL: "http://agent.internal/mcp", PublicMCPURL: "https://agent.example/mcp"},
		{Name: "server", Title: "Server", Description: "Runtime server", MCPURL: "http://server.internal/mcp", PublicMCPURL: "https://server.example/mcp"},
	}
	tests := []struct {
		name, query, wantReason string
	}{
		{name: "English name", query: "agent", wantReason: "name"},
		{name: "Japanese alias", query: "エージェント", wantReason: "alias"},
		{name: "NFKC", query: "ＡＧＥＮＴ", wantReason: "name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			searcher := &fakeSearcher{}
			got, err := New(searcher, instances, 0.20, 0.05).Route(context.Background(), tt.query, 3)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Fatalf("got %d candidates, want 1: %+v", len(got), got)
			}
			if got[0].Name != "agent" || got[0].Reason != tt.wantReason || got[0].MCPURL != "https://agent.example/mcp" {
				t.Fatalf("unexpected candidate: %+v", got[0])
			}
			if got[0].Score != 3 {
				t.Fatalf("Score = %v, want 3", got[0].Score)
			}
			if searcher.query == "" {
				t.Fatal("normalized query was not sent to Search")
			}
		})
	}
}

func TestRouteSectionAggregationAndReasonOrder(t *testing.T) {
	searcher := &fakeSearcher{matches: []model.Match{
		{InstanceName: "agent", Score: 1},
		{InstanceName: "agent", Score: 4},
		{InstanceName: "agent", Score: 2},
		{InstanceName: "agent", Score: 3},
		{InstanceName: "unknown", Score: 100},
	}}
	instances := []model.Instance{{Name: "agent", Title: "Agent topic", Description: "agent reference", Aliases: []string{"agent alias"}}}
	got, err := New(searcher, instances, 0.20, 0.05).Route(context.Background(), "agent", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d candidates, want 1", len(got))
	}
	if got[0].Score != 15.25 {
		t.Fatalf("Score = %v, want 15.25", got[0].Score)
	}
	if got[0].Reason != "name, title, alias, description, llms sections" {
		t.Fatalf("Reason = %q", got[0].Reason)
	}
}

func TestRouteThresholdAndAmbiguity(t *testing.T) {
	instances := []model.Instance{{Name: "a"}, {Name: "b"}}

	t.Run("below threshold", func(t *testing.T) {
		searcher := &fakeSearcher{matches: []model.Match{{InstanceName: "a", Score: 0.19}}}
		got, err := New(searcher, instances, 0.20, 0.05).Route(context.Background(), "query", 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 0 {
			t.Fatalf("got %+v, want no candidates", got)
		}
	})

	t.Run("ambiguous top one returns two", func(t *testing.T) {
		searcher := &fakeSearcher{matches: []model.Match{
			{InstanceName: "a", Score: 0.50},
			{InstanceName: "b", Score: 0.48},
		}}
		got, err := New(searcher, instances, 0.20, 0.05).Route(context.Background(), "query", 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].Name != "a" || got[1].Name != "b" {
			t.Fatalf("unexpected ambiguous candidates: %+v", got)
		}
	})
}

func TestRouteInputAndErrors(t *testing.T) {
	instances := []model.Instance{{Name: "agent"}}
	for _, tc := range []struct {
		name, query string
		topK        int
	}{
		{name: "blank", query: " \t\n", topK: 1},
		{name: "zero topK", query: "agent", topK: 0},
		{name: "negative topK", query: "agent", topK: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := New(&fakeSearcher{}, instances, 0.20, 0.05).Route(context.Background(), tc.query, tc.topK)
			if err != nil || len(got) != 0 {
				t.Fatalf("got (%+v, %v), want empty success", got, err)
			}
		})
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := New(&fakeSearcher{}, instances, 0.20, 0.05).Route(ctx, "agent", 1)
	if err != context.Canceled || got != nil {
		t.Fatalf("got (%+v, %v), want nil, context.Canceled", got, err)
	}

	wantErr := errors.New("search failed")
	got, err = New(&fakeSearcher{err: wantErr}, instances, 0.20, 0.05).Route(context.Background(), "agent", 1)
	if !errors.Is(err, wantErr) || got != nil {
		t.Fatalf("got (%+v, %v), want nil, wrapped search error", got, err)
	}
}

func TestRoutePriority(t *testing.T) {
	instances := []model.Instance{
		{Name: "relevant", Priority: 0},
		{Name: "priority", Priority: 100},
	}

	t.Run("does not reverse relevance", func(t *testing.T) {
		searcher := &fakeSearcher{matches: []model.Match{
			{InstanceName: "relevant", Score: 0.5},
			{InstanceName: "priority", Score: 0.4},
		}}
		got, err := New(searcher, instances, 0.20, 0.05).Route(context.Background(), "query", 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].Name != "relevant" || got[1].Name != "priority" {
			t.Fatalf("unexpected order: %+v", got)
		}
	})

	t.Run("breaks exact tie", func(t *testing.T) {
		searcher := &fakeSearcher{matches: []model.Match{
			{InstanceName: "relevant", Score: 0.5},
			{InstanceName: "priority", Score: 0.5},
		}}
		got, err := New(searcher, instances, 0.20, 0.05).Route(context.Background(), "query", 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].Name != "priority" || got[1].Name != "relevant" {
			t.Fatalf("unexpected tie order: %+v", got)
		}
	})
}

func BenchmarkRoute100Instances10000Sections(b *testing.B) {
	instances := make([]model.Instance, 100)
	documents := make([]model.Document, 100)
	for i := range instances {
		name := fmt.Sprintf("instance-%03d", i)
		instances[i] = model.Instance{Name: name, Title: "Shared routing service"}
		var content strings.Builder
		for section := 0; section < 100; section++ {
			fmt.Fprintf(&content, "# Topic %d\nshared routing topic instance %d section %d\n", section, i, section)
		}
		documents[i] = model.Document{InstanceName: name, Content: []byte(content.String())}
	}

	ctx := context.Background()
	memory := index.NewMemoryIndex()
	if err := memory.Replace(ctx, "benchmark", documents); err != nil {
		b.Fatal(err)
	}
	router := New(memory, instances, 0.20, 0.05)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := router.Route(ctx, "shared routing topic", 3); err != nil {
			b.Fatal(err)
		}
	}
}
