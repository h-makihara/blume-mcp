package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var envNameRegex = regexp.MustCompile(`^(int|stg|prd)$`)

// ValidateMCPConfig performs validation on the parsed MCPConfig.
func ValidateMCPConfig(dirName string, cfg *MCPConfig) []string {
	// Validate apiVersion and kind
	if cfg.APIVersion != "blume-mcp.openai.example/v1alpha1" {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: apiVersion must be 'blume-mcp.openai.example/v1alpha1', got %q", dirName, cfg.APIVersion)}
	}
	if cfg.Kind != "MCPDocumentation" {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: kind must be 'MCPDocumentation', got %q", dirName, cfg.Kind)}
	}

	if cfg.Metadata.Name != dirName {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: metadata.name must match directory name: got %q, want %q", dirName, cfg.Metadata.Name, dirName)}
	}
	if dirName == "dispatcher" || dirName == "sample-catalog" || dirName == "index" {
		return []string{fmt.Sprintf("docs/%s: name is reserved for platform components", dirName)}
	}

	if cfg.Metadata.Title == "" {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: metadata.title is required", dirName)}
	}

	if cfg.Metadata.Description == "" {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: metadata.description is required", dirName)}
	}

	if cfg.Metadata.Owner == "" {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: metadata.owner is required", dirName)}
	}

	if cfg.Metadata.Lifecycle == "" {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: metadata.lifecycle is required", dirName)}
	}

	// Check if enabled is explicitly set. nil means missing/unspecified.
	if cfg.Spec.Enabled == nil {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: spec.enabled is required", dirName)}
	}

	if !*cfg.Spec.Enabled {
		return nil
	}

	if cfg.Spec.Resources.Requests.CPU == "" {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: spec.resources.requests.cpu is required", dirName)}
	}

	if cfg.Spec.Resources.Requests.Memory == "" {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: spec.resources.requests.memory is required", dirName)}
	}

	if cfg.Spec.Resources.Limits.CPU == "" {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: spec.resources.limits.cpu is required", dirName)}
	}

	if cfg.Spec.Resources.Limits.Memory == "" {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: spec.resources.limits.memory is required", dirName)}
	}

	if cfg.Spec.Dispatcher.Priority < 0 || cfg.Spec.Dispatcher.Priority > 1000 {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: dispatcher.priority must be 0-1000", dirName)}
	}

	if len(cfg.Spec.Replicas) == 0 {
		return []string{fmt.Sprintf("docs/%s/mcp.yaml: spec.replicas is required", dirName)}
	}

	// Replicas must be defined for all 3 environments
	for _, envName := range []string{"int", "stg", "prd"} {
		if _, ok := cfg.Spec.Replicas[envName]; !ok {
			return []string{fmt.Sprintf("docs/%s/mcp.yaml: replicas for %s is required", dirName, envName)}
		}
	}

	// Validate replicas ranges
	for envName, count := range cfg.Spec.Replicas {
		if !envNameRegex.MatchString(envName) {
			return []string{fmt.Sprintf("docs/%s/mcp.yaml: invalid replica env %q, must be int, stg, or prd", dirName, envName)}
		}
		if count < 0 || count > 10 {
			return []string{fmt.Sprintf("docs/%s/mcp.yaml: replicas for %s must be 0-10, got %d", dirName, envName, count)}
		}
		// prd must have at least 1 replica for enabled instances
		if envName == "prd" && count < 1 {
			return []string{fmt.Sprintf("docs/%s/mcp.yaml: prd replicas must be >= 1", dirName)}
		}
	}

	return nil
}

