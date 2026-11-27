package secrets

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestExtractField(t *testing.T) {
	cases := []struct{ raw, field, want, err string }{
		{`plain`, "", "plain", ""},
		{`{"password":"p1"}`, "", "p1", ""}, // single key unwrapped
		{`{"a":"1","b":"2"}`, "", `{"a":"1","b":"2"}`, ""},
		{`{"a":"1","b":2}`, "b", "2", ""},
		{`{"a":"1"}`, "z", "", `key "z" not found (available: a)`},
		{`nope`, "z", "", "not a JSON object"},
	}
	for _, c := range cases {
		got, err := extractField(c.raw, c.field)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s#%s: err %v, want %q", c.raw, c.field, err, c.err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s#%s = %q, %v; want %q", c.raw, c.field, got, err, c.want)
		}
	}
}

type fakeProvider struct {
	calls atomic.Int32
	val   string
	err   error
}

func (f *fakeProvider) Name() string               { return "fake" }
func (f *fakeProvider) Configured() (bool, string) { return true, "" }
func (f *fakeProvider) Fetch(context.Context, string) (string, error) {
	f.calls.Add(1)
	return f.val, f.err
}

func TestCacheAndStale(t *testing.T) {
	fp := &fakeProvider{val: `{"k":"v1"}`}
	x := NewExternal(fp)
	now := time.Unix(1000, 0)
	x.now = func() time.Time { return now }
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if v, err := x.Resolve(ctx, "fake", "a#k"); err != nil || v != "v1" {
			t.Fatalf("resolve: %q %v", v, err)
		}
	}
	if fp.calls.Load() != 1 {
		t.Fatalf("expected 1 backend call, got %d", fp.calls.Load())
	}
	// expired + backend down: stale value served
	now = now.Add(x.TTL + time.Second)
	fp.err = errors.New("down")
	if v, err := x.Resolve(ctx, "fake", "a#k"); err != nil || v != "v1" {
		t.Fatalf("stale: %q %v", v, err)
	}
	// fresh never serves stale
	if _, err := x.ResolveFresh(ctx, "fake", "a#k"); err == nil {
		t.Fatal("ResolveFresh should fail when the backend is down")
	}
	// beyond the stale window: error
	now = now.Add(x.StaleFor)
	if _, err := x.Resolve(ctx, "fake", "a#k"); err == nil {
		t.Fatal("expected error past stale window")
	}
	if _, err := x.Resolve(ctx, "nope", "a"); err == nil {
		t.Fatal("unknown provider should fail")
	}
}

func TestVaultTokenKV2Shorthand(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Vault-Token") != "root" || r.Header.Get("X-Vault-Namespace") != "team" {
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/v1/secret/data/app":
			io.WriteString(w, `{"data":{"data":{"password":"s3cr3t","user":"bob"},"metadata":{"version":3}}}`)
		case "/v1/kv1/app":
			io.WriteString(w, `{"data":{"token":"abc"}}`)
		default:
			w.WriteHeader(404)
			io.WriteString(w, `{"errors":[]}`)
		}
	}))
	defer srv.Close()
	v := &Vault{Addr: srv.URL, Token: "root", Namespace: "team", Client: srv.Client()}
	x := NewExternal(v)
	ctx := context.Background()
	for ref, want := range map[string]string{
		"secret/data/app#password": "s3cr3t",
		"secret/app#user":          "bob", // KV v2 shorthand
		"kv1/app":                  "abc", // KV v1, single key unwrapped
	} {
		got, err := x.ResolveFresh(ctx, "vault", ref)
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", ref, got, err, want)
		}
	}
	if _, err := x.ResolveFresh(ctx, "vault", "secret/missing#x"); err == nil {
		t.Error("missing path should fail")
	}
}

