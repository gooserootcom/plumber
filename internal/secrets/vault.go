package secrets

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Vault reads secrets from HashiCorp Vault (KV v1 or v2, or any engine that
// returns a "data" object). Auth: static token, AppRole or Kubernetes.
//
// Reference: "<path>[#key]", the API path without /v1/, e.g.
// "secret/data/myapp#password". For KV v2 the "/data/" segment may be
// omitted ("secret/myapp#password") and is added automatically.
type Vault struct {
	Addr      string
	Namespace string
	Token     string // static token (VAULT_TOKEN or ~/.vault-token)

	RoleID, SecretID, AppRoleMount  string // AppRole auth
	K8sRole, K8sMount, K8sTokenPath string // Kubernetes auth

	Client *http.Client

	mu      sync.Mutex
	token   string
	expires time.Time // zero = does not expire / unknown
}

// VaultFromEnv configures Vault from the usual VAULT_* variables.
func VaultFromEnv() *Vault {
	v := &Vault{
		Addr:         strings.TrimRight(os.Getenv("VAULT_ADDR"), "/"),
		Namespace:    os.Getenv("VAULT_NAMESPACE"),
		Token:        os.Getenv("VAULT_TOKEN"),
		RoleID:       os.Getenv("VAULT_ROLE_ID"),
		SecretID:     os.Getenv("VAULT_SECRET_ID"),
		AppRoleMount: firstEnv("VAULT_APPROLE_MOUNT"),
		K8sRole:      os.Getenv("VAULT_K8S_ROLE"),
		K8sMount:     firstEnv("VAULT_K8S_MOUNT"),
		K8sTokenPath: firstEnv("VAULT_K8S_TOKEN_PATH"),
	}
	if f := os.Getenv("VAULT_SECRET_ID_FILE"); f != "" && v.SecretID == "" {
		if b, err := os.ReadFile(f); err == nil {
			v.SecretID = strings.TrimSpace(string(b))
		}
	}
	if v.Token == "" && v.RoleID == "" && v.K8sRole == "" {
		if home, err := os.UserHomeDir(); err == nil {
			if b, err := os.ReadFile(home + "/.vault-token"); err == nil {
				v.Token = strings.TrimSpace(string(b))
			}
		}
	}
	v.Client = vaultHTTPClient()
	return v
}

func vaultHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if ca := os.Getenv("VAULT_CACERT"); ca != "" {
		if pem, err := os.ReadFile(ca); err == nil {
			pool := x509.NewCertPool()
			if pool.AppendCertsFromPEM(pem) {
				cfg.RootCAs = pool
			}
		}
	}
	if s := os.Getenv("VAULT_SKIP_VERIFY"); s == "1" || strings.EqualFold(s, "true") {
		cfg.InsecureSkipVerify = true
	}
	tr.TLSClientConfig = cfg
	return &http.Client{Timeout: 15 * time.Second, Transport: tr}
}

func (v *Vault) Name() string { return "vault" }

func (v *Vault) Configured() (bool, string) {
	if v.Addr == "" {
		return false, "set VAULT_ADDR and VAULT_TOKEN (or VAULT_ROLE_ID/VAULT_SECRET_ID, or VAULT_K8S_ROLE)"
	}
	switch {
	case v.RoleID != "":
		return true, v.Addr + " (AppRole)"
	case v.K8sRole != "":
		return true, v.Addr + " (Kubernetes auth)"
	case v.Token != "":
		return true, v.Addr + " (token)"
	}
	return false, v.Addr + ": no credentials (VAULT_TOKEN, AppRole or VAULT_K8S_ROLE)"
}

func (v *Vault) Fetch(ctx context.Context, ref string) (string, error) {
	if ok, why := v.Configured(); !ok {
		return "", errors.New(why)
	}
	path := strings.Trim(ref, "/")
	data, err := v.read(ctx, path)
	if statusOf(err) == http.StatusNotFound || statusOf(err) == http.StatusForbidden {
		// KV v2 shorthand: secret/myapp -> secret/data/myapp
		if mount, rest, ok := strings.Cut(path, "/"); ok && !strings.HasPrefix(rest, "data/") {
			if d2, err2 := v.read(ctx, mount+"/data/"+rest); err2 == nil {
				data, err = d2, nil
			}
		}
	}
	if err != nil {
		return "", err
	}
	// KV v2 wraps the payload in data.data
	if inner, ok := data["data"].(map[string]any); ok {
		if _, hasMeta := data["metadata"]; hasMeta {
			data = inner
		}
	}
	b, _ := json.Marshal(data)
	return string(b), nil
}

func (v *Vault) read(ctx context.Context, path string) (map[string]any, error) {
	var out struct {
		Data map[string]any `json:"data"`
	}
	err := v.call(ctx, http.MethodGet, path, nil, &out, true)
	if err != nil {
		return nil, err
	}
	if out.Data == nil {
		return nil, fmt.Errorf("no data at %s", path)
	}
	return out.Data, nil
}

func (v *Vault) call(ctx context.Context, method, path string, body any, out any, auth bool) error {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, v.Addr+"/v1/"+path, rd)
	if err != nil {
		return err
	}
	if v.Namespace != "" {
		req.Header.Set("X-Vault-Namespace", v.Namespace)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		tok, err := v.authToken(ctx, false)
		if err != nil {
			return err
		}
		req.Header.Set("X-Vault-Token", tok)
	}
	err = doJSON(v.Client, req, out)
	if auth && statusOf(err) == http.StatusForbidden && v.canLogin() {
		// token may have been revoked/expired early: log in again once
		tok, lerr := v.authToken(ctx, true)
		if lerr != nil {
			return lerr
		}
		req2 := req.Clone(ctx)
		req2.Body, req2.GetBody = nil, nil
		req2.Header.Set("X-Vault-Token", tok)
		err = doJSON(v.Client, req2, out)
	}
	return err
}

func (v *Vault) canLogin() bool { return v.RoleID != "" || v.K8sRole != "" }

func (v *Vault) authToken(ctx context.Context, force bool) (string, error) {
	if !v.canLogin() {
		return v.Token, nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if !force && v.token != "" && (v.expires.IsZero() || time.Until(v.expires) > 30*time.Second) {
		return v.token, nil
	}
	var mount string
	var body map[string]string
	if v.RoleID != "" {
		mount = orDefault(v.AppRoleMount, "approle")
		body = map[string]string{"role_id": v.RoleID, "secret_id": v.SecretID}
	} else {
		mount = orDefault(v.K8sMount, "kubernetes")
		jwt, err := os.ReadFile(orDefault(v.K8sTokenPath, "/var/run/secrets/kubernetes.io/serviceaccount/token"))
		if err != nil {
			return "", fmt.Errorf("vault kubernetes auth: %w", err)
		}
		body = map[string]string{"role": v.K8sRole, "jwt": strings.TrimSpace(string(jwt))}
	}
	var out struct {
		Auth struct {
			ClientToken   string `json:"client_token"`
			LeaseDuration int    `json:"lease_duration"`
		} `json:"auth"`
	}
	if err := v.call(ctx, http.MethodPost, "auth/"+mount+"/login", body, &out, false); err != nil {
		return "", fmt.Errorf("vault login (%s): %w", mount, err)
	}
	if out.Auth.ClientToken == "" {
		return "", errors.New("vault login returned no token")
	}
	v.token = out.Auth.ClientToken
	v.expires = time.Time{}
	if out.Auth.LeaseDuration > 0 {
		v.expires = time.Now().Add(time.Duration(out.Auth.LeaseDuration) * time.Second)
	}
	return v.token, nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