// Discover reads docs/*/mcp.yaml files and returns validated instances with warnings.
// Decode errors and validation errors are returned immediately as error.
// Only hidden directories (starting with ".") and underscore-prefixed directories are silently skipped.
func Discover(docsDir string) ([]InstanceData, []string, error) {
	info, err := os.Lstat(docsDir)
	if err != nil {
		return nil, nil, fmt.Errorf("stat docs dir: %w", err)
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("docs root must be an ordinary directory")
	}
	entries, err := os.ReadDir(docsDir)
	if err != nil {
		return nil, nil, fmt.Errorf("read docs dir: %w", err)
	}

	var instances []InstanceData
	var warnings []string

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		dirName := entry.Name()

		// Skip hidden directories, files starting with underscore
		if strings.HasPrefix(dirName, ".") || strings.HasPrefix(dirName, "_") {
			continue
		}

		// Validate DNS label
		if !DNSLabelValidation(dirName) {
			return nil, nil, fmt.Errorf("docs/%s: invalid DNS label", dirName)
		}

		mcpPath := filepath.Join(docsDir, dirName, "mcp.yaml")

		data, err := os.ReadFile(mcpPath)
		if err != nil {
			// Missing mcp.yaml is a configuration error for the directory
			return nil, nil, fmt.Errorf("docs/%s/mcp.yaml: missing or unreadable", dirName)
		}

		var cfg MCPConfig
		decoder := yaml.NewDecoder(strings.NewReader(string(data)))
		decoder.KnownFields(true)
		if err := decoder.Decode(&cfg); err != nil {
			return nil, nil, fmt.Errorf("docs/%s/mcp.yaml: decode error: %w", dirName, err)
		}

		// Check for multi-document YAML (must be single document).
		// Only EOF from the second decode is accepted; nil means valid document, err means decode error.
		if err := decoder.Decode(new(interface{})); err != io.EOF {
			if err == nil {
				return nil, nil, fmt.Errorf("docs/%s/mcp.yaml: unsupported multi-document YAML", dirName)
			}
			return nil, nil, fmt.Errorf("docs/%s/mcp.yaml: unsupported multi-document YAML", dirName)
		}

		// Validate required fields and structure
		if errs := ValidateMCPConfig(dirName, &cfg); len(errs) > 0 {
			return nil, nil, fmt.Errorf("%s", errs[0])
		}

		if !*cfg.Spec.Enabled {
			continue
		}

		// Check that at least one markdown file exists (not just index.md)
		foundMD := false
		markdownFiles, _ := os.ReadDir(filepath.Join(docsDir, dirName))
		for _, f := range markdownFiles {
			if !f.IsDir() && (strings.HasSuffix(f.Name(), ".md") || strings.HasSuffix(f.Name(), ".mdx")) {
				foundMD = true
				break
			}
		}
		if !foundMD {
			return nil, nil, fmt.Errorf("no markdown (.md or .mdx) file found")
		}

		instances = append(instances, InstanceData{
			Name:        cfg.Metadata.Name,
			Title:       cfg.Metadata.Title,
			Description: cfg.Metadata.Description,
			Owner:       cfg.Metadata.Owner,
			Lifecycle:   cfg.Metadata.Lifecycle,
			Tags:        cfg.Metadata.Tags,
			Replicas:    cfg.Spec.Replicas,
			Resources:   cfg.Spec.Resources,
			Priority:    cfg.Spec.Dispatcher.Priority,
			Aliases:     cfg.Spec.Dispatcher.Aliases,
			Dir:         dirName,
		})
	}

	// Check for alias duplicates with normalized aliases and sorted warnings
	aliasMap := make(map[string][]string)
	for _, inst := range instances {
		for _, alias := range inst.Aliases {
			normalized := strings.ToLower(strings.TrimSpace(alias))
			aliasMap[normalized] = append(aliasMap[normalized], inst.Name)
		}
	}
	var aliasWarnings []string
	for alias, names := range aliasMap {
		if len(names) > 1 {
			sort.Strings(names)
			aliasWarnings = append(aliasWarnings, fmt.Sprintf("alias %q is shared by instances: %s", alias, strings.Join(names, ", ")))
		}
	}
	sort.Strings(aliasWarnings)
	warnings = append(warnings, aliasWarnings...)

	return instances, warnings, nil
}

