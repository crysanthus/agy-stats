package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"agy-stats/internal/model"
	"agy-stats/internal/store"
	"agy-stats/internal/web"
)

type tabState struct {
	openConns int
}

// Server serves the embedded web dashboard and JSON/SSE telemetry APIs.
type Server struct {
	store *store.Store
	mux   *http.ServeMux

	clientMu   sync.Mutex
	tabs       map[string]*tabState
	anonConns  int
	idleGrace  time.Duration
	onIdleExit func()
	exitTimer  *time.Timer
}

// New constructs an HTTP handler wired to st.
func New(st *store.Store) (*Server, error) {
	s := &Server{
		store: st,
		mux:   http.NewServeMux(),
		tabs:  make(map[string]*tabState),
	}
	if err := s.registerRoutes(); err != nil {
		return nil, err
	}
	return s, nil
}

// Handler returns the root http.Handler.
func (s *Server) Handler() http.Handler {
	return s.mux
}

// SetIdleExit configures an optional callback invoked when the last active SSE
// client disconnects and no new client reconnects within grace.
func (s *Server) SetIdleExit(grace time.Duration, onExit func()) {
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	s.idleGrace = grace
	s.onIdleExit = onExit
}

func (s *Server) onClientConnect(clientID string) {
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	if clientID != "" {
		tab, ok := s.tabs[clientID]
		if !ok {
			tab = &tabState{}
			s.tabs[clientID] = tab
		}
		tab.openConns++
	} else {
		s.anonConns++
	}
	if s.exitTimer != nil {
		s.exitTimer.Stop()
		s.exitTimer = nil
	}
}

func (s *Server) onClientDisconnect(clientID string) {
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	if clientID != "" {
		if tab, ok := s.tabs[clientID]; ok && tab.openConns > 0 {
			tab.openConns--
		}
		// Keep the tab registered across passive SSE drops (e.g., background throttling or sleep).
		return
	}
	if s.anonConns > 0 {
		s.anonConns--
	}
	s.maybeScheduleIdleExitLocked()
}

func (s *Server) onTabClose(clientID string) {
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	if _, ok := s.tabs[clientID]; !ok {
		return
	}
	delete(s.tabs, clientID)
	s.maybeScheduleIdleExitLocked()
}

func (s *Server) maybeScheduleIdleExitLocked() {
	if len(s.tabs) > 0 || s.anonConns > 0 || s.onIdleExit == nil {
		return
	}
	if s.exitTimer != nil {
		s.exitTimer.Stop()
		s.exitTimer = nil
	}
	grace := s.idleGrace
	onExit := s.onIdleExit
	if grace <= 0 {
		go onExit()
		return
	}
	s.exitTimer = time.AfterFunc(grace, func() {
		s.clientMu.Lock()
		if len(s.tabs) > 0 || s.anonConns > 0 || s.onIdleExit == nil {
			s.clientMu.Unlock()
			return
		}
		s.exitTimer = nil
		cb := s.onIdleExit
		s.clientMu.Unlock()
		cb()
	})
}

func (s *Server) registerRoutes() error {
	staticSub, err := fs.Sub(web.StaticFS, "static")
	if err != nil {
		return err
	}
	fileServer := http.FileServer(http.FS(staticSub))

	s.mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		data, err := web.StaticFS.ReadFile("static/index.html")
		if err != nil {
			http.Error(w, "missing index.html", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})

	s.mux.Handle("GET /static/", http.StripPrefix("/static/", fileServer))
	s.mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		data, err := web.StaticFS.ReadFile("static/favicon.ico")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/x-icon")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(data)
	})

	s.mux.HandleFunc("GET /api/summary", s.handleSummary)
	s.mux.HandleFunc("GET /api/conversations", s.handleConversations)
	s.mux.HandleFunc("GET /api/conversations/{id}", s.handleConversationDetail)
	s.mux.HandleFunc("GET /api/conversations/{id}/steps/{stepIndex}", s.handleStepDetail)
	s.mux.HandleFunc("GET /api/tools", s.handleTools)
	s.mux.HandleFunc("GET /api/pricing", s.handlePricing)
	s.mux.HandleFunc("GET /api/events", s.handleEvents)
	s.mux.HandleFunc("POST /api/client/close", s.handleClientClose)

	return nil
}

