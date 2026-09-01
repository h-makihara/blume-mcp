package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"time"

	"blume-mcp/dispatcher/internal/catalog"
	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/fetcher"
	"blume-mcp/dispatcher/internal/model"
)

func main() {
	cfg := config.LoadFromEnv()

	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "invalid config: %v\n", err)
		os.Exit(1)
	}

	// Load token from file if specified, else use env var
	if cfg.BackstageTokenFile != "" {
		tokenBytes, err := os.ReadFile(cfg.BackstageTokenFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "failed to read token file %s: %v\n", cfg.BackstageTokenFile, err)
			os.Exit(1)
		}
		cfg.CatalogToken = string(tokenBytes)
	}
	if cfg.BackstageBaseURL != "" {
		cfg.CatalogURL = cfg.BackstageBaseURL
	}

	// Build allowlist from config
	allowList := []string{}
	if cfg.AllowedFetchHostSuffix != "" {
		allowList = append(allowList, cfg.AllowedFetchHostSuffix)
	}

	store := model.NewSnapshotStore()
	f := fetcher.NewFetcher(cfg, allowList, store)
	client := catalog.NewClient(cfg)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	// Run immediately
	runCatalog(ctx, client)
	runFetch(ctx, client, f)

	// Run in loop with separate intervals
	catalogTicker := time.NewTicker(cfg.CatalogRefreshInterval)
	defer catalogTicker.Stop()

	llmsTicker := time.NewTicker(cfg.LLMSRefreshInterval)
	defer llmsTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-catalogTicker.C:
			runCatalog(ctx, client)
		case <-llmsTicker.C:
			runFetch(ctx, client, f)
		}
	}
}

func runCatalog(ctx context.Context, client *catalog.Client) {
	instances, err := client.Discover()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error discovering instances: %v\n", stripInternalDetails(err))
		return
	}

	fmt.Printf("discovered %d instances\n", len(instances))
}

func runFetch(ctx context.Context, client *catalog.Client, f *fetcher.Fetcher) {
	instances, err := client.Discover()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error discovering instances: %v\n", stripInternalDetails(err))
		return
	}

	snapshot, err := f.FetchMultiple(ctx, instances)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error fetching llms.txt: %v\n", stripInternalDetails(err))
	}

	fmt.Printf("snapshot gen %d, docs %d\n", snapshot.Generation, len(snapshot.Documents))
}

// stripInternalDetails removes internal URLs, IPs, and tokens from error messages.
func stripInternalDetails(err error) error {
	if err == nil {
		return nil
	}

	str := err.Error()

	// Remove internal IPs and private ranges
	privateIP := regexp.MustCompile(`\b(?:127\.\d{1,3}\.\d{1,3}\.\d{1,3}|10\.\d{1,3}\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|localhost)\b`)
	str = privateIP.ReplaceAllString(str, "[redacted-host]")

	// Remove URLs
	urlRegex := regexp.MustCompile(`https?://[^\s,)"']+`)
	str = urlRegex.ReplaceAllStringFunc(str, func(u string) string {
		if parsed, err := url.Parse(u); err == nil {
			if parsed.Hostname() != "" {
				return "[redacted-url:" + parsed.Hostname() + "]"
			}
		}
		return "[redacted-url]"
	})

	// Remove tokens
	tokenRegex := regexp.MustCompile(`Bearer\s+[A-Za-z0-9\-._~+/]+=*\b`)
	str = tokenRegex.ReplaceAllString(str, "Bearer [redacted-token]")

	if str != err.Error() {
		return fmt.Errorf("%s", str)
	}
	return err
}
