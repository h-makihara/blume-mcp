package main

import "regexp"

var dnsLabelRegex = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// MCPConfig represents the parsed mcp.yaml structure per spec section 5.
type MCPConfig struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   Meta   `yaml:"metadata"`
	Spec       Spec   `yaml:"spec"`
}

// Meta is the metadata block inside mcp.yaml.
type Meta struct {
	Name        string   `yaml:"name"`
	Title       string   `yaml:"title"`
	Description string   `yaml:"description"`
	Owner       string   `yaml:"owner"`
	Lifecycle   string   `yaml:"lifecycle"`
	Tags        []string `yaml:"tags"`
}

// Spec is the spec block inside mcp.yaml.
type Spec struct {
	Enabled    *bool      `yaml:"enabled"`
	Replicas   Replicas   `yaml:"replicas"`
	Resources  Resources  `yaml:"resources"`
	Dispatcher Dispatcher `yaml:"dispatcher"`
}

// Replicas maps environment names to replica counts.
type Replicas map[string]int

// Resources holds CPU and memory requests/limits.
type Resources struct {
	Requests ResourceSpec `yaml:"requests"`
	Limits   ResourceSpec `yaml:"limits"`
}

// ResourceSpec holds a single resource constraint.
type ResourceSpec struct {
	CPU    string `yaml:"cpu"`
	Memory string `yaml:"memory"`
}

// Dispatcher holds dispatcher-specific configuration.
type Dispatcher struct {
	Priority int      `yaml:"priority"`
	Aliases  []string `yaml:"aliases"`
}

// InstanceData holds parsed instance data from mcp.yaml.
type InstanceData struct {
	Name        string
	Title       string
	Description string
	Owner       string
	Lifecycle   string
	Tags        []string
	Replicas    Replicas // per-environment replica counts
	Resources   Resources
	Priority    int
	Aliases     []string
	Dir         string
}

// Instance represents an instance in deploy values.
type Instance struct {
	Name             string    `yaml:"name"`
	Title            string    `yaml:"title"`
	Image            string    `yaml:"image"`
	Host             string    `yaml:"host"`
	Replicas         int       `yaml:"replicas"`
	MCPPath          string    `yaml:"mcpPath"`
	LLMSPath         string    `yaml:"llmsPath"`
	CatalogEntityRef string    `yaml:"catalogEntityRef"`
	Resources        Resources `yaml:"resources"`
}

// DeploymentValues represents the generated deploy/generated/<env>.yaml structure.
type DeploymentValues struct {
	Environment string     `yaml:"environment"`
	BaseDomain  string     `yaml:"baseDomain"`
	Instances   []Instance `yaml:"instances"`
}

// BackstageComponent represents a single Backstage catalog YAML entry.
type BackstageComponent struct {
	APIVersion string        `yaml:"apiVersion"`
	Kind       string        `yaml:"kind"`
	Metadata   ComponentMeta `yaml:"metadata"`
	Spec       ComponentSpec `yaml:"spec"`
}

// ComponentMeta is the metadata block for a Backstage Component.
type ComponentMeta struct {
	Name        string            `yaml:"name"`
	Title       string            `yaml:"title"`
	Description string            `yaml:"description"`
	Tags        []string          `yaml:"tags"`
	Annotations map[string]string `yaml:"annotations"`
	Links       []Link            `yaml:"links"`
}

// ComponentSpec is the spec block for a Backstage Component.
type ComponentSpec struct {
	Type      string `yaml:"type"`
	Lifecycle string `yaml:"lifecycle"`
	Owner     string `yaml:"owner"`
	System    string `yaml:"system"`
}

// Link is a link inside a Backstage Component.
type Link struct {
	URL   string `yaml:"url"`
	Title string `yaml:"title"`
}

// EnvValidation checks if env is valid (int, stg, or prd).
func EnvValidation(env string) bool {
	return env == "int" || env == "stg" || env == "prd"
}

// Config holds CLI configuration for sync.
type Config struct {
	Env        string
	BaseDomain string
	Registry   string
	ImageTag   string
	Instance   string // update only this instance's image; preserve other pins
	Check      bool
	DocsDir    string
	DeployDir  string
	CatalogDir string
}

// DNSLabelValidation checks if name is a valid DNS label (max 40 chars per spec).
func DNSLabelValidation(name string) bool {
	return dnsLabelRegex.MatchString(name)
}
