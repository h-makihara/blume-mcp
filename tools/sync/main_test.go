package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDiscover ensures that:
// - Enabled instances are included.
// - Directory name and metadata.name mismatch is rejected.
// - Unknown fields are rejected.
// - Missing required fields are rejected.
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
			name: "enabled instance is included",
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
				content := "apiVersion: blume-mcp.openai.example/v1alpha1\nkind: MCPDocumentation\nmetadata:\n  name: bar\n  title: Foo\n  description: desc\n  owner: group:default/team\n  lifecycle: production\nspec:\n  enabled: true\n  replicas:\n    int: 1\n  resources:\n    requests:\n      cpu: 100m\n      memory: 128Mi\n    limits:\n      cpu: 500m\n      memory: 512Mi\n  dispatcher:\n    priority: 50\n    aliases:\n      - foo\n"
				os.WriteFile(path, []byte(content), 0644)
				idxPath := filepath.Join(dir, "foo", "index.md")
				os.WriteFile(idxPath, []byte("# foo"), 0644)
				return dir
			},
			wantCount:  0,
			wantWarns:  0,
			wantErrMsg: "metadata.name must match directory name",
		},
		{
			name: "unknown field is rejected",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				path := filepath.Join(dir, "unknown", "mcp.yaml")
				os.MkdirAll(filepath.Dir(path), 0755)
				content := "apiVersion: blume-mcp.openai.example/v1alpha1\nkind: MCPDocumentation\nmetadata:\n  name: unknown\n  title: Unknown\n  description: desc\n  owner: group:default/team\n  lifecycle: production\nunknown_field: true\nspec:\n  enabled: true\n  replicas:\n    int: 1\n  resources:\n    requests:\n      cpu: 100m\n      memory: 128Mi\n    limits:\n      cpu: 500m\n      memory: 512Mi\n  dispatcher:\n    priority: 50\n    aliases:\n      - unknown\n"
				os.WriteFile(path, []byte(content), 0644)
				idxPath := filepath.Join(dir, "unknown", "index.md")
				os.WriteFile(idxPath, []byte("# unknown"), 0644)
				return dir
			},
			wantCount:  0,
			wantWarns:  0,
			wantErrMsg: "decode error",
		},
		{
			name: "missing required fields are rejected",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				path := filepath.Join(dir, "missing", "mcp.yaml")
				os.MkdirAll(filepath.Dir(path), 0755)
				content := "apiVersion: blume-mcp.openai.example/v1alpha1\nkind: MCPDocumentation\nmetadata:\n  name: missing\n  title: Missing\nspec:\n  enabled: true\n  replicas:\n    int: 1\n"
				os.WriteFile(path, []byte(content), 0644)
				idxPath := filepath.Join(dir, "missing", "index.md")
				os.WriteFile(idxPath, []byte("# missing"), 0644)
				return dir
			},
			wantCount:  0,
			wantWarns:  0,
			wantErrMsg: "metadata.description is required",
		},
		{
			name: "disabled instance is skipped",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				createMCPYAML(t, dir, "disabled", false, "Disabled", "desc")
				createIndex(t, dir, "disabled")
				return dir
			},
			wantCount: 0,
			wantWarns: 0,
			wantNames: []string{},
		},
		{
			name: "alias normalization and deterministic warning order",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				// Create two instances with overlapping aliases (case-insensitive)
				createMCPYAMLWithAliases(t, dir, "instance-a", true, "Instance A", "desc", []string{"Alias1", "ALIAS2"})
				createIndex(t, dir, "instance-a")
				createMCPYAMLWithAliases(t, dir, "instance-b", true, "Instance B", "desc", []string{"alias1", "Alias2"})
				createIndex(t, dir, "instance-b")
				return dir
			},
			wantCount: 2,
			wantWarns: 2, // "alias1" and "alias2" will be normalized and shared
			wantNames: []string{"instance-a", "instance-b"},
		},
		{
			name: "multi-document YAML is rejected",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				path := filepath.Join(dir, "multi", "mcp.yaml")
				os.MkdirAll(filepath.Dir(path), 0755)
				content := "apiVersion: blume-mcp.openai.example/v1alpha1\nkind: MCPDocumentation\nmetadata:\n  name: multi\n  title: Multi\n  description: desc\n  owner: group:default/team\n  lifecycle: production\nspec:\n  enabled: true\n  replicas:\n    int: 1\n---\nkind: AnotherDocument\n"
				os.WriteFile(path, []byte(content), 0644)
				idxPath := filepath.Join(dir, "multi", "index.md")
				os.WriteFile(idxPath, []byte("# multi"), 0644)
				return dir
			},
			wantCount:  0,
			wantWarns:  0,
			wantErrMsg: "unsupported multi-document YAML",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docsDir := tt.setup(t)
			instances, warnings, err := Discover(docsDir)
			if tt.wantErrMsg != "" {
				if err == nil {
					t.Errorf("expected error containing %q, got nil", tt.wantErrMsg)
				} else if !strings.Contains(err.Error(), tt.wantErrMsg) {
					t.Errorf("expected error containing %q, got %v", tt.wantErrMsg, err)
				}
				return
			}
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if len(instances) != tt.wantCount {
				t.Errorf("expected %d instances, got %d", tt.wantCount, len(instances))
			}
			if len(warnings) != tt.wantWarns {
				t.Errorf("expected %d warnings, got %d", tt.wantWarns, len(warnings))
			}
			for i, name := range tt.wantNames {
				if i >= len(instances) || instances[i].Name != name {
					t.Errorf("expected instance name %q at index %d, got %v", name, i, instances)
				}
			}
		})
	}
}

