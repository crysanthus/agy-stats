package store

import (
	"database/sql"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func setupTestDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()

	dbPath := filepath.Join(dir, "conversation_summaries.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE conversation_summaries (
			conversation_id text PRIMARY KEY,
			title text NOT NULL DEFAULT "",
			step_count integer NOT NULL DEFAULT 0,
			last_modified_time datetime NOT NULL,
			workspace_uris text NOT NULL,
			status text NOT NULL DEFAULT "",
			source text NOT NULL DEFAULT "",
			project_id text NOT NULL DEFAULT "",
			agent_name text NOT NULL DEFAULT "",
			parent_conversation_id text NOT NULL DEFAULT "",
			nesting_depth integer NOT NULL DEFAULT 0
		);
	`)
	if err != nil {
		t.Fatalf("create table: %v", err)
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.Exec(`
		INSERT INTO conversation_summaries
			(conversation_id, title, step_count, last_modified_time, workspace_uris, status, source, project_id, agent_name, parent_conversation_id, nesting_depth)
		VALUES
			('parent-1', 'Parent Task', 6, ?, '["file:///home/dev/proj-a"]', 'CASCADE_RUN_STATUS_RUNNING', '', 'proj-a-id', '', '', 0),
			('child-1', '', 2, ?, '', 'CASCADE_RUN_STATUS_IDLE', 'CORTEX_TRAJECTORY_SOURCE_CLI', 'outside-of-project', 'research', 'parent-1', 1);
	`, nowStr, nowStr)
	if err != nil {
		t.Fatalf("insert rows: %v", err)
	}
	return dir
}

func writeTranscript(t *testing.T, dataDir, convID, content string) string {
	t.Helper()
	logsDir := filepath.Join(dataDir, "brain", convID, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}
	p := filepath.Join(logsDir, "transcript.jsonl")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	return p
}

func TestIncrementalTailingLargeLinesAndTruncation(t *testing.T) {
	dir := setupTestDataDir(t)
	now := time.Now().UTC()
	ts1 := now.Add(-10 * time.Minute).Format(time.RFC3339)
	ts2 := now.Add(-5 * time.Minute).Format(time.RFC3339)
	ts3 := now.Add(-2 * time.Minute).Format(time.RFC3339)

	// Include a >128KB content field to verify bufio.Reader handles huge lines.
	hugeContent := strings.Repeat("x", 150*1024)
	line1, _ := json.Marshal(map[string]any{
		"step_index": 1,
		"type":       "PLANNER_RESPONSE",
		"created_at": ts1,
		"model":      "gemini-4-neon-high",
		"input_tokens": 1000,
		"cache_read_tokens": 500,
		"output_tokens": 200,
		"content":    hugeContent,
		"tool_calls": []map[string]any{{"name": "run_command"}},
	})
	// Partial trailing line without newline: must NOT be parsed yet.
	partial := `{"step_index":2,"type":"PLANNER_RESPONSE","created_at":"` + ts2 + `","input_tokens":450`

	p := writeTranscript(t, dir, "parent-1", string(line1)+"\n"+partial)

	st, err := New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}

	detail, ok := st.GetConversationDetail("parent-1")
	if !ok {
		t.Fatalf("expected parent-1 detail")
	}
	if len(detail.Steps) != 1 {
		t.Fatalf("expected 1 complete step, got %d", len(detail.Steps))
	}
	if detail.Steps[0].InputTokens != 1000 {
		t.Fatalf("unexpected input tokens: %d", detail.Steps[0].InputTokens)
	}

	// Complete the partial line and append a USER_INPUT + legacy step (empty model).
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open append: %v", err)
	}
	rest := `,"cache_read_tokens":1700,"output_tokens":100,"model":"gemini-4-neon-high"}` + "\n" +
		`{"step_index":3,"type":"USER_INPUT","created_at":"` + ts2 + `"}` + "\n" +
		`{"step_index":4,"type":"PLANNER_RESPONSE","created_at":"` + ts3 + `","input_tokens":300,"cache_read_tokens":2000,"output_tokens":80}` + "\n"
	if _, err := f.WriteString(rest); err != nil {
		t.Fatalf("append: %v", err)
	}
	_ = f.Close()

	changed, err := st.SyncTranscript("parent-1", p)
	if err != nil || !changed {
		t.Fatalf("SyncTranscript changed=%v err=%v", changed, err)
	}

	detail, _ = st.GetConversationDetail("parent-1")
	if len(detail.Steps) != 4 {
		t.Fatalf("expected 4 steps after completing line (including USER_INPUT), got %d", len(detail.Steps))
	}
	// Step 1 invoked run_command and Step 2 had 450 fresh input tokens -> NextFreshDelta == 450.
	if detail.Steps[0].NextFreshDelta != 450 {
		t.Fatalf("expected NextFreshDelta=450, got %d", detail.Steps[0].NextFreshDelta)
	}
	// Step 4 had empty model -> labeled "unknown (legacy)".
	if detail.Steps[3].Model != "unknown (legacy)" {
		t.Fatalf("expected legacy model label, got %q", detail.Steps[3].Model)
	}

	// Verify file truncation resets state cleanly.
	truncLine := `{"step_index":1,"type":"CHECKPOINT","created_at":"` + ts3 + `","input_tokens":10,"cache_read_tokens":90,"output_tokens":20}` + "\n"
	if err := os.WriteFile(p, []byte(truncLine), 0o644); err != nil {
		t.Fatalf("truncate write: %v", err)
	}
	changed, err = st.SyncTranscript("parent-1", p)
	if err != nil || !changed {
		t.Fatalf("SyncTranscript after truncate changed=%v err=%v", changed, err)
	}
	detail, _ = st.GetConversationDetail("parent-1")
	if len(detail.Steps) != 1 || detail.Steps[0].Model != "compaction" {
		t.Fatalf("expected 1 compaction step after truncation, got %+v", detail.Steps)
	}
}

func TestNextFreshDeltaResetsAcrossUserInputAndSubagentRollup(t *testing.T) {
	dir := setupTestDataDir(t)
	now := time.Now().UTC()
	ts := now.Add(-3 * time.Minute).Format(time.RFC3339)

	parentContent := strings.Join([]string{
		`{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"` + ts + `","model":"gemini-4-neon-high","input_tokens":500,"cache_read_tokens":0,"output_tokens":50,"tool_calls":[{"name":"read_file"},{"name":"edit_file"}]}`,
		`{"step_index":2,"type":"USER_INPUT","created_at":"` + ts + `"}`,
		`{"step_index":3,"type":"PLANNER_RESPONSE","created_at":"` + ts + `","model":"gemini-4-neon-high","input_tokens":900,"cache_read_tokens":500,"output_tokens":40}`,
	}, "\n") + "\n"

	childContent := `{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"` + ts + `","model":"gemini-4-hydrogen-high","input_tokens":200,"cache_read_tokens":100,"output_tokens":30}` + "\n"

	writeTranscript(t, dir, "parent-1", parentContent)
	writeTranscript(t, dir, "child-1", childContent)

	st, err := New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}

	detail, ok := st.GetConversationDetail("parent-1")
	if !ok {
		t.Fatalf("missing parent-1")
	}
	// USER_INPUT intervened between step 1 and step 3, so NextFreshDelta must remain 0.
	if detail.Steps[0].NextFreshDelta != 0 {
		t.Fatalf("expected NextFreshDelta=0 across USER_INPUT, got %d", detail.Steps[0].NextFreshDelta)
	}

	// Direct total = (500+0+50) + (900+500+40) = 1990
	if detail.Summary.Direct.TotalTokens != 1990 {
		t.Fatalf("expected Direct.TotalTokens=1990, got %d", detail.Summary.Direct.TotalTokens)
	}
	// Rollup total = 1990 + (200+100+30) = 2320
	if detail.Summary.Rollup.TotalTokens != 2320 {
		t.Fatalf("expected Rollup.TotalTokens=2320, got %d", detail.Summary.Rollup.TotalTokens)
	}
	if detail.Summary.ChildCount != 1 {
		t.Fatalf("expected ChildCount=1, got %d", detail.Summary.ChildCount)
	}

	convs := st.GetConversations(FilterParams{Range: "all"}, true, "")
	if len(convs.Conversations) != 1 || convs.Conversations[0].Meta.ID != "parent-1" {
		t.Fatalf("expected 1 rolled-up top-level conversation, got %+v", convs.Conversations)
	}
}

func TestGetStepDetailOnDemand(t *testing.T) {
	dir := setupTestDataDir(t)
	now := time.Now().UTC()
	ts := now.Add(-2 * time.Minute).Format(time.RFC3339)

	compactLines := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","created_at":"` + ts + `","content":"<USER_REQUEST>\nshort\n</USER_REQUEST>"}`,
		`{"step_index":1,"type":"SYSTEM_MESSAGE","source":"SYSTEM","created_at":"` + ts + `","content":"<SYSTEM_MESSAGE>\ntruncated sys\n</SYSTEM_MESSAGE>","truncated_fields":["content"]}`,
		`{"step_index":2,"type":"PLANNER_RESPONSE","source":"MODEL","created_at":"` + ts + `","model":"gemini-4-neon-high","input_tokens":400,"cache_read_tokens":100,"output_tokens":50,"thinking":"short thought","tool_calls":[{"name":"read_file","args":{"Path":"/tmp/a.txt"}}]}`,
		`{"step_index":3,"type":"GENERIC","source":"MODEL","created_at":"` + ts + `","content":"file contents here"}`,
	}, "\n") + "\n"

	writeTranscript(t, dir, "parent-1", compactLines)

	// Write transcript_full.jsonl with a >220 KB system message and untruncated thinking.
	hugeSys := "<SYSTEM_MESSAGE>\n" + strings.Repeat("S", 220*1024) + "\n</SYSTEM_MESSAGE>"
	fullUser, _ := json.Marshal(map[string]any{
		"step_index": 0, "type": "USER_INPUT", "source": "USER_EXPLICIT", "created_at": ts,
		"content": "<USER_REQUEST>\nInspect my prompts cleanly\n</USER_REQUEST>",
	})
	fullSys, _ := json.Marshal(map[string]any{
		"step_index": 1, "type": "SYSTEM_MESSAGE", "source": "SYSTEM", "created_at": ts,
		"content": hugeSys,
	})
	fullPlan, _ := json.Marshal(map[string]any{
		"step_index": 2, "type": "PLANNER_RESPONSE", "source": "MODEL", "created_at": ts,
		"model": "gemini-4-neon-high", "input_tokens": 400, "cache_read_tokens": 100, "output_tokens": 50,
		"thinking": "Full reasoning trace from transcript_full",
		"tool_calls": []map[string]any{{"name": "read_file", "args": map[string]string{"Path": "/tmp/a.txt"}}},
	})
	fullGen, _ := json.Marshal(map[string]any{
		"step_index": 3, "type": "GENERIC", "source": "MODEL", "created_at": ts,
		"content": "Full GENERIC output from transcript_full",
	})
	fullPath := filepath.Join(dir, "brain", "parent-1", ".system_generated", "logs", "transcript_full.jsonl")
	if err := os.WriteFile(fullPath, []byte(string(fullUser)+"\n"+string(fullSys)+"\n"+string(fullPlan)+"\n"+string(fullGen)+"\n"), 0o644); err != nil {
		t.Fatalf("write transcript_full.jsonl: %v", err)
	}

	st, err := New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}

	detail, ok := st.GetConversationDetail("parent-1")
	if !ok {
		t.Fatalf("expected parent-1 detail")
	}
	if len(detail.Steps) != 3 {
		t.Fatalf("expected 3 timeline steps (USER_INPUT, SYSTEM_MESSAGE, PLANNER_RESPONSE), got %d", len(detail.Steps))
	}
	if detail.Steps[1].Type != "SYSTEM_MESSAGE" || detail.Steps[1].Preview == "" {
		t.Fatalf("expected SYSTEM_MESSAGE with non-empty preview, got %+v", detail.Steps[1])
	}

	// Verify truncated read (full=false) on >200KB SYSTEM_MESSAGE
	sysStep, found, err := st.GetStepDetail("parent-1", 1, false)
	if err != nil || !found {
		t.Fatalf("GetStepDetail sys found=%v err=%v", found, err)
	}
	if sysStep.LogFile != "transcript_full.jsonl" || !sysStep.ContentTruncated || len(sysStep.Content) != 200*1024 {
		t.Fatalf("unexpected truncated sys step: log=%s trunc=%v len=%d", sysStep.LogFile, sysStep.ContentTruncated, len(sysStep.Content))
	}

	// Verify untruncated read (full=true)
	sysFull, found, err := st.GetStepDetail("parent-1", 1, true)
	if err != nil || !found || sysFull.ContentTruncated || len(sysFull.Content) != len(hugeSys) {
		t.Fatalf("unexpected full sys step: found=%v err=%v trunc=%v len=%d", found, err, sysFull.ContentTruncated, len(sysFull.Content))
	}

	// Verify PLANNER_RESPONSE pulls thinking, tool_calls args, and immediately following GENERIC output
	planStep, found, err := st.GetStepDetail("parent-1", 2, false)
	if err != nil || !found {
		t.Fatalf("GetStepDetail plan found=%v err=%v", found, err)
	}
	if planStep.Thinking != "Full reasoning trace from transcript_full" {
		t.Fatalf("unexpected thinking: %q", planStep.Thinking)
	}
	if len(planStep.ToolCalls) != 1 || planStep.ToolCalls[0].Name != "read_file" || !strings.Contains(string(planStep.ToolCalls[0].Args), "/tmp/a.txt") {
		t.Fatalf("unexpected toolCalls: %+v", planStep.ToolCalls)
	}
	if len(planStep.ToolOutputs) != 1 || planStep.ToolOutputs[0].Content != "Full GENERIC output from transcript_full" {
		t.Fatalf("unexpected toolOutputs: %+v", planStep.ToolOutputs)
	}

	// Path traversal / unknown ID must return found=false without touching disk
	if _, found, err := st.GetStepDetail("../../etc", 0, false); err != nil || found {
		t.Fatalf("expected traversal convID rejected, found=%v err=%v", found, err)
	}
}

