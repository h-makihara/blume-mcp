package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestTargetedUpdateAndRollbackPreserveOtherImages(t *testing.T) {
	cfg := &Config{Env: "int", BaseDomain: "mcp.example.com", Registry: "registry.example.com/blume-mcp", ImageTag: "v1", DocsDir: t.TempDir(), DeployDir: t.TempDir(), CatalogDir: t.TempDir()}
	for _, name := range []string{"agent", "server"} {
		createMCPYAML(t, cfg.DocsDir, name, true, name, "description")
		createIndex(t, cfg.DocsDir, name)
	}
	if err := run(cfg); err != nil {
		t.Fatal(err)
	}
	read := func() DeploymentValues {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(cfg.DeployDir, "generated", "int.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		var v DeploymentValues
		if err := yaml.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := read()
	cfg.Instance = "agent"
	for _, tag := range []string{"v2", "sha256:" + strings.Repeat("a", 64), "v1"} {
		cfg.ImageTag = tag
		if err := run(cfg); err != nil {
			t.Fatal(err)
		}
		after := read()
		if !reflect.DeepEqual(after.Instances[1], before.Instances[1]) {
			t.Fatal("unrelated instance changed")
		}
		sep := ":"
		if strings.HasPrefix(tag, "sha256:") {
			sep = "@"
		}
		if after.Instances[0].Image != cfg.Registry+"/agent"+sep+tag {
			t.Fatalf("wrong image: %s", after.Instances[0].Image)
		}
		cfg.Check = true
		if err := run(cfg); err != nil {
			t.Fatal(err)
		}
		cfg.Check = false
	}
	cfg.Instance, cfg.ImageTag = "", ""
	if err := run(cfg); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, read()) {
		t.Fatal("metadata-only sync changed images")
	}
	cfg.Instance, cfg.ImageTag = "typo", "v3"
	if err := run(cfg); err == nil {
		t.Fatal("unknown instance accepted")
	}
	if !reflect.DeepEqual(before, read()) {
		t.Fatal("failed sync wrote values")
	}
}

func TestRepositoryDocsAreDeployable(t *testing.T) {
	instances, _, err := Discover("../../docs")
	if err != nil {
		t.Fatal(err)
	}
	if len(instances) < 2 {
		t.Fatal("sample instances missing")
	}
}
