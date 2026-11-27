package secrets

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// AWS reads secrets from AWS Secrets Manager.
//
// Reference: "<name-or-arn>[#key]", optionally "?version_stage=AWSPREVIOUS"
// or "?version_id=..." before the "#". The region comes from the ARN, else
// AWS_REGION / AWS_DEFAULT_REGION.
//
// Credentials follow the standard chain: AWS_ACCESS_KEY_ID/AWS_SECRET_ACCESS_KEY
// (+AWS_SESSION_TOKEN), web identity (EKS IRSA: AWS_WEB_IDENTITY_TOKEN_FILE +
// AWS_ROLE_ARN), the shared credentials file (AWS_PROFILE), ECS task role and
// EC2 instance metadata (IMDSv2).
type AWS struct {
	Region   string
	Endpoint string // override, e.g. LocalStack (AWS_ENDPOINT_URL_SECRETS_MANAGER)
	Client   *http.Client

	// Creds overrides the credential chain (tests).
	Creds func(ctx context.Context) (awsCreds, error)

	mu    sync.Mutex
	cache awsCreds
}

type awsCreds struct {
	AccessKey, SecretKey, Token string
	Expires                     time.Time
	Source                      string
}

// AWSFromEnv configures AWS from the environment.
func AWSFromEnv() *AWS {
	return &AWS{
		Region:   firstEnv("AWS_REGION", "AWS_DEFAULT_REGION"),
		Endpoint: strings.TrimRight(firstEnv("AWS_ENDPOINT_URL_SECRETS_MANAGER", "AWS_ENDPOINT_URL"), "/"),
		Client:   httpClient,
	}
}

func (a *AWS) Name() string { return "aws" }

func (a *AWS) Configured() (bool, string) {
	src := ""
	switch {
	case os.Getenv("AWS_ACCESS_KEY_ID") != "":
		src = "environment keys"
	case os.Getenv("AWS_WEB_IDENTITY_TOKEN_FILE") != "":
		src = "web identity"
	case os.Getenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI") != "" || os.Getenv("AWS_CONTAINER_CREDENTIALS_FULL_URI") != "":
		src = "ECS task role"
	case sharedCredsFile() != "":
		src = "shared credentials file"
	default:
		src = "instance metadata (if running on EC2)"
	}
	region := a.Region
	if region == "" {
		region = "region from ARN only (set AWS_REGION)"
	}
	return true, region + ", " + src
}

func (a *AWS) Fetch(ctx context.Context, ref string) (string, error) {
	id, query, _ := strings.Cut(ref, "?")
	body := map[string]string{"SecretId": id}
	if query != "" {
		q, err := url.ParseQuery(query)
		if err != nil {
			return "", fmt.Errorf("bad reference options: %w", err)
		}
		if s := q.Get("version_stage"); s != "" {
			body["VersionStage"] = s
		}
		if s := q.Get("version_id"); s != "" {
			body["VersionId"] = s
		}
	}
	creds, err := a.credentials(ctx)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	region := a.Region // may have been filled in from instance metadata
	a.mu.Unlock()
	if strings.HasPrefix(id, "arn:") {
		if parts := strings.Split(id, ":"); len(parts) > 4 && parts[3] != "" {
			region = parts[3]
		}
	}
	if region == "" {
		return "", errors.New("no region: use a full ARN or set AWS_REGION")
	}
	endpoint := a.Endpoint
	if endpoint == "" {
		endpoint = "https://secretsmanager." + region + ".amazonaws.com"
	}
	payload, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", "secretsmanager.GetSecretValue")
	signV4(req, payload, creds, region, "secretsmanager", time.Now().UTC())
	var out struct {
		SecretString *string `json:"SecretString"`
		SecretBinary *string `json:"SecretBinary"`
	}
	if err := doJSON(a.client(), req, &out); err != nil {
		if statusOf(err) == http.StatusBadRequest || statusOf(err) == http.StatusForbidden {
			a.mu.Lock()
			a.cache = awsCreds{} // credentials may have rotated
			a.mu.Unlock()
		}
		return "", err
	}
	switch {
	case out.SecretString != nil:
		return *out.SecretString, nil
	case out.SecretBinary != nil:
		b, err := base64.StdEncoding.DecodeString(*out.SecretBinary)
		return string(b), err
	}
	return "", errors.New("secret has no value")
}

func (a *AWS) client() *http.Client {
	if a.Client != nil {
		return a.Client
	}
	return httpClient
}

// ---- credential chain ----

