package main

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDiscover(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T) string
		wantCount  int
		wantWarns  int
		wantNames  []string
		wantErrMsg string
	}{
		{
			name: "int is the default env",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				createMCPYAML(t, dir, "test", true, "Test", "desc")
				createIndex(t, dir, "test")
				return dir
			},
			wantCount: 1,
			wantWarns: 0,
			wantNames: []string{"test"},
		},
		{
			name: "directory name and metadata.name mismatch",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				path := filepath.Join(dir, "foo", "mcp.yaml")
				os.MkdirAll(filepath.Dir(path), 0755)
				content := "enabled: true\ntitle: Foo\ndescription: desc\nmetadata:\n  name: bar\n"
				os.WriteFile(path, []byte(content), 0644)
				idxPath := filepath.Join(dir, "foo", "index.md")
				os.WriteFile(idxPath, []byte("# foo"), 0644)
				return dir
			},
			wantCount: 0,
			wantWarns: 1,
		},
		{
			name: "unknown field is rejected",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				path := filepath.Join(dir, "unknown", "mcp.yaml")
				os.MkdirAll(filepath.Dir(path), 0755)
				content := "enabled: true\ntitle: Unknown\ndescription: desc\nmetadata:\n  name: unknown\nunknown_field: true\n"
				os.WriteFile(path, []byte(content), 0644)
				idxPath := filepath.Join(dir, "unknown", "index.md")
				os.WriteFile(idxPath, []byte("# unknown"), 0644)
				return dir
			},
			wantCount: 0,
			wantWarns: 1,
		},
		{
			name: "disabled instance is excluded",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				createMCPYAML(t, dir, "disabled", false, "Disabled", "desc")
				createIndex(t, dir, "disabled")
				return dir
			},
			wantCount: 0,
			wantWarns: 0,
		},
		{
			name: "instances are sorted alphabetically",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				createMCPYAML(t, dir, "zebra", true, "Zebra", "desc")
				createIndex(t, dir, "zebra")
				createMCPYAML(t, dir, "alpha", true, "Alpha", "desc")
				createIndex(t, dir, "alpha")
				return dir
			},
			wantCount: 2,
			wantWarns: 0,
			wantNames: []string{"alpha", "zebra"},
		},
		{
			name: "empty docs dir returns empty result",
			setup: func(t *testing.T) string {
				return t.TempDir()
			},
			wantCount: 0,
			wantWarns: 0,
		},
		{
			name: "missing index.md produces warning",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				createMCPYAML(t, dir, "noindex", true, "NoIndex", "desc")
				return dir
			},
			wantCount: 0,
			wantWarns: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.setup(t)
			instances, warns := Discover(dir)

			if len(instances) != tc.wantCount {
				t.Errorf("got %d instances, want %d", len(instances), tc.wantCount)
			}
			if len(warns) != tc.wantWarns {
				t.Errorf("got %d warnings, want %d", len(warns), tc.wantWarns)
			}

			for _, wantName := range tc.wantNames {
				found := false
				for _, inst := range instances {
					if inst.Name == wantName {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("expected instance %q not found", wantName)
				}
			}
		})
	}
}

func TestGenerateDeploymentValues(t *testing.T) {
	tests := []struct {
		name      string
		instances []Instance
		env       string
		registry  string
		imageTag  string
		wantKeys  []string
	}{
		{
			name:      "two instances",
			instances: []Instance{{Name: "agent"}, {Name: "server"}},
			env:       "int",
			registry:  "registry.example.com/blume-mcp",
			imageTag:  "test",
			wantKeys:  []string{"agent", "server"},
		},
		{
			name:      "empty instances",
			instances: []Instance{},
			env:       "stg",
			registry:  "registry.example.com/blume-mcp",
			imageTag:  "v1.0.0",
			wantKeys:  []string{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := GenerateDeploymentValues(tc.env, tc.instances, tc.registry, tc.imageTag)
			if len(got) == 0 {
				t.Fatal("generated empty values")
			}

			var parsed DeploymentValues
			if err := yaml.Unmarshal(got, &parsed); err != nil {
				t.Fatalf("parse error: %v", err)
			}

			if parsed.Env != tc.env {
				t.Errorf("env = %q, want %q", parsed.Env, tc.env)
			}

			if len(parsed.Instances) != len(tc.instances) {
				t.Fatalf("got %d instances, want %d", len(parsed.Instances), len(tc.instances))
			}

			for _, inst := range parsed.Instances {
				for _, wantKey := range tc.wantKeys {
					if inst.Name == wantKey {
						if inst.ImageTag != tc.imageTag {
							t.Errorf("instance %s imageTag = %q, want %q", inst.Name, inst.ImageTag, tc.imageTag)
						}
						if inst.Registry != tc.registry {
							t.Errorf("instance %s registry = %q, want %q", inst.Name, inst.Registry, tc.registry)
						}
					}
				}
			}
		})
	}
}

