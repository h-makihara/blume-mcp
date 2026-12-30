package model

import (
	"sync/atomic"
	"time"
)

// Instance represents a discovered MCP instance from Backstage catalog.
type Instance struct {
	Name         string
	Title        string
	Description  string
	Owner        string
	Kind         string
	Environment  string
	LLMSURL      string
	MCPURL       string
	PublicMCPURL string
	Enabled      bool
	Priority     int
	Aliases      []string
}

// Document represents a fetched llms.txt content with versioning.
type Document struct {
	InstanceName string
	SourceURL    string
	Content      []byte
	ETag         string
	LastModified string
}

// Snapshot represents a generation of documents.
type Snapshot struct {
	Generation         int64
	PreviousGeneration int64
	Documents          []Document
	LastFetchedAt      time.Time
	IsStale            bool
	Ready              bool
}

// SnapshotStore provides an in-memory atomic snapshot storage.
type SnapshotStore struct {
	current *atomic.Pointer[Snapshot]
}

// NewSnapshotStore creates a new empty snapshot store.
func NewSnapshotStore() *SnapshotStore {
	var p atomic.Pointer[Snapshot]
	p.Store(&Snapshot{Generation: 0, Documents: []Document{}})
	return &SnapshotStore{current: &p}
}

// Get returns an owned copy of the current snapshot, including document content.
func (s *SnapshotStore) Get() *Snapshot {
	return cloneSnapshot(s.current.Load())
}

// Set publishes an owned copy of the snapshot atomically.
func (s *SnapshotStore) Set(snapshot *Snapshot) {
	s.current.Store(cloneSnapshot(snapshot))
}

func cloneSnapshot(snapshot *Snapshot) *Snapshot {
	cloned := *snapshot
	cloned.Documents = make([]Document, len(snapshot.Documents))
	for i, doc := range snapshot.Documents {
		cloned.Documents[i] = doc
		cloned.Documents[i].Content = append([]byte(nil), doc.Content...)
	}
	return &cloned
}

// Match represents a matched section from a document.
type Match struct {
	InstanceName string
	SectionTitle string
	SectionText  string
	Score        float64
}

// Candidate represents a routed MCP instance.
type Candidate struct {
	Name   string
	Score  float64
	Reason string
	MCPURL string
}