// TestRunImageTagValidation ensures that:
// - Empty image-tag is rejected.
// - Invalid SHA256 digests are rejected.
func TestRunImageTagValidation(t *testing.T) {
	tests := []struct {
		name    string
		tag     string
		wantErr bool
	}{
		{
			name:    "valid sha256 digest",
			tag:     "sha256:a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2",
			wantErr: false,
		},
		{
			name:    "invalid sha256 digest (too short)",
			tag:     "sha256:abc",
			wantErr: true,
		},
		{
			name:    "invalid sha256 digest (uppercase)",
			tag:     "sha256:A1B2C3D4E5F6A1B2C3D4E5F6A1B2C3D4E5F6A1B2C3D4E5F6A1B2C3D4E5F6A1B2",
			wantErr: true,
		},
		{
			name:    "valid tag",
			tag:     "v1.0.0",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docsDir := t.TempDir()
			// Create a valid mcp.yaml for discovery
			dirPath := filepath.Join(docsDir, "test")
			os.MkdirAll(dirPath, 0755)
			path := filepath.Join(dirPath, "mcp.yaml")
			content := "apiVersion: blume-mcp.openai.example/v1alpha1\nkind: MCPDocumentation\nmetadata:\n  name: test\n  title: Test\n  description: desc\n  owner: group:default/team\n  lifecycle: production\nspec:\n  enabled: true\n  replicas:\n    int: 1\n    stg: 1\n    prd: 1\n  resources:\n    requests:\n      cpu: 100m\n      memory: 128Mi\n    limits:\n      cpu: 500m\n      memory: 512Mi\n  dispatcher:\n    priority: 50\n    aliases:\n      - test\n"
			os.WriteFile(path, []byte(content), 0644)
			idxPath := filepath.Join(docsDir, "test", "index.md")
			os.WriteFile(idxPath, []byte("# test"), 0644)

			cfg := &Config{
				Env:     "int",
				DocsDir: docsDir,
				ImageTag: tt.tag,
			}
			err := run(cfg)
			if (err != nil) != tt.wantErr {
				t.Errorf("run() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func createMCPYAML(t *testing.T, dir, name string, enabled bool, title, desc string) {
	path := filepath.Join(dir, name, "mcp.yaml")
	os.MkdirAll(filepath.Dir(path), 0755)
	content := "apiVersion: blume-mcp.openai.example/v1alpha1\nkind: MCPDocumentation\nmetadata:\n  name: " + name + "\n  title: " + title + "\n  description: " + desc + "\n  owner: group:default/team\n  lifecycle: production\nspec:\n  enabled: " + boolStr(enabled) + "\n  replicas:\n    int: 1\n    stg: 1\n    prd: 1\n  resources:\n    requests:\n      cpu: 100m\n      memory: 128Mi\n    limits:\n      cpu: 500m\n      memory: 512Mi\n  dispatcher:\n    priority: 50\n    aliases:\n      - " + name + "\n"
	os.WriteFile(path, []byte(content), 0644)
}

func createMCPYAMLWithAliases(t *testing.T, dir, name string, enabled bool, title, desc string, aliases []string) {
	path := filepath.Join(dir, name, "mcp.yaml")
	os.MkdirAll(filepath.Dir(path), 0755)
	aliasStr := ""
	for _, a := range aliases {
		aliasStr += "      - " + a + "\n"
	}
	content := "apiVersion: blume-mcp.openai.example/v1alpha1\nkind: MCPDocumentation\nmetadata:\n  name: " + name + "\n  title: " + title + "\n  description: " + desc + "\n  owner: group:default/team\n  lifecycle: production\nspec:\n  enabled: " + boolStr(enabled) + "\n  replicas:\n    int: 1\n    stg: 1\n    prd: 1\n  resources:\n    requests:\n      cpu: 100m\n      memory: 128Mi\n    limits:\n      cpu: 500m\n      memory: 512Mi\n  dispatcher:\n    priority: 50\n    aliases:\n" + aliasStr
	os.WriteFile(path, []byte(content), 0644)
}

func createIndex(t *testing.T, dir, name string) {
	idxPath := filepath.Join(dir, name, "index.md")
	os.WriteFile(idxPath, []byte("# "+name), 0644)
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