// GenerateDeployValues creates the deploy/generated/<env>.yaml structure.
func GenerateDeployValues(env, baseDomain, registry string, imageTag string, instances []InstanceData) ([]byte, error) {
	deployValues := DeploymentValues{
		Environment: env,
		BaseDomain:  baseDomain,
		Instances:   make([]Instance, len(instances)),
	}

	for i, inst := range instances {
		deployValues.Instances[i] = Instance{
			Name:  inst.Name,
			Title: inst.Title,
			Image: func() string {
				if strings.HasPrefix(imageTag, "sha256:") && len(imageTag) == 71 {
					digest := imageTag[7:]
					valid := true
					for _, c := range digest {
						if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
							valid = false
							break
						}
					}
					if valid {
						return fmt.Sprintf("%s/%s@%s", registry, inst.Name, imageTag)
					}
				}
				return fmt.Sprintf("%s/%s:%s", registry, inst.Name, imageTag)
			}(),
			Host:             fmt.Sprintf("%s.%s.%s", inst.Name, env, baseDomain),
			Replicas:         inst.Replicas[env],
			MCPPath:          "/mcp",
			LLMSPath:         "/llms.txt",
			CatalogEntityRef: fmt.Sprintf("component:default/blume-mcp-%s", inst.Name),
			Resources:        inst.Resources,
		}
	}

	data, err := yaml.Marshal(deployValues)
	if err != nil {
		return nil, fmt.Errorf("marshal deploy values: %w", err)
	}
	return data, nil
}

// GenerateCatalogEntry creates a Backstage catalog entry for an instance.
func GenerateCatalogEntry(env, baseDomain string, inst InstanceData) ([]byte, error) {
	component := BackstageComponent{
		APIVersion: "backstage.io/v1alpha1",
		Kind:       "Component",
		Metadata: ComponentMeta{
			Name:        fmt.Sprintf("blume-mcp-%s", inst.Name),
			Title:       inst.Title,
			Description: inst.Description,
			Tags:        append(append([]string(nil), inst.Tags...), "mcp", "blume"),
			Annotations: map[string]string{
				"blume-mcp.openai.example/enabled":     "true",
				"blume-mcp.openai.example/environment": env,
				"blume-mcp.openai.example/aliases":     strings.Join(inst.Aliases, ","),
				"blume-mcp.openai.example/priority":    fmt.Sprintf("%d", inst.Priority),
			},
		},
		Spec: ComponentSpec{
			Type:      "mcp-server",
			Lifecycle: inst.Lifecycle,
			Owner:     inst.Owner,
			System:    "blume-mcp-platform",
		},
	}

	// Calculate cluster URLs
	clusterHost := fmt.Sprintf("blume-%s.blume-mcp-%s.svc.cluster.local", inst.Name, env)
	component.Metadata.Annotations["blume-mcp.openai.example/mcp-url"] = fmt.Sprintf("http://%s/mcp", clusterHost)
	component.Metadata.Annotations["blume-mcp.openai.example/llms-url"] = fmt.Sprintf("http://%s/llms.txt", clusterHost)
	component.Metadata.Annotations["blume-mcp.openai.example/public-mcp-url"] = fmt.Sprintf("https://%s.%s.%s/mcp", inst.Name, env, baseDomain)

	// Generate links
	component.Metadata.Links = []Link{
		{URL: fmt.Sprintf("https://%s.%s.%s", inst.Name, env, baseDomain), Title: "Documentation"},
		{URL: fmt.Sprintf("https://%s.%s.%s/.well-known/mcp.json", inst.Name, env, baseDomain), Title: "MCP Discovery"},
	}

	data, err := yaml.Marshal(component)
	if err != nil {
		return nil, fmt.Errorf("marshal catalog entry for %s: %w", inst.Name, err)
	}

	// Note: No side-effects here. WriteOutput handles all file I/O atomically.
	return data, nil
}

