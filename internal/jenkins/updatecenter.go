package jenkins

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// UpdateCenterURL is the public Jenkins plugin catalogue.
const UpdateCenterURL = "https://updates.jenkins.io/current/update-center.actual.json"

// CatalogPlugin is a plugin listed in the update center.
type CatalogPlugin struct {
	Name         string   `json:"name"`
	Title        string   `json:"title"`
	Version      string   `json:"version"`
	Excerpt      string   `json:"excerpt"`
	Labels       []string `json:"labels"`
	URL          string   `json:"url"`
	WikiURL      string   `json:"wiki"`
	Popularity   int      `json:"popularity"`
	RequiredCore string   `json:"required_core"`
	Dependencies []string `json:"dependencies"`
	ReleaseDate  string   `json:"release_date"`
}

// Catalog caches the update center index.
type Catalog struct {
	URL string

	mu      sync.Mutex
	plugins []CatalogPlugin
	fetched time.Time
	err     error
}

// Search returns plugins matching q (name, title, excerpt, labels), most popular first.
func (c *Catalog) Search(ctx context.Context, q string, limit int) ([]CatalogPlugin, int, error) {
	all, err := c.load(ctx)
	if err != nil {
		return nil, 0, err
	}
	q = strings.ToLower(strings.TrimSpace(q))
	var out []CatalogPlugin
	for _, p := range all {
		if q == "" || strings.Contains(strings.ToLower(p.Name), q) || strings.Contains(strings.ToLower(p.Title), q) ||
			strings.Contains(strings.ToLower(p.Excerpt), q) || containsLabel(p.Labels, q) {
			out = append(out, p)
		}
	}
	total := len(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, total, nil
}

// Get returns one plugin by name.
func (c *Catalog) Get(ctx context.Context, name string) (*CatalogPlugin, error) {
	all, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Name == name {
			return &all[i], nil
		}
	}
	return nil, fmt.Errorf("plugin %q not found in update center", name)
}

func containsLabel(ls []string, q string) bool {
	for _, l := range ls {
		if strings.Contains(strings.ToLower(l), q) {
			return true
		}
	}
	return false
}

func (c *Catalog) load(ctx context.Context) ([]CatalogPlugin, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.plugins != nil && time.Since(c.fetched) < 6*time.Hour {
		return c.plugins, nil
	}
	if c.err != nil && time.Since(c.fetched) < time.Minute {
		return nil, c.err
	}
	u := c.URL
	if u == "" {
		u = UpdateCenterURL
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("User-Agent", "Plumber-plugin-browser")
	resp, err := http.DefaultClient.Do(req)
	c.fetched = time.Now()
	if err != nil {
		c.err = fmt.Errorf("update center unreachable: %w", err)
		return nil, c.err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		c.err = fmt.Errorf("update center: HTTP %d", resp.StatusCode)
		return nil, c.err
	}
	var raw struct {
		Plugins map[string]struct {
			Name         string   `json:"name"`
			Title        string   `json:"title"`
			Version      string   `json:"version"`
			Excerpt      string   `json:"excerpt"`
			Labels       []string `json:"labels"`
			URL          string   `json:"url"`
			Wiki         string   `json:"wiki"`
			Popularity   int      `json:"popularity"`
			RequiredCore string   `json:"requiredCore"`
			ReleaseTS    string   `json:"releaseTimestamp"`
			Dependencies []struct {
				Name     string `json:"name"`
				Optional bool   `json:"optional"`
			} `json:"dependencies"`
		} `json:"plugins"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		c.err = fmt.Errorf("update center: %w", err)
		return nil, c.err
	}
	out := make([]CatalogPlugin, 0, len(raw.Plugins))
	for _, p := range raw.Plugins {
		var deps []string
		for _, d := range p.Dependencies {
			if !d.Optional {
				deps = append(deps, d.Name)
			}
		}
		out = append(out, CatalogPlugin{
			Name: p.Name, Title: p.Title, Version: p.Version, Excerpt: stripTags(p.Excerpt), Labels: p.Labels,
			URL: "https://plugins.jenkins.io/" + p.Name + "/", WikiURL: p.Wiki, Popularity: p.Popularity,
			RequiredCore: p.RequiredCore, Dependencies: deps, ReleaseDate: p.ReleaseTS,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Popularity > out[j].Popularity })
	c.plugins, c.err = out, nil
	return out, nil
}
