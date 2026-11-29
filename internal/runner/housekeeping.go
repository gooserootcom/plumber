package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Disk housekeeping for an agent's work directory and Docker host.
//
// Automatic housekeeping (Housekeep) runs hourly with the server's policy:
//   - job caches (work/cache/<pipeline>/*.tgz) not used for CacheMaxAgeDays are deleted, then the
//     least recently used ones until the agent's caches fit in CacheMaxGB;
//   - workspaces left behind by a crash (work/jobs/<id> of jobs not running here) are deleted;
//   - Docker: images built by docker-build, dangling layers and build cache older than
//     DockerImageDays are removed (deferred removal, so later jobs can still use a fresh image),
//     plus stopped Plumber job/service containers.
//
// Clean performs the same work on demand, with no age limits, for the admin "Clean now" action.

// DockerImageLabel marks images built by the docker-build plugin, so deferred removal only
// touches images Plumber created.
const DockerImageLabel = "goosecicd=image"

// Policy is the server's housekeeping policy. Zero values disable the matching rule.
type Policy struct {
	CacheMaxAgeDays int     `json:"cache_max_age_days"`
	CacheMaxGB      float64 `json:"cache_max_gb"`
	DockerImageDays int     `json:"docker_image_days"`
}

// CleanOptions selects what a manual clean removes.
type CleanOptions struct {
	ID         string `json:"id,omitempty"` // request id, echoed in the result
	Caches     bool   `json:"caches"`       // job caches (cache: in goose.yml)
	ToolCaches bool   `json:"tool_caches"`  // Sonar/Trivy scanner caches
	Workspaces bool   `json:"workspaces"`   // leftover workspaces of jobs not running
	Docker     bool   `json:"docker"`       // Plumber-built images, dangling layers, build cache, stopped containers
	DockerAll  bool   `json:"docker_all"`   // also every unused image (pulled tool/job images are re-pulled)
}

// Any reports whether the options select anything.
func (o CleanOptions) Any() bool {
	return o.Caches || o.ToolCaches || o.Workspaces || o.Docker || o.DockerAll
}

