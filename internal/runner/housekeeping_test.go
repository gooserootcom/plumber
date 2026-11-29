package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFile(t *testing.T, p string, size int, age time.Duration) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	ts := time.Now().Add(-age)
	_ = os.Chtimes(p, ts, ts)
}

func TestHousekeepCachesAndWorkspaces(t *testing.T) {
	dir := t.TempDir()
	r := &Runner{WorkDir: dir}
	day := 24 * time.Hour
	writeFile(t, filepath.Join(dir, "cache", "1", "old.tgz"), 100, 30*day)
	writeFile(t, filepath.Join(dir, "cache", "1", "mid.tgz"), 100, 3*day)
	writeFile(t, filepath.Join(dir, "cache", "2", "new.tgz"), 100, 0)
	writeFile(t, filepath.Join(dir, "cache", "trivy", "db"), 50, 90*day) // tool cache: untouched
	writeFile(t, filepath.Join(dir, "jobs", "7", "ws", "f"), 10, 0)
	writeFile(t, filepath.Join(dir, "jobs", "8", "ws", "f"), 10, 0)
	old := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(filepath.Join(dir, "jobs", "7"), old, old)
	_ = os.Chtimes(filepath.Join(dir, "jobs", "8"), old, old)
	r.jobStarted(8) // running: must survive

	// 14 days by age, then a 150-byte cap: drops old (age) and mid (LRU over the cap).
	res := r.Housekeep(context.Background(), Policy{CacheMaxAgeDays: 14, CacheMaxGB: 150.0 / (1 << 30)})
	for _, p := range []string{"cache/1/old.tgz", "cache/1/mid.tgz", "jobs/7"} {
		if _, err := os.Stat(filepath.Join(dir, p)); !os.IsNotExist(err) {
			t.Errorf("%s should be removed", p)
		}
	}
	for _, p := range []string{"cache/2/new.tgz", "cache/trivy/db", "jobs/8"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Errorf("%s should be kept: %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "cache", "1")); !os.IsNotExist(err) {
		t.Error("empty cache/1 should be removed")
	}
	if res.FreedBytes != 210 {
		t.Errorf("freed = %d, want 210 (%v)", res.FreedBytes, res.Details)
	}

	rep := r.Storage(context.Background())
	if rep.CacheFiles != 1 || rep.CacheBytes != 100 || rep.ToolCacheBytes != 50 || rep.Workspaces != 1 {
		t.Errorf("report = %+v", rep)
	}

	r.jobDone(8)
	res = r.Clean(context.Background(), CleanOptions{Caches: true, ToolCaches: true, Workspaces: true})
	rep = r.Storage(context.Background())
	if rep.CacheFiles != 0 || rep.ToolCacheBytes != 0 || rep.Workspaces != 0 {
		t.Errorf("after clean report = %+v (%v %v)", rep, res.Details, res.Errors)
	}
}

func TestDockerOutputParsing(t *testing.T) {
	img := []byte("Deleted Images:\nuntagged: app:1\ndeleted: sha256:aaa\ndeleted: sha256:bbb\n\nTotal reclaimed space: 1.5GB\n")
	if n := countDeleted(img); n != 2 {
		t.Errorf("image count = %d", n)
	}
	if b := reclaimed(img); b != 1_500_000_000 {
		t.Errorf("image bytes = %d", b)
	}
	ctr := []byte("Deleted Containers:\n4a7f\n9bc1\n\nTotal reclaimed space: 12kB\n")
	if n, b := countDeleted(ctr), reclaimed(ctr); n != 2 || b != 12_000 {
		t.Errorf("containers = %d, %d", n, b)
	}
	bc := []byte("Deleted build cache objects:\nx1\nx2\nx3\n\nTotal:\t230MB\n")
	if n, b := countDeleted(bc), reclaimed(bc); n != 3 || b != 230_000_000 {
		t.Errorf("build cache = %d, %d", n, b)
	}
	if b := reclaimed([]byte("Total reclaimed space: 0B")); b != 0 {
		t.Errorf("zero = %d", b)
	}
}
