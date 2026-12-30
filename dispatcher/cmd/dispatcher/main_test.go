package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/server"
)

// The runtime double isolates network refresh dependencies while the process
// loop, TCP listener, HTTP handler, and shutdown run as they do in production.
type processRuntime struct {
	catalog   func(context.Context) error
	documents func(context.Context) error
	route     func(context.Context, string, int) (server.RouteResult, error)
}

func (r processRuntime) RefreshCatalog(ctx context.Context) error { return r.catalog(ctx) }
func (r processRuntime) RefreshDocuments(ctx context.Context) error {
	if r.documents != nil {
		return r.documents(ctx)
	}
	return nil
}
func (r processRuntime) Route(ctx context.Context, query string, topK int) (server.RouteResult, error) {
	if r.route != nil {
		return r.route(ctx, query, topK)
	}
	return server.RouteResult{}, server.ErrNotReady
}
func (r processRuntime) View() server.View { return server.View{} }

type observedListener struct {
	net.Listener
	accept func() error
	closed chan struct{}
	once   sync.Once
}

func (l *observedListener) Accept() (net.Conn, error) {
	if l.accept != nil {
		if err := l.accept(); err != nil {
			return nil, err
		}
	}
	return l.Listener.Accept()
}
func (l *observedListener) Close() error {
	err := l.Listener.Close()
	l.once.Do(func() { close(l.closed) })
	return err
}

func processListener(t *testing.T) *observedListener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return &observedListener{Listener: l, closed: make(chan struct{})}
}

func processConfig() config.Config {
	cfg := config.DefaultConfig()
	cfg.CatalogRefreshInterval = time.Hour
	cfg.LLMSRefreshInterval = time.Hour
	return cfg
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for process event")
		var zero T
		return zero
	}
}

func startProcess(t *testing.T, cfg config.Config, runtime processRuntime, listener net.Listener) (context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, runtime, listener) }()
	return cancel, done
}

func TestNewHTTPServerBoundsSlowClients(t *testing.T) {
	httpServer := newHTTPServer(processRuntime{}, 3)

	if httpServer.ReadHeaderTimeout != 5*time.Second {
		t.Errorf("ReadHeaderTimeout = %s, want 5s", httpServer.ReadHeaderTimeout)
	}
	if httpServer.ReadTimeout != 10*time.Second {
		t.Errorf("ReadTimeout = %s, want 10s", httpServer.ReadTimeout)
	}
	if httpServer.IdleTimeout != 60*time.Second {
		t.Errorf("IdleTimeout = %s, want 60s", httpServer.IdleTimeout)
	}
	if httpServer.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %s, want disabled for streaming responses", httpServer.WriteTimeout)
	}
}