func (a *AWS) credentials(ctx context.Context) (awsCreds, error) {
	if a.Creds != nil {
		return a.Creds(ctx)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cache.AccessKey != "" && (a.cache.Expires.IsZero() || time.Until(a.cache.Expires) > 2*time.Minute) {
		return a.cache, nil
	}
	c, err := a.loadCreds(ctx)
	if err != nil {
		return awsCreds{}, err
	}
	a.cache = c
	return c, nil
}

func (a *AWS) loadCreds(ctx context.Context) (awsCreds, error) {
	if k := os.Getenv("AWS_ACCESS_KEY_ID"); k != "" {
		return awsCreds{AccessKey: k, SecretKey: os.Getenv("AWS_SECRET_ACCESS_KEY"), Token: os.Getenv("AWS_SESSION_TOKEN"), Source: "env"}, nil
	}
	if f := os.Getenv("AWS_WEB_IDENTITY_TOKEN_FILE"); f != "" && os.Getenv("AWS_ROLE_ARN") != "" {
		return a.webIdentity(ctx, f, os.Getenv("AWS_ROLE_ARN"))
	}
	if c, ok := sharedCreds(); ok {
		return c, nil
	}
	if rel := os.Getenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI"); rel != "" {
		return a.containerCreds(ctx, "http://169.254.170.2"+rel)
	}
	if full := os.Getenv("AWS_CONTAINER_CREDENTIALS_FULL_URI"); full != "" {
		return a.containerCreds(ctx, full)
	}
	if c, err := a.imds(ctx); err == nil {
		return c, nil
	}
	return awsCreds{}, errors.New("no AWS credentials found (env, web identity, shared file, ECS or EC2 metadata)")
}

func (a *AWS) webIdentity(ctx context.Context, file, role string) (awsCreds, error) {
	tok, err := os.ReadFile(file)
	if err != nil {
		return awsCreds{}, err
	}
	region := a.Region
	host := "https://sts.amazonaws.com"
	if region != "" {
		host = "https://sts." + region + ".amazonaws.com"
	}
	q := url.Values{
		"Action": {"AssumeRoleWithWebIdentity"}, "Version": {"2011-06-15"},
		"RoleArn": {role}, "RoleSessionName": {orDefault(os.Getenv("AWS_ROLE_SESSION_NAME"), "plumber")},
		"WebIdentityToken": {strings.TrimSpace(string(tok))},
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, host+"/", strings.NewReader(q.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.client().Do(req)
	if err != nil {
		return awsCreds{}, err
	}
	defer resp.Body.Close()
	var out struct {
		Result struct {
			Credentials struct {
				AccessKeyID     string    `xml:"AccessKeyId"`
				SecretAccessKey string    `xml:"SecretAccessKey"`
				SessionToken    string    `xml:"SessionToken"`
				Expiration      time.Time `xml:"Expiration"`
			} `xml:"Credentials"`
		} `xml:"AssumeRoleWithWebIdentityResult"`
	}
	if resp.StatusCode != 200 {
		return awsCreds{}, fmt.Errorf("sts AssumeRoleWithWebIdentity: HTTP %d", resp.StatusCode)
	}
	if err := xml.NewDecoder(resp.Body).Decode(&out); err != nil {
		return awsCreds{}, err
	}
	c := out.Result.Credentials
	return awsCreds{AccessKey: c.AccessKeyID, SecretKey: c.SecretAccessKey, Token: c.SessionToken, Expires: c.Expiration, Source: "web identity"}, nil
}

type awsJSONCreds struct {
	AccessKeyID     string    `json:"AccessKeyId"`
	SecretAccessKey string    `json:"SecretAccessKey"`
	Token           string    `json:"Token"`
	Expiration      time.Time `json:"Expiration"`
}

func (a *AWS) containerCreds(ctx context.Context, u string) (awsCreds, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	auth := os.Getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN")
	if f := os.Getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE"); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			auth = strings.TrimSpace(string(b))
		}
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	var c awsJSONCreds
	if err := doJSON(a.client(), req, &c); err != nil {
		return awsCreds{}, fmt.Errorf("ECS credentials: %w", err)
	}
	return awsCreds{AccessKey: c.AccessKeyID, SecretKey: c.SecretAccessKey, Token: c.Token, Expires: c.Expiration, Source: "ecs"}, nil
}

func (a *AWS) imds(ctx context.Context) (awsCreds, error) {
	const base = "http://169.254.169.254/latest"
	cl := &http.Client{Timeout: 2 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPut, base+"/api/token", nil)
	req.Header.Set("X-aws-ec2-metadata-token-ttl-seconds", "21600")
	resp, err := cl.Do(req)
	if err != nil {
		return awsCreds{}, err
	}
	tokB := new(bytes.Buffer)
	tokB.ReadFrom(resp.Body)
	resp.Body.Close()
	tok := tokB.String()
	get := func(p string) (string, error) {
		r, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+p, nil)
		r.Header.Set("X-aws-ec2-metadata-token", tok)
		resp, err := cl.Do(r)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b := new(bytes.Buffer)
		b.ReadFrom(resp.Body)
		if resp.StatusCode != 200 {
			return "", fmt.Errorf("imds HTTP %d", resp.StatusCode)
		}
		return strings.TrimSpace(b.String()), nil
	}
	role, err := get("/meta-data/iam/security-credentials/")
	if err != nil {
		return awsCreds{}, err
	}
	role, _, _ = strings.Cut(role, "\n")
	raw, err := get("/meta-data/iam/security-credentials/" + role)
	if err != nil {
		return awsCreds{}, err
	}
	var c awsJSONCreds
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return awsCreds{}, err
	}
	if a.Region == "" {
		if r, err := get("/meta-data/placement/region"); err == nil {
			a.Region = r
		}
	}
	return awsCreds{AccessKey: c.AccessKeyID, SecretKey: c.SecretAccessKey, Token: c.Token, Expires: c.Expiration, Source: "imds"}, nil
}

