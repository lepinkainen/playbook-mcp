// Command playbook serves the llm-shared documentation and templates
// repository over MCP (stdio or streamable HTTP), read by default and
// optionally writable via -write.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lepinkainen/playbook-mcp/internal/catalog"
	"github.com/lepinkainen/playbook-mcp/internal/httpx"
	"github.com/lepinkainen/playbook-mcp/internal/mcpserver"
)

// Set via -ldflags at build time.
var (
	version   = "dev"
	gitHash   = "unknown"
	buildTime = "unknown"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	if err := run(); err != nil {
		slog.Error("playbook: fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		root          string
		transport     string
		addr          string
		write         bool
		authTokenFile string
		printVersion  bool
		check         bool
	)

	addrDefault := os.Getenv("PLAYBOOK_ADDR")
	if addrDefault == "" {
		addrDefault = "127.0.0.1:8080"
	}

	flag.StringVar(&root, "root", os.Getenv("PLAYBOOK_ROOT"), "path to the mounted llm-shared checkout (default: $PLAYBOOK_ROOT)")
	flag.StringVar(&transport, "transport", "stdio", "transport to serve on: stdio or http")
	flag.StringVar(&addr, "addr", addrDefault, "address to listen on for -transport=http (default: $PLAYBOOK_ADDR, or 127.0.0.1:8080)")
	flag.BoolVar(&write, "write", false, "enable the add_guidance write tool (default: read-only)")
	flag.StringVar(&authTokenFile, "auth-token-file", "", "path to a file containing the bearer token required for HTTP requests (or set $PLAYBOOK_TOKEN); there is no -auth-token flag, since argv is visible in ps to every user on the host")
	flag.BoolVar(&printVersion, "version", false, "print version and exit")
	flag.BoolVar(&check, "check", false, "validate -root and exit, without serving")
	flag.Parse()

	if printVersion {
		fmt.Printf("playbook %s (%s, built %s)\n", version, gitHash, buildTime)
		return nil
	}

	if root == "" {
		return errors.New("no llm-shared root: pass -root or set PLAYBOOK_ROOT")
	}

	c, err := catalog.New(root)
	if err != nil {
		return fmt.Errorf("initializing catalog: %w", err)
	}

	if check {
		fmt.Println("ok")
		return nil
	}

	srv := mcpserver.New(c, version, write)

	switch transport {
	case "stdio":
		return srv.Run(context.Background(), &mcp.StdioTransport{})
	case "http":
		token, err := loadToken(authTokenFile)
		if err != nil {
			return err
		}
		if write && token == "" {
			return errors.New("refusing to start: -write over HTTP requires a bearer token; set $PLAYBOOK_TOKEN or -auth-token-file")
		}
		if token == "" {
			slog.Warn("playbook: no bearer token configured; anyone who can reach the port can read the catalog")
		}
		return runHTTP(srv, addr, token)
	default:
		return fmt.Errorf("unknown -transport %q: want stdio or http", transport)
	}
}

// loadToken resolves the HTTP bearer token: $PLAYBOOK_TOKEN takes
// precedence, else the contents of authTokenFile, trimmed. Returns "" if
// neither is set, meaning the server runs unauthenticated.
func loadToken(authTokenFile string) (string, error) {
	if v := os.Getenv("PLAYBOOK_TOKEN"); v != "" {
		return v, nil
	}
	if authTokenFile == "" {
		return "", nil
	}
	data, err := os.ReadFile(authTokenFile) // #nosec G304 -- operator-supplied path from a flag, not user input
	if err != nil {
		return "", fmt.Errorf("reading -auth-token-file: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

func runHTTP(srv *mcp.Server, addr, token string) error {
	mux := http.NewServeMux()

	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{
			SessionTimeout: 30 * time.Minute,
			// The listener may be a loopback address behind a reverse proxy
			// (tailscale funnel), which would otherwise 403 every request:
			// the SDK's DNS-rebinding guard keys off the listener being
			// loopback, not the deployment's real trust boundary. Cross-origin
			// protection below is the correct check for that boundary instead.
			DisableLocalhostProtection: true,
		})
	handler := http.NewCrossOriginProtection().Handler(mcpHandler)
	if token != "" {
		handler = httpx.RequireBearer(token, handler)
	}
	mux.Handle("/mcp", handler)
	mux.Handle("/", handler)
	// /whoami is intentionally not gated: it's an identity endpoint by
	// workspace convention, and leaks only a version string.
	mux.HandleFunc("/whoami", httpx.WhoamiHandler("playbook", version, gitHash, buildTime))

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		// No WriteTimeout: responses are text/event-stream and a write
		// deadline would sever live SSE streams.
		IdleTimeout: 120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		slog.Info("playbook: listening", "addr", addr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		slog.Info("playbook: shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		return <-errCh
	case err := <-errCh:
		return err
	}
}
