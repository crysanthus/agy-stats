package store

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agy-stats/internal/model"
	"agy-stats/internal/pricing"
	_ "modernc.org/sqlite"
)

// FilterParams narrows query results by time window and metadata dimensions.
type FilterParams struct {
	Range   string // "5h", "24h", "7d", "30d", "all"
	Surface string
	Model   string
	Project string
}

type convState struct {
	path   string
	offset int64
	steps  []model.StepRecord
}

type rawToolCall struct {
	Name string `json:"name"`
}

type rawStep struct {
	StepIndex       int           `json:"step_index"`
	Type            string        `json:"type"`
	CreatedAt       string        `json:"created_at"`
	Model           string        `json:"model"`
	InputTokens     int64         `json:"input_tokens"`
	CacheReadTokens int64         `json:"cache_read_tokens"`
	OutputTokens    int64         `json:"output_tokens"`
	ToolCalls       []rawToolCall `json:"tool_calls"`
	Error           string        `json:"error"`
	Content         string        `json:"content"`
}

// Store maintains an in-memory, incrementally updated index of Antigravity
// conversations, steps, and SQLite metadata.
type Store struct {
	dataDir string
	catalog *pricing.Catalog

	mu        sync.RWMutex
	meta      map[string]*model.ConversationMeta
	convs     map[string]*convState
	version   uint64
	lastDBMod time.Time

	subMu sync.Mutex
	subs  map[chan uint64]struct{}
}

// New initializes a Store rooted at dataDir with built-in default pricing.
func New(dataDir string) (*Store, error) {
	return NewWithPricing(dataDir, pricing.DefaultCatalog())
}

// NewWithPricing initializes a Store rooted at dataDir using cat for cost estimation.
func NewWithPricing(dataDir string, cat *pricing.Catalog) (*Store, error) {
	if cat == nil {
		cat = pricing.DefaultCatalog()
	}
	s := &Store{
		dataDir: dataDir,
		catalog: cat,
		meta:    make(map[string]*model.ConversationMeta),
		convs:   make(map[string]*convState),
		subs:    make(map[chan uint64]struct{}),
	}
	if err := s.ReloadAll(); err != nil {
		return nil, err
	}
	return s, nil
}

// PricingCatalog returns the active pricing catalog.
func (s *Store) PricingCatalog() *pricing.Catalog {
	return s.catalog
}

// Version returns the monotonically increasing mutation counter.
func (s *Store) Version() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.version
}

// Subscribe registers a listener channel that receives store version numbers on changes.
func (s *Store) Subscribe() (chan uint64, func()) {
	ch := make(chan uint64, 16)
	s.subMu.Lock()
	s.subs[ch] = struct{}{}
	s.subMu.Unlock()

	cancel := func() {
		s.subMu.Lock()
		if _, ok := s.subs[ch]; ok {
			delete(s.subs, ch)
			close(ch)
		}
		s.subMu.Unlock()
	}
	return ch, cancel
}

func (s *Store) notify(version uint64) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- version:
		default:
		}
	}
}

// ReloadAll refreshes SQLite metadata and incrementally syncs all transcripts.
func (s *Store) ReloadAll() error {
	dbChanged, err := s.reloadDBInternal(true)
	if err != nil {
		return err
	}
	txChanged, err := s.syncAllTranscriptsInternal()
	if err != nil {
		return err
	}
	if dbChanged || txChanged {
		s.mu.Lock()
		s.version++
		ver := s.version
		s.mu.Unlock()
		s.notify(ver)
	}
	return nil
}

// ReloadDBIfModified checks DB/WAL mtimes and reloads metadata if updated.
func (s *Store) ReloadDBIfModified() (bool, error) {
	changed, err := s.reloadDBInternal(false)
	if err != nil || !changed {
		return false, err
	}
	s.mu.Lock()
	s.version++
	ver := s.version
	s.mu.Unlock()
	s.notify(ver)
	return true, nil
}

// SyncAllTranscripts scans brain/*/.system_generated/logs/transcript.jsonl for new lines.
func (s *Store) SyncAllTranscripts() (bool, error) {
	changed, err := s.syncAllTranscriptsInternal()
	if err != nil || !changed {
		return false, err
	}
	s.mu.Lock()
	s.version++
	ver := s.version
	s.mu.Unlock()
	s.notify(ver)
	return true, nil
}

// SyncTranscript incrementally reads newly appended lines for a single transcript.
func (s *Store) SyncTranscript(convID, path string) (bool, error) {
	changed, err := s.syncSingleTranscript(convID, path)
	if err != nil || !changed {
		return false, err
	}
	s.mu.Lock()
	s.version++
	ver := s.version
	s.mu.Unlock()
	s.notify(ver)
	return true, nil
}

func (s *Store) latestDBModTime() time.Time {
	var latest time.Time
	for _, name := range []string{"conversation_summaries.db", "conversation_summaries.db-wal"} {
		if info, err := os.Stat(filepath.Join(s.dataDir, name)); err == nil {
			if info.ModTime().After(latest) {
				latest = info.ModTime()
			}
		}
	}
	return latest
}