func sharedCredsFile() string {
	f := os.Getenv("AWS_SHARED_CREDENTIALS_FILE")
	if f == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		f = filepath.Join(home, ".aws", "credentials")
	}
	if _, err := os.Stat(f); err != nil {
		return ""
	}
	return f
}

// sharedCreds reads static keys for AWS_PROFILE (default "default").
func sharedCreds() (awsCreds, bool) {
	f := sharedCredsFile()
	if f == "" {
		return awsCreds{}, false
	}
	fh, err := os.Open(f)
	if err != nil {
		return awsCreds{}, false
	}
	defer fh.Close()
	want := orDefault(os.Getenv("AWS_PROFILE"), "default")
	var c awsCreds
	in := false
	sc := bufio.NewScanner(fh)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || l[0] == '#' || l[0] == ';' {
			continue
		}
		if strings.HasPrefix(l, "[") {
			in = strings.TrimSpace(strings.Trim(l, "[]")) == want
			continue
		}
		if !in {
			continue
		}
		k, v, _ := strings.Cut(l, "=")
		switch strings.TrimSpace(k) {
		case "aws_access_key_id":
			c.AccessKey = strings.TrimSpace(v)
		case "aws_secret_access_key":
			c.SecretKey = strings.TrimSpace(v)
		case "aws_session_token":
			c.Token = strings.TrimSpace(v)
		}
	}
	c.Source = "shared file"
	return c, c.AccessKey != "" && c.SecretKey != ""
}

// ---- SigV4 ----

func signV4(req *http.Request, payload []byte, c awsCreds, region, service string, t time.Time) {
	amzDate := t.Format("20060102T150405Z")
	day := t.Format("20060102")
	ph := sha256.Sum256(payload)
	payloadHash := hex.EncodeToString(ph[:])
	req.Header.Set("X-Amz-Date", amzDate)
	if c.Token != "" {
		req.Header.Set("X-Amz-Security-Token", c.Token)
	}
	host := req.URL.Host
	req.Host = host

	names := []string{"host"}
	vals := map[string]string{"host": host}
	for k := range req.Header {
		lk := strings.ToLower(k)
		if lk == "content-type" || strings.HasPrefix(lk, "x-amz-") {
			names = append(names, lk)
			vals[lk] = strings.TrimSpace(req.Header.Get(k))
		}
	}
	sort.Strings(names)
	var ch strings.Builder
	for _, n := range names {
		ch.WriteString(n + ":" + vals[n] + "\n")
	}
	signed := strings.Join(names, ";")
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	canonical := strings.Join([]string{req.Method, path, req.URL.Query().Encode(), ch.String(), signed, payloadHash}, "\n")
	scope := day + "/" + region + "/" + service + "/aws4_request"
	ch2 := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(ch2[:])
	k := hmacSHA(hmacSHA(hmacSHA(hmacSHA([]byte("AWS4"+c.SecretKey), day), region), service), "aws4_request")
	sig := hex.EncodeToString(hmacSHA(k, toSign))
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", c.AccessKey, scope, signed, sig))
}

func hmacSHA(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}