// GenerateCatalogIndex creates the catalog index for an environment.
func GenerateCatalogIndex(env string, instances []InstanceData) ([]byte, error) {
	targets := make([]string, len(instances))
	for i, inst := range instances {
		targets[i] = fmt.Sprintf("./%s.yaml", inst.Name)
	}

	index := map[string]interface{}{
		"apiVersion": "backstage.io/v1alpha1",
		"kind":       "Location",
		"metadata": map[string]interface{}{
			"name":        fmt.Sprintf("blume-mcp-%s", env),
			"description": fmt.Sprintf("Blume MCP instances for %s environment", env),
			"tags":        []string{"blume", "mcp", env},
		},
		"spec": map[string]interface{}{
			"targets": targets,
		},
	}

	data, err := yaml.Marshal(index)
	if err != nil {
		return nil, fmt.Errorf("marshal catalog index: %w", err)
	}
	return data, nil
}

// GenerateCatalogFiles creates the same file set for check and write.
func GenerateCatalogFiles(env, baseDomain string, instances []InstanceData) (map[string][]byte, error) {
	files := make(map[string][]byte, len(instances)+1)
	for _, inst := range instances {
		if !DNSLabelValidation(inst.Name) || inst.Name == "index" || inst.Name == "dispatcher" || inst.Name == "sample-catalog" {
			return nil, fmt.Errorf("invalid or reserved instance name %q", inst.Name)
		}
		name := inst.Name + ".yaml"
		if _, exists := files[name]; exists {
			return nil, fmt.Errorf("duplicate catalog filename %q", name)
		}
		data, err := GenerateCatalogEntry(env, baseDomain, inst)
		if err != nil {
			return nil, err
		}
		files[name] = data
	}
	index, err := GenerateCatalogIndex(env, instances)
	if err != nil {
		return nil, err
	}
	files["index.yaml"] = index
	return files, nil
}

// WriteOutput replaces deploy values and catalog entries as one operation.
// It only touches the specified environment's files, preserving others.
// If deploy replacement fails after catalog replacement, the old catalog is
// restored before the error is returned.
// Note: Concurrent sync for the same environment is not supported without external locking.
func WriteOutput(deployRoot, catalogRoot, env string, deployData []byte, catalogEntries map[string][]byte) error {
	return writeOutput(deployRoot, catalogRoot, env, deployData, catalogEntries, os.Rename)
}

