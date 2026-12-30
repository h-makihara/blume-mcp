package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var validDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var validTag = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

func main() {
	cfg := &Config{
		Env:        "int",
		BaseDomain: "mcp.example.com",
		Registry:   "registry.example.com/blume-mcp",
		DocsDir:    "docs",
	}

	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	list := fs.Bool("list", false, "print validated enabled instances as JSON without writing files")
	fs.StringVar(&cfg.Env, "env", cfg.Env, "environment (int, stg, or prd)")
	fs.StringVar(&cfg.BaseDomain, "base-domain", cfg.BaseDomain, "base domain for ingresses")
	fs.StringVar(&cfg.Registry, "registry", cfg.Registry, "OCI image registry")
	fs.StringVar(&cfg.ImageTag, "image-tag", "", "new image tag/digest (omit to preserve current images)")
	fs.StringVar(&cfg.Instance, "instance", "", "update only this instance's image")
	fs.BoolVar(&cfg.Check, "check", false, "check mode: validate without writing files")

	if err := fs.Parse(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *list {
		instances, _, err := Discover(cfg.DocsDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if instances == nil {
			instances = []InstanceData{}
		}
		if err := json.NewEncoder(os.Stdout).Encode(instances); err != nil {
			os.Exit(1)
		}
		return
	}

	if err := run(cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// ValidateImageTag ensures the image tag is a valid OCI/Docker tag or SHA256 digest.
func ValidateImageTag(tag string) error {
	if tag == "" {
		return fmt.Errorf("--image-tag is required")
	}
	if tag == "latest" {
		return fmt.Errorf("image-tag 'latest' is forbidden; use a fixed digest")
	}
	if strings.HasPrefix(tag, "sha256:") {
		if !validDigest.MatchString(tag) {
			return fmt.Errorf("invalid image-tag %q: SHA256 digest must be lowercase hex (64 chars)", tag)
		}
	} else if !validTag.MatchString(tag) {
		return fmt.Errorf("invalid image-tag %q: must be a valid OCI/Docker tag (1-128 chars)", tag)
	}
	return nil
}

func run(cfg *Config) error {
	if !EnvValidation(cfg.Env) {
		return fmt.Errorf("invalid env %q: must be int, stg, or prd", cfg.Env)
	}

	if cfg.ImageTag != "" {
		if err := ValidateImageTag(cfg.ImageTag); err != nil {
			return err
		}
	}
	if cfg.Instance != "" && (!DNSLabelValidation(cfg.Instance) || cfg.ImageTag == "") {
		return fmt.Errorf("--instance requires a valid instance name and --image-tag")
	}

	docsDir := cfg.DocsDir
	instances, warns, err := Discover(docsDir)
	if err != nil {
		return fmt.Errorf("discover: %w", err)
	}

	for _, w := range warns {
		fmt.Fprintln(os.Stderr, "warning: "+w)
	}

	deployDir := cfg.DeployDir
	if deployDir == "" {
		deployDir = "deploy"
	}
	catalogDir := cfg.CatalogDir
	if catalogDir == "" {
		catalogDir = "catalog"
	}
	deployData, err := resolveDeployValues(cfg, deployDir, instances)
	if err != nil {
		return err
	}

	if cfg.Check {
		// Check catalog drift
		generatedCatalogs := make(map[string][]byte)
		for _, inst := range instances {
			data, err := GenerateCatalogEntry(cfg.Env, cfg.BaseDomain, inst)
			if err != nil {
				return fmt.Errorf("generate catalog entry for %s: %w", inst.Name, err)
			}
			generatedCatalogs[inst.Name+".yaml"] = data
		}
		idxData, err := GenerateCatalogIndex(cfg.Env, instances)
		if err != nil {
			return fmt.Errorf("generate catalog index: %w", err)
		}
		generatedCatalogs["index.yaml"] = idxData

		existing, err := ReadExistingCatalogFiles(catalogDir, cfg.Env)
		if err != nil {
			return fmt.Errorf("read existing catalog files: %w", err)
		}

		diffs := CalculateDifferences(generatedCatalogs, existing)
		if len(diffs) > 0 {
			for _, d := range diffs {
				fmt.Fprintln(os.Stderr, "drift: "+d)
			}
			return fmt.Errorf("catalog drift detected")
		}

		// Check deploy values drift
		deployPath := filepath.Join(deployDir, "generated", cfg.Env+".yaml")
		existingDeploy, err := os.ReadFile(deployPath)
		if err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("drift: missing deploy/generated/%s.yaml", cfg.Env)
			}
			return fmt.Errorf("read existing deploy files: %w", err)
		}
		if string(deployData) != string(existingDeploy) {
			return fmt.Errorf("drift: deploy/generated/%s.yaml changed", cfg.Env)
		}

		fmt.Fprintln(os.Stdout, "checked "+fmt.Sprintf("%d instances, no drift", len(instances)))
		return nil
	}

	// Generate catalog entries
	generatedCatalogs := make(map[string][]byte)
	for _, inst := range instances {
		data, err := GenerateCatalogEntry(cfg.Env, cfg.BaseDomain, inst)
		if err != nil {
			return fmt.Errorf("generate catalog entry for %s: %w", inst.Name, err)
		}
		generatedCatalogs[inst.Name+".yaml"] = data
	}

	// Generate catalog index
	idxData, err := GenerateCatalogIndex(cfg.Env, instances)
	if err != nil {
		return fmt.Errorf("generate catalog index: %w", err)
	}
	generatedCatalogs["index.yaml"] = idxData

	// Atomic write
	if err := WriteOutput(deployDir, catalogDir, cfg.Env, deployData, generatedCatalogs); err != nil {
		return fmt.Errorf("write output: %w", err)
	}

	fmt.Fprintln(os.Stdout, "generated deploy and catalog values for "+fmt.Sprintf("%d instance(s)", len(instances)))
	return nil
}
