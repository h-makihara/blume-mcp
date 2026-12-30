package index

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"blume-mcp/dispatcher/internal/model"
)

func TestSearchDoesNotRebuildTermStatistics(t *testing.T) {
	ctx := context.Background()
	docs := make([]model.Document, 500)
	for i := range docs {
		docs[i] = model.Document{InstanceName: fmt.Sprint(i), Content: []byte("# Common topic\ncommon shared words")}
	}
	idx := NewMemoryIndex()
	if err := idx.Replace(ctx, "benchmark", docs); err != nil {
		t.Fatal(err)
	}
	allocs := testing.AllocsPerRun(5, func() {
		matches, err := idx.Search(ctx, "rare", 4)
		if err != nil || len(matches) != 0 {
			panic("unexpected result")
		}
	})
	if allocs > 30 {
		t.Fatalf("miss search allocated %.0f times", allocs)
	}
}

func TestBoundedIndexFallbackPreservesRanking(t *testing.T) {
	ctx := context.Background()
	sections := []section{{"a", "common 全角", "rare rare words"}, {"b", "common", "words words rare"}, {"c", "日本語　 common", "other"}}
	fast, err := buildSectionSnapshot(ctx, sections, 100, 100, 1000)
	if err != nil || fast.postings == nil {
		t.Fatalf("normal index: %v", err)
	}
	for _, limits := range [][3]int{{1, 100, 1000}, {100, 1, 1000}, {100, 100, 1}} {
		slow, err := buildSectionSnapshot(ctx, sections, limits[0], limits[1], limits[2])
		if err != nil || slow.postings != nil {
			t.Fatalf("fallback not selected: %v", err)
		}
		for _, q := range []string{"rare rare words", "COMMON", "日本語 全角", "missing"} {
			a, err := (&MemoryIndex{snapshot: fast}).Search(ctx, q, 10)
			if err != nil {
				t.Fatal(err)
			}
			b, err := (&MemoryIndex{snapshot: slow}).Search(ctx, q, 10)
			if err != nil || !reflect.DeepEqual(a, b) {
				t.Fatalf("%q: fast=%+v slow=%+v err=%v", q, a, b, err)
			}
		}
	}
}

func TestOversizedVocabularyUsesBoundedFallback(t *testing.T) {
	var text strings.Builder
	for i := 0; i < maxIndexTerms+100; i++ {
		fmt.Fprintf(&text, "%011d ", i)
	}
	idx := NewMemoryIndex()
	if err := idx.Replace(context.Background(), "large", []model.Document{{InstanceName: "large", Content: []byte(text.String())}}); err != nil {
		t.Fatal(err)
	}
	if idx.snapshot.postings != nil {
		t.Fatal("large vocabulary retained")
	}
	matches, err := idx.Search(context.Background(), "00000000001", 1)
	if err != nil || len(matches) != 1 || matches[0].Score <= 0 {
		t.Fatalf("fallback lost result: %+v %v", matches, err)
	}
}