func writeOutput(deployRoot, catalogRoot, env string, deployData []byte, catalogEntries map[string][]byte, rename func(string, string) error) error {
	deployParent := filepath.Join(deployRoot, "generated")
	if err := os.MkdirAll(deployParent, 0755); err != nil {
		return fmt.Errorf("mkdir deploy parent: %w", err)
	}

	catParent := filepath.Join(catalogRoot, "generated")
	if err := os.MkdirAll(catParent, 0755); err != nil {
		return fmt.Errorf("mkdir catalog parent: %w", err)
	}

	// Create temp file in deploy parent
	tempDeployFile, err := os.CreateTemp(deployParent, ".sync-deploy-*.yaml")
	if err != nil {
		return fmt.Errorf("create temp deploy: %w", err)
	}
	defer os.Remove(tempDeployFile.Name())

	// Write temp deploy file
	if err := tempDeployFile.Close(); err != nil {
		return fmt.Errorf("close temp deploy: %w", err)
	}
	if err := os.WriteFile(tempDeployFile.Name(), deployData, 0644); err != nil {
		return fmt.Errorf("write temp deploy: %w", err)
	}

	// Create temp dir in catalog parent
	tempCatDir, err := os.MkdirTemp(catParent, ".sync-catalog-*.tmp")
	if err != nil {
		return fmt.Errorf("mkdir temp catalog: %w", err)
	}
	defer os.RemoveAll(tempCatDir)

	for name, data := range catalogEntries {
		if err := os.WriteFile(filepath.Join(tempCatDir, name), data, 0644); err != nil {
			return fmt.Errorf("write temp catalog %s: %w", name, err)
		}
	}

	// Backup existing catalog dir
	targetCatDir := filepath.Join(catParent, env)
	var backupCatDir string
	if _, err := os.Stat(targetCatDir); err == nil {
		backupCatDir, err = os.MkdirTemp(catParent, ".sync-cat-backup-*")
		if err != nil {
			return fmt.Errorf("create catalog backup path: %w", err)
		}
		if err := os.Remove(backupCatDir); err != nil {
			return fmt.Errorf("prepare catalog backup path: %w", err)
		}
		if err := rename(targetCatDir, backupCatDir); err != nil {
			return fmt.Errorf("backup catalog: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat catalog: %w", err)
	}

	// Note: Concurrent sync for the same environment is not supported.
	// This function lacks internal locking; use external locking (e.g., CI concurrency control or flock)
	// to prevent race conditions between parallel sync runs for the same environment.
	// If both catalog and deploy rename succeed but one fails after, the other is rolled back.
	// Atomic rename catalog
	if err := rename(tempCatDir, targetCatDir); err != nil {
		if backupCatDir != "" {
			if rollbackErr := rename(backupCatDir, targetCatDir); rollbackErr != nil {
				return fmt.Errorf("rename catalog: %v; restore catalog (backup %s): %w", err, backupCatDir, rollbackErr)
			}
		}
		return fmt.Errorf("rename catalog: %w", err)
	}

	// Atomic rename deploy
	targetDeployFile := filepath.Join(deployParent, env+".yaml")
	if err := rename(tempDeployFile.Name(), targetDeployFile); err != nil {
		if rollbackErr := os.RemoveAll(targetCatDir); rollbackErr != nil {
			return fmt.Errorf("rename deploy: %v; remove new catalog during rollback: %w", err, rollbackErr)
		}
		if backupCatDir != "" {
			if rollbackErr := rename(backupCatDir, targetCatDir); rollbackErr != nil {
				return fmt.Errorf("rename deploy: %v; restore catalog (backup %s): %w", err, backupCatDir, rollbackErr)
			}
		}
		return fmt.Errorf("rename deploy: %w", err)
	}

	if backupCatDir != "" {
		if err := os.RemoveAll(backupCatDir); err != nil {
			return fmt.Errorf("output replaced; backup cleanup: %w", err)
		}
	}
	return nil
}

// ReadExistingCatalogFiles reads existing catalog files for an environment.
func ReadExistingCatalogFiles(catalogRoot, env string) (map[string]string, error) {
	dir := filepath.Join(catalogRoot, "generated", env)
	files, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	result := make(map[string]string)
	for _, f := range files {
		if !f.IsDir() && strings.HasSuffix(f.Name(), ".yaml") {
			data, err := os.ReadFile(filepath.Join(dir, f.Name()))
			if err != nil {
				return nil, err
			}
			result[f.Name()] = string(data)
		}
	}
	return result, nil
}

// CalculateDifferences compares generated catalog files with existing ones.
func CalculateDifferences(generated map[string][]byte, existing map[string]string) []string {
	var diffs []string

	// Check for stale files
	for name := range existing {
		if _, ok := generated[name]; !ok {
			diffs = append(diffs, fmt.Sprintf("stale file: %s", name))
		}
	}

	// Check for changes and new files
	for name, newContent := range generated {
		oldContent, ok := existing[name]
		if !ok {
			diffs = append(diffs, fmt.Sprintf("new file: %s", name))
		} else if string(newContent) != oldContent {
			diffs = append(diffs, fmt.Sprintf("changed file: %s", name))
		}
	}

	sort.Strings(diffs)
	return diffs
}