func TestVaultAppRoleRelogin(t *testing.T) {
	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth/approle/login":
			var in map[string]string
			json.NewDecoder(r.Body).Decode(&in)
			if in["role_id"] != "rid" || in["secret_id"] != "sid" {
				w.WriteHeader(400)
				return
			}
			n := logins.Add(1)
			json.NewEncoder(w).Encode(map[string]any{"auth": map[string]any{"client_token": "t" + string(rune('0'+n)), "lease_duration": 3600}})
		case "/v1/secret/data/app":
			if r.Header.Get("X-Vault-Token") != "t2" { // first token is "revoked"
				w.WriteHeader(403)
				return
			}
			io.WriteString(w, `{"data":{"data":{"k":"v"},"metadata":{}}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	v := &Vault{Addr: srv.URL, RoleID: "rid", SecretID: "sid", Client: srv.Client()}
	got, err := v.Fetch(context.Background(), "secret/data/app")
	if err != nil || got != `{"k":"v"}` {
		t.Fatalf("got %q %v", got, err)
	}
	if logins.Load() != 2 {
		t.Fatalf("expected re-login, logins=%d", logins.Load())
	}
}

// AWS SigV4 test suite: get-vanilla.
func TestSigV4Vector(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.amazonaws.com/", nil)
	ts, _ := time.Parse("20060102T150405Z", "20150830T123600Z")
	signV4(req, nil, awsCreds{AccessKey: "AKIDEXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}, "us-east-1", "service", ts)
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("signature mismatch\n got %s\nwant %s", got, want)
	}
}

func TestAWSFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Amz-Target") != "secretsmanager.GetSecretValue" ||
			!strings.Contains(r.Header.Get("Authorization"), "Credential=AK/") ||
			!strings.Contains(r.Header.Get("Authorization"), "/eu-west-1/secretsmanager/aws4_request") ||
			r.Header.Get("X-Amz-Security-Token") != "ST" {
			w.WriteHeader(403)
			io.WriteString(w, `{"message":"bad sig"}`)
			return
		}
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		switch in["SecretId"] {
		case "prod/db":
			if in["VersionStage"] == "AWSPREVIOUS" {
				io.WriteString(w, `{"SecretString":"{\"password\":\"old\"}"}`)
				return
			}
			io.WriteString(w, `{"SecretString":"{\"password\":\"pw\",\"user\":\"u\"}"}`)
		case "bin":
			io.WriteString(w, `{"SecretBinary":"`+base64.StdEncoding.EncodeToString([]byte("raw-bytes"))+`"}`)
		default:
			w.WriteHeader(400)
			io.WriteString(w, `{"__type":"ResourceNotFoundException"}`)
		}
	}))
	defer srv.Close()
	a := &AWS{Region: "eu-west-1", Endpoint: srv.URL, Client: srv.Client(),
		Creds: func(context.Context) (awsCreds, error) {
			return awsCreds{AccessKey: "AK", SecretKey: "SK", Token: "ST"}, nil
		}}
	x := NewExternal(a)
	ctx := context.Background()
	for ref, want := range map[string]string{
		"prod/db#password":                           "pw",
		"prod/db?version_stage=AWSPREVIOUS#password": "old",
		"bin": "raw-bytes",
	} {
		got, err := x.ResolveFresh(ctx, "aws", ref)
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", ref, got, err, want)
		}
	}
	if _, err := x.ResolveFresh(ctx, "aws", "missing"); err == nil || !strings.Contains(err.Error(), "ResourceNotFound") {
		t.Errorf("missing: %v", err)
	}
	// region taken from ARN
	a.Region = ""
	if _, err := x.ResolveFresh(ctx, "aws", "arn:aws:secretsmanager:eu-west-1:123:secret:prod/db"); err == nil || !strings.Contains(err.Error(), "ResourceNotFound") {
		t.Errorf("arn region: %v", err)
	}
}

func TestGCPResourceName(t *testing.T) {
	g := &GCP{Project: "def"}
	for in, want := range map[string]string{
		"db":                              "projects/def/secrets/db/versions/latest",
		"db@3":                            "projects/def/secrets/db/versions/3",
		"other/db":                        "projects/other/secrets/db/versions/latest",
		"projects/p/secrets/s":            "projects/p/secrets/s/versions/latest",
		"projects/p/secrets/s/versions/7": "projects/p/secrets/s/versions/7",
	} {
		got, err := g.resourceName(in)
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := (&GCP{}).resourceName("db"); err == nil {
		t.Error("expected error without project")
	}
}

func TestGCPServiceAccount(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	var tokenCalls atomic.Int32
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		parts := strings.Split(r.Form.Get("assertion"), ".")
		if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || len(parts) != 3 {
			w.WriteHeader(400)
			return
		}
		claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
		if !strings.Contains(string(claims), `"iss":"sa@p.iam.gserviceaccount.com"`) {
			w.WriteHeader(401)
			return
		}
		tokenCalls.Add(1)
		io.WriteString(w, `{"access_token":"ya29.x","expires_in":3600}`)
	})
	mux.HandleFunc("/v1/projects/p/secrets/s/versions/latest:access", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ya29.x" {
			w.WriteHeader(401)
			return
		}
		io.WriteString(w, `{"payload":{"data":"`+base64.StdEncoding.EncodeToString([]byte(`{"api_key":"K"}`))+`"}}`)
	})

	dir := t.TempDir()
	cred := filepath.Join(dir, "sa.json")
	b, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "sa@p.iam.gserviceaccount.com", "private_key": keyPEM, "token_uri": srv.URL + "/token"})
	os.WriteFile(cred, b, 0o600)
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", cred)
	t.Setenv("GOOGLE_OAUTH_ACCESS_TOKEN", "")

	g := &GCP{Endpoint: srv.URL, Client: srv.Client()}
	x := NewExternal(g)
	for i := 0; i < 2; i++ {
		got, err := x.ResolveFresh(context.Background(), "gcp", "projects/p/secrets/s#api_key")
		if err != nil || got != "K" {
			t.Fatalf("got %q %v", got, err)
		}
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("access token should be cached, exchanges=%d", tokenCalls.Load())
	}
}
