package runner

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"goosecicd/internal/pipeline"
	"goosecicd/internal/store"
)

// globFiles returns workspace-relative files matching any of the patterns.
func globFiles(root string, patterns []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, pat := range patterns {
		pat = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(pat)), "./")
		if pat == "" {
			continue
		}
		// Fast path: no wildcard.
		if !strings.ContainsAny(pat, "*?[") {
			full := filepath.Join(root, pat)
			st, err := os.Stat(full)
			if err != nil {
				continue
			}
			if st.IsDir() {
				pat = strings.TrimSuffix(pat, "/") + "/**"
			} else {
				if !seen[pat] {
					seen[pat] = true
					out = append(out, pat)
				}
				continue
			}
		}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if pipeline.MatchGlob(pat, rel) && !seen[rel] {
				seen[rel] = true
				out = append(out, rel)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(out)
	return out, nil
}

// hashFiles hashes the content of files matching the patterns (for cache keys).
func hashFiles(root string, patterns []string) string {
	files, _ := globFiles(root, patterns)
	if len(files) == 0 {
		return ""
	}
	h := sha256.New()
	for _, f := range files {
		fh, err := os.Open(filepath.Join(root, f))
		if err != nil {
			continue
		}
		io.WriteString(h, f)
		io.Copy(h, fh)
		fh.Close()
	}
	return hex.EncodeToString(h.Sum(nil))[:20]
}

// tarPaths archives workspace-relative paths into a gzip tarball.
func tarPaths(root string, paths []string, dest string) (int, error) {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return 0, err
	}
	tmp := dest + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	count := 0
	for _, p := range paths {
		base := filepath.Join(root, filepath.Clean(p))
		_ = filepath.Walk(base, func(full string, info os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(root, full)
			link := ""
			if info.Mode()&os.ModeSymlink != 0 {
				link, _ = os.Readlink(full)
			}
			hdr, err := tar.FileInfoHeader(info, link)
			if err != nil {
				return nil
			}
			hdr.Name = filepath.ToSlash(rel)
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if info.Mode().IsRegular() {
				src, err := os.Open(full)
				if err != nil {
					return nil
				}
				_, err = io.Copy(tw, src)
				src.Close()
				if err != nil {
					return err
				}
				count++
			}
			return nil
		})
	}
	if err := tw.Close(); err != nil {
		f.Close()
		return 0, err
	}
	gz.Close()
	f.Close()
	return count, os.Rename(tmp, dest)
}

// untar extracts a gzip tarball into root, refusing paths that escape it.
func untar(src, root string) (int, error) {
	f, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, err
	}
	tr := tar.NewReader(gz)
	count := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return count, nil
		}
		if err != nil {
			return count, err
		}
		target := filepath.Join(root, filepath.FromSlash(hdr.Name))
		if !strings.HasPrefix(target, filepath.Clean(root)+string(os.PathSeparator)) && target != filepath.Clean(root) {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			_ = os.MkdirAll(target, os.FileMode(hdr.Mode)|0o700)
		case tar.TypeSymlink:
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			_ = os.Symlink(hdr.Linkname, target)
		case tar.TypeReg:
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)|0o600)
			if err != nil {
				return count, err
			}
			_, err = io.Copy(out, tr)
			out.Close()
			if err != nil {
				return count, err
			}
			count++
		}
	}
}

// ---- JUnit ----

type junitSuites struct {
	Suites []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name   string       `xml:"name,attr"`
	Cases  []junitCase  `xml:"testcase"`
	Suites []junitSuite `xml:"testsuite"`
}

type junitCase struct {
	Name      string  `xml:"name,attr"`
	Classname string  `xml:"classname,attr"`
	Time      string  `xml:"time,attr"`
	Failure   *jcText `xml:"failure"`
	Error     *jcText `xml:"error"`
	Skipped   *jcText `xml:"skipped"`
}

type jcText struct {
	Message string `xml:"message,attr"`
	Body    string `xml:",chardata"`
}

