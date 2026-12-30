package catalog

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"blume-mcp/dispatcher/internal/model"
	"blume-mcp/dispatcher/internal/urlpolicy"
)

const (
	// Annotation keys
	AnnotationEnabled      = "blume-mcp.openai.example/enabled"
	AnnotationEnvironment  = "blume-mcp.openai.example/environment"
	AnnotationLLMSURL      = "blume-mcp.openai.example/llms-url"
	AnnotationMCPURL       = "blume-mcp.openai.example/mcp-url"
	AnnotationPublicMCPURL = "blume-mcp.openai.example/public-mcp-url"
	AnnotationPriority     = "blume-mcp.openai.example/priority"
	AnnotationAliases      = "blume-mcp.openai.example/aliases"
)

// Component represents a Backstage Catalog Component.
type Component struct {
	APIVersion string                 `json:"apiVersion"`
	Kind       string                 `json:"kind"`
	Metadata   map[string]interface{} `json:"metadata"`
	Spec       map[string]interface{} `json:"spec"`
}

// getAnnotations safely extracts the annotations map from component metadata.
func getAnnotations(metadata map[string]interface{}) map[string]interface{} {
	annotations, _ := metadata["annotations"].(map[string]interface{})
	return annotations
}

// parseComponent converts a Backstage Component to model.Instance.
func (c *Client) parseComponent(comp Component, env string) (model.Instance, error) {
	metadata := comp.Metadata
	spec := comp.Spec

	annotations := getAnnotations(metadata)
	name := getString(metadata, "name")
	llmsURL := getString(annotations, AnnotationLLMSURL)
	mcpURL := getString(annotations, AnnotationMCPURL)
	publicMCPURL := getString(annotations, AnnotationPublicMCPURL)

	var priority int
	if value, ok := annotations[AnnotationPriority].(string); ok {
		var err error
		priority, err = strconv.Atoi(value)
		if err != nil {
			return model.Instance{}, fmt.Errorf("invalid priority")
		}
	}
	var aliases []string
	for _, alias := range strings.Split(getString(annotations, AnnotationAliases), ",") {
		if alias = strings.TrimSpace(alias); alias != "" {
			aliases = append(aliases, alias)
		}
	}

	if name == "" || llmsURL == "" || mcpURL == "" || publicMCPURL == "" {
		return model.Instance{}, fmt.Errorf("missing required fields: name, llms-url, mcp-url, public-mcp-url")
	}
	if !urlpolicy.ValidEndpoint(llmsURL, "/llms.txt", c.allowList) || !urlpolicy.ValidEndpoint(mcpURL, "/mcp", c.allowList) {
		return model.Instance{}, fmt.Errorf("invalid endpoint")
	}
	if !validPublicMCPURL(publicMCPURL) {
		return model.Instance{}, fmt.Errorf("invalid public MCP endpoint")
	}

	return model.Instance{
		Name:         name,
		Title:        getString(metadata, "title"),
		Description:  getString(metadata, "description"),
		Owner:        getString(spec, "owner"),
		Kind:         comp.Kind,
		LLMSURL:      llmsURL,
		MCPURL:       mcpURL,
		PublicMCPURL: publicMCPURL,
		Enabled:      true,
		Environment:  env,
		Priority:     priority,
		Aliases:      aliases,
	}, nil
}

func validPublicMCPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil &&
		u.Hostname() != "" && u.Fragment == "" && u.RawQuery == "" && !u.ForceQuery &&
		u.Path == "/mcp"
}

func getString(m map[string]interface{}, key string) string {
	v, _ := m[key].(string)
	return v
}
