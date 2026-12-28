// Package mcpserver exposes a running Medusa campaign to local MCP clients.
package mcpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/crytic/medusa/fuzzing"
	"github.com/crytic/medusa/logging"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server owns the loopback listener for a single campaign.
type Server struct {
	listener net.Listener
	http     http.Server
	mcp      *mcp.Server
	campaign atomic.Pointer[campaign]
}

// Listen reserves the requested port without accepting requests until Start.
func Listen(port int, version string) (*Server, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("port must be between 1 and 65535")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return nil, err
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "medusa", Version: version}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	return &Server{
		listener: listener,
		mcp:      server,
		http: http.Server{
			Handler:           handler(server, port),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       30 * time.Second,
			MaxHeaderBytes:    64 << 10,
		},
	}, nil
}

// Start runs after the test providers have registered and before workers start.
func (s *Server) Start(event fuzzing.FuzzerStartingEvent) error {
	c := newCampaign(event)
	s.campaign.Store(c)
	p := registerPriorities(s.mcp, c)
	samples := registerSampling(s.mcp, c)
	registerProgress(s.mcp, event.Fuzzer, p, samples)
	registerReplay(s.mcp, c)
	registerReload(s.mcp, c)
	registerCoverage(s.mcp, event.Fuzzer)
	registerStop(s.mcp, event.Fuzzer.Stop)

	logging.GlobalLogger.Info("MCP server listening at http://", s.listener.Addr().String(), "/mcp")
	go func() {
		if err := s.http.Serve(s.listener); !errors.Is(err, http.ErrServerClosed) {
			logging.GlobalLogger.Error("MCP server stopped unexpectedly", err)
			c.stop()
		}
	}()
	return nil
}

// Close allows a pending stop acknowledgement to finish, even on a fast exit.
func (s *Server) Close() {
	// An early return from startup can bypass FuzzerStopping. Drain any
	// operations using the campaign before handing control back to the CLI.
	if c := s.campaign.Load(); c != nil {
		c.stop()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.http.Shutdown(ctx); err != nil {
		_ = s.http.Close()
	}
	// Compilation or campaign startup may have failed before Serve took ownership.
	_ = s.listener.Close()
}

func handler(server *mcp.Server, port int) http.Handler {
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 1 << 20})
	suffix := ":" + strconv.Itoa(port)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}

		// Accept only the bound authority or its localhost alias. Browsers must be same-origin.
		host := r.Host
		if port == 80 && !strings.Contains(host, ":") {
			host += ":80"
		}
		if host != "127.0.0.1"+suffix && !strings.EqualFold(host, "localhost"+suffix) {
			http.Error(w, "invalid Host", http.StatusForbidden)
			return
		}
		origins := r.Header.Values("Origin")
		if len(origins) > 1 || len(origins) == 1 && !strings.EqualFold(origins[0], "http://"+r.Host) {
			http.Error(w, "invalid Origin", http.StatusForbidden)
			return
		}
		transport.ServeHTTP(w, r)
	})
}

func registerStop(server *mcp.Server, stop func()) {
	type result struct {
		StopRequested bool `json:"stopRequested" jsonschema:"True once shutdown has been requested"`
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "stop",
		Description: "Request graceful campaign shutdown. Pending shrinking and reporting may continue.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true), IdempotentHint: true, OpenWorldHint: new(false)},
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, result, error) {
		stop()
		return nil, result{StopRequested: true}, nil
	})
}
