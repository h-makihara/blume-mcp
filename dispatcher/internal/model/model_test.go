package model

import "testing"

func TestSnapshotStoreOwnsPublishedContent(t *testing.T) {
	store := NewSnapshotStore()
	snapshot := &Snapshot{
		Generation: 1,
		Documents: []Document{{
			InstanceName: "agent",
			Content:      []byte("original"),
		}},
	}
	store.Set(snapshot)
	snapshot.Generation = 99
	snapshot.Documents[0].InstanceName = "changed"
	snapshot.Documents[0].Content[0] = 'X'

	first := store.Get()
	assertSnapshotContent(t, first)
	first.Generation = 100
	first.Documents[0].InstanceName = "changed again"
	first.Documents[0].Content[0] = 'Y'
	assertSnapshotContent(t, store.Get())
}

func assertSnapshotContent(t *testing.T, snapshot *Snapshot) {
	t.Helper()
	if snapshot.Generation != 1 || len(snapshot.Documents) != 1 {
		t.Fatalf("stored snapshot changed: %+v", snapshot)
	}
	doc := snapshot.Documents[0]
	if doc.InstanceName != "agent" || string(doc.Content) != "original" {
		t.Fatalf("stored document changed: %+v", doc)
	}
}