// parseJUnit reads a JUnit/xUnit XML report.
func parseJUnit(path string) ([]store.TestCase, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var suites []junitSuite
	var root junitSuites
	if err := xml.Unmarshal(b, &root); err == nil && len(root.Suites) > 0 {
		suites = root.Suites
	} else {
		var s junitSuite
		if err := xml.Unmarshal(b, &s); err != nil {
			return nil, fmt.Errorf("%s: not a JUnit report: %w", filepath.Base(path), err)
		}
		suites = []junitSuite{s}
	}
	var out []store.TestCase
	var walk func(s junitSuite)
	walk = func(s junitSuite) {
		for _, c := range s.Cases {
			tc := store.TestCase{Suite: s.Name, Name: c.Name, Status: "passed"}
			if tc.Suite == "" {
				tc.Suite = c.Classname
			}
			if f, err := strconv.ParseFloat(c.Time, 64); err == nil {
				tc.DurationMS = int64(f * 1000)
			}
			switch {
			case c.Failure != nil:
				tc.Status, tc.Message = "failed", firstNonEmpty(c.Failure.Message, c.Failure.Body)
			case c.Error != nil:
				tc.Status, tc.Message = "failed", firstNonEmpty(c.Error.Message, c.Error.Body)
			case c.Skipped != nil:
				tc.Status, tc.Message = "skipped", c.Skipped.Message
			}
			if len(tc.Message) > 4000 {
				tc.Message = tc.Message[:4000]
			}
			out = append(out, tc)
		}
		for _, sub := range s.Suites {
			walk(sub)
		}
	}
	for _, s := range suites {
		walk(s)
	}
	return out, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

// ---- git ----

type checkoutOpts struct {
	URL, Ref, Commit, Credential, Dir string
	Depth                             int
	Submodules                        bool
	TmpDir                            string
}

// gitCheckout clones a repository with optional token/SSH-key credentials.
func gitCheckout(ctx context.Context, o checkoutOpts, out io.Writer) error {
	if _, err := exec.LookPath("git"); err != nil {
		return fmt.Errorf("git is not installed on this agent")
	}
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	remote := o.URL
	cred := strings.TrimSpace(o.Credential)
	if cred != "" {
		if strings.Contains(cred, "PRIVATE KEY") {
			keyFile := filepath.Join(o.TmpDir, fmt.Sprintf("ssh-key-%d", len(o.Dir)))
			if err := os.WriteFile(keyFile, []byte(cred+"\n"), 0o600); err != nil {
				return err
			}
			defer os.Remove(keyFile)
			env = append(env, "GIT_SSH_COMMAND=ssh -i "+keyFile+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new")
		} else if u, err := url.Parse(remote); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
			user, pass := "x-access-token", cred
			if a, b, ok := strings.Cut(cred, ":"); ok {
				user, pass = a, b
			}
			u.User = url.UserPassword(user, pass)
			remote = u.String()
		}
	}
	git := func(dir string, args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = env
		cmd.Stdout, cmd.Stderr = out, out
		return cmd.Run()
	}
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return err
	}
	if err := git(o.Dir, "init", "-q"); err != nil {
		return fmt.Errorf("git init: %w", err)
	}
	_ = git(o.Dir, "config", "advice.detachedHead", "false")
	if err := git(o.Dir, "remote", "add", "origin", remote); err != nil {
		return fmt.Errorf("git remote: %w", err)
	}
	fetch := []string{"fetch", "--no-tags", "--prune", "--progress"}
	if o.Depth > 0 {
		fetch = append(fetch, "--depth", strconv.Itoa(o.Depth))
	}
	target := o.Commit
	refspec := ""
	switch {
	case strings.HasPrefix(o.Ref, "refs/"):
		refspec = o.Ref
	case o.Ref != "":
		refspec = o.Ref
	}
	if refspec == "" && target == "" {
		refspec = "HEAD"
	}
	args := append(fetch, "origin")
	if refspec != "" {
		args = append(args, refspec)
	}
	if err := git(o.Dir, args...); err != nil {
		// Some servers refuse fetching a tag by short name without refs/tags.
		if o.Ref != "" && !strings.HasPrefix(o.Ref, "refs/") {
			if err2 := git(o.Dir, append(fetch, "origin", "refs/tags/"+o.Ref)...); err2 == nil {
				goto checkout
			}
		}
		return fmt.Errorf("git fetch failed (check the repository URL and credential)")
	}
checkout:
	if target != "" {
		if err := git(o.Dir, "checkout", "-q", "--force", target); err != nil {
			// Commit may be outside the shallow window: deepen and retry.
			_ = git(o.Dir, append(fetch[:4], "origin", target)...)
			if err := git(o.Dir, "checkout", "-q", "--force", target); err != nil {
				return fmt.Errorf("git checkout %s: %w", target, err)
			}
		}
	} else if err := git(o.Dir, "checkout", "-q", "--force", "FETCH_HEAD"); err != nil {
		return fmt.Errorf("git checkout: %w", err)
	}
	if o.Submodules {
		if err := git(o.Dir, "submodule", "update", "--init", "--recursive", "--depth", "1"); err != nil {
			return fmt.Errorf("git submodules: %w", err)
		}
	}
	// Remove the credential from the stored remote.
	_ = git(o.Dir, "remote", "set-url", "origin", o.URL)
	return nil
}

// copyDir copies a directory tree (skipping heavy VCS/dependency caches).
func copyDir(src, dst string) (int, error) {
	n := 0
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") && rel != "." {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return nil
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case info.Mode()&os.ModeSymlink != 0:
			link, _ := os.Readlink(p)
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
			if err != nil {
				return err
			}
			_, err = io.Copy(out, in)
			out.Close()
			n++
			return err
		}
		return nil
	})
	return n, err
}