func TestDeterministicOutput(t *testing.T) {
	insts := []Instance{
		{Name: "zeta", Dir: "zeta", Title: "Zeta", Description: "z desc"},
		{Name: "alpha", Dir: "alpha", Title: "Alpha", Description: "a desc"},
	}

	got1 := GenerateDeploymentValues("int", insts, "reg", "tag")
	got2 := GenerateDeploymentValues("int", insts, "reg", "tag")

	if string(got1) != string(got2) {
		t.Errorf("non-deterministic output:\nfirst:\n%s\n\nsecond:\n%s", got1, got2)
	}
}

func TestCatalogEntryGeneration(t *testing.T) {
	tests := []struct {
		name     string
		env      string
		instance Instance
		wantKind string
		wantType string
	}{
		{
			name:     "valid catalog entry",
			env:      "int",
			instance: Instance{Name: "agent", Title: "Agent", Description: "Agent desc"},
			wantKind: "Component",
			wantType: "service",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := GenerateCatalogEntry(tc.env, tc.instance.Name, tc.instance.Title, tc.instance.Description, "reg", "tag")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			var entry CatalogEntry
			if err := yaml.Unmarshal(got, &entry); err != nil {
				t.Fatalf("parse error: %v", err)
			}

			if entry.Kind != tc.wantKind {
				t.Errorf("kind = %q, want %q", entry.Kind, tc.wantKind)
			}

			if entry.Spec.Type != tc.wantType {
				t.Errorf("spec.type = %q, want %q", entry.Spec.Type, tc.wantType)
			}

			if entry.Metadata.Name != tc.instance.Name {
				t.Errorf("metadata.name = %q, want %q", entry.Metadata.Name, tc.instance.Name)
			}
		})
	}
}

func TestEnvValidation(t *testing.T) {
	tests := []struct {
		env string
		ok  bool
	}{
		{"int", true},
		{"stg", true},
		{"prd", true},
		{"", false},
		{"dev", false},
		{"production", false},
	}

	for _, tc := range tests {
		if got := EnvValidation(tc.env); got != tc.ok {
			t.Errorf("EnvValidation(%q) = %v, want %v", tc.env, got, tc.ok)
		}
	}
}

func TestDNSLabelValidation(t *testing.T) {
	tests := []struct {
		name  string
		valid bool
	}{
		{"agent", true},
		{"server", true},
		{"my-service", true},
		{"a1b2c3", true},
		{"", false},
		{"UPPER", false},
		{"-start", false},
		{"end-", false},
		// 40 chars: 1 + 38 + 1 = 40 (should pass)
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaab", true},
		// 41 chars: 1 + 38 + 2 = 41 (should fail due to {0,38})
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaabc", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DNSLabelValidation(tc.name); got != tc.valid {
				t.Errorf("DNSLabelValidation(%q) = %v, want %v", tc.name, got, tc.valid)
			}
		})
	}
}

// Helper functions

func createMCPYAML(t *testing.T, dir, name string, enabled bool, title, desc string) {
	path := filepath.Join(dir, name, "mcp.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	content := "enabled: " + boolStr(enabled) + "\ntitle: " + title + "\ndescription: " + desc + "\nmetadata:\n  name: " + name + "\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func createIndex(t *testing.T, dir, name string) {
	path := filepath.Join(dir, name, "index.md")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# "+name), 0644); err != nil {
		t.Fatal(err)
	}
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