func (s *Store) reloadDBInternal(force bool) (bool, error) {
	dbPath := filepath.Join(s.dataDir, "conversation_summaries.db")
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	modTime := s.latestDBModTime()
	s.mu.RLock()
	prevMod := s.lastDBMod
	s.mu.RUnlock()
	if !force && !modTime.IsZero() && !modTime.After(prevMod) {
		return false, nil
	}

	dsn := fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(2000)", strings.ReplaceAll(filepath.ToSlash(dbPath), " ", "%20"))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return false, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	defer db.Close()

	rows, err := db.Query(`
		SELECT
			conversation_id,
			COALESCE(title, ''),
			COALESCE(step_count, 0),
			COALESCE(last_modified_time, ''),
			COALESCE(workspace_uris, ''),
			COALESCE(status, ''),
			COALESCE(source, ''),
			COALESCE(project_id, ''),
			COALESCE(agent_name, ''),
			COALESCE(parent_conversation_id, ''),
			COALESCE(nesting_depth, 0)
		FROM conversation_summaries
	`)
	if err != nil {
		return false, fmt.Errorf("query conversation_summaries: %w", err)
	}
	defer rows.Close()

	nextMeta := make(map[string]*model.ConversationMeta)
	for rows.Next() {
		var (
			id, title, lastModStr, wsRaw, status, source, projectID, agentName, parentID string
			stepCount, nestingDepth                                                      int
		)
		if err := rows.Scan(&id, &title, &stepCount, &lastModStr, &wsRaw, &status, &source, &projectID, &agentName, &parentID, &nestingDepth); err != nil {
			return false, fmt.Errorf("scan conversation_summaries: %w", err)
		}
		uris := parseWorkspaceURIs(wsRaw)
		m := &model.ConversationMeta{
			ID:            id,
			Title:         title,
			WorkspaceURIs: uris,
			ProjectName:   deriveProjectName(uris, projectID),
			ProjectID:     projectID,
			Source:        source,
			Surface:       deriveSurface(source),
			Status:        status,
			IsRunning:     status == "CASCADE_RUN_STATUS_RUNNING",
			AgentName:     agentName,
			ParentID:      parentID,
			NestingDepth:  nestingDepth,
			StepCount:     stepCount,
			LastModified:  parseTimestamp(lastModStr),
		}
		nextMeta[id] = m
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("rows conversation_summaries: %w", err)
	}

	s.mu.Lock()
	changed := metaMapChanged(s.meta, nextMeta)
	s.meta = nextMeta
	if !modTime.IsZero() {
		s.lastDBMod = modTime
	}
	s.mu.Unlock()
	return changed, nil
}

func metaMapChanged(oldMap, newMap map[string]*model.ConversationMeta) bool {
	if len(oldMap) != len(newMap) {
		return true
	}
	for id, nm := range newMap {
		om, ok := oldMap[id]
		if !ok {
			return true
		}
		if om.Title != nm.Title ||
			om.Status != nm.Status ||
			om.StepCount != nm.StepCount ||
			!om.LastModified.Equal(nm.LastModified) ||
			om.Surface != nm.Surface ||
			om.ProjectName != nm.ProjectName ||
			om.ParentID != nm.ParentID ||
			om.AgentName != nm.AgentName {
			return true
		}
	}
	return false
}

func (s *Store) syncAllTranscriptsInternal() (bool, error) {
	pattern := filepath.Join(s.dataDir, "brain", "*", ".system_generated", "logs", "transcript.jsonl")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return false, err
	}
	anyChanged := false
	for _, path := range matches {
		convID := convIDFromTranscriptPath(path)
		if convID == "" {
			continue
		}
		changed, err := s.syncSingleTranscript(convID, path)
		if err != nil {
			continue
		}
		if changed {
			anyChanged = true
		}
	}
	return anyChanged, nil
}

func convIDFromTranscriptPath(path string) string {
	// .../brain/<conv-id>/.system_generated/logs/transcript.jsonl
	logsDir := filepath.Dir(path)
	sysDir := filepath.Dir(logsDir)
	convDir := filepath.Dir(sysDir)
	id := filepath.Base(convDir)
	if id == "" || id == "." || id == "brain" {
		return ""
	}
	return id
}

func (s *Store) syncSingleTranscript(convID, path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	size := info.Size()

	s.mu.RLock()
	st, exists := s.convs[convID]
	var prevOffset int64
	if exists {
		prevOffset = st.offset
	}
	s.mu.RUnlock()

	if exists && size == prevOffset {
		return false, nil
	}

	reset := false
	if size < prevOffset {
		prevOffset = 0
		reset = true
	}

	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	if prevOffset > 0 {
		if _, err := f.Seek(prevOffset, io.SeekStart); err != nil {
			return false, err
		}
	}

	reader := bufio.NewReaderSize(f, 64*1024)
	var newSteps []model.StepRecord
	newOffset := prevOffset

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			// Do not advance offset past an incomplete trailing line without '\n'.
			if readErr == io.EOF && line[len(line)-1] != '\n' {
				break
			}
			newOffset += int64(len(line))
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				if rec, keep := parseRawStep(convID, trimmed); keep {
					newSteps = append(newSteps, rec)
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return false, readErr
		}
	}

	if !reset && newOffset == prevOffset {
		return false, nil
	}

	s.mu.Lock()
	st, exists = s.convs[convID]
	if !exists {
		st = &convState{path: path}
		s.convs[convID] = st
	}
	st.path = path
	if reset {
		st.steps = nil
	}
	st.offset = newOffset
	if len(newSteps) > 0 {
		st.steps = append(st.steps, newSteps...)
		recomputeStepDerived(st.steps, s.catalog)
	}
	s.mu.Unlock()
	return true, nil
}

func parseRawStep(convID string, raw []byte) (model.StepRecord, bool) {
	var rs rawStep
	if err := json.Unmarshal(raw, &rs); err != nil {
		return model.StepRecord{}, false
	}

	hasTokens := rs.InputTokens > 0 || rs.CacheReadTokens > 0 || rs.OutputTokens > 0
	hasTools := len(rs.ToolCalls) > 0

	switch rs.Type {
	case "PLANNER_RESPONSE", "CHECKPOINT", "USER_INPUT", "SYSTEM_MESSAGE", "ERROR_MESSAGE":
		// Keep these step types for timeline, compaction, prompt, error, and token tracking.
	default:
		if !hasTokens && !hasTools {
			return model.StepRecord{}, false
		}
	}

	modelName := strings.TrimSpace(rs.Model)
	if modelName == "" {
		switch rs.Type {
		case "PLANNER_RESPONSE":
			modelName = "unknown (legacy)"
		case "CHECKPOINT":
			modelName = "compaction"
		}
	}

	var tools []string
	if len(rs.ToolCalls) > 0 {
		tools = make([]string, 0, len(rs.ToolCalls))
		for _, tc := range rs.ToolCalls {
			name := strings.TrimSpace(tc.Name)
			if name == "" {
				name = "unknown"
			}
			tools = append(tools, name)
		}
	}

	ctxSize := rs.InputTokens + rs.CacheReadTokens
	var hitRate float64
	if ctxSize > 0 {
		hitRate = float64(rs.CacheReadTokens) / float64(ctxSize)
	}

	errMsg := strings.TrimSpace(rs.Error)
	if len(errMsg) > 200 {
		errMsg = errMsg[:197] + "..."
	}

	return model.StepRecord{
		StepIndex:       rs.StepIndex,
		ConvID:          convID,
		Type:            rs.Type,
		CreatedAt:       parseTimestamp(rs.CreatedAt),
		Model:           modelName,
		InputTokens:     rs.InputTokens,
		CacheReadTokens: rs.CacheReadTokens,
		OutputTokens:    rs.OutputTokens,
		ContextSize:     ctxSize,
		CacheHitRate:    hitRate,
		Tools:           tools,
		ErrorMsg:        errMsg,
		Preview:         makePreview(rs.Type, rs.Content),
	}, true
}

