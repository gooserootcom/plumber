package secrets

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// GCP reads secrets from Google Cloud Secret Manager.
//
// Reference: "projects/<p>/secrets/<s>[/versions/<v>][#key]", or the short
// form "<s>[@<version>]" / "<project>/<s>[@<version>]" (project defaults to
// GOOGLE_CLOUD_PROJECT). Version defaults to "latest".
//
// Credentials: GOOGLE_OAUTH_ACCESS_TOKEN, GOOGLE_APPLICATION_CREDENTIALS
// (service account key or gcloud user ADC), the gcloud ADC file, or the
// GCE/GKE metadata server (workload identity).
type GCP struct {
	Project  string
	Endpoint string // default https://secretmanager.googleapis.com
	Client   *http.Client

	// Token overrides the credential chain (tests).
	Token func(ctx context.Context) (string, error)

	mu      sync.Mutex
	tok     string
	expires time.Time
}

// GCPFromEnv configures GCP from the environment.
func GCPFromEnv() *GCP {
	return &GCP{
		Project:  firstEnv("GOOGLE_CLOUD_PROJECT", "GCLOUD_PROJECT", "CLOUDSDK_CORE_PROJECT"),
		Endpoint: strings.TrimRight(os.Getenv("GOOSE_GCP_SECRETMANAGER_ENDPOINT"), "/"),
		Client:   httpClient,
	}
}

func (g *GCP) Name() string { return "gcp" }

func (g *GCP) Configured() (bool, string) {
	src := "metadata server (if running on GCP)"
	switch {
	case os.Getenv("GOOGLE_OAUTH_ACCESS_TOKEN") != "":
		src = "access token"
	case os.Getenv("GOOGLE_APPLICATION_CREDENTIALS") != "":
		src = "GOOGLE_APPLICATION_CREDENTIALS"
	case adcFile() != "":
		src = "gcloud application-default credentials"
	}
	p := g.Project
	if p == "" {
		p = "no default project (use full resource names)"
	}
	return true, p + ", " + src
}

// resourceName expands short references to a full version resource name.
func (g *GCP) resourceName(ref string) (string, error) {
	ref = strings.Trim(ref, "/")
	if strings.HasPrefix(ref, "projects/") {
		parts := strings.Split(ref, "/")
		switch {
		case len(parts) == 4 && parts[2] == "secrets":
			return ref + "/versions/latest", nil
		case len(parts) == 6 && parts[2] == "secrets" && parts[4] == "versions":
			return ref, nil
		}
		return "", fmt.Errorf("expected projects/<p>/secrets/<s>[/versions/<v>], got %q", ref)
	}
	name, ver, _ := strings.Cut(ref, "@")
	ver = orDefault(ver, "latest")
	project := g.Project
	if p, s, ok := strings.Cut(name, "/"); ok {
		project, name = p, s
	}
	if project == "" {
		return "", errors.New("no project: use projects/<p>/secrets/<s> or set GOOGLE_CLOUD_PROJECT")
	}
	if name == "" || strings.Contains(name, "/") {
		return "", fmt.Errorf("bad secret reference %q", ref)
	}
	return "projects/" + project + "/secrets/" + name + "/versions/" + ver, nil
}

func (g *GCP) Fetch(ctx context.Context, ref string) (string, error) {
	name, err := g.resourceName(ref)
	if err != nil {
		return "", err
	}
	tok, err := g.accessToken(ctx)
	if err != nil {
		return "", err
	}
	ep := orDefault(g.Endpoint, "https://secretmanager.googleapis.com")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep+"/v1/"+name+":access", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	var out struct {
		Payload struct {
			Data string `json:"data"`
		} `json:"payload"`
	}
	if err := doJSON(g.client(), req, &out); err != nil {
		if statusOf(err) == http.StatusUnauthorized {
			g.mu.Lock()
			g.tok = ""
			g.mu.Unlock()
		}
		return "", err
	}
	b, err := base64.StdEncoding.DecodeString(out.Payload.Data)
	if err != nil {
		return "", fmt.Errorf("decode payload: %w", err)
	}
	return string(b), nil
}

