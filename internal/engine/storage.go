package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"goosecicd/internal/runner"
)

// Storage housekeeping: retention of artifacts on the server, and cache / workspace / Docker
// cleanup on agents. The built-in agent is cleaned in-process; remote agents get the policy and
// any manual clean request in their heartbeat reply and report back usage and results.

// Housekeeping settings keys and defaults.
const (
	SettingArtifactDays  = "retention.artifact_days" // delete artifacts older than N days (0: keep with run)
	SettingArtifactsGB   = "retention.artifacts_gb"  // total artifact size cap (0: none)
	SettingCacheDays     = "cache.max_age_days"      // delete job caches unused for N days (0: never)
	SettingCacheGB       = "cache.max_gb"            // per-agent job cache cap (0: none)
	SettingDockerDays    = "docker.image_days"       // deferred removal of built images/layers (0: never)
	defaultCacheDays     = 14
	defaultDockerDays    = 7
	builtinReportMaxAge  = time.Minute
	janitorFirstPassWait = 5 * time.Minute
)

// StorageSettingKeys lists the housekeeping settings (all non-negative numbers).
var StorageSettingKeys = []string{SettingArtifactDays, SettingArtifactsGB, SettingCacheDays, SettingCacheGB, SettingDockerDays}

// agentStorage is what the server knows about one agent's disk.
type agentStorage struct {
	Report    *runner.StorageReport `json:"report"`
	Pending   *runner.CleanOptions  `json:"pending,omitempty"` // manual clean waiting for the agent
	PendingAt *time.Time            `json:"pending_at,omitempty"`
	Running   bool                  `json:"running"` // manual clean in progress (built-in agent)
	LastClean *runner.CleanResult   `json:"last_clean,omitempty"`
	LastAuto  *runner.CleanResult   `json:"last_auto,omitempty"`
}

type storageState struct {
	mu        sync.Mutex
	agents    map[int64]*agentStorage
	builtin   *runner.Runner
	builtinID int64
}

func (s *storageState) get(id int64) *agentStorage {
	if s.agents == nil {
		s.agents = map[int64]*agentStorage{}
	}
	a := s.agents[id]
	if a == nil {
		a = &agentStorage{}
		s.agents[id] = a
	}
	return a
}

func (e *Engine) setBuiltinRunner(id int64, r *runner.Runner) {
	e.stor.mu.Lock()
	e.stor.builtin, e.stor.builtinID = r, id
	e.stor.mu.Unlock()
}

func (e *Engine) settingFloat(ctx context.Context, key string, def float64) float64 {
	v := strings.TrimSpace(e.Store.Setting(ctx, key))
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 {
		return def
	}
	return f
}

// Policy returns the agent housekeeping policy from settings.
func (e *Engine) Policy(ctx context.Context) runner.Policy {
	return runner.Policy{
		CacheMaxAgeDays: int(e.settingFloat(ctx, SettingCacheDays, defaultCacheDays)),
		CacheMaxGB:      e.settingFloat(ctx, SettingCacheGB, 0),
		DockerImageDays: int(e.settingFloat(ctx, SettingDockerDays, defaultDockerDays)),
	}
}

// housekeep is the hourly storage pass run by the janitor.
func (e *Engine) housekeep(ctx context.Context) {
	days := e.settingFloat(ctx, SettingArtifactDays, 0)
	gb := e.settingFloat(ctx, SettingArtifactsGB, 0)
	if days > 0 || gb > 0 {
		var before time.Time
		if days > 0 {
			before = time.Now().Add(-time.Duration(days * float64(24*time.Hour)))
		}
		if n, freed, err := e.pruneArtifacts(ctx, before, int64(gb*(1<<30))); err != nil {
			e.Log.Warn("prune artifacts", "err", err)
		} else if n > 0 {
			e.Log.Info("pruned artifacts", "files", n, "bytes", freed)
		}
	}
	e.stor.mu.Lock()
	r, id := e.stor.builtin, e.stor.builtinID
	e.stor.mu.Unlock()
	if r == nil {
		return
	}
	res := r.Housekeep(ctx, e.Policy(ctx))
	rep := r.Storage(ctx)
	e.stor.mu.Lock()
	st := e.stor.get(id)
	st.LastAuto, st.Report = &res, &rep
	e.stor.mu.Unlock()
	if res.FreedBytes > 0 || len(res.Errors) > 0 {
		e.Log.Info("built-in agent housekeeping", "freed", res.FreedBytes, "details", strings.Join(res.Details, "; "), "errors", len(res.Errors))
	}
}

