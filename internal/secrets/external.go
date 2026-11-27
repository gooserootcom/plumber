package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Provider fetches a secret value from an external secret manager.
// ref is provider-specific; any "#key" suffix has already been stripped.
type Provider interface {
	Name() string
	// Configured reports whether the provider has enough settings to be tried,
	// with a short human-readable detail (address, region, project...).
	Configured() (bool, string)
	Fetch(ctx context.Context, ref string) (string, error)
}

// ProviderInfo describes a provider for the API/UI.
type ProviderInfo struct {
	Name       string `json:"name"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	Detail     string `json:"detail"`
	RefExample string `json:"ref_example"`
}

// External resolves references against external secret managers, with a
// short in-memory cache so a busy server does not hammer the backend.
// Stale values are served (up to StaleFor) when the backend is unreachable.
type External struct {
	TTL      time.Duration
	StaleFor time.Duration

	providers map[string]Provider
	mu        sync.Mutex
	cache     map[string]cached
	now       func() time.Time
}

type cached struct {
	val string
	at  time.Time
}

// NewExternal builds a resolver from the given providers.
func NewExternal(ps ...Provider) *External {
	x := &External{TTL: 5 * time.Minute, StaleFor: time.Hour, providers: map[string]Provider{}, cache: map[string]cached{}, now: time.Now}
	for _, p := range ps {
		x.providers[p.Name()] = p
	}
	return x
}

// ExternalFromEnv wires Vault, AWS Secrets Manager and GCP Secret Manager
// from their standard environment variables / credential chains.
// GOOSE_SECRETS_CACHE_TTL (Go duration, "0" disables caching) tunes the cache.
func ExternalFromEnv() *External {
	x := NewExternal(VaultFromEnv(), AWSFromEnv(), GCPFromEnv())
	if v := os.Getenv("GOOSE_SECRETS_CACHE_TTL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= 0 {
			x.TTL = d
		}
	}
	return x
}

var providerMeta = map[string][2]string{
	"vault": {"HashiCorp Vault", "secret/data/myapp#password"},
	"aws":   {"AWS Secrets Manager", "prod/myapp/db#password"},
	"gcp":   {"GCP Secret Manager", "projects/my-proj/secrets/db-password/versions/latest"},
}

// Providers lists the known providers and whether they are configured.
func (x *External) Providers() []ProviderInfo {
	var out []ProviderInfo
	for name, p := range x.providers {
		ok, detail := p.Configured()
		m := providerMeta[name]
		out = append(out, ProviderInfo{Name: name, Label: m[0], Configured: ok, Detail: detail, RefExample: m[1]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Has reports whether provider name is known.
func (x *External) Has(name string) bool { _, ok := x.providers[name]; return ok }

// Resolve fetches provider/ref, honouring the cache.
func (x *External) Resolve(ctx context.Context, provider, ref string) (string, error) {
	return x.resolve(ctx, provider, ref, false)
}

// ResolveFresh bypasses the cache (used to validate a reference on save).
func (x *External) ResolveFresh(ctx context.Context, provider, ref string) (string, error) {
	return x.resolve(ctx, provider, ref, true)
}

func (x *External) resolve(ctx context.Context, provider, ref string, fresh bool) (string, error) {
	p, ok := x.providers[provider]
	if !ok {
		return "", fmt.Errorf("unknown secret provider %q", provider)
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", errors.New("empty secret reference")
	}
	key := provider + "\x00" + ref
	now := x.now()
	x.mu.Lock()
	c, hit := x.cache[key]
	x.mu.Unlock()
	if hit && !fresh && x.TTL > 0 && now.Sub(c.at) < x.TTL {
		return c.val, nil
	}
	path, field := splitField(ref)
	raw, err := p.Fetch(ctx, path)
	if err == nil {
		raw, err = extractField(raw, field)
	}
	if err != nil {
		if hit && !fresh && now.Sub(c.at) < x.TTL+x.StaleFor {
			return c.val, nil // backend down: keep builds going on the last good value
		}
		return "", fmt.Errorf("%s: %w", provider, err)
	}
	if x.TTL > 0 {
		x.mu.Lock()
		x.cache[key] = cached{val: raw, at: now}
		x.mu.Unlock()
	}
	return raw, nil
}

// Forget drops cached values (all when provider is empty).
func (x *External) Forget(provider, ref string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if provider == "" {
		x.cache = map[string]cached{}
		return
	}
	delete(x.cache, provider+"\x00"+strings.TrimSpace(ref))
}

// splitField separates "path#field" on the last '#'.
func splitField(ref string) (string, string) {
	i := strings.LastIndexByte(ref, '#')
	if i < 0 {
		return ref, ""
	}
	return ref[:i], ref[i+1:]
}

// extractField picks a key from a JSON-object value. Without a field, the
// value is returned as-is (a JSON object with exactly one key is unwrapped).
func extractField(raw, field string) (string, error) {
	if field == "" {
		var m map[string]any
		if json.Unmarshal([]byte(raw), &m) == nil && len(m) == 1 {
			for _, v := range m {
				return scalar(v), nil
			}
		}
		return raw, nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return "", fmt.Errorf("value is not a JSON object, cannot select key %q", field)
	}
	v, ok := m[field]
	if !ok {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return "", fmt.Errorf("key %q not found (available: %s)", field, strings.Join(keys, ", "))
	}
	return scalar(v), nil
}

func scalar(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

// ---- shared HTTP helpers ----

var httpClient = &http.Client{Timeout: 15 * time.Second}

type httpError struct {
	Status int
	Body   string
}

func (e *httpError) Error() string {
	b := strings.TrimSpace(e.Body)
	if len(b) > 300 {
		b = b[:300] + "…"
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, b)
}

func doJSON(c *http.Client, req *http.Request, out any) error {
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		return &httpError{Status: resp.StatusCode, Body: string(body)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func statusOf(err error) int {
	var he *httpError
	if errors.As(err, &he) {
		return he.Status
	}
	return 0
}

func firstEnv(names ...string) string {
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}