func (g *GCP) client() *http.Client {
	if g.Client != nil {
		return g.Client
	}
	return httpClient
}

// ---- credentials ----

func (g *GCP) accessToken(ctx context.Context) (string, error) {
	if g.Token != nil {
		return g.Token(ctx)
	}
	if t := os.Getenv("GOOGLE_OAUTH_ACCESS_TOKEN"); t != "" {
		return t, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tok != "" && time.Until(g.expires) > time.Minute {
		return g.tok, nil
	}
	var (
		tok string
		ttl int
		err error
	)
	if f := orDefault(os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"), adcFile()); f != "" {
		tok, ttl, err = g.fileToken(ctx, f)
	} else {
		tok, ttl, err = g.metadataToken(ctx)
	}
	if err != nil {
		return "", err
	}
	g.tok, g.expires = tok, time.Now().Add(time.Duration(ttl)*time.Second)
	return tok, nil
}

func adcFile() string {
	dir := os.Getenv("CLOUDSDK_CONFIG")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".config", "gcloud")
	}
	f := filepath.Join(dir, "application_default_credentials.json")
	if _, err := os.Stat(f); err != nil {
		return ""
	}
	return f
}

type tokenResp struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
}

func (g *GCP) fileToken(ctx context.Context, path string) (string, int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	var f struct {
		Type         string `json:"type"`
		ClientEmail  string `json:"client_email"`
		PrivateKey   string `json:"private_key"`
		TokenURI     string `json:"token_uri"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return "", 0, fmt.Errorf("%s: %w", path, err)
	}
	tokenURI := orDefault(f.TokenURI, "https://oauth2.googleapis.com/token")
	var form url.Values
	switch f.Type {
	case "service_account":
		assertion, err := signJWT(f.ClientEmail, f.PrivateKey, tokenURI, time.Now())
		if err != nil {
			return "", 0, err
		}
		form = url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	case "authorized_user":
		form = url.Values{"grant_type": {"refresh_token"}, "client_id": {f.ClientID}, "client_secret": {f.ClientSecret}, "refresh_token": {f.RefreshToken}}
	default:
		return "", 0, fmt.Errorf("unsupported credential type %q in %s", f.Type, path)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, tokenURI, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out tokenResp
	if err := doJSON(g.client(), req, &out); err != nil {
		return "", 0, fmt.Errorf("google token exchange: %w", err)
	}
	return out.AccessToken, out.ExpiresIn, nil
}

func (g *GCP) metadataToken(ctx context.Context) (string, int, error) {
	host := orDefault(os.Getenv("GCE_METADATA_HOST"), "169.254.169.254")
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+"/computeMetadata/v1/instance/service-accounts/default/token", nil)
	req.Header.Set("Metadata-Flavor", "Google")
	var out tokenResp
	if err := doJSON(&http.Client{Timeout: 3 * time.Second}, req, &out); err != nil {
		return "", 0, fmt.Errorf("no GCP credentials (GOOGLE_APPLICATION_CREDENTIALS unset, metadata server: %v)", err)
	}
	return out.AccessToken, out.ExpiresIn, nil
}

func signJWT(email, keyPEM, aud string, now time.Time) (string, error) {
	blk, _ := pem.Decode([]byte(keyPEM))
	if blk == nil {
		return "", errors.New("service account private_key is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		if k1, err1 := x509.ParsePKCS1PrivateKey(blk.Bytes); err1 == nil {
			k, err = k1, nil
		} else {
			return "", err
		}
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return "", errors.New("service account key is not RSA")
	}
	enc := base64.RawURLEncoding
	hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{
		"iss": email, "aud": aud, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"scope": "https://www.googleapis.com/auth/cloud-platform",
	})
	unsigned := enc.EncodeToString(hdr) + "." + enc.EncodeToString(claims)
	h := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(nil, rk, crypto.SHA256, h[:])
	if err != nil {
		return "", err
	}
	return unsigned + "." + enc.EncodeToString(sig), nil
}