func recomputeStepDerived(steps []model.StepRecord, cat *pricing.Catalog) {
	lastModel := ""
	for i := range steps {
		steps[i].NextFreshDelta = 0
		steps[i].BloatCostUSD = 0
		steps[i].Cost = model.CostTotals{}

		if steps[i].Type == "PLANNER_RESPONSE" && steps[i].Model != "" && steps[i].Model != "unknown (legacy)" {
			lastModel = steps[i].Model
		}

		if cat != nil && stepHasTokens(steps[i]) {
			priceModel := steps[i].Model
			if steps[i].Type == "CHECKPOINT" && lastModel != "" {
				priceModel = lastModel
			}
			inUSD, cacheUSD, outUSD, totUSD, savedUSD, priced := cat.Calculate(
				priceModel, steps[i].InputTokens, steps[i].CacheReadTokens, steps[i].OutputTokens,
			)
			if priced {
				steps[i].Cost = model.CostTotals{
					InputUSD:      inUSD,
					CacheReadUSD:  cacheUSD,
					OutputUSD:     outUSD,
					TotalUSD:      totUSD,
					CacheSavedUSD: savedUSD,
				}
			} else {
				steps[i].Cost = model.CostTotals{UnpricedSteps: 1}
			}
		}

		if steps[i].Type != "PLANNER_RESPONSE" || len(steps[i].Tools) == 0 {
			continue
		}
		for j := i + 1; j < len(steps); j++ {
			t := steps[j].Type
			if t == "USER_INPUT" || t == "CHECKPOINT" {
				break
			}
			if t == "PLANNER_RESPONSE" {
				steps[i].NextFreshDelta = steps[j].InputTokens
				if cat != nil && steps[j].InputTokens > 0 {
					if c, ok := cat.InputCost(steps[j].Model, steps[j].InputTokens); ok {
						steps[i].BloatCostUSD = c
					}
				}
				break
			}
		}
	}
}

func parseWorkspaceURIs(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var uris []string
	if err := json.Unmarshal([]byte(raw), &uris); err != nil {
		return nil
	}
	out := make([]string, 0, len(uris))
	for _, u := range uris {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		u = strings.TrimPrefix(u, "file://")
		out = append(out, u)
	}
	return out
}

func deriveProjectName(uris []string, projectID string) string {
	if len(uris) > 0 {
		base := filepath.Base(uris[0])
		if base != "" && base != "." && base != "/" {
			return base
		}
		return uris[0]
	}
	if projectID != "" && projectID != "outside-of-project" {
		return projectID
	}
	return "No Workspace"
}

func deriveSurface(source string) string {
	switch source {
	case "":
		return "Antigravity App"
	case "CORTEX_TRAJECTORY_SOURCE_CLI":
		return "Antigravity CLI"
	default:
		trimmed := strings.TrimPrefix(source, "CORTEX_TRAJECTORY_SOURCE_")
		if trimmed == "" {
			return "Antigravity App"
		}
		return trimmed
	}
}