func parseClientID(r *http.Request) string {
	id := strings.TrimSpace(r.URL.Query().Get("clientId"))
	if len(id) > 128 {
		id = id[:128]
	}
	return id
}

func (s *Server) handleClientClose(w http.ResponseWriter, r *http.Request) {
	if id := parseClientID(r); id != "" {
		s.onTabClose(id)
	}
	w.WriteHeader(http.StatusNoContent)
}

func parseFilter(r *http.Request) store.FilterParams {
	q := r.URL.Query()
	rangeVal := strings.TrimSpace(q.Get("range"))
	if rangeVal == "" {
		rangeVal = "7d"
	}
	return store.FilterParams{
		Range:   rangeVal,
		Surface: strings.TrimSpace(q.Get("surface")),
		Model:   strings.TrimSpace(q.Get("model")),
		Project: strings.TrimSpace(q.Get("project")),
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

func (s *Server) handleSummary(w http.ResponseWriter, r *http.Request) {
	res := s.store.GetSummary(parseFilter(r))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConversations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rollup := q.Get("rollup") != "false"
	search := q.Get("q")
	res := s.store.GetConversations(parseFilter(r), rollup, search)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConversationDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing conversation id"})
		return
	}
	res, ok := s.store.GetConversationDetail(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "conversation not found"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleStepDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing conversation id"})
		return
	}
	stepStr := strings.TrimSpace(r.PathValue("stepIndex"))
	stepIdx, err := strconv.Atoi(stepStr)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid step index"})
		return
	}
	full := r.URL.Query().Get("full") == "true"
	res, ok, err := s.store.GetStepDetail(id, stepIdx, full)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "step not found"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTools(w http.ResponseWriter, r *http.Request) {
	res := s.store.GetTools(parseFilter(r))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handlePricing(w http.ResponseWriter, r *http.Request) {
	cat := s.store.PricingCatalog()
	rawRates := cat.List()
	rates := make([]model.PricingRate, 0, len(rawRates))
	for _, rt := range rawRates {
		rates = append(rates, model.PricingRate{
			Family:              rt.Family,
			Label:               rt.Label,
			InputPerMillion:     rt.InputPerMillion,
			CacheReadPerMillion: rt.CacheReadPerMillion,
			OutputPerMillion:    rt.OutputPerMillion,
			Notes:               rt.Notes,
		})
	}
	writeJSON(w, http.StatusOK, model.PricingResponse{
		Source:     cat.Source(),
		Currency:   "USD",
		Unit:       "per 1M tokens",
		Disclaimer: "Estimated API-equivalent USD using published per-1M-token rates. Flat-rate plans (Pro/Ultra/Free) are billed by subscription; legacy steps without a logged model are marked unpriced.",
		Rates:      rates,
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	clientID := parseClientID(r)
	s.onClientConnect(clientID)
	defer s.onClientDisconnect(clientID)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	subCh, cancel := s.store.Subscribe()
	defer cancel()

	if _, err := fmt.Fprint(w, "retry: 1500\n\n"); err != nil {
		return
	}

	sendUpdate := func(ver uint64) error {
		sum := s.store.GetSummary(store.FilterParams{Range: "5h"})
		payload, _ := json.Marshal(map[string]any{
			"version":     ver,
			"activeCount": sum.Live.ActiveCount,
		})
		if _, err := fmt.Fprintf(w, "event: update\ndata: %s\n\n", payload); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	if err := sendUpdate(s.store.Version()); err != nil {
		return
	}

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ver, open := <-subCh:
			if !open {
				return
			}
			if err := sendUpdate(ver); err != nil {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, "event: ping\ndata: {}\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
