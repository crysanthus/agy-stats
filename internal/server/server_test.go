package server

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agy-stats/internal/store"
)

func newTestServer(t *testing.T, grace time.Duration) (*httptest.Server, *atomic.Int32, chan struct{}) {
	t.Helper()
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	srv, err := New(st)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	var calls atomic.Int32
	done := make(chan struct{})
	srv.SetIdleExit(grace, func() {
		if calls.Add(1) == 1 {
			close(done)
		}
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, &calls, done
}

func openSSE(t *testing.T, baseURL string) (*http.Response, context.CancelFunc) {
	t.Helper()
	return openSSEWithClient(t, baseURL, "")
}

func openSSEWithClient(t *testing.T, baseURL, clientID string) (*http.Response, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	u := baseURL + "/api/events"
	if clientID != "" {
		u += "?clientId=" + url.QueryEscape(clientID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		cancel()
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("GET /api/events: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		t.Fatalf("unexpected status: %d", resp.StatusCode)
	}
	// Read initial event: update line so server has definitely registered this client.
	r := bufio.NewReader(resp.Body)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			resp.Body.Close()
			cancel()
			t.Fatalf("read initial SSE: %v", err)
		}
		if strings.HasPrefix(line, "event: update") {
			break
		}
	}
	return resp, cancel
}

func TestAutoExitOnLastClientClose(t *testing.T) {
	ts, calls, done := newTestServer(t, 120*time.Millisecond)
	resp, cancel := openSSE(t, ts.URL)

	if calls.Load() != 0 {
		t.Fatalf("expected 0 exit calls while connected")
	}

	cancel()
	_ = resp.Body.Close()

	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("timed out waiting for auto-exit callback")
	}
}

func TestAutoExitCancelledOnReload(t *testing.T) {
	ts, calls, done := newTestServer(t, 120*time.Millisecond)
	resp1, cancel1 := openSSE(t, ts.URL)

	cancel1()
	_ = resp1.Body.Close()

	// Reconnect within grace period (simulating page reload).
	time.Sleep(30 * time.Millisecond)
	resp2, cancel2 := openSSE(t, ts.URL)

	// Wait longer than grace period while second tab is open: must NOT exit.
	time.Sleep(200 * time.Millisecond)
	if calls.Load() != 0 {
		cancel2()
		_ = resp2.Body.Close()
		t.Fatalf("expected auto-exit cancelled on reload, got %d calls", calls.Load())
	}

	// Now close second tab: must exit.
	cancel2()
	_ = resp2.Body.Close()

	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("timed out waiting for auto-exit after second tab closed")
	}
}

func TestAutoExitWaitsForLastOfMultipleTabs(t *testing.T) {
	ts, calls, done := newTestServer(t, 120*time.Millisecond)
	resp1, cancel1 := openSSE(t, ts.URL)
	resp2, cancel2 := openSSE(t, ts.URL)

	// Close first tab only.
	cancel1()
	_ = resp1.Body.Close()

	time.Sleep(220 * time.Millisecond)
	if calls.Load() != 0 {
		cancel2()
		_ = resp2.Body.Close()
		t.Fatalf("expected no exit while second tab open, got %d", calls.Load())
	}

	// Close remaining tab.
	cancel2()
	_ = resp2.Body.Close()

	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("timed out waiting for auto-exit after all tabs closed")
	}
}

func closeTab(t *testing.T, baseURL, clientID string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/client/close?clientId="+url.QueryEscape(clientID), nil)
	if err != nil {
		t.Fatalf("NewRequest closeTab: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /api/client/close: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 No Content from /api/client/close, got %d", resp.StatusCode)
	}
}

func TestTabIdleDisconnectDoesNotAutoExit(t *testing.T) {
	ts, calls, done := newTestServer(t, 120*time.Millisecond)
	resp, cancel := openSSEWithClient(t, ts.URL, "tab-1")

	// Simulate passive SSE drop (tab frozen/throttled or sleep) without closing tab.
	cancel()
	_ = resp.Body.Close()

	time.Sleep(240 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatalf("expected 0 exit calls on passive SSE disconnect, got %d", calls.Load())
	}

	// Tab wakes up and reconnects SSE.
	resp2, cancel2 := openSSEWithClient(t, ts.URL, "tab-1")
	time.Sleep(150 * time.Millisecond)
	if calls.Load() != 0 {
		cancel2()
		_ = resp2.Body.Close()
		t.Fatalf("expected 0 exit calls after tab SSE reconnect, got %d", calls.Load())
	}

	// Explicit tab close triggers exit after grace period.
	closeTab(t, ts.URL, "tab-1")
	cancel2()
	_ = resp2.Body.Close()

	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("timed out waiting for auto-exit after explicit tab close")
	}
}

func TestTabCloseAutoExitAndReloadCancel(t *testing.T) {
	ts, calls, done := newTestServer(t, 120*time.Millisecond)
	resp1, cancel1 := openSSEWithClient(t, ts.URL, "tab-1")

	// Beacon arrives before SSE EOF (common during pagehide).
	closeTab(t, ts.URL, "tab-1")
	cancel1()
	_ = resp1.Body.Close()

	// Page reload opens a new tabId within grace period.
	time.Sleep(30 * time.Millisecond)
	resp2, cancel2 := openSSEWithClient(t, ts.URL, "tab-2")

	time.Sleep(220 * time.Millisecond)
	if calls.Load() != 0 {
		cancel2()
		_ = resp2.Body.Close()
		t.Fatalf("expected auto-exit cancelled on reload, got %d calls", calls.Load())
	}

	closeTab(t, ts.URL, "tab-2")
	cancel2()
	_ = resp2.Body.Close()

	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("timed out waiting for auto-exit after reloaded tab closed")
	}
}

func TestTabCloseWaitsForIdleSiblingTab(t *testing.T) {
	ts, calls, done := newTestServer(t, 120*time.Millisecond)
	resp1, cancel1 := openSSEWithClient(t, ts.URL, "tab-1")
	resp2, cancel2 := openSSEWithClient(t, ts.URL, "tab-2")

	// tab-1 goes idle/frozen and drops SSE without closing.
	cancel1()
	_ = resp1.Body.Close()

	// tab-2 is explicitly closed while tab-1 is still open in the background.
	closeTab(t, ts.URL, "tab-2")
	cancel2()
	_ = resp2.Body.Close()

	time.Sleep(220 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatalf("expected no exit while sibling tab-1 is still open, got %d", calls.Load())
	}

	// Now tab-1 is closed.
	closeTab(t, ts.URL, "tab-1")

	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("timed out waiting for auto-exit after sibling tab closed")
	}
}