func parseTimestamp(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func rangeStartTime(rangeStr string, now time.Time) time.Time {
	switch strings.ToLower(strings.TrimSpace(rangeStr)) {
	case "5h":
		return now.Add(-5 * time.Hour)
	case "24h":
		return now.Add(-24 * time.Hour)
	case "7d":
		return now.Add(-7 * 24 * time.Hour)
	case "30d":
		return now.Add(-30 * 24 * time.Hour)
	default:
		return time.Time{}
	}
}

func (s *Store) metaForConvLocked(convID string) model.ConversationMeta {
	if m, ok := s.meta[convID]; ok {
		return *m
	}
	return model.ConversationMeta{
		ID:          convID,
		Title:       "Untitled Conversation",
		ProjectName: "No Workspace",
		Surface:     "Antigravity App",
	}
}

func (s *Store) matchesStepFilter(meta model.ConversationMeta, st model.StepRecord, filter FilterParams, since time.Time) bool {
	if !since.IsZero() && (st.CreatedAt.IsZero() || st.CreatedAt.Before(since)) {
		return false
	}
	if filter.Surface != "" && meta.Surface != filter.Surface {
		return false
	}
	if filter.Project != "" && meta.ProjectName != filter.Project {
		return false
	}
	if filter.Model != "" {
		if st.Model != filter.Model {
			return false
		}
	}
	return true
}

func (s *Store) filterOptionsLocked() model.FilterOptions {
	surfSet := make(map[string]struct{})
	modelSet := make(map[string]struct{})
	projSet := make(map[string]struct{})

	for convID, st := range s.convs {
		meta := s.metaForConvLocked(convID)
		surfSet[meta.Surface] = struct{}{}
		projSet[meta.ProjectName] = struct{}{}
		for _, step := range st.steps {
			if step.Model != "" {
				modelSet[step.Model] = struct{}{}
			}
		}
	}
	for _, m := range s.meta {
		surfSet[m.Surface] = struct{}{}
		projSet[m.ProjectName] = struct{}{}
	}

	return model.FilterOptions{
		Surfaces: sortedKeys(surfSet),
		Models:   sortedKeys(modelSet),
		Projects: sortedKeys(projSet),
	}
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		if k != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func stepHasTokens(st model.StepRecord) bool {
	return st.InputTokens > 0 || st.CacheReadTokens > 0 || st.OutputTokens > 0
}

func stepTokenTotals(st model.StepRecord) model.TokenTotals {
	var t model.TokenTotals
	t.InputTokens = st.InputTokens
	t.CacheReadTokens = st.CacheReadTokens
	t.OutputTokens = st.OutputTokens
	t.Cost = st.Cost
	if stepHasTokens(st) {
		t.Steps = 1
	}
	t.ComputeDerived()
	return t
}

// GetSummary computes rolling windows, filtered breakdowns, time series, top tools, and live snapshot.
func (s *Store) GetSummary(filter FilterParams) model.SummaryResponse {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	if filter.Range == "" {
		filter.Range = "7d"
	}
	since := rangeStartTime(filter.Range, now)
	since5h := now.Add(-5 * time.Hour)
	since24h := now.Add(-24 * time.Hour)
	since7d := now.Add(-7 * 24 * time.Hour)
	since5m := now.Add(-5 * time.Minute)

	var win5h, win24h, win7d, winAll model.TokenTotals
	var filteredTotals model.TokenTotals

	type groupAgg struct {
		tokens model.TokenTotals
		convs  map[string]struct{}
	}
	surfaceMap := make(map[string]*groupAgg)
	modelMap := make(map[string]*groupAgg)
	projectMap := make(map[string]*groupAgg)
	matchedConvs := make(map[string]struct{})

	addGroup := func(m map[string]*groupAgg, key, convID string, st model.TokenTotals) {
		if key == "" {
			return
		}
		g, ok := m[key]
		if !ok {
			g = &groupAgg{convs: make(map[string]struct{})}
			m[key] = g
		}
		g.tokens.Add(st)
		g.convs[convID] = struct{}{}
	}

	bucketsMap := make(map[int64]*model.TimeBucket)
	var minMatchedTime, maxMatchedTime time.Time

	type convToolAgg struct {
		calls     int
		bloat     int64
		bloatCost float64
	}
	type toolAgg struct {
		stat  model.ToolStat
		convs map[string]*convToolAgg
	}
	toolsMap := make(map[string]*toolAgg)

	var tokens5m, fresh5m int64
	var cost5m float64
	var recentEvents []model.LiveEvent

	for convID, cs := range s.convs {
		meta := s.metaForConvLocked(convID)
		for _, step := range cs.steps {
			hasTok := stepHasTokens(step)
			stTok := stepTokenTotals(step)

			// Rolling windows respect metadata filters (Surface/Model/Project) if selected,
			// so users can inspect 5h/24h/7d for a specific surface or model as well as overall.
			metaMatch := (filter.Surface == "" || meta.Surface == filter.Surface) &&
				(filter.Project == "" || meta.ProjectName == filter.Project) &&
				(filter.Model == "" || step.Model == filter.Model)

			if metaMatch && hasTok {
				winAll.Add(stTok)
				if !step.CreatedAt.IsZero() {
					if !step.CreatedAt.Before(since7d) {
						win7d.Add(stTok)
					}
					if !step.CreatedAt.Before(since24h) {
						win24h.Add(stTok)
					}
					if !step.CreatedAt.Before(since5h) {
						win5h.Add(stTok)
					}
				}
			}

			if !step.CreatedAt.IsZero() && !step.CreatedAt.Before(since5m) && hasTok {
				tokens5m += stTok.TotalTokens
				fresh5m += stTok.InputTokens
				cost5m += step.Cost.TotalUSD
			}

			if hasTok || len(step.Tools) > 0 || step.Type == "ERROR_MESSAGE" {
				title := meta.Title
				if title == "" && meta.AgentName != "" {
					title = "Subagent: " + meta.AgentName
				}
				if title == "" {
					title = convID[:min(8, len(convID))]
				}
				recentEvents = append(recentEvents, model.LiveEvent{
					ConvID:          convID,
					ConvTitle:       title,
					Surface:         meta.Surface,
					AgentName:       meta.AgentName,
					StepIndex:       step.StepIndex,
					Type:            step.Type,
					Model:           step.Model,
					Tools:           step.Tools,
					InputTokens:     step.InputTokens,
					CacheReadTokens: step.CacheReadTokens,
					OutputTokens:    step.OutputTokens,
					ContextSize:     step.ContextSize,
					CostUSD:         step.Cost.TotalUSD,
					CreatedAt:       step.CreatedAt,
				})
			}

			if !s.matchesStepFilter(meta, step, filter, since) {
				continue
			}

			if hasTok {
				filteredTotals.Add(stTok)
				matchedConvs[convID] = struct{}{}
				addGroup(surfaceMap, meta.Surface, convID, stTok)
				if step.Model != "" {
					addGroup(modelMap, step.Model, convID, stTok)
				}
				addGroup(projectMap, meta.ProjectName, convID, stTok)

				if !step.CreatedAt.IsZero() {
					if minMatchedTime.IsZero() || step.CreatedAt.Before(minMatchedTime) {
						minMatchedTime = step.CreatedAt
					}
					if maxMatchedTime.IsZero() || step.CreatedAt.After(maxMatchedTime) {
						maxMatchedTime = step.CreatedAt
					}
					bTime, bLabel := bucketForTime(step.CreatedAt.Local(), filter.Range)
					bKey := bTime.Unix()
					b, ok := bucketsMap[bKey]
					if !ok {
						b = &model.TimeBucket{Timestamp: bTime, Label: bLabel}
						bucketsMap[bKey] = b
					}
					b.InputTokens += step.InputTokens
					b.CacheReadTokens += step.CacheReadTokens
					b.OutputTokens += step.OutputTokens
					b.InputUSD += step.Cost.InputUSD
					b.CacheReadUSD += step.Cost.CacheReadUSD
					b.OutputUSD += step.Cost.OutputUSD
					b.TotalUSD += step.Cost.TotalUSD
					b.Steps++
				}
			}

			if len(step.Tools) > 0 {
				matchedConvs[convID] = struct{}{}
				k := int64(len(step.Tools))
				bloatShare := step.NextFreshDelta / k
				rem := step.NextFreshDelta % k
				bloatCostShare := step.BloatCostUSD / float64(k)
				seenInStep := make(map[string]struct{}, len(step.Tools))
				for idx, toolName := range step.Tools {
					ta, ok := toolsMap[toolName]
					if !ok {
						ta = &toolAgg{
							stat:  model.ToolStat{Name: toolName},
							convs: make(map[string]*convToolAgg),
						}
						toolsMap[toolName] = ta
					}
					ta.stat.Calls++
					share := bloatShare
					if int64(idx) < rem {
						share++
					}
					ta.stat.ContextBloat += share
					ta.stat.BloatCostUSD += bloatCostShare
					cta, ok := ta.convs[convID]
					if !ok {
						cta = &convToolAgg{}
						ta.convs[convID] = cta
					}
					cta.calls++
					cta.bloat += share
					cta.bloatCost += bloatCostShare
					if _, dup := seenInStep[toolName]; !dup {
						seenInStep[toolName] = struct{}{}
						ta.stat.Steps++
						ta.stat.InputTokens += step.InputTokens
						ta.stat.CacheReadTokens += step.CacheReadTokens
						ta.stat.OutputTokens += step.OutputTokens
						ta.stat.OutputCostUSD += step.Cost.OutputUSD
					}
				}
			}
		}
	}

	toBreakdowns := func(m map[string]*groupAgg) []model.BreakdownItem {
		out := make([]model.BreakdownItem, 0, len(m))
		for k, g := range m {
			var share float64
			if filteredTotals.TotalTokens > 0 {
				share = float64(g.tokens.TotalTokens) / float64(filteredTotals.TotalTokens)
			}
			out = append(out, model.BreakdownItem{
				Key:           k,
				Label:         k,
				Tokens:        g.tokens,
				Conversations: len(g.convs),
				Share:         share,
			})
		}
		sort.Slice(out, func(i, j int) bool {
			return out[i].Tokens.TotalTokens > out[j].Tokens.TotalTokens
		})
		return out
	}

	timeSeries := make([]model.TimeBucket, 0, len(bucketsMap))
	for _, b := range bucketsMap {
		timeSeries = append(timeSeries, *b)
	}
	sort.Slice(timeSeries, func(i, j int) bool {
		return timeSeries[i].Timestamp.Before(timeSeries[j].Timestamp)
	})

	topTools := make([]model.ToolStat, 0, len(toolsMap))
	for _, ta := range toolsMap {
		if ta.stat.Calls > 0 {
			ta.stat.AvgBloatPerCall = float64(ta.stat.ContextBloat) / float64(ta.stat.Calls)
			ta.stat.AvgBloatCostUSD = ta.stat.BloatCostUSD / float64(ta.stat.Calls)
		}
		refs := make([]model.ToolConvRef, 0, len(ta.convs))
		for cid, cta := range ta.convs {
			cm := s.metaForConvLocked(cid)
			title := cm.Title
			if title == "" {
				title = cid[:min(8, len(cid))]
			}
			refs = append(refs, model.ToolConvRef{
				ID:           cid,
				Title:        title,
				Calls:        cta.calls,
				ContextBloat: cta.bloat,
				BloatCostUSD: cta.bloatCost,
			})
		}
		sort.Slice(refs, func(i, j int) bool {
			if refs[i].Calls != refs[j].Calls {
				return refs[i].Calls > refs[j].Calls
			}
			return refs[i].ContextBloat > refs[j].ContextBloat
		})
		if len(refs) > 5 {
			refs = refs[:5]
		}
		ta.stat.TopConversations = refs
		topTools = append(topTools, ta.stat)
	}
	sort.Slice(topTools, func(i, j int) bool {
		if topTools[i].ContextBloat != topTools[j].ContextBloat {
			return topTools[i].ContextBloat > topTools[j].ContextBloat
		}
		return topTools[i].Calls > topTools[j].Calls
	})

	activeConvs := s.buildConversationSummariesLocked(FilterParams{Range: "all"}, false, "")
	var running []model.ConversationSummary
	for _, c := range activeConvs {
		if c.Meta.IsRunning {
			running = append(running, c)
		}
	}

	sort.Slice(recentEvents, func(i, j int) bool {
		if !recentEvents[i].CreatedAt.Equal(recentEvents[j].CreatedAt) {
			return recentEvents[i].CreatedAt.After(recentEvents[j].CreatedAt)
		}
		return recentEvents[i].StepIndex > recentEvents[j].StepIndex
	})
	if len(recentEvents) > 30 {
		recentEvents = recentEvents[:30]
	}

	limitedTopTools := topTools
	if len(limitedTopTools) > 10 {
		limitedTopTools = limitedTopTools[:10]
	}

	return model.SummaryResponse{
		Version:     s.version,
		GeneratedAt: now,
		Range:       filter.Range,
		RollingWindows: []model.RollingWindow{
			{Key: "5h", Label: "Last 5 Hours", Tokens: win5h},
			{Key: "24h", Label: "Last 24 Hours", Tokens: win24h},
			{Key: "7d", Label: "Last 7 Days", Tokens: win7d},
			{Key: "all", Label: "All Time", Tokens: winAll},
		},
		FilteredTotals: filteredTotals,
		Conversations:  len(matchedConvs),
		ActiveTools:    len(topTools),
		BySurface:      toBreakdowns(surfaceMap),
		ByModel:        toBreakdowns(modelMap),
		ByProject:      toBreakdowns(projectMap),
		TimeSeries:     timeSeries,
		TopTools:       limitedTopTools,
		Live: model.LiveSnapshot{
			ActiveCount:         len(running),
			ActiveConversations: running,
			TokensPerMin5m:      float64(tokens5m) / 5.0,
			FreshPerMin5m:       float64(fresh5m) / 5.0,
			EstCost5m:           cost5m,
			EstCostPerHour5m:    cost5m * 12.0,
			RecentEvents:        recentEvents,
		},
		Options: s.filterOptionsLocked(),
	}
}

func bucketForTime(t time.Time, rangeStr string) (time.Time, string) {
	switch strings.ToLower(strings.TrimSpace(rangeStr)) {
	case "5h":
		minBucket := (t.Minute() / 15) * 15
		bt := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), minBucket, 0, 0, t.Location())
		return bt, bt.Format("15:04")
	case "24h":
		bt := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, t.Location())
		return bt, bt.Format("Jan 2 15:00")
	default:
		bt := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
		return bt, bt.Format("Jan 2")
	}
}

