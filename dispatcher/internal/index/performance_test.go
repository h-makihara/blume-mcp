package index

import (
	"context"
	"fmt"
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
