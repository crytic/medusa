package mcpserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crytic/medusa/fuzzing"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func TestMCPEndpoint(t *testing.T) {
	t.Parallel()
	const host = "127.0.0.1:9000"
	const origin = "http://" + host
	h := handler(mcp.NewServer(&mcp.Implementation{Name: "test"}, nil), 9000)
	for _, tc := range []struct {
		name, host, path string
		origins          []string
		want             int
	}{
		{"no origin", host, "/mcp", nil, http.StatusMethodNotAllowed},
		{"same origin", host, "/mcp", []string{origin}, http.StatusMethodNotAllowed},
		{"localhost", "localhost:9000", "/mcp", []string{"http://localhost:9000"}, http.StatusMethodNotAllowed},
		{"other path", host, "/", nil, http.StatusNotFound},
		{"foreign host", "example.org:9000", "/mcp", nil, http.StatusForbidden},
		{"wrong port", "localhost:8000", "/mcp", nil, http.StatusForbidden},
		{"foreign origin", host, "/mcp", []string{"https://example.org"}, http.StatusForbidden},
		{"other local origin", host, "/mcp", []string{"http://127.0.0.1:8000"}, http.StatusForbidden},
		{"multiple origins", host, "/mcp", []string{origin, "https://example.org"}, http.StatusForbidden},
		{"empty origin", host, "/mcp", []string{""}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+tc.path, nil)
			req.Header["Origin"] = tc.origins
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			require.Equal(t, tc.want, w.Code)
		})
	}

	req := httptest.NewRequest(http.MethodPost, origin+"/mcp", strings.NewReader(strings.Repeat(" ", (1<<20)+1)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
}

func TestMCPCloseBeforeStart(t *testing.T) {
	t.Parallel()
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	require.NoError(t, listener.SetDeadline(time.Now()))
	s := &Server{listener: listener}
	s.Close()
	_, err = listener.Accept()
	require.ErrorIs(t, err, net.ErrClosed)
}

func TestMCPCloseDuringStartup(t *testing.T) {
	f := progressFuzzer(t)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	s := &Server{listener: listener, mcp: mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)}
	t.Cleanup(s.Close)
	require.NoError(t, s.Start(fuzzing.FuzzerStartingEvent{Fuzzer: f}))

	// Startup can fail after the listener opens but before FuzzerStopping.
	c := s.campaign.Load()
	release, err := c.begin()
	require.NoError(t, err)
	release = sync.OnceFunc(release)
	defer release()
	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	require.Eventually(t, func() bool {
		end, err := c.begin()
		if err != nil {
			return true
		}
		end()
		return false
	}, time.Second, time.Millisecond)
	select {
	case <-closed:
		t.Fatal("server closed with an active campaign operation")
	default:
	}
	release()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not close after the operation finished")
	}
	_, err = c.begin()
	require.ErrorContains(t, err, "stopping")
}

func TestMCPStopAcknowledgement(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	s := &Server{listener: listener, mcp: mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)}
	t.Cleanup(s.Close)
	s.http.Handler = handler(s.mcp, listener.Addr().(*net.TCPAddr).Port)

	// Simulate an immediate campaign exit. Wait for the listener to close
	// before returning the result, so the reply must survive shutdown.
	serveDone := make(chan struct{})
	closed := make(chan struct{})
	registerStop(s.mcp, func() {
		go func() {
			s.Close()
			close(closed)
		}()
		<-serveDone
	})
	go func() {
		defer close(serveDone)
		_ = s.http.Serve(listener)
	}()

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"stop","arguments":{}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+listener.Addr().String()+"/mcp", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var reply struct {
		Result mcp.CallToolResult `json:"result"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&reply))
	require.Equal(t, map[string]any{"stopRequested": true}, reply.Result.StructuredContent)
	require.Len(t, reply.Result.Content, 1)
	require.JSONEq(t, `{"stopRequested":true}`, reply.Result.Content[0].(*mcp.TextContent).Text)
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("server did not shut down")
	}
}