// GetConversations returns filtered conversation summaries with optional subagent rollup.
func (s *Store) GetConversations(filter FilterParams, rollupSubagents bool, query string) model.ConversationsResponse {
	s.mu.RLock()
	defer s.mu.RUnlock()

	list := s.buildConversationSummariesLocked(filter, rollupSubagents, query)
	return model.ConversationsResponse{
		Version:       s.version,
		Conversations: list,
		TotalCount:    len(list),
	}
}

func (s *Store) buildConversationSummariesLocked(filter FilterParams, rollupSubagents bool, query string) []model.ConversationSummary {
	now := time.Now()
	since := rangeStartTime(filter.Range, now)

	// Collect union of all conversation IDs from meta and transcript states.
	allIDs := make(map[string]struct{})
	for id := range s.meta {
		allIDs[id] = struct{}{}
	}
	for id := range s.convs {
		allIDs[id] = struct{}{}
	}

	childrenByParent := make(map[string][]string)
	directMap := make(map[string]*model.ConversationSummary, len(allIDs))
	matchedIDs := make(map[string]bool, len(allIDs))

	for id := range allIDs {
		meta := s.metaForConvLocked(id)
		if meta.ParentID != "" {
			childrenByParent[meta.ParentID] = append(childrenByParent[meta.ParentID], id)
		}

		sum := &model.ConversationSummary{
			Meta: meta,
		}

		modelCounts := make(map[string]int64)
		var csSteps []model.StepRecord
		if cs, ok := s.convs[id]; ok {
			csSteps = cs.steps
		}

		for _, step := range csSteps {
			if !s.matchesStepFilter(meta, step, filter, since) {
				continue
			}
			matchedIDs[id] = true
			if stepHasTokens(step) {
				sum.Direct.Add(stepTokenTotals(step))
				if step.ContextSize > sum.PeakContext {
					sum.PeakContext = step.ContextSize
				}
				if step.Model != "" && step.Model != "compaction" {
					modelCounts[step.Model] += step.InputTokens + step.CacheReadTokens + step.OutputTokens
				}
			}
			if step.Type == "CHECKPOINT" {
				sum.Compactions++
			}
			if step.Type == "ERROR_MESSAGE" {
				sum.Errors++
			}
			sum.ToolCalls += len(step.Tools)
			if !step.CreatedAt.IsZero() {
				if sum.FirstStepAt.IsZero() || step.CreatedAt.Before(sum.FirstStepAt) {
					sum.FirstStepAt = step.CreatedAt
				}
				if sum.LastStepAt.IsZero() || step.CreatedAt.After(sum.LastStepAt) {
					sum.LastStepAt = step.CreatedAt
				}
			}
		}

		// If there are no filters restricting steps and the conversation exists in DB with 0 transcript steps,
		// include it if within time range.
		if !matchedIDs[id] && filter.Model == "" &&
			(filter.Surface == "" || meta.Surface == filter.Surface) &&
			(filter.Project == "" || meta.ProjectName == filter.Project) &&
			(since.IsZero() || (!meta.LastModified.IsZero() && !meta.LastModified.Before(since))) {
			matchedIDs[id] = true
		}

		sum.PrimaryModel = topModelKey(modelCounts)
		if sum.LastStepAt.IsZero() && !meta.LastModified.IsZero() {
			sum.LastStepAt = meta.LastModified
		}
		sum.Rollup = sum.Direct
		directMap[id] = sum
	}

	// Recursive rollup of children into parents.
	var addDescendants func(parentID string, root *model.ConversationSummary, visited map[string]bool)
	addDescendants = func(parentID string, root *model.ConversationSummary, visited map[string]bool) {
		for _, childID := range childrenByParent[parentID] {
			if visited[childID] {
				continue
			}
			visited[childID] = true
			child, ok := directMap[childID]
			if !ok {
				continue
			}
			root.ChildCount++
			root.Rollup.Add(child.Direct)
			if child.PeakContext > root.PeakContext {
				root.PeakContext = child.PeakContext
			}
			root.Compactions += child.Compactions
			root.Errors += child.Errors
			root.ToolCalls += child.ToolCalls
			if !child.LastStepAt.IsZero() && child.LastStepAt.After(root.LastStepAt) {
				root.LastStepAt = child.LastStepAt
			}
			if child.Meta.IsRunning {
				root.Meta.IsRunning = true
			}
			if matchedIDs[childID] {
				matchedIDs[root.Meta.ID] = true
			}
			addDescendants(childID, root, visited)
		}
	}

	for id, sum := range directMap {
		visited := map[string]bool{id: true}
		addDescendants(id, sum, visited)
	}

	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]model.ConversationSummary, 0, len(directMap))
	for id, sum := range directMap {
		if !matchedIDs[id] {
			continue
		}
		if rollupSubagents && sum.Meta.NestingDepth > 0 && sum.Meta.ParentID != "" {
			if _, parentExists := directMap[sum.Meta.ParentID]; parentExists {
				continue
			}
		}
		if sum.Rollup.TotalTokens == 0 && sum.Direct.TotalTokens == 0 && sum.Meta.StepCount == 0 {
			continue
		}
		if q != "" {
			haystack := strings.ToLower(sum.Meta.Title + " " + sum.Meta.ProjectName + " " + sum.Meta.Surface + " " + sum.PrimaryModel + " " + sum.Meta.ID + " " + sum.Meta.AgentName)
			if !strings.Contains(haystack, q) {
				continue
			}
		}
		out = append(out, *sum)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Meta.IsRunning != out[j].Meta.IsRunning {
			return out[i].Meta.IsRunning
		}
		if !out[i].LastStepAt.Equal(out[j].LastStepAt) {
			return out[i].LastStepAt.After(out[j].LastStepAt)
		}
		return out[i].Rollup.TotalTokens > out[j].Rollup.TotalTokens
	})

	return out
}

