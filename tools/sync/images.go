package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Generated values also record the last selected image for each instance. A
// targeted update must never invent a new version for its untouched neighbours.
func resolveDeployValues(cfg *Config, deployDir string, instances []InstanceData) ([]byte, error) {
	if cfg.Instance == "" && cfg.ImageTag != "" {
		return GenerateDeployValues(cfg.Env, cfg.BaseDomain, cfg.Registry, cfg.ImageTag, instances)
	}
	previous := DeploymentValues{}
	data, err := os.ReadFile(filepath.Join(deployDir, "generated", cfg.Env+".yaml"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		decoder := yaml.NewDecoder(strings.NewReader(string(data)))
		decoder.KnownFields(true)
		if err := decoder.Decode(&previous); err != nil {
			return nil, fmt.Errorf("read previous image pins: %w", err)
		}
		if previous.Environment != cfg.Env {
			return nil, fmt.Errorf("previous image pins belong to another environment")
		}
	}
	images := map[string]string{}
	for _, inst := range previous.Instances {
		if _, exists := images[inst.Name]; exists {
			return nil, fmt.Errorf("duplicate previous image pin for %s", inst.Name)
		}
		images[inst.Name] = inst.Image
	}
	// Use the existing generator for all non-image settings.
	data, err = GenerateDeployValues(cfg.Env, cfg.BaseDomain, cfg.Registry, "placeholder", instances)
	if err != nil {
		return nil, err
	}
	var next DeploymentValues
	if err := yaml.Unmarshal(data, &next); err != nil {
		return nil, err
	}
	found := cfg.Instance == ""
	for i := range next.Instances {
		inst := &next.Instances[i]
		if inst.Name == cfg.Instance {
			found = true
			separator := ":"
			if strings.HasPrefix(cfg.ImageTag, "sha256:") {
				separator = "@"
			}
			inst.Image = cfg.Registry + "/" + inst.Name + separator + cfg.ImageTag
		} else {
			inst.Image = images[inst.Name]
			if inst.Image == "" {
				return nil, fmt.Errorf("no image pin for %s; initialize with --image-tag or select it with --instance", inst.Name)
			}
		}
	}
	if !found {
		return nil, fmt.Errorf("instance %q is not enabled or does not exist", cfg.Instance)
	}
	return yaml.Marshal(next)
}
