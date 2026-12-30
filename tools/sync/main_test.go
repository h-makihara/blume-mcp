package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestDiscover ensures that:
// - Enabled instances are included.
// - Directory name and metadata.name mismatch is rejected.
// - Unknown fields are rejected.
// - Missing required fields are rejected.

// TestCheckMode ensures that --check mode detects drift without modifying files.
func TestCheckMode(t *testing.T) {
	docsDir := t.TempDir()
	// Create a valid mcp.yaml
	dirPath := filepath.Join(docsDir, "test")
	os.MkdirAll(dirPath, 0755)
	path := filepath.Join(dirPath, "mcp.yaml")
	content := "apiVersion: blume-mcp.openai.example/v1alpha1\nkind: MCPDocumentation\nmetadata:\n  name: test\n  title: Test\n  description: desc\n  owner: group:default/team\n  lifecycle: production\nspec:\n  enabled: true\n  replicas:\n    int: 1\n    stg: 1\n    prd: 1\n  resources:\n    requests:\n      cpu: 100m\n      memory: 128Mi\n    limits:\n      cpu: 500m\n      memory: 512Mi\n  dispatcher:\n    priority: 50\n    aliases:\n      - test\n"
	os.WriteFile(path, []byte(content), 0644)
	idxPath := filepath.Join(docsDir, "test", "index.md")
	os.WriteFile(idxPath, []byte("# test"), 0644)

	// Create valid deploy/catalog files in temp dirs
	deployDir := t.TempDir()
	catalogDir := t.TempDir()

	// Generate valid content
	instances, _, err := Discover(docsDir)
	if err != nil {
		t.Fatalf("discover error: %v", err)
	}

	deployData, err := GenerateDeployValues("int", "mcp.example.com", "registry.example.com/blume-mcp", "v1.0.0", instances)
	if err != nil {
		t.Fatalf("generate deploy values error: %v", err)
	}

	generatedCatalogs := make(map[string][]byte)
	for _, inst := range instances {
		data, err := GenerateCatalogEntry("int", "mcp.example.com", inst)
		if err != nil {
			t.Fatalf("generate catalog entry error: %v", err)
		}
		generatedCatalogs[inst.Name+".yaml"] = data
	}
	idxData, err := GenerateCatalogIndex("int", instances)
	if err != nil {
		t.Fatalf("generate catalog index error: %v", err)
	}
	generatedCatalogs["index.yaml"] = idxData

	// Write valid content to temp dirs (matching expected paths)
	deployPath := filepath.Join(deployDir, "generated", "int"+".yaml")
	os.MkdirAll(filepath.Dir(deployPath), 0755)
	os.WriteFile(deployPath, deployData, 0644)

	for name, data := range generatedCatalogs {
		filePath := filepath.Join(catalogDir, "generated", "int", name)
		os.MkdirAll(filepath.Dir(filePath), 0755)
		os.WriteFile(filePath, data, 0644)
	}

	// Test with no drift
	cfg := &Config{
		Env:        "int",
		DocsDir:    docsDir,
		ImageTag:   "v1.0.0",
		Check:      true,
		DeployDir:  deployDir,
		CatalogDir: catalogDir,
		BaseDomain: "mcp.example.com",
		Registry:   "registry.example.com/blume-mcp",
	}
	err = run(cfg)
	if err != nil {
		t.Errorf("run() expected no error, got: %v", err)
	}

	// Test with drift (modify deploy file)
	driftedDeploy := []byte("environment: int\ninstances: []")
	if err := os.WriteFile(deployPath, driftedDeploy, 0644); err != nil {
		t.Fatal(err)
	}
	catalogPath := filepath.Join(catalogDir, "generated", "int", "test.yaml")
	catalogBefore, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	err = run(cfg)
	if err == nil {
		t.Errorf("run() expected error due to drift, got nil")
	}
	deployAfter, err := os.ReadFile(deployPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(deployAfter, driftedDeploy) {
		t.Errorf("check mode modified deploy output:\ngot:\n%s\nwant:\n%s", deployAfter, driftedDeploy)
	}
	catalogAfter, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(catalogAfter, catalogBefore) {
		t.Errorf("check mode modified catalog output:\ngot:\n%s\nwant:\n%s", catalogAfter, catalogBefore)
	}

	if err := os.WriteFile(deployPath, deployData, 0644); err != nil {
		t.Fatal(err)
	}
	driftedCatalog := []byte("kind: Component\nmetadata:\n  name: drifted\n")
	if err := os.WriteFile(catalogPath, driftedCatalog, 0644); err != nil {
		t.Fatal(err)
	}
	if err := run(cfg); err == nil {
		t.Error("run() expected catalog drift error, got nil")
	}
	catalogAfter, err = os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(catalogAfter, driftedCatalog) {
		t.Errorf("check mode modified drifted catalog output:\ngot:\n%s\nwant:\n%s", catalogAfter, driftedCatalog)
	}
}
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
func TestValidateImageTag(t *testing.T) {
	tests := []struct {
		name    string
		tag     string
		wantErr bool
	}{
		{name: "empty", tag: "", wantErr: true},
		{name: "latest", tag: "latest", wantErr: true},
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
		{name: "valid leading underscore", tag: "_build", wantErr: false},
		{name: "valid 128 characters", tag: "a" + strings.Repeat("b", 127), wantErr: false},
		{name: "invalid colon", tag: "v1:bad", wantErr: true},
		{name: "invalid whitespace", tag: "v1 bad", wantErr: true},
		{name: "invalid 129 characters", tag: "a" + strings.Repeat("b", 128), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateImageTag(tt.tag)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateImageTag() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestRunUsesDefaultOutputRoots(t *testing.T) {
	tempDir := t.TempDir()
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tempDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldDir); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})

	docsDir := filepath.Join(tempDir, "docs")
	createMCPYAML(t, docsDir, "test", true, "Test", "desc")
	createIndex(t, docsDir, "test")
	err = run(&Config{
		Env:        "int",
		BaseDomain: "mcp.example.com",
		Registry:   "registry.example.com/blume-mcp",
		ImageTag:   "v1.0.0",
		DocsDir:    docsDir,
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		filepath.Join("deploy", "generated", "int.yaml"),
		filepath.Join("catalog", "generated", "int", "test.yaml"),
		filepath.Join("catalog", "generated", "int", "index.yaml"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected output %s: %v", path, err)
		}
	}
	if _, err := os.Stat("generated"); !os.IsNotExist(err) {
		t.Errorf("unexpected root generated directory: %v", err)
	}
}

func TestCalculateDifferencesIsSorted(t *testing.T) {
	got := CalculateDifferences(
		map[string][]byte{"a.yaml": []byte("new")},
		map[string]string{"z.yaml": "stale"},
	)
	want := []string{"new file: a.yaml", "stale file: z.yaml"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CalculateDifferences() = %v, want %v", got, want)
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

func TestHelmSelectorsAreInstanceSpecific(t *testing.T) {
	resources := renderHelmResources(t, "prd")
	for _, instance := range []string{"agent", "server"} {
		deployment := resources["Deployment/blume-"+instance]
		assertNestedValue(t, deployment, instance, "spec", "selector", "matchLabels", "app.kubernetes.io/instance")
		assertNestedValue(t, deployment, instance, "spec", "template", "metadata", "labels", "app.kubernetes.io/instance")

		service := resources["Service/blume-"+instance]
		assertNestedValue(t, service, instance, "spec", "selector", "app.kubernetes.io/instance")

		pdb := resources["PodDisruptionBudget/blume-"+instance]
		assertNestedValue(t, pdb, instance, "spec", "selector", "matchLabels", "app.kubernetes.io/instance")
	}
}

func TestHelmSchemaRejectsInvalidImageTag(t *testing.T) {
	cmd := exec.Command(
		"helm", "template", "blume-mcp", "../../deploy/chart",
		"-f", "../../deploy/env/int.yaml",
		"-f", "../../deploy/generated/int.yaml",
		"--set-string", "instances[0].image=registry.example.com/blume-mcp/agent:v1:bad",
	)
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("helm accepted invalid image tag:\n%s", output)
	}
	if !strings.Contains(string(output), "/instances/0/image") || !strings.Contains(string(output), "does not match pattern") {
		t.Fatalf("helm failed for an unrelated reason: %v\n%s", err, output)
	}
}

func renderHelmResources(t *testing.T, env string, extra ...string) map[string]map[string]interface{} {
	t.Helper()
	cmd := exec.Command(
		"helm", "template", "blume-mcp", "../../deploy/chart",
		"-f", "../../deploy/env/"+env+".yaml",
		"-f", "../../deploy/generated/"+env+".yaml",
	)
	cmd.Args = append(cmd.Args, extra...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, output)
	}
	return parseHelmResources(t, output)
}

func parseHelmResources(t *testing.T, output []byte) map[string]map[string]interface{} {
	t.Helper()
	resources := make(map[string]map[string]interface{})
	decoder := yaml.NewDecoder(strings.NewReader(string(output)))
	for {
		var resource map[string]interface{}
		err := decoder.Decode(&resource)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("decode rendered manifest: %v", err)
		}
		if len(resource) == 0 {
			continue
		}
		metadata, ok := resource["metadata"].(map[string]interface{})
		if !ok {
			t.Fatalf("resource has no metadata: %v", resource)
		}
		kind, _ := resource["kind"].(string)
		name, _ := metadata["name"].(string)
		resources[kind+"/"+name] = resource
	}
	return resources
}

func TestLocalHelmImageUpdateDoesNotRestartNeighbours(t *testing.T) {
	// The sole dependency is the repository's local chart; no registry is used.
	staged := t.TempDir()
	for _, relative := range []string{"chart", "local/chart"} {
		source := filepath.Join("../../deploy", relative)
		err := filepath.WalkDir(source, func(file string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() && entry.Name() == "charts" {
				return filepath.SkipDir
			}
			rel, err := filepath.Rel(source, file)
			if err != nil {
				return err
			}
			target := filepath.Join(staged, relative, rel)
			if entry.IsDir() {
				return os.MkdirAll(target, 0755)
			}
			content, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			return os.WriteFile(target, content, 0644)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	chart := filepath.Join(staged, "local/chart")
	if output, err := exec.Command("helm", "dependency", "build", chart, "--skip-refresh").CombinedOutput(); err != nil {
		t.Fatalf("prepare local chart: %v\n%s", err, output)
	}
	render := func(extra ...string) map[string]map[string]interface{} {
		t.Helper()
		args := append([]string{"template", "blume-mcp", chart, "-f", filepath.Join(chart, "values.yaml"), "--namespace", "blume-mcp-int"}, extra...)
		output, err := exec.Command("helm", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("render local chart: %v\n%s", err, output)
		}
		return parseHelmResources(t, output)
	}
	before := render()
	after := render("--set-string", "documentation.instances[0].image=blume-mcp-local/agent:changed")
	if reflect.DeepEqual(before["Deployment/blume-agent"], after["Deployment/blume-agent"]) {
		t.Fatal("selected image did not change")
	}
	for _, name := range []string{"blume-server", "blume-dispatcher", "blume-sample-catalog"} {
		if !reflect.DeepEqual(before["Deployment/"+name], after["Deployment/"+name]) {
			t.Fatalf("unrelated Deployment %s changed", name)
		}
	}
}

func TestHelmDispatcherAndIndependentImages(t *testing.T) {
	flags := []string{"--set", "dispatcher.enabled=true", "--set-string", "dispatcher.image=registry.example.com/blume-mcp/dispatcher:v1", "--set-string", "dispatcher.host=dispatcher.int.mcp.example.com", "--set-string", "dispatcher.backstageBaseUrl=http://backstage:7007", "--set-string", "dispatcher.backstageTokenSecret=backstage-token"}
	before := renderHelmResources(t, "int", flags...)
	for _, kind := range []string{"Deployment", "Service", "Ingress", "PodDisruptionBudget"} {
		if before[kind+"/blume-dispatcher"] == nil {
			t.Fatalf("missing %s/dispatcher", kind)
		}
	}
	after := renderHelmResources(t, "int", append(flags, "--set-string", "instances[0].image=registry.example.com/blume-mcp/agent:v2")...)
	for _, name := range []string{"blume-server", "blume-dispatcher"} {
		if !reflect.DeepEqual(before["Deployment/"+name], after["Deployment/"+name]) {
			t.Fatalf("unrelated deployment %s changed", name)
		}
	}
	policy, _ := yaml.Marshal(before["NetworkPolicy/blume-agent"])
	if !strings.Contains(string(policy), "app.kubernetes.io/name: blume-dispatcher") {
		t.Fatal("dispatcher cannot access Blume")
	}
}

func assertNestedValue(t *testing.T, root map[string]interface{}, want string, path ...string) {
	t.Helper()
	if root == nil {
		t.Fatalf("missing rendered resource for %s", strings.Join(path, "."))
	}
	var value interface{} = root
	for _, key := range path {
		mapping, ok := value.(map[string]interface{})
		if !ok {
			t.Fatalf("%s is not a mapping", strings.Join(path, "."))
		}
		value, ok = mapping[key]
		if !ok {
			t.Fatalf("missing %s", strings.Join(path, "."))
		}
	}
	if value != want {
		t.Errorf("%s = %v, want %s", strings.Join(path, "."), value, want)
	}
}

func TestCatalogGenerationRejectsCollisionsAndPreservesTags(t *testing.T) {
	tags := make([]string, 1, 3)
	tags[0] = "original"
	inst := InstanceData{Name: "agent", Tags: tags}
	if _, err := GenerateCatalogFiles("int", "example.com", []InstanceData{inst, inst}); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err := GenerateCatalogFiles("int", "example.com", []InstanceData{{Name: "index"}}); err == nil {
		t.Fatal("reserved index accepted")
	}
	if _, err := GenerateCatalogFiles("int", "example.com", []InstanceData{inst}); err != nil {
		t.Fatal(err)
	}
	if tags[:3][1] != "" {
		t.Fatal("source tag backing array was mutated")
	}
}

func TestWriteOutputPreservesBackupIfRollbackFails(t *testing.T) {
	deploy, catalog := t.TempDir(), t.TempDir()
	old := filepath.Join(catalog, "generated", "int")
	if err := os.MkdirAll(old, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "index.yaml"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	rename := func(from, to string) error {
		if to == filepath.Join(deploy, "generated", "int.yaml") || strings.Contains(from, ".sync-cat-backup-") {
			return fmt.Errorf("injected rename failure")
		}
		return os.Rename(from, to)
	}
	err := writeOutput(deploy, catalog, "int", []byte("deploy"), map[string][]byte{"index.yaml": []byte("new")}, rename)
	if err == nil || !strings.Contains(err.Error(), "restore catalog") {
		t.Fatalf("unexpected: %v", err)
	}
	backups, err := filepath.Glob(filepath.Join(catalog, "generated", ".sync-cat-backup-*"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("backup lost: %v, %v", backups, err)
	}
	bytes, err := os.ReadFile(filepath.Join(backups[0], "index.yaml"))
	if err != nil || string(bytes) != "old" {
		t.Fatal("backup content lost")
	}
}

func TestDiscoverRejectsSymlinkedDocsRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "outside"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "outside"), filepath.Join(root, "docs")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Discover(filepath.Join(root, "docs")); err == nil {
		t.Fatal("symlink root accepted")
	}
}