func topModelKey(counts map[string]int64) string {
	var best string
	var bestVal int64 = -1
	for k, v := range counts {
		if v > bestVal {
			bestVal = v
			best = k
		}
	}
	return best
}

// GetConversationDetail returns deep-dive timeline, subagents, tools, and model stats for one conversation.
func (s *Store) GetConversationDetail(id string) (model.ConversationDetailResponse, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	_, inMeta := s.meta[id]
	cs, inConvs := s.convs[id]
	if !inMeta && !inConvs {
		return model.ConversationDetailResponse{}, false
	}

	allSums := s.buildConversationSummariesLocked(FilterParams{Range: "all"}, false, "")
	sumByID := make(map[string]model.ConversationSummary, len(allSums))
	for _, item := range allSums {
		sumByID[item.Meta.ID] = item
	}

	summary, ok := sumByID[id]
	if !ok {
		summary = model.ConversationSummary{Meta: s.metaForConvLocked(id)}
	}

	var parentMeta *model.ConversationMeta
	if summary.Meta.ParentID != "" {
		pm := s.metaForConvLocked(summary.Meta.ParentID)
		parentMeta = &pm
	}

	var children []model.ConversationSummary
	for _, item := range allSums {
		if item.Meta.ParentID == id {
			children = append(children, item)
		}
	}
	sort.Slice(children, func(i, j int) bool {
		return children[i].Direct.TotalTokens > children[j].Direct.TotalTokens
	})

	var steps []model.StepRecord
	if cs != nil {
		steps = make([]model.StepRecord, len(cs.steps))
		copy(steps, cs.steps)
	}

	toolMap := make(map[string]*model.ToolStat)
	modelMap := make(map[string]*model.TokenTotals)
	var directTotal int64

	for _, step := range steps {
		if stepHasTokens(step) {
			stTok := stepTokenTotals(step)
			directTotal += stTok.TotalTokens
			if step.Model != "" {
				mt, ok := modelMap[step.Model]
				if !ok {
					mt = &model.TokenTotals{}
					modelMap[step.Model] = mt
				}
				mt.Add(stTok)
			}
		}
		if len(step.Tools) > 0 {
			k := int64(len(step.Tools))
			bloatShare := step.NextFreshDelta / k
			rem := step.NextFreshDelta % k
			bloatCostShare := step.BloatCostUSD / float64(k)
			seen := make(map[string]struct{}, len(step.Tools))
			for idx, toolName := range step.Tools {
				ts, ok := toolMap[toolName]
				if !ok {
					ts = &model.ToolStat{Name: toolName}
					toolMap[toolName] = ts
				}
				ts.Calls++
				share := bloatShare
				if int64(idx) < rem {
					share++
				}
				ts.ContextBloat += share
				ts.BloatCostUSD += bloatCostShare
				if _, dup := seen[toolName]; !dup {
					seen[toolName] = struct{}{}
					ts.Steps++
					ts.InputTokens += step.InputTokens
					ts.CacheReadTokens += step.CacheReadTokens
					ts.OutputTokens += step.OutputTokens
					ts.OutputCostUSD += step.Cost.OutputUSD
				}
			}
		}
	}

	tools := make([]model.ToolStat, 0, len(toolMap))
	for _, ts := range toolMap {
		if ts.Calls > 0 {
			ts.AvgBloatPerCall = float64(ts.ContextBloat) / float64(ts.Calls)
			ts.AvgBloatCostUSD = ts.BloatCostUSD / float64(ts.Calls)
		}
		tools = append(tools, *ts)
	}
	sort.Slice(tools, func(i, j int) bool {
		if tools[i].ContextBloat != tools[j].ContextBloat {
			return tools[i].ContextBloat > tools[j].ContextBloat
		}
		return tools[i].Calls > tools[j].Calls
	})

	byModel := make([]model.BreakdownItem, 0, len(modelMap))
	for k, mt := range modelMap {
		var share float64
		if directTotal > 0 {
			share = float64(mt.TotalTokens) / float64(directTotal)
		}
		byModel = append(byModel, model.BreakdownItem{
			Key:           k,
			Label:         k,
			Tokens:        *mt,
			Conversations: 1,
			Share:         share,
		})
	}
	sort.Slice(byModel, func(i, j int) bool {
		return byModel[i].Tokens.TotalTokens > byModel[j].Tokens.TotalTokens
	})

	return model.ConversationDetailResponse{
		Version:  s.version,
		Summary:  summary,
		Parent:   parentMeta,
		Children: children,
		Steps:    steps,
		Tools:    tools,
		ByModel:  byModel,
	}, true
}