// CleanResult describes one housekeeping or clean pass.
type CleanResult struct {
	ID         string    `json:"id,omitempty"`
	Manual     bool      `json:"manual"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	FreedBytes int64     `json:"freed_bytes"`
	Removed    int       `json:"removed"` // files/directories removed (Docker objects are counted in Details)
	Details    []string  `json:"details"`
	Errors     []string  `json:"errors,omitempty"`
}

// DockerUsage is one row of `docker system df`.
type DockerUsage struct {
	Type        string `json:"type"`
	Count       string `json:"count"`
	Size        string `json:"size"`
	Reclaimable string `json:"reclaimable"`
}

// StorageReport summarises what an agent keeps on disk.
type StorageReport struct {
	At              time.Time     `json:"at"`
	WorkDir         string        `json:"work_dir"`
	CacheBytes      int64         `json:"cache_bytes"`
	CacheFiles      int           `json:"cache_files"`
	ToolCacheBytes  int64         `json:"tool_cache_bytes"`
	WorkspaceBytes  int64         `json:"workspace_bytes"`
	Workspaces      int           `json:"workspaces"`
	DiskFreeBytes   int64         `json:"disk_free_bytes"`
	DiskTotalBytes  int64         `json:"disk_total_bytes"`
	DockerAvailable bool          `json:"docker_available"`
	Docker          []DockerUsage `json:"docker,omitempty"`
}

// housekeeper serialises cleanup passes and tracks running jobs (zero value ready).
type housekeeper struct {
	mu     sync.Mutex // one pass at a time
	jobsMu sync.Mutex
	active map[int64]bool
}

func (r *Runner) jobStarted(id int64) {
	r.hk.jobsMu.Lock()
	if r.hk.active == nil {
		r.hk.active = map[int64]bool{}
	}
	r.hk.active[id] = true
	r.hk.jobsMu.Unlock()
}

func (r *Runner) jobDone(id int64) {
	r.hk.jobsMu.Lock()
	delete(r.hk.active, id)
	r.hk.jobsMu.Unlock()
}

func (r *Runner) isActive(id int64) bool {
	r.hk.jobsMu.Lock()
	defer r.hk.jobsMu.Unlock()
	return r.hk.active[id]
}

// staleWorkspaceAge is how old an orphaned workspace must be before automatic cleanup removes it.
const staleWorkspaceAge = 6 * time.Hour

// Housekeep applies the automatic policy.
func (r *Runner) Housekeep(ctx context.Context, p Policy) CleanResult {
	r.hk.mu.Lock()
	defer r.hk.mu.Unlock()
	res := CleanResult{StartedAt: time.Now()}
	r.pruneCaches(&res, time.Duration(p.CacheMaxAgeDays)*24*time.Hour, int64(p.CacheMaxGB*(1<<30)))
	r.pruneWorkspaces(&res, staleWorkspaceAge)
	if p.DockerImageDays > 0 && dockerReady() {
		r.pruneDocker(ctx, &res, time.Duration(p.DockerImageDays)*24*time.Hour, false)
	}
	res.FinishedAt = time.Now()
	return res
}

// Clean removes what the options select, regardless of age.
func (r *Runner) Clean(ctx context.Context, o CleanOptions) CleanResult {
	r.hk.mu.Lock()
	defer r.hk.mu.Unlock()
	res := CleanResult{ID: o.ID, Manual: true, StartedAt: time.Now()}
	if o.Caches {
		r.clearCaches(&res)
	}
	if o.ToolCaches {
		for _, t := range toolCaches {
			r.removeTree(&res, filepath.Join(r.WorkDir, "cache", t), t+" cache")
		}
	}
	if o.Workspaces {
		r.pruneWorkspaces(&res, 0)
	}
	if o.Docker || o.DockerAll {
		if dockerReady() {
			r.pruneDocker(ctx, &res, 0, o.DockerAll)
		} else {
			res.Details = append(res.Details, "Docker is not available on this agent")
		}
	}
	res.FinishedAt = time.Now()
	return res
}

var toolCaches = []string{"sonar", "trivy"}

func isToolCache(name string) bool {
	for _, t := range toolCaches {
		if name == t {
			return true
		}
	}
	return false
}

type cacheFile struct {
	path string
	size int64
	used time.Time
}

// jobCaches lists cache tarballs (tool caches excluded), least recently used first.
func (r *Runner) jobCaches() []cacheFile {
	root := filepath.Join(r.WorkDir, "cache")
	dirs, _ := os.ReadDir(root)
	var out []cacheFile
	for _, d := range dirs {
		if !d.IsDir() || isToolCache(d.Name()) {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(root, d.Name()))
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".tgz") {
				continue
			}
			if info, err := f.Info(); err == nil {
				out = append(out, cacheFile{filepath.Join(root, d.Name(), f.Name()), info.Size(), info.ModTime()})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].used.Before(out[j].used) })
	return out
}

func (r *Runner) pruneCaches(res *CleanResult, maxAge time.Duration, maxBytes int64) {
	files := r.jobCaches()
	var total int64
	for _, f := range files {
		total += f.size
	}
	n, freed := 0, int64(0)
	cutoff := time.Now().Add(-maxAge)
	for _, f := range files {
		old := maxAge > 0 && f.used.Before(cutoff)
		over := maxBytes > 0 && total > maxBytes
		if !old && !over {
			continue
		}
		if err := os.Remove(f.path); err != nil {
			res.Errors = append(res.Errors, err.Error())
			continue
		}
		total -= f.size
		freed += f.size
		n++
	}
	r.removeEmptyCacheDirs()
	if n > 0 {
		res.Removed += n
		res.FreedBytes += freed
		res.Details = append(res.Details, fmt.Sprintf("Job caches: removed %d unused tarball(s), %s", n, humanBytes(freed)))
	}
}

func (r *Runner) clearCaches(res *CleanResult) {
	n, freed := 0, int64(0)
	for _, f := range r.jobCaches() {
		if err := os.Remove(f.path); err != nil {
			res.Errors = append(res.Errors, err.Error())
			continue
		}
		n++
		freed += f.size
	}
	r.removeEmptyCacheDirs()
	res.Removed += n
	res.FreedBytes += freed
	res.Details = append(res.Details, fmt.Sprintf("Job caches: removed %d tarball(s), %s", n, humanBytes(freed)))
}

func (r *Runner) removeEmptyCacheDirs() {
	root := filepath.Join(r.WorkDir, "cache")
	dirs, _ := os.ReadDir(root)
	for _, d := range dirs {
		if d.IsDir() && !isToolCache(d.Name()) {
			_ = os.Remove(filepath.Join(root, d.Name())) // only succeeds when empty
		}
	}
}

func (r *Runner) removeTree(res *CleanResult, dir, label string) {
	size, _ := dirSize(dir)
	if size == 0 {
		if _, err := os.Stat(dir); err != nil {
			return
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		res.Errors = append(res.Errors, err.Error())
		return
	}
	res.Removed++
	res.FreedBytes += size
	res.Details = append(res.Details, fmt.Sprintf("%s: removed, %s", strings.ToUpper(label[:1])+label[1:], humanBytes(size)))
}

// pruneWorkspaces removes work/jobs/<id> directories of jobs not running on this agent.
func (r *Runner) pruneWorkspaces(res *CleanResult, minAge time.Duration) {
	root := filepath.Join(r.WorkDir, "jobs")
	entries, _ := os.ReadDir(root)
	n, freed := 0, int64(0)
	for _, e := range entries {
		id, err := strconv.ParseInt(e.Name(), 10, 64)
		if err != nil || !e.IsDir() || r.isActive(id) {
			continue
		}
		if info, err := e.Info(); err != nil || time.Since(info.ModTime()) < minAge {
			continue
		}
		dir := filepath.Join(root, e.Name())
		size, _ := dirSize(dir)
		if err := os.RemoveAll(dir); err != nil {
			res.Errors = append(res.Errors, err.Error())
			continue
		}
		n++
		freed += size
	}
	if n > 0 || minAge == 0 {
		res.Removed += n
		res.FreedBytes += freed
		res.Details = append(res.Details, fmt.Sprintf("Leftover workspaces: removed %d, %s", n, humanBytes(freed)))
	}
}

// pruneDocker removes Plumber-built images, dangling layers, build cache and stopped Plumber
// containers older than age (everything when age is 0). all also removes every unused image.
func (r *Runner) pruneDocker(ctx context.Context, res *CleanResult, age time.Duration, all bool) {
	var until []string
	if age > 0 {
		until = []string{"--filter", "until=" + fmt.Sprintf("%dh", int(age.Hours()))}
	}
	ctrAge := []string{"--filter", "until=1h"} // a stopped container may still be read by its job
	steps := []struct {
		label string
		args  []string
	}{
		{"Stopped Plumber containers", append([]string{"container", "prune", "-f", "--filter", "label=goosecicd"}, ctrAge...)},
		{"Plumber-built images", append([]string{"image", "prune", "-a", "-f", "--filter", "label=" + DockerImageLabel}, until...)},
		{"Dangling image layers", append([]string{"image", "prune", "-f"}, until...)},
		{"Build cache", append([]string{"builder", "prune", "-f"}, until...)},
	}
	if all {
		steps = append(steps, struct {
			label string
			args  []string
		}{"All unused images", []string{"image", "prune", "-a", "-f"}})
	}
	for _, s := range steps {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		out, err := exec.CommandContext(cctx, "docker", s.args...).CombinedOutput()
		cancel()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if len(msg) > 300 {
				msg = msg[:300]
			}
			res.Errors = append(res.Errors, fmt.Sprintf("docker %s: %v %s", strings.Join(s.args[:2], " "), err, msg))
			continue
		}
		freed := reclaimed(out)
		objs := countDeleted(out)
		if freed > 0 || objs > 0 || age == 0 {
			res.FreedBytes += freed
			res.Details = append(res.Details, fmt.Sprintf("Docker · %s: %d object(s), %s", s.label, objs, humanBytes(freed)))
		}
	}
}

var reclaimRe = regexp.MustCompile(`(?i)(?:total reclaimed space|total):\s*([0-9.]+)\s*([kmgtp]?i?b)`)

// reclaimed parses Docker's "Total reclaimed space: 1.2GB" line.
func reclaimed(out []byte) int64 {
	m := reclaimRe.FindSubmatch(out)
	if m == nil {
		return 0
	}
	return parseSize(string(m[1]), string(m[2]))
}

func parseSize(num, unit string) int64 {
	f, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	u := strings.ToLower(unit)
	base := 1000.0
	if strings.Contains(u, "i") {
		base = 1024
	}
	mult := 1.0
	switch u[0] {
	case 'k':
		mult = base
	case 'm':
		mult = base * base
	case 'g':
		mult = base * base * base
	case 't':
		mult = base * base * base * base
	case 'p':
		mult = base * base * base * base * base
	}
	return int64(f * mult)
}

// countDeleted counts "deleted:"/"untagged:" image lines, container ids or build cache ids.
func countDeleted(out []byte) int {
	n := 0
	sc := bufio.NewScanner(bytes.NewReader(out))
	section := false
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(l, "Deleted Containers:"), strings.HasPrefix(l, "Deleted build cache objects:"):
			section = true
		case strings.HasPrefix(l, "deleted: "):
			n++
		case l == "" || strings.HasPrefix(l, "Total"):
			section = false
		case section && !strings.Contains(l, " "):
			n++
		}
	}
	return n
}

// Storage measures the agent's work directory and Docker usage.
func (r *Runner) Storage(ctx context.Context) StorageReport {
	rep := StorageReport{At: time.Now(), WorkDir: r.WorkDir}
	for _, f := range r.jobCaches() {
		rep.CacheBytes += f.size
		rep.CacheFiles++
	}
	for _, t := range toolCaches {
		n, _ := dirSize(filepath.Join(r.WorkDir, "cache", t))
		rep.ToolCacheBytes += n
	}
	entries, _ := os.ReadDir(filepath.Join(r.WorkDir, "jobs"))
	for _, e := range entries {
		if e.IsDir() {
			rep.Workspaces++
		}
	}
	rep.WorkspaceBytes, _ = dirSize(filepath.Join(r.WorkDir, "jobs"))
	rep.DiskFreeBytes, rep.DiskTotalBytes = diskSpace(r.WorkDir)
	if dockerReady() {
		rep.DockerAvailable = true
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		out, err := exec.CommandContext(cctx, "docker", "system", "df", "--format", "{{json .}}").Output()
		cancel()
		if err == nil {
			sc := bufio.NewScanner(bytes.NewReader(out))
			for sc.Scan() {
				var row struct{ Type, TotalCount, Size, Reclaimable string }
				if json.Unmarshal(sc.Bytes(), &row) == nil && row.Type != "" {
					rep.Docker = append(rep.Docker, DockerUsage{Type: row.Type, Count: row.TotalCount, Size: row.Size, Reclaimable: row.Reclaimable})
				}
			}
		}
	}
	return rep
}

// dirSize sums the sizes of regular files under dir.
func dirSize(dir string) (int64, int) {
	var total int64
	n := 0
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
				n++
			}
		}
		return nil
	})
	return total, n
}

// DirSize is exported for the server's own storage overview.
func DirSize(dir string) int64 {
	n, _ := dirSize(dir)
	return n
}

// DiskSpace returns free and total bytes of the filesystem holding path (0 when unknown).
func DiskSpace(path string) (free, total int64) { return diskSpace(path) }
