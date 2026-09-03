package index

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"blume-mcp/dispatcher/internal/model"
)

func TestMemoryIndexMarkdownSections(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		query     string
		wantTitle string
	}{
		{
			name:      "heading",
			content:   "# Heading\nbody",
			query:     "body",
			wantTitle: "Heading",
		},
		{
			name:      "plain",
			content:   "plain body",
			query:     "plain",
			wantTitle: "",
		},
		{
			name:      "not-heading",
			content:   "#not-a-heading\nbody",
			query:     "#not-a-heading",
			wantTitle: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx := NewMemoryIndex()
			doc := model.Document{InstanceName: "test-instance", Content: []byte(tt.content)}
			if err := idx.Replace(context.Background(), "generation-1", []model.Document{doc}); err != nil {
				t.Fatalf("Replace: %v", err)
			}
			matches, err := idx.Search(context.Background(), tt.query, 10)
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			if len(matches) != 1 {
				t.Fatalf("len(matches) = %d, want 1", len(matches))
			}
			if matches[0].SectionTitle != tt.wantTitle {
				t.Errorf("SectionTitle = %q, want %q", matches[0].SectionTitle, tt.wantTitle)
			}
		})
	}
}

func TestMemoryIndexReplace(t *testing.T) {
	idx := NewMemoryIndex()

	oldDoc := model.Document{InstanceName: "old-instance", Content: []byte("# Old\nold content")}
	if err := idx.Replace(context.Background(), "gen-1", []model.Document{oldDoc}); err != nil {
		t.Fatalf("Replace old: %v", err)
	}

	matches, err := idx.Search(context.Background(), "old", 10)
	if err != nil {
		t.Fatalf("Search old: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("len(old matches) = %d, want 1", len(matches))
	}
	if matches[0].SectionTitle != "Old" {
		t.Errorf("old SectionTitle = %q, want %q", matches[0].SectionTitle, "Old")
	}

	newDoc := model.Document{InstanceName: "new-instance", Content: []byte("# New\nnew content")}
	if err := idx.Replace(context.Background(), "gen-2", []model.Document{newDoc}); err != nil {
		t.Fatalf("Replace new: %v", err)
	}

	matches, err = idx.Search(context.Background(), "old", 10)
	if err != nil {
		t.Fatalf("Search old after replace: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("len(old matches after replace) = %d, want 0", len(matches))
	}

	matches, err = idx.Search(context.Background(), "new", 10)
	if err != nil {
		t.Fatalf("Search new after replace: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("len(new matches after replace) = %d, want 1", len(matches))
	}
	if matches[0].SectionTitle != "New" {
		t.Errorf("new SectionTitle = %q, want %q", matches[0].SectionTitle, "New")
	}
}

func TestMemoryIndexMultipleMatchingSections(t *testing.T) {
	idx := NewMemoryIndex()
	content := "# First\nshared alpha\n## Second\nshared beta"
	doc := model.Document{InstanceName: "shared-instance", Content: []byte(content)}
	if err := idx.Replace(context.Background(), "gen-1", []model.Document{doc}); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	matches, err := idx.Search(context.Background(), "shared", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("len(matches) = %d, want 2", len(matches))
	}
	if matches[0].SectionTitle != "First" || matches[1].SectionTitle != "Second" {
		t.Errorf("titles = %q, %q, want %q, %q", matches[0].SectionTitle, matches[1].SectionTitle, "First", "Second")
	}
	if matches[0].InstanceName != "shared-instance" || matches[1].InstanceName != "shared-instance" {
		t.Errorf("InstanceName mismatch")
	}
}

func TestMemoryIndexDeterministicTieOrder(t *testing.T) {
	idx := NewMemoryIndex()
	docs := []model.Document{
		{InstanceName: "b", Content: []byte("# Z\nshared")},
		{InstanceName: "a", Content: []byte("# B\nshared")},
		{InstanceName: "a", Content: []byte("# A\nshared")},
	}
	if err := idx.Replace(context.Background(), "gen-1", docs); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	matches, err := idx.Search(context.Background(), "shared", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(matches) != 3 {
		t.Fatalf("len(matches) = %d, want 3", len(matches))
	}

	expected := []struct {
		Instance string
		Title    string
	}{
		{"a", "A"},
		{"a", "B"},
		{"b", "Z"},
	}

	for i, want := range expected {
		if matches[i].InstanceName != want.Instance {
			t.Errorf("match[%d].InstanceName = %q, want %q", i, matches[i].InstanceName, want.Instance)
		}
		if matches[i].SectionTitle != want.Title {
			t.Errorf("match[%d].SectionTitle = %q, want %q", i, matches[i].SectionTitle, want.Title)
		}
	}
}

func TestMemoryIndexSearchEdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		query   string
		limit   int
		wantLen int
	}{
		{"empty_query", "", 10, 0},
		{"whitespace_query", "   \t\n  ", 10, 0},
		{"limit_zero", "test", 0, 0},
		{"negative_limit", "test", -1, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx := NewMemoryIndex()
			doc := model.Document{InstanceName: "test", Content: []byte("# Title\ntest content")}
			if err := idx.Replace(context.Background(), "gen-1", []model.Document{doc}); err != nil {
				t.Fatalf("Replace: %v", err)
			}
			matches, err := idx.Search(context.Background(), tt.query, tt.limit)
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			if len(matches) != tt.wantLen {
				t.Errorf("len(matches) = %d, want %d", len(matches), tt.wantLen)
			}
		})
	}
}

func TestMemoryIndexSearchCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	idx := NewMemoryIndex()
	doc := model.Document{InstanceName: "test", Content: []byte("# Title\ntest content")}
	if err := idx.Replace(context.Background(), "gen-1", []model.Document{doc}); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	matches, err := idx.Search(ctx, "test", 10)
	if err != context.Canceled {
		t.Fatalf("Search error = %v, want %v", err, context.Canceled)
	}
	if matches != nil {
		t.Errorf("matches = %v, want nil", matches)
	}
}

func TestMemoryIndexReplaceCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	idx := NewMemoryIndex()
	oldDoc := model.Document{InstanceName: "old", Content: []byte("# Old\nold content")}
	if err := idx.Replace(context.Background(), "gen-1", []model.Document{oldDoc}); err != nil {
		t.Fatalf("Replace old: %v", err)
	}

	newDoc := model.Document{InstanceName: "new", Content: []byte("# New\nnew content")}
	err := idx.Replace(ctx, "gen-2", []model.Document{newDoc})
	if err != context.Canceled {
		t.Fatalf("Replace error = %v, want %v", err, context.Canceled)
	}

	matches, err := idx.Search(context.Background(), "old", 10)
	if err != nil {
		t.Fatalf("Search old: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("len(old matches) = %d, want 1", len(matches))
	}
	if matches[0].SectionTitle != "Old" {
		t.Errorf("old SectionTitle = %q, want %q", matches[0].SectionTitle, "Old")
	}

	matches, err = idx.Search(context.Background(), "new", 10)
	if err != nil {
		t.Fatalf("Search new: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("len(new matches) = %d, want 0", len(matches))
	}
}

func TestMemoryIndexBM25RareAndCommonTerms(t *testing.T) {
	idx := NewMemoryIndex()
	docs := []model.Document{
		{InstanceName: "both", Content: []byte("# Both\nrare common")},
		{InstanceName: "common1", Content: []byte("# Common1\ncommon common")},
		{InstanceName: "common2", Content: []byte("# Common2\ncommon")},
	}
	if err := idx.Replace(context.Background(), "gen-1", docs); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	matches, err := idx.Search(context.Background(), "rare common", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(matches) != 3 {
		t.Fatalf("len(matches) = %d, want 3", len(matches))
	}

	if matches[0].SectionTitle != "Both" {
		t.Errorf("first result SectionTitle = %q, want %q", matches[0].SectionTitle, "Both")
	}

	bothScore := matches[0].Score
	for _, m := range matches[1:] {
		if m.Score >= bothScore {
			t.Errorf("common-only result Score %v >= both Score %v", m.Score, bothScore)
		}
	}
}

func TestMemoryIndexReplaceAtomicVisibility(t *testing.T) {
	idx := NewMemoryIndex()
	oldDocs := []model.Document{
		{InstanceName: "old1", Content: []byte("# Old1\nshared")},
		{InstanceName: "old2", Content: []byte("# Old2\nshared")},
	}
	newDocs := []model.Document{
		{InstanceName: "new1", Content: []byte("# New1\nshared")},
		{InstanceName: "new2", Content: []byte("# New2\nshared")},
	}
	if err := idx.Replace(context.Background(), "old", oldDocs); err != nil {
		t.Fatalf("seed old snapshot: %v", err)
	}

	start := make(chan struct{})
	errors := make(chan error, 5)
	var workers sync.WaitGroup

	workers.Add(1)
	go func() {
		defer workers.Done()
		<-start
		for i := 0; i < 100; i++ {
			docs := oldDocs
			if i%2 != 0 {
				docs = newDocs
			}
			if err := idx.Replace(context.Background(), "generation", docs); err != nil {
				errors <- err
				return
			}
		}
	}()

	reader := func() {
		defer workers.Done()
		<-start
		for i := 0; i < 100; i++ {
			matches, err := idx.Search(context.Background(), "shared", 10)
			if err != nil {
				errors <- err
				return
			}
			if len(matches) != 2 {
				errors <- fmt.Errorf("got %d matches, want 2", len(matches))
				return
			}
			titles := map[string]struct{}{
				matches[0].SectionTitle: {},
				matches[1].SectionTitle: {},
			}
			_, old1 := titles["Old1"]
			_, old2 := titles["Old2"]
			_, new1 := titles["New1"]
			_, new2 := titles["New2"]
			isOld := len(titles) == 2 && old1 && old2
			isNew := len(titles) == 2 && new1 && new2
			if !isOld && !isNew {
				errors <- fmt.Errorf("observed partial or mixed snapshot: %v", titles)
				return
			}
		}
	}

	workers.Add(4)
	for i := 0; i < 4; i++ {
		go reader()
	}
	close(start)
	workers.Wait()
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
}