// GetTools returns ranked tool usage and context bloat metrics across filtered steps.
func (s *Store) GetTools(filter FilterParams) model.ToolsResponse {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	since := rangeStartTime(filter.Range, now)

	type convToolAgg struct {
		calls     int
		bloat     int64
		bloatCost float64
	}
	type toolAgg struct {
		stat  model.ToolStat
		convs map[string]*convToolAgg
	}
	toolsMap := make(map[string]*toolAgg)

	for convID, cs := range s.convs {
		meta := s.metaForConvLocked(convID)
		for _, step := range cs.steps {
			if len(step.Tools) == 0 {
				continue
			}
			if !s.matchesStepFilter(meta, step, filter, since) {
				continue
			}
			k := int64(len(step.Tools))
			bloatShare := step.NextFreshDelta / k
			rem := step.NextFreshDelta % k
			bloatCostShare := step.BloatCostUSD / float64(k)
			seen := make(map[string]struct{}, len(step.Tools))
			for idx, toolName := range step.Tools {
				ta, ok := toolsMap[toolName]
				if !ok {
					ta = &toolAgg{
						stat:  model.ToolStat{Name: toolName},
						convs: make(map[string]*convToolAgg),
					}
					toolsMap[toolName] = ta
				}
				ta.stat.Calls++
				share := bloatShare
				if int64(idx) < rem {
					share++
				}
				ta.stat.ContextBloat += share
				ta.stat.BloatCostUSD += bloatCostShare
				cta, ok := ta.convs[convID]
				if !ok {
					cta = &convToolAgg{}
					ta.convs[convID] = cta
				}
				cta.calls++
				cta.bloat += share
				cta.bloatCost += bloatCostShare
				if _, dup := seen[toolName]; !dup {
					seen[toolName] = struct{}{}
					ta.stat.Steps++
					ta.stat.InputTokens += step.InputTokens
					ta.stat.CacheReadTokens += step.CacheReadTokens
					ta.stat.OutputTokens += step.OutputTokens
					ta.stat.OutputCostUSD += step.Cost.OutputUSD
				}
			}
		}
	}

	out := make([]model.ToolStat, 0, len(toolsMap))
	for _, ta := range toolsMap {
		if ta.stat.Calls > 0 {
			ta.stat.AvgBloatPerCall = float64(ta.stat.ContextBloat) / float64(ta.stat.Calls)
			ta.stat.AvgBloatCostUSD = ta.stat.BloatCostUSD / float64(ta.stat.Calls)
		}
		refs := make([]model.ToolConvRef, 0, len(ta.convs))
		for cid, cta := range ta.convs {
			cm := s.metaForConvLocked(cid)
			title := cm.Title
			if title == "" {
				title = cid[:min(8, len(cid))]
			}
			refs = append(refs, model.ToolConvRef{
				ID:           cid,
				Title:        title,
				Calls:        cta.calls,
				ContextBloat: cta.bloat,
				BloatCostUSD: cta.bloatCost,
			})
		}
		sort.Slice(refs, func(i, j int) bool {
			if refs[i].ContextBloat != refs[j].ContextBloat {
				return refs[i].ContextBloat > refs[j].ContextBloat
			}
			return refs[i].Calls > refs[j].Calls
		})
		if len(refs) > 5 {
			refs = refs[:5]
		}
		ta.stat.TopConversations = refs
		out = append(out, ta.stat)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ContextBloat != out[j].ContextBloat {
			return out[i].ContextBloat > out[j].ContextBloat
		}
		return out[i].Calls > out[j].Calls
	})

	return model.ToolsResponse{
		Version: s.version,
		Tools:   out,
	}
}