// pruneArtifacts deletes artifact rows and files; returns files removed and bytes freed.
func (e *Engine) pruneArtifacts(ctx context.Context, before time.Time, capBytes int64) (int, int64, error) {
	del, err := e.Store.PruneArtifacts(ctx, before, capBytes)
	if err != nil {
		return 0, 0, err
	}
	var freed int64
	runs := map[int64]bool{}
	for _, a := range del {
		p := filepath.Join(e.ArtifactDir(a.RunID), fmt.Sprint(a.JobID), filepath.FromSlash(a.Path))
		if err := os.Remove(p); err == nil || os.IsNotExist(err) {
			freed += a.Size
		}
		runs[a.RunID] = true
	}
	for id := range runs {
		removeEmptyDirs(e.ArtifactDir(id))
	}
	return len(del), freed, nil
}

// removeEmptyDirs deletes empty directories under (and including) root, deepest first.
func removeEmptyDirs(root string) {
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, d := range dirs {
		_ = os.Remove(d) // fails unless empty
	}
}

// ---- remote agents (heartbeat) ----

// AgentHeartbeatIn is the optional body of an agent heartbeat.
type AgentHeartbeatIn struct {
	Storage   *runner.StorageReport `json:"storage,omitempty"`
	Clean     *runner.CleanResult   `json:"clean,omitempty"`     // result of the last manual clean
	Housekeep *runner.CleanResult   `json:"housekeep,omitempty"` // result of the last automatic pass
}

// AgentHeartbeatOut is the housekeeping part of the heartbeat reply.
type AgentHeartbeatOut struct {
	Housekeeping runner.Policy        `json:"housekeeping"`
	Clean        *runner.CleanOptions `json:"clean,omitempty"`
}

// AgentStorageHeartbeat records an agent's report and returns its policy and pending clean.
func (e *Engine) AgentStorageHeartbeat(ctx context.Context, agentID int64, in AgentHeartbeatIn) AgentHeartbeatOut {
	out := AgentHeartbeatOut{Housekeeping: e.Policy(ctx)}
	e.stor.mu.Lock()
	defer e.stor.mu.Unlock()
	st := e.stor.get(agentID)
	if in.Storage != nil {
		st.Report = in.Storage
	}
	if in.Housekeep != nil {
		st.LastAuto = in.Housekeep
	}
	if in.Clean != nil {
		if st.Pending != nil && in.Clean.ID == st.Pending.ID {
			st.Pending, st.PendingAt = nil, nil
		}
		if st.LastClean == nil || st.LastClean.ID != in.Clean.ID {
			e.Log.Info("agent clean finished", "agent", agentID, "freed", in.Clean.FreedBytes)
		}
		st.LastClean = in.Clean
	}
	out.Clean = st.Pending
	return out
}

// ---- manual clean ----

// CleanRequest is an admin "Clean now" request.
type CleanRequest struct {
	Artifacts              bool                `json:"artifacts"`
	ArtifactsOlderThanDays int                 `json:"artifacts_older_than_days"` // 0: all artifacts of finished runs
	Agent                  runner.CleanOptions `json:"agent"`
	AgentIDs               []int64             `json:"agent_ids"` // empty: every agent
}

// CleanResponse reports what was done immediately and which agents were asked.
type CleanResponse struct {
	ArtifactsRemoved int      `json:"artifacts_removed"`
	ArtifactsFreed   int64    `json:"artifacts_freed"`
	Agents           []string `json:"agents"` // agents asked to clean
}

