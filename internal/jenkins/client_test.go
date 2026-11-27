package jenkins

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeJenkins emulates the REST endpoints used by the bridge.
func fakeJenkins(t *testing.T) (*httptest.Server, *string) {
	var mu sync.Mutex
	var script string
	logParts := []string{"[Pipeline] node\n", "Running junit\n", "Finished: SUCCESS\n"}
	polls := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/crumbIssuer/api/json", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "s1"})
		fmt.Fprint(w, `{"crumb":"abc","crumbRequestField":"Jenkins-Crumb"}`)
	})
	needCrumb := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Jenkins-Crumb") != "abc" {
			http.Error(w, "No valid crumb", http.StatusForbidden)
			return false
		}
		if u, p, _ := r.BasicAuth(); u != "goose" || p != "pw" {
			http.Error(w, "auth", http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("/createItem", func(w http.ResponseWriter, r *http.Request) {
		if !needCrumb(w, r) {
			return
		}
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		script = string(b)
		mu.Unlock()
	})
	mux.HandleFunc("/job/goose-x/build", func(w http.ResponseWriter, r *http.Request) {
		if !needCrumb(w, r) {
			return
		}
		w.Header().Set("Location", "http://"+r.Host+"/queue/item/7/")
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("/queue/item/7/api/json", func(w http.ResponseWriter, r *http.Request) {
		polls++
		if polls < 2 {
			fmt.Fprint(w, `{"why":"waiting"}`)
			return
		}
		fmt.Fprint(w, `{"executable":{"number":3}}`)
	})
	mux.HandleFunc("/job/goose-x/3/logText/progressiveText", func(w http.ResponseWriter, r *http.Request) {
		start := r.URL.Query().Get("start")
		idx := map[string]int{"0": 0, "1": 1, "2": 2}[start]
		w.Header().Set("X-Text-Size", fmt.Sprint(idx+1))
		if idx < len(logParts)-1 {
			w.Header().Set("X-More-Data", "true")
		}
		fmt.Fprint(w, logParts[idx])
	})
	mux.HandleFunc("/job/goose-x/3/api/json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"result":"SUCCESS","building":false}`)
	})
	mux.HandleFunc("/job/goose-x/doDelete", func(w http.ResponseWriter, r *http.Request) {})
	return httptest.NewServer(mux), &script
}

func TestBridgeRun(t *testing.T) {
	srv, script := fakeJenkins(t)
	defer srv.Close()
	c := New(Config{URL: srv.URL, User: "goose", Token: "pw"})
	var out bytes.Buffer
	res, err := c.Run(context.Background(), RunRequest{JobName: "goose-x", Workspace: "/work/ws", Script: StepCall("junit", map[string]any{"testResults": "r/*.xml", "allowEmptyResults": true}),
		Env: map[string]string{"A": "it's"}}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if res != "SUCCESS" {
		t.Fatalf("result %s", res)
	}
	if !strings.Contains(out.String(), "Running junit") || !strings.Contains(out.String(), "Finished: SUCCESS") {
		t.Fatalf("log = %q", out.String())
	}
	for _, want := range []string{"ws(&#39;/work/ws&#39;)", "junit(allowEmptyResults: true, testResults: &#39;r/*.xml&#39;)", `A=it\&#39;s`} {
		if !strings.Contains(*script, want) {
			t.Errorf("job xml missing %s:\n%s", want, *script)
		}
	}
}

func TestGroovyValue(t *testing.T) {
	got := GroovyValue(map[string]any{"target": map[string]any{"reportDir": "cov", "keep": false}, "list": []any{"a", 1}})
	want := `[list: ['a', 1], target: [keep: false, reportDir: 'cov']]`
	if got != want {
		t.Fatalf("got %s", got)
	}
}