func makePreview(stepType, content string) string {
	switch stepType {
	case "USER_INPUT", "SYSTEM_MESSAGE", "CHECKPOINT":
	default:
		return ""
	}
	s := strings.TrimSpace(content)
	if s == "" {
		return ""
	}
	if stepType == "USER_INPUT" {
		if idx := strings.Index(s, "<USER_REQUEST>"); idx >= 0 {
			s = s[idx+len("<USER_REQUEST>"):]
			if end := strings.Index(s, "</USER_REQUEST>"); end >= 0 {
				s = s[:end]
			}
		}
	} else if stepType == "SYSTEM_MESSAGE" {
		if idx := strings.Index(s, "<SYSTEM_MESSAGE>"); idx >= 0 {
			s = s[idx+len("<SYSTEM_MESSAGE>"):]
			if end := strings.Index(s, "</SYSTEM_MESSAGE>"); end >= 0 {
				s = s[:end]
			}
		}
	}
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) > 110 {
		return string(runes[:107]) + "..."
	}
	return s
}

func truncateUTF8(s string, maxBytes int) (string, bool, int) {
	origLen := len(s)
	if maxBytes <= 0 || origLen <= maxBytes {
		return s, false, origLen
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true, origLen
}

type rawFullToolCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type rawFullStep struct {
	StepIndex       int               `json:"step_index"`
	Type            string            `json:"type"`
	Source          string            `json:"source"`
	Status          string            `json:"status"`
	CreatedAt       string            `json:"created_at"`
	Model           string            `json:"model"`
	InputTokens     int64             `json:"input_tokens"`
	CacheReadTokens int64             `json:"cache_read_tokens"`
	OutputTokens    int64             `json:"output_tokens"`
	Content         string            `json:"content"`
	Thinking        string            `json:"thinking"`
	Error           string            `json:"error"`
	ToolCalls       []rawFullToolCall `json:"tool_calls"`
}

// GetStepDetail lazily reads full prompt, system message, reasoning, tool call args,
// and subsequent GENERIC tool outputs for a single step from transcript_full.jsonl
// (falling back to transcript.jsonl).
func (s *Store) GetStepDetail(convID string, stepIndex int, full bool) (model.StepDetailResponse, bool, error) {
	s.mu.RLock()
	st, ok := s.convs[convID]
	var fallbackPath string
	if ok {
		fallbackPath = st.path
	}
	s.mu.RUnlock()
	if !ok || fallbackPath == "" {
		return model.StepDetailResponse{}, false, nil
	}

	logsDir := filepath.Dir(fallbackPath)
	fullPath := filepath.Join(logsDir, "transcript_full.jsonl")
	chosenPath := fallbackPath
	logFile := filepath.Base(fallbackPath)
	if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
		chosenPath = fullPath
		logFile = "transcript_full.jsonl"
	}

	f, err := os.Open(chosenPath)
	if err != nil {
		return model.StepDetailResponse{}, false, err
	}
	defer f.Close()

	const maxFieldBytes = 200 * 1024
	reader := bufio.NewReaderSize(f, 64*1024)
	var matched *rawFullStep
	var outputs []model.StepOutput

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				var rs rawFullStep
				if err := json.Unmarshal(trimmed, &rs); err == nil {
					if matched == nil {
						if rs.StepIndex == stepIndex {
							copyStep := rs
							matched = &copyStep
							if matched.Type != "PLANNER_RESPONSE" {
								break
							}
						}
					} else {
						if rs.Type == "GENERIC" && len(outputs) < 12 {
							outText := rs.Content
							trunc := false
							orig := len(outText)
							if !full {
								outText, trunc, orig = truncateUTF8(outText, maxFieldBytes)
							}
							outputs = append(outputs, model.StepOutput{
								StepIndex:     rs.StepIndex,
								Type:          rs.Type,
								Content:       outText,
								Truncated:     trunc,
								OriginalBytes: orig,
							})
						} else {
							break
						}
					}
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return model.StepDetailResponse{}, false, readErr
		}
	}

	if matched == nil {
		return model.StepDetailResponse{}, false, nil
	}

	contentText := matched.Content
	contentTrunc := false
	contentBytes := len(contentText)
	if !full {
		contentText, contentTrunc, contentBytes = truncateUTF8(contentText, maxFieldBytes)
	}

	thinkingText := matched.Thinking
	thinkingTrunc := false
	thinkingBytes := len(thinkingText)
	if !full {
		thinkingText, thinkingTrunc, thinkingBytes = truncateUTF8(thinkingText, maxFieldBytes)
	}

	var toolCalls []model.ToolCallDetail
	if len(matched.ToolCalls) > 0 {
		toolCalls = make([]model.ToolCallDetail, 0, len(matched.ToolCalls))
		for _, tc := range matched.ToolCalls {
			toolCalls = append(toolCalls, model.ToolCallDetail{
				Name: tc.Name,
				Args: tc.Args,
			})
		}
	}

	return model.StepDetailResponse{
		ConvID:            convID,
		StepIndex:         matched.StepIndex,
		Type:              matched.Type,
		Source:            matched.Source,
		Status:            matched.Status,
		Model:             matched.Model,
		CreatedAt:         parseTimestamp(matched.CreatedAt),
		InputTokens:       matched.InputTokens,
		CacheReadTokens:   matched.CacheReadTokens,
		OutputTokens:      matched.OutputTokens,
		Content:           contentText,
		ContentTruncated:  contentTrunc,
		ContentBytes:      contentBytes,
		Thinking:          thinkingText,
		ThinkingTruncated: thinkingTrunc,
		ThinkingBytes:     thinkingBytes,
		Error:             matched.Error,
		ToolCalls:         toolCalls,
		ToolOutputs:       outputs,
		LogFile:           logFile,
	}, true, nil
}
