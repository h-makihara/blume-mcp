package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	var env, baseDomain, registry, imageTag string
	var check bool

	flag.StringVar(&env, "env", "int", "environment (int, stg, prd)")
	flag.StringVar(&baseDomain, "base-domain", "mcp.example.com", "base domain for ingresses")
	flag.StringVar(&registry, "registry", "registry.example.com/blume-mcp", "OCI image registry")
	flag.StringVar(&imageTag, "image-tag", "latest", "image tag for all instances")
	flag.BoolVar(&check, "check", false, "check mode: validate without writing files")
	flag.Parse()

	if !EnvValidation(env) {
		fmt.Fprintf(os.Stderr, "error: invalid env %q: must be int, stg, or prd\n", env)
		os.Exit(1)
	}

	docsDir := "docs"
	instances, warns := Discover(docsDir)

	for _, w := range warns {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}

	if check {
		fmt.Printf("checked %d instances\n", len(instances))
		os.Exit(0)
	}

	if err := WriteDeployValues(env, instances, registry, imageTag); err != nil {
		fmt.Fprintf(os.Stderr, "error: write deploy values: %v\n", err)
		os.Exit(1)
	}

	if err := WriteCatalogEntries(env, instances, registry, imageTag); err != nil {
		fmt.Fprintf(os.Stderr, "error: write catalog entries: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("generated deploy and catalog values for %d instance(s)\n", len(instances))
}