func TestCostCalculationsAndRollup(t *testing.T) {
	dir := setupTestDataDir(t)
	now := time.Now().UTC()
	ts := now.Add(-2 * time.Minute).Format(time.RFC3339)

	// Parent:
	// Step 1: gemini-4-neon-high ($3/1M in, $0.15/1M cache, $15/1M out), calls read_file
	//   1,000,000 in ($3.00) + 0 cache + 100,000 out ($1.50) = $4.50
	// Step 2: gemini-4-neon-high, 500,000 in ($1.50 bloat cost for step 1!) + 1,000,000 cache ($0.15, saved $2.85) + 0 out = $1.65
	// Step 3: CHECKPOINT (inherits gemini-4-neon-high), 100,000 in ($0.30) + 1,000,000 cache ($0.15, saved $2.85) + 100,000 out ($1.50) = $1.95
	// Step 4: unknown (legacy), 1000 in + 1000 cache + 100 out -> unpriced (UnpricedSteps=1)
	parentContent := strings.Join([]string{
		`{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"` + ts + `","model":"gemini-4-neon-high","input_tokens":1000000,"cache_read_tokens":0,"output_tokens":100000,"tool_calls":[{"name":"read_file"}]}`,
		`{"step_index":2,"type":"PLANNER_RESPONSE","created_at":"` + ts + `","model":"gemini-4-neon-high","input_tokens":500000,"cache_read_tokens":1000000,"output_tokens":0}`,
		`{"step_index":3,"type":"CHECKPOINT","created_at":"` + ts + `","input_tokens":100000,"cache_read_tokens":1000000,"output_tokens":100000}`,
		`{"step_index":4,"type":"PLANNER_RESPONSE","created_at":"` + ts + `","input_tokens":1000,"cache_read_tokens":1000,"output_tokens":100}`,
	}, "\n") + "\n"

	// Child: gemini-4-hydrogen-high ($1.50/1M in, $0.075/1M cache, $7.50/1M out)
	//   1,000,000 in ($1.50) + 0 cache + 100,000 out ($0.75) = $2.25
	childContent := `{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"` + ts + `","model":"gemini-4-hydrogen-high","input_tokens":1000000,"cache_read_tokens":0,"output_tokens":100000}` + "\n"

	writeTranscript(t, dir, "parent-1", parentContent)
	writeTranscript(t, dir, "child-1", childContent)

	st, err := New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}

	detail, ok := st.GetConversationDetail("parent-1")
	if !ok {
		t.Fatalf("missing parent-1")
	}

	// Direct total = $4.50 + $1.65 + $1.95 = $8.10; CacheSaved = $2.85 + $2.85 = $5.70; UnpricedSteps = 1
	if math.Abs(detail.Summary.Direct.Cost.TotalUSD-8.10) > 1e-6 {
		t.Fatalf("Direct.Cost.TotalUSD = %v, want 8.10", detail.Summary.Direct.Cost.TotalUSD)
	}
	if math.Abs(detail.Summary.Direct.Cost.CacheSavedUSD-5.70) > 1e-6 {
		t.Fatalf("Direct.Cost.CacheSavedUSD = %v, want 5.70", detail.Summary.Direct.Cost.CacheSavedUSD)
	}
	if detail.Summary.Direct.Cost.UnpricedSteps != 1 {
		t.Fatalf("Direct.Cost.UnpricedSteps = %d, want 1", detail.Summary.Direct.Cost.UnpricedSteps)
	}

	// Rollup total = $8.10 + $2.25 = $10.35
	if math.Abs(detail.Summary.Rollup.Cost.TotalUSD-10.35) > 1e-6 {
		t.Fatalf("Rollup.Cost.TotalUSD = %v, want 10.35", detail.Summary.Rollup.Cost.TotalUSD)
	}

	// Tool BloatCostUSD for read_file = $1.50 (step 2 input cost)
	tools := st.GetTools(FilterParams{Range: "all"})
	if len(tools.Tools) != 1 || tools.Tools[0].Name != "read_file" {
		t.Fatalf("unexpected tools: %+v", tools.Tools)
	}
	if math.Abs(tools.Tools[0].BloatCostUSD-1.50) > 1e-6 {
		t.Fatalf("read_file BloatCostUSD = %v, want 1.50", tools.Tools[0].BloatCostUSD)
	}
}
