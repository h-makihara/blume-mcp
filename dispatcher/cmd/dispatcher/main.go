package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"syscall"
	"time"

	"blume-mcp/dispatcher/internal/catalog"
	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/fetcher"
	"blume-mcp/dispatcher/internal/model"
	"blume-mcp/dispatcher/internal/server"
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

	runtime := server.NewRuntime(client, f, cfg.RouterMinScore, cfg.RouterAmbiguityDelta)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to listen: %v\n", stripInternalDetails(err))
		os.Exit(1)
	}
	if err := run(ctx, cfg, runtime, listener); err != nil {
		fmt.Fprintf(os.Stderr, "dispatcher failed: %v\n", stripInternalDetails(err))
		os.Exit(1)
	}
}

type runtimeService interface {
	RefreshCatalog(context.Context) error
	RefreshDocuments(context.Context) error
	Route(context.Context, string, int) (server.RouteResult, error)
	View() server.View
}

// run owns listener, including when cancellation interrupts the initial refresh.
// Refresh methods must honor context cancellation so the loop can shut down.
func run(ctx context.Context, cfg config.Config, runtime runtimeService, listener net.Listener) error {
	defer listener.Close()
	refreshCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	if err := runtime.RefreshCatalog(refreshCtx); err != nil {
		fmt.Fprintf(os.Stderr, "error refreshing catalog: %v\n", stripInternalDetails(err))
	}
	if refreshCtx.Err() != nil {
		return nil
	}

	httpServer := newHTTPServer(runtime, cfg.RouterTopK)
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- httpServer.Serve(listener)
		// A failed listener must also interrupt any in-flight refresh.
		cancel()
	}()

	catalogTicker := time.NewTicker(cfg.CatalogRefreshInterval)
	defer catalogTicker.Stop()
	llmsTicker := time.NewTicker(cfg.LLMSRefreshInterval)
	defer llmsTicker.Stop()

	// One loop executes both refresh paths, so they never overlap.
	for refreshCtx.Err() == nil {
		select {
		case <-refreshCtx.Done():
		case <-catalogTicker.C:
			if err := runtime.RefreshCatalog(refreshCtx); err != nil {
				fmt.Fprintf(os.Stderr, "error refreshing catalog: %v\n", stripInternalDetails(err))
			}
		case <-llmsTicker.C:
			if err := runtime.RefreshDocuments(refreshCtx); err != nil {
				fmt.Fprintf(os.Stderr, "error refreshing documents: %v\n", stripInternalDetails(err))
			}
		}
	}

	// Parent cancellation stops refreshes, but active requests get a fresh grace
	// period. Shutdown alone does not close active connections on timeout.
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	shutdownErr := httpServer.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		_ = httpServer.Close()
	}
	serveErr := <-serveDone
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(serveErr, shutdownErr)
}

func newHTTPServer(runtime runtimeService, routerTopK int) *http.Server {
	return &http.Server{
		Handler:           server.NewHandler(runtime, routerTopK),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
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
