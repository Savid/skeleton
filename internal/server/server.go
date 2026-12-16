// Package server hosts the HTTP API and the embedded web UI.
package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ogen-go/ogen/ogenerrors"

	"github.com/savid/skeleton/api"
	"github.com/savid/skeleton/api/rest"
	"github.com/savid/skeleton/internal/ui"
)

// shutdownTimeout outlasts sseWriteTimeout, so a write blocked on a stalled
// stream client fails before shutdown gives up.
const shutdownTimeout = 10 * time.Second

// Config holds what the server needs to start.
type Config struct {
	// Listen is the TCP address to serve on, e.g. 127.0.0.1:8080.
	Listen string
	// AllowedHosts are the names, besides IP addresses, localhost and the
	// Listen host, that requests may address the daemon by: what a proxy or
	// DNS puts in Host. A leading dot allows a domain and its subdomains.
	AllowedHosts []string
	// Name is the daemon's display name, reported by getConfig.
	Name string
	// Version is reported by the health and config endpoints.
	Version string
	// StreamInterval is how often the event stream repeats its health event.
	// Zero takes the default of 5 s. Keep it under the client's 15 s stale
	// timeout in useEventStream, or the client drops a healthy stream.
	StreamInterval time.Duration
	// Now returns the current time; nil takes time.Now. Tests set it.
	Now func() time.Time
}

func (c Config) withDefaults() Config {
	if c.Name == "" {
		c.Name = "skeleton"
	}

	if c.StreamInterval <= 0 {
		c.StreamInterval = 5 * time.Second
	}

	if c.Now == nil {
		c.Now = time.Now
	}

	// A name given to listen on is one the daemon is addressed by.
	if host, _, err := net.SplitHostPort(c.Listen); err == nil && host != "" {
		c.AllowedHosts = append(slices.Clone(c.AllowedHosts), strings.ToLower(host))
	}

	return c
}

// Server serves /api/v1, the OpenAPI spec and the web UI on one listener.
type Server struct {
	log  *slog.Logger
	cfg  Config
	http *http.Server
}

// New builds the route table for the generated API, spec and UI.
func New(log *slog.Logger, cfg Config, assets fs.FS) (*Server, error) {
	cfg = cfg.withDefaults()
	// Every line the server logs inside a request carries that request's ID.
	log = slog.New(requestIDHandler{log.Handler()})
	s := &Server{log: log, cfg: cfg}
	shutdown := make(chan struct{})
	ops := &operations{
		log: log, name: cfg.Name, version: cfg.Version, now: cfg.Now,
		streamInterval: cfg.StreamInterval, shutdown: shutdown,
	}

	generated, err := rest.NewServer(
		ops,
		rest.WithErrorHandler(s.handleError),
		rest.WithNotFound(func(w http.ResponseWriter, _ *http.Request) {
			writeProblem(w, problem(http.StatusNotFound, "no such API route"))
		}),
		rest.WithMethodNotAllowed(func(w http.ResponseWriter, _ *http.Request, allowed string) {
			w.Header().Set("Allow", allowed)
			writeProblem(w, problem(http.StatusMethodNotAllowed, ""))
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("api: %w", err)
	}

	// The page carries the configuration the API also serves, so the UI's
	// first render does not wait for a request.
	app, err := ui.Handler(log, assets, func() ([]byte, error) { return ops.config().MarshalJSON() })
	if err != nil {
		return nil, fmt.Errorf("ui: %w", err)
	}

	mux := http.NewServeMux()
	mux.Handle("/api/v1/", withStreamDeadlines(generated))
	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(api.Spec)
	})
	mux.Handle("/", app)

	// Refusals carry the security headers and the request ID, and are logged.
	handler := securityHeaders(hostCheck(log, cfg.AllowedHosts, crossOriginProtection(log, mux)))

	s.http = &http.Server{
		Handler:           withRequestID(accessLog(log, handler)),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// No WriteTimeout: event streams are long-lived and bound each write
		// themselves.
	}
	// Shutdown waits for handlers to return; event streams end on this.
	s.http.RegisterOnShutdown(func() { close(shutdown) })

	return s, nil
}

// Handler returns the served handler (the route table behind the request
// ID, access log and security middleware), for tests.
func (s *Server) Handler() http.Handler {
	return s.http.Handler
}

// Run serves until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	return s.Serve(ctx, ln)
}

// Serve serves on ln until ctx is cancelled, then shuts down gracefully.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	s.log.InfoContext(ctx, "serving", "addr", "http://"+ln.Addr().String())

	served := make(chan error, 1)
	go func() { served <- s.http.Serve(ln) }()

	select {
	case serveErr := <-served:
		return fmt.Errorf("serve: %w", serveErr)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()

	if err := s.http.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}

	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}

	s.log.InfoContext(ctx, "stopped")

	return nil
}

// handleError answers the errors ogen keeps from NewError, such as an
// unimplemented operation or a response that failed to encode, as problems.
func (s *Server) handleError(ctx context.Context, w http.ResponseWriter, _ *http.Request, err error) {
	code := ogenerrors.ErrorCode(err)
	if code >= http.StatusInternalServerError {
		s.log.ErrorContext(ctx, "api request failed", "error", err)
		writeProblem(w, problem(code, ""))

		return
	}

	writeProblem(w, problem(code, err.Error()))
}

func writeProblem(w http.ResponseWriter, p *rest.ProblemStatusCode) {
	body, err := p.Response.MarshalJSON()
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.StatusCode)
	_, _ = w.Write(body)
}