func getHealth(t *testing.T, listener net.Listener) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	resp, err := client.Get("http://" + listener.Addr().String() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"status":"ok"}` {
		t.Fatalf("health response: status=%d body=%s err=%v", resp.StatusCode, body, err)
	}
}

func TestRunRefreshesBeforeServingAndRunsBothPeriodicRefreshes(t *testing.T) {
	listener := processListener(t)
	var catalogs, documents atomic.Int32
	var servingBeforeRefresh atomic.Bool
	listener.accept = func() error {
		if catalogs.Load() == 0 {
			servingBeforeRefresh.Store(true)
		}
		return nil
	}
	catalogRefreshed, documentsRefreshed := make(chan struct{}, 1), make(chan struct{}, 1)
	runtime := processRuntime{
		catalog: func(context.Context) error {
			if catalogs.Add(1) == 2 {
				catalogRefreshed <- struct{}{}
			}
			return nil
		},
		documents: func(context.Context) error {
			if documents.Add(1) == 1 {
				documentsRefreshed <- struct{}{}
			}
			return nil
		},
	}
	cfg := processConfig()
	cfg.CatalogRefreshInterval, cfg.LLMSRefreshInterval = time.Millisecond, 2*time.Millisecond
	cancel, done := startProcess(t, cfg, runtime, listener)
	getHealth(t, listener)
	receive(t, catalogRefreshed)
	receive(t, documentsRefreshed)
	cancel()
	if err := receive(t, done); err != nil {
		t.Fatal(err)
	}
	if servingBeforeRefresh.Load() {
		t.Fatal("accepted HTTP connections before initial catalog refresh")
	}
	receive(t, listener.closed)
}

func TestRunServesAfterRefreshErrorsAndSanitizesLogs(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	originalStderr := os.Stderr
	os.Stderr = write
	defer func() { os.Stderr = originalStderr; _ = write.Close(); _ = read.Close() }()
	logs := make(chan string, 1)
	go func() { data, _ := io.ReadAll(read); logs <- string(data) }()
	refreshErr := errors.New("GET https://internal.example/private?token=secret-token 10.2.3.4 Bearer secret-token")
	var catalogs, documents atomic.Int32
	periodicCatalog, periodicDocuments := make(chan struct{}, 1), make(chan struct{}, 1)
	runtime := processRuntime{
		catalog: func(context.Context) error {
			if catalogs.Add(1) == 2 {
				periodicCatalog <- struct{}{}
			}
			return refreshErr
		},
		documents: func(context.Context) error {
			if documents.Add(1) == 1 {
				periodicDocuments <- struct{}{}
			}
			return refreshErr
		},
	}
	cfg := processConfig()
	cfg.CatalogRefreshInterval, cfg.LLMSRefreshInterval = time.Millisecond, 2*time.Millisecond
	listener := processListener(t)
	cancel, done := startProcess(t, cfg, runtime, listener)
	getHealth(t, listener)
	receive(t, periodicCatalog)
	receive(t, periodicDocuments)
	cancel()
	if err := receive(t, done); err != nil {
		t.Fatal(err)
	}
	_ = write.Close()
	output := receive(t, logs)
	for _, secret := range []string{"https://", "/private", "secret-token", "10.2.3.4"} {
		if strings.Contains(output, secret) {
			t.Fatalf("log leaked %q: %s", secret, output)
		}
	}
	if strings.Count(output, "[redacted-token]") < 3 {
		t.Fatalf("expected initial and both periodic failures in logs: %s", output)
	}
}

func TestRunCancellationDuringInitialRefreshClosesListenerWithoutServing(t *testing.T) {
	listener := processListener(t)
	var accepted atomic.Bool
	listener.accept = func() error { accepted.Store(true); return nil }
	entered := make(chan struct{})
	runtime := processRuntime{catalog: func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}}
	cancel, done := startProcess(t, processConfig(), runtime, listener)
	receive(t, entered)
	cancel()
	if err := receive(t, done); err != nil {
		t.Fatal(err)
	}
	receive(t, listener.closed)
	if accepted.Load() {
		t.Fatal("started serving after startup cancellation")
	}
}

func TestRunPropagatesServeFailureAndCancelsInFlightRefresh(t *testing.T) {
	for _, refresh := range []string{"catalog", "documents"} {
		t.Run(refresh, func(t *testing.T) {
			listener := processListener(t)
			serveErr := errors.New("listener failed")
			refreshEntered := make(chan struct{})
			listener.accept = func() error { <-refreshEntered; return serveErr }
			var catalogs int
			block := func(ctx context.Context) error {
				close(refreshEntered)
				<-ctx.Done()
				return ctx.Err()
			}
			runtime := processRuntime{catalog: func(ctx context.Context) error {
				catalogs++
				if refresh == "catalog" && catalogs > 1 {
					return block(ctx)
				}
				return nil
			}}
			cfg := processConfig()
			if refresh == "catalog" {
				cfg.CatalogRefreshInterval = time.Millisecond
			} else {
				cfg.LLMSRefreshInterval = time.Millisecond
				runtime.documents = block
			}
			_, done := startProcess(t, cfg, runtime, listener)
			if err := receive(t, done); !errors.Is(err, serveErr) {
				t.Fatalf("run error = %v, want listener failure", err)
			}
			receive(t, listener.closed)
		})
	}
}

func TestRunGracefullyDrainsActiveRequest(t *testing.T) {
	listener := processListener(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	runtime := processRuntime{
		catalog: func(context.Context) error { return nil },
		route: func(ctx context.Context, query string, topK int) (server.RouteResult, error) {
			if query != "hello" || topK != 7 {
				return server.RouteResult{}, errors.New("wrong configured routing parameters")
			}
			close(entered)
			select {
			case <-release:
				return server.RouteResult{Generation: "test-generation"}, nil
			case <-ctx.Done():
				return server.RouteResult{}, ctx.Err()
			}
		},
	}
	cfg := processConfig()
	cfg.RouterTopK = 7
	cancel, done := startProcess(t, cfg, runtime, listener)
	requestDone := routeRequest(listener)
	receive(t, entered)
	cancel()
	receive(t, listener.closed)
	select {
	case err := <-done:
		t.Fatalf("returned before active request completed: %v", err)
	default:
	}
	releaseOnce.Do(func() { close(release) })
	if err := receive(t, requestDone); err != nil {
		t.Fatal(err)
	}
	if err := receive(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestRunBoundsShutdownAndClosesActiveConnections(t *testing.T) {
	listener := processListener(t)
	entered, requestCanceled := make(chan struct{}), make(chan struct{})
	runtime := processRuntime{
		catalog: func(context.Context) error { return nil },
		route: func(ctx context.Context, _ string, _ int) (server.RouteResult, error) {
			close(entered)
			<-ctx.Done()
			close(requestCanceled)
			return server.RouteResult{}, ctx.Err()
		},
	}
	cancel, done := startProcess(t, processConfig(), runtime, listener)
	requestDone := routeRequest(listener)
	receive(t, entered)
	cancel()
	if err := receive(t, done); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run error = %v, want shutdown deadline exceeded", err)
	}
	receive(t, requestCanceled)
	if err := receive(t, requestDone); err == nil {
		t.Fatal("expected active connection to close at shutdown deadline")
	}
}

func routeRequest(listener net.Listener) <-chan error {
	done := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 14 * time.Second}
		defer client.CloseIdleConnections()
		resp, err := client.Post("http://"+listener.Addr().String()+"/v1/route", "application/json", strings.NewReader(`{"query":"hello"}`))
		if err == nil {
			defer resp.Body.Close()
			_, err = io.Copy(io.Discard, resp.Body)
			if resp.StatusCode != http.StatusOK {
				err = errors.New("route request failed: " + resp.Status)
			}
		}
		done <- err
	}()
	return done
}

func TestMainLoadsTokenFileAndHandlesSIGTERM(t *testing.T) {
	requests := make(chan string, 1)
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Header.Get("Authorization")
		<-r.Context().Done()
	}))
	defer catalog.Close()
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("file-token"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestDispatcherMainProcess$")
	cmd.Env = append(os.Environ(),
		"DISPATCHER_MAIN_TEST=1",
		"ENVIRONMENT=int",
		"BACKSTAGE_BASE_URL="+catalog.URL,
		"BACKSTAGE_TOKEN_FILE="+tokenFile,
		"HTTP_ADDR=127.0.0.1:0",
		"CATALOG_REFRESH_INTERVAL=1h", "LLMS_REFRESH_INTERVAL=1h",
		"FETCH_TIMEOUT=30s", "MAX_CONTENT_SIZE=1024",
		"ROUTER_TOP_K=3", "ROUTER_MIN_SCORE=0.2", "ROUTER_AMBIGUITY_DELTA=0.05",
	)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if authorization := receive(t, requests); authorization != "Bearer file-token" {
		t.Fatalf("catalog authorization = %q", authorization)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := receive(t, done); err != nil {
		t.Fatalf("dispatcher did not exit cleanly after SIGTERM: %v\n%s", err, output.String())
	}
}

func TestDispatcherMainProcess(t *testing.T) {
	if os.Getenv("DISPATCHER_MAIN_TEST") != "1" {
		return
	}
	main()
}
