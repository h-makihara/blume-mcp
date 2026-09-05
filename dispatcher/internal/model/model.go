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

// Get returns the current snapshot.
func (s *SnapshotStore) Get() *Snapshot {
	p := s.current.Load()
	c := *p
	c.Documents = make([]Document, len(p.Documents))
	for i, d := range p.Documents {
		c.Documents[i] = d
		c.Documents[i].Content = append([]byte(nil), d.Content...)
	}
	return &c
}

// Set updates the snapshot atomically.
func (s *SnapshotStore) Set(snapshot *Snapshot) {
	c := *snapshot
	c.Documents = make([]Document, len(snapshot.Documents))
	for i, d := range snapshot.Documents {
		c.Documents[i] = d
		c.Documents[i].Content = append([]byte(nil), d.Content...)
	}
	s.current.Store(&c)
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
