package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Discover reads docs/*/mcp.yaml files and returns validated instances.
func Discover(docsDir string) ([]Instance, []string) {
	entries, err := os.ReadDir(docsDir)
	if err != nil {
		return nil, []string{fmt.Sprintf("read docs dir: %v", err)}
	}

	var instances []Instance
	var warnings []string

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		dirName := entry.Name()
		mcpPath := filepath.Join(docsDir, dirName, "mcp.yaml")

		data, err := os.ReadFile(mcpPath)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("docs/%s/mcp.yaml: read error: %v", dirName, err))
			continue
		}

		var cfg MCPConfig
		decoder := yaml.NewDecoder(strings.NewReader(string(data)))
		decoder.KnownFields(true)
		if err := decoder.Decode(&cfg); err != nil {
			warnings = append(warnings, fmt.Sprintf("docs/%s/mcp.yaml: decode error: %v", dirName, err))
			continue
		}

		if !cfg.Enabled {
			continue
		}

		if cfg.Metadata == nil || cfg.Metadata.Name == "" {
			warnings = append(warnings, fmt.Sprintf("docs/%s/mcp.yaml: metadata.name must match directory name", dirName))
			continue
		}

		if cfg.Metadata.Name != dirName {
			warnings = append(warnings, fmt.Sprintf("docs/%s/mcp.yaml: metadata.name must match directory name: got %q, want %q", dirName, cfg.Metadata.Name, dirName))
			continue
		}

		if !DNSLabelValidation(dirName) {
			warnings = append(warnings, fmt.Sprintf("docs/%s/mcp.yaml: directory name %q is not a valid DNS label", dirName, dirName))
			continue
		}

		// Check index.md exists
		idxPath := filepath.Join(docsDir, dirName, "index.md")
		if _, err := os.Stat(idxPath); os.IsNotExist(err) {
			warnings = append(warnings, fmt.Sprintf("docs/%s/index.md: file not found", dirName))
			continue
		}

		instances = append(instances, Instance{
			Name:        cfg.Metadata.Name,
			Title:       cfg.Title,
			Description: cfg.Description,
			Dir:         dirName,
		})
	}

	// Sort deterministically by name
	sort.Slice(instances, func(i, j int) bool {
		return instances[i].Name < instances[j].Name
	})

	return instances, warnings
}

// WriteDeployValues writes deploy/generated/<env>.yaml
func WriteDeployValues(env string, instances []Instance, registry, imageTag string) error {
	data := GenerateDeploymentValues(env, instances, registry, imageTag)

	outDir := filepath.Join("deploy", "generated")
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return fmt.Errorf("mkdir deploy/generated: %w", err)
	}

	outPath := filepath.Join(outDir, env+".yaml")
	if err := os.WriteFile(outPath, data, 0644); err != nil {
		return fmt.Errorf("write %s: %w", outPath, err)
	}

	return nil
}

// WriteCatalogEntries writes catalog/generated/<env>/<name>.yaml for each instance
func WriteCatalogEntries(env string, instances []Instance, registry, imageTag string) error {
	outDir := filepath.Join("catalog", "generated", env)
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return fmt.Errorf("mkdir catalog/generated/%s: %w", env, err)
	}

	for _, inst := range instances {
		data, err := GenerateCatalogEntry(env, inst.Name, inst.Title, inst.Description, registry, imageTag)
		if err != nil {
			return fmt.Errorf("generate catalog entry for %s: %w", inst.Name, err)
		}

		outPath := filepath.Join(outDir, inst.Name+".yaml")
		if err := os.WriteFile(outPath, data, 0644); err != nil {
			return fmt.Errorf("write %s: %w", outPath, err)
		}
	}

	return nil
}

// GenerateDeploymentValues creates the deploy/generated/<env>.yaml content.
func GenerateDeploymentValues(env string, instances []Instance, registry, imageTag string) []byte {
	values := DeploymentValues{
		Env: env,
	}
	for _, inst := range instances {
		instCopy := inst
		instCopy.ImageTag = imageTag
		instCopy.Registry = registry
		values.Instances = append(values.Instances, instCopy)
	}

	data, err := yaml.Marshal(values)
	if err != nil {
		return []byte("")
	}
	return data
}

// GenerateCatalogEntry creates a Backstage catalog YAML entry for one instance.
func GenerateCatalogEntry(env, name, title, description, registry, imageTag string) ([]byte, error) {
	entry := CatalogEntry{
		APIVersion: "backstage.io/v1alpha1",
		Kind:       "Component",
		Metadata: InstanceMeta{
			Name: name,
			Labels: map[string]string{
				"blume-mcp/env": env,
			},
		},
		Spec: CatalogSpec{
			Type:     "service",
			Owner:    "platform-team",
			Provides: []string{name},
			Consumes: []string{},
			Links: []CatalogLink{
				{
					URL:  fmt.Sprintf("https://%s.%s", name, env+".mcp.example.com"),
					Name: fmt.Sprintf("%s UI", title),
					Type: "website",
				},
			},
		},
	}

	data, err := yaml.Marshal(entry)
	if err != nil {
		return nil, fmt.Errorf("marshal catalog entry: %w", err)
	}
	return data, nil
}

// GenerateCatalogEntryJSON creates a JSON representation of a catalog entry.
func GenerateCatalogEntryJSON(env, name, title, description, registry, imageTag string) (string, error) {
	data, err := GenerateCatalogEntry(env, name, title, description, registry, imageTag)
	if err != nil {
		return "", err
	}

	var jsonResult interface{}
	if err := json.Unmarshal(data, &jsonResult); err != nil {
		return "", fmt.Errorf("json marshal: %w", err)
	}

	jsonData, err := json.MarshalIndent(jsonResult, "", "  ")
	if err != nil {
		return "", fmt.Errorf("json marshal indent: %w", err)
	}
	return string(jsonData), nil
}
