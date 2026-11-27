package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMatches(t *testing.T) {
	fin := func(status, prev string) Message { return Message{Event: "finished", Status: status, Previous: prev} }
	cases := []struct {
		on   []string
		m    Message
		want bool
	}{
		{nil, fin("failed", "success"), true},   // default: failure
		{nil, fin("success", "failed"), true},   // default: fixed
		{nil, fin("success", "success"), false}, // default ignores plain success
		{nil, Message{Event: "started"}, false}, // default ignores started
		{[]string{"started"}, Message{Event: "started"}, true},
		{[]string{"approval"}, Message{Event: "waiting"}, true},
		{[]string{"waiting"}, Message{Event: "waiting"}, true}, // alias
		{[]string{"always"}, Message{Event: "started"}, false}, // always = every finished run
		{[]string{"always"}, fin("cancelled", ""), true},
		{[]string{"failed"}, fin("failed", ""), true}, // alias
		{[]string{"changed"}, fin("failed", "success"), true},
		{[]string{"changed"}, fin("failed", "failed"), false},
		{[]string{"cancelled"}, fin("cancelled", "success"), true},
		{[]string{"success"}, Message{Status: "success"}, true}, // empty Event = finished (YAML back-compat)
	}
	for _, c := range cases {
		if got := Matches(c.on, c.m); got != c.want {
			t.Errorf("Matches(%v, %s/%s/%s) = %v, want %v", c.on, c.m.Event, c.m.Status, c.m.Previous, got, c.want)
		}
	}
}

func TestRuleClean(t *testing.T) {
	r := Rule{Name: " Ops ", Channel: "Email", Target: "a@x.io; b@x.io", Events: []string{"failed", "failure", "waiting"}}
	if err := r.Clean(); err != nil {
		t.Fatal(err)
	}
	if r.ID == "" || r.Name != "Ops" || r.Channel != "email" || r.Target != "a@x.io, b@x.io" {
		t.Errorf("cleaned rule = %+v", r)
	}
	if strings.Join(r.Events, ",") != "failure,approval" {
		t.Errorf("events = %v", r.Events)
	}
	bad := []Rule{
		{Name: "", Channel: "slack", Target: "https://x"},
		{Name: "n", Channel: "pager", Target: "https://x"},
		{Name: "n", Channel: "slack", Target: "not a url"},
		{Name: "n", Channel: "email", Target: "nope"},
		{Name: "n", Channel: "slack", Target: "https://x", Events: []string{"exploded"}},
	}
	for _, b := range bad {
		if err := b.Clean(); err == nil {
			t.Errorf("Clean(%+v) should fail", b)
		}
	}
	ok := Rule{Name: "n", Channel: "slack", Target: "${{ secrets.SLACK }}"}
	if err := ok.Clean(); err != nil || strings.Join(ok.Events, ",") != "failure,fixed" {
		t.Errorf("secret ref target: err=%v events=%v", err, ok.Events)
	}
}

func TestSendChannels(t *testing.T) {
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		got = append(got, m)
	}))
	defer srv.Close()
	m := Message{Event: "waiting", Pipeline: "api", Number: 7, Job: "deploy", Approval: "Ship to prod?", URL: "http://ci/runs/1"}
	for _, ch := range []string{ChannelSlack, ChannelDiscord, ChannelTeams, ChannelWebhook} {
		if err := Send(context.Background(), ch, srv.URL, SMTP{}, m); err != nil {
			t.Fatalf("%s: %v", ch, err)
		}
	}
	if got[0]["text"] != "api #7 is waiting for approval (deploy)" {
		t.Errorf("slack text = %v", got[0]["text"])
	}
	if c, _ := got[1]["content"].(string); !strings.Contains(c, "Ship to prod?") {
		t.Errorf("discord content = %q", c)
	}
	if got[2]["@type"] != "MessageCard" {
		t.Errorf("teams payload = %v", got[2])
	}
	if got[3]["event"] != "run.waiting" {
		t.Errorf("webhook event = %v", got[3]["event"])
	}
	if err := Send(context.Background(), ChannelEmail, "a@x.io", SMTP{}, m); err == nil {
		t.Error("email without SMTP should fail")
	}
}