// CleanStorage deletes artifacts now and starts (built-in) or queues (remote) agent cleans.
func (e *Engine) CleanStorage(ctx context.Context, req CleanRequest) (*CleanResponse, error) {
	out := &CleanResponse{Agents: []string{}}
	if req.Artifacts {
		before := time.Now().Add(time.Minute) // everything finished so far
		if req.ArtifactsOlderThanDays > 0 {
			before = time.Now().Add(-time.Duration(req.ArtifactsOlderThanDays) * 24 * time.Hour)
		}
		n, freed, err := e.pruneArtifacts(ctx, before, 0)
		if err != nil {
			return nil, err
		}
		out.ArtifactsRemoved, out.ArtifactsFreed = n, freed
	}
	if !req.Agent.Any() {
		return out, nil
	}
	agents, err := e.Store.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	want := map[int64]bool{}
	for _, id := range req.AgentIDs {
		want[id] = true
	}
	e.stor.mu.Lock()
	defer e.stor.mu.Unlock()
	for _, a := range agents {
		if len(want) > 0 && !want[a.ID] {
			continue
		}
		opts := req.Agent
		opts.ID = newCleanID()
		st := e.stor.get(a.ID)
		if a.Builtin {
			r := e.stor.builtin
			if r == nil || a.ID != e.stor.builtinID {
				continue // a built-in agent of another server process
			}
			if st.Running {
				out.Agents = append(out.Agents, a.Name)
				continue
			}
			st.Running = true
			id := a.ID
			go func() {
				bg := context.WithoutCancel(ctx)
				res := r.Clean(bg, opts)
				rep := r.Storage(bg)
				e.stor.mu.Lock()
				st := e.stor.get(id)
				st.Running, st.LastClean, st.Report = false, &res, &rep
				e.stor.mu.Unlock()
				e.Log.Info("built-in agent clean finished", "freed", res.FreedBytes)
			}()
		} else {
			now := time.Now()
			st.Pending, st.PendingAt = &opts, &now
		}
		out.Agents = append(out.Agents, a.Name)
	}
	return out, nil
}

func newCleanID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- overview ----

// StorageOverview is the admin storage page.
type StorageOverview struct {
	Server struct {
		DataDir        string `json:"data_dir"`
		ArtifactsBytes int64  `json:"artifacts_bytes"`
		ArtifactsCount int    `json:"artifacts_count"`
		LogsBytes      int64  `json:"logs_bytes"`
		DatabaseBytes  int64  `json:"database_bytes"`
		DiskFreeBytes  int64  `json:"disk_free_bytes"`
		DiskTotalBytes int64  `json:"disk_total_bytes"`
	} `json:"server"`
	Policy   runner.Policy  `json:"policy"`
	Settings map[string]any `json:"settings"`
	Agents   []AgentStorage `json:"agents"`
}

// AgentStorage is one agent's row in the overview.
type AgentStorage struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Builtin bool   `json:"builtin"`
	Online  bool   `json:"online"`
	agentStorage
}

// Storage builds the overview (refreshing the built-in agent's report when stale).
func (e *Engine) Storage(ctx context.Context) (*StorageOverview, error) {
	o := &StorageOverview{Policy: e.Policy(ctx), Settings: map[string]any{}}
	o.Server.DataDir = e.DataDir
	o.Server.ArtifactsCount, o.Server.ArtifactsBytes, _ = e.Store.ArtifactUsage(ctx)
	o.Server.LogsBytes = runner.DirSize(filepath.Join(e.DataDir, "logs"))
	for _, f := range []string{"goose.db", "goose.db-wal", "goose.db-shm"} {
		if st, err := os.Stat(filepath.Join(e.DataDir, f)); err == nil {
			o.Server.DatabaseBytes += st.Size()
		}
	}
	o.Server.DiskFreeBytes, o.Server.DiskTotalBytes = runner.DiskSpace(e.DataDir)
	for _, k := range StorageSettingKeys {
		o.Settings[k] = e.Store.Setting(ctx, k)
	}

	e.stor.mu.Lock()
	r, bid := e.stor.builtin, e.stor.builtinID
	var stale bool
	if r != nil {
		st := e.stor.get(bid)
		stale = !st.Running && (st.Report == nil || time.Since(st.Report.At) > builtinReportMaxAge)
	}
	e.stor.mu.Unlock()
	if stale {
		rep := r.Storage(ctx)
		e.stor.mu.Lock()
		e.stor.get(bid).Report = &rep
		e.stor.mu.Unlock()
	}

	agents, err := e.Store.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	e.stor.mu.Lock()
	defer e.stor.mu.Unlock()
	for _, a := range agents {
		row := AgentStorage{ID: a.ID, Name: a.Name, Builtin: a.Builtin, Online: a.Online || (a.Builtin && a.ID == bid)}
		if st := e.stor.agents[a.ID]; st != nil {
			row.agentStorage = *st
		}
		o.Agents = append(o.Agents, row)
	}
	return o, nil
}
