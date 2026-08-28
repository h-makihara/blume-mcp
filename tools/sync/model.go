package main

import "regexp"

var dnsLabelRegex = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// MCPConfig represents the parsed mcp.yaml structure.
type MCPConfig struct {
	Enabled     bool        `yaml:"enabled"`
	Title       string      `yaml:"title"`
	Description string      `yaml:"description"`
	Metadata    *InstanceMeta `yaml:"metadata"`
}

// InstanceMeta is the metadata block inside mcp.yaml.
type InstanceMeta struct {
	Name   string            `yaml:"name"`
	Labels map[string]string `yaml:"labels"`
}

// Instance represents a discovered MCP instance.
type Instance struct {
	Name        string
	Title       string
	Description string
	ImageTag    string
	Registry    string
	Env         string
	Dir         string
}

// DeploymentValues represents the generated deploy/generated/<env>.yaml structure.
type DeploymentValues struct {
	Env       string     `yaml:"env"`
	Instances []Instance `yaml:"instances"`
}

// CatalogEntry represents a single Backstage catalog YAML entry.
type CatalogEntry struct {
	APIVersion string       `yaml:"apiVersion"`
	Kind       string       `yaml:"kind"`
	Metadata   InstanceMeta `yaml:"metadata"`
	Spec       CatalogSpec  `yaml:"spec"`
}

// CatalogSpec is the spec block for a Backstage Component.
type CatalogSpec struct {
	Type     string        `yaml:"type"`
	Owner    string        `yaml:"owner"`
	Provides []string      `yaml:"provides"`
	Consumes []string      `yaml:"consumes"`
	Links    []CatalogLink `yaml:"links"`
}

// CatalogLink is a link inside a catalog spec.
type CatalogLink struct {
	URL  string `yaml:"url"`
	Name string `yaml:"name"`
	Type string `yaml:"type"`
}

// EnvValidation checks if env is valid (int, stg, or prd).
func EnvValidation(env string) bool {
	return env == "int" || env == "stg" || env == "prd"
}

// DNSLabelValidation checks if name is a valid DNS label.
func DNSLabelValidation(name string) bool {
	return dnsLabelRegex.MatchString(name)
}
