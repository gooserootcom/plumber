package pipeline

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCronForms(t *testing.T) {
	s, err := Parse([]byte(`
on:
  timezone: Europe/Berlin
  cron:
    - "0 2 * * *"
    - { schedule: "0 9 * * 1-5", timezone: Asia/Kolkata, branch: develop, params: { suite: full }, catch_up: true }
  poll: 5m
jobs: { a: { steps: [x] } }
`))
	if err != nil {
		t.Fatal(err)
	}
	c := s.On.Cron
	if len(c) != 2 || c[0].Schedule != "0 2 * * *" || c[1].Timezone != "Asia/Kolkata" || c[1].Branch != "develop" || c[1].Params["suite"] != "full" || !c[1].CatchUp {
		t.Fatalf("parsed %+v", c)
	}
	if got := c[0].Expr(s.On.Timezone); got != "CRON_TZ=Europe/Berlin 0 2 * * *" {
		t.Errorf("default timezone not applied: %q", got)
	}
	if got := c[1].Expr(s.On.Timezone); got != "CRON_TZ=Asia/Kolkata 0 9 * * 1-5" {
		t.Errorf("entry timezone should win: %q", got)
	}
	// 09:00 in Kolkata is 03:30 UTC.
	next, err := c[1].Next("", time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), 1) // a Monday
	if err != nil || len(next) != 1 || next[0].UTC().Format("15:04") != "03:30" {
		t.Errorf("next = %v %v", next, err)
	}
	// A single string is still accepted.
	s2, err := Parse([]byte("on: { cron: '@daily' }\njobs: { a: { steps: [x] } }"))
	if err != nil || len(s2.On.Cron) != 1 || s2.On.Cron[0].Schedule != "@daily" {
		t.Fatalf("%v %+v", err, s2)
	}
}

func TestCronJSONKeepsSimpleEntriesAsStrings(t *testing.T) {
	b, _ := json.Marshal(CronList{{Schedule: "0 2 * * *"}, {Schedule: "@hourly", CatchUp: true}})
	if string(b) != `["0 2 * * *",{"schedule":"@hourly","catch_up":true}]` {
		t.Fatalf("json = %s", b)
	}
	var back CronList
	if err := json.Unmarshal(b, &back); err != nil || len(back) != 2 || !back[1].CatchUp || back[0].Schedule != "0 2 * * *" {
		t.Fatalf("%v %+v", err, back)
	}
	s, _, _, err := Decode([]byte("on:\n  cron:\n    - '0 2 * * *'\n    - { schedule: '@hourly', timezone: UTC }\njobs: { a: { steps: [x] } }\n"))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := Render(s, nil)
	if !strings.Contains(out, "- 0 2 * * *") || !strings.Contains(out, "timezone: UTC") {
		t.Errorf("render:\n%s", out)
	}
}

func TestScheduleValidation(t *testing.T) {
	bad := map[string]string{
		"on: { cron: ['not a cron'] }":                                "invalid schedule",
		"on: { cron: [{ schedule: '@daily', timezone: Mars/Base }] }": "not a known timezone",
		"on: { timezone: Nowhere, cron: ['@daily'] }":                 "on.timezone",
		"on: { cron: [{ timezone: UTC }] }":                           "schedule is required",
		"on: { cron: [{ schedule: '@daily', when: x }] }":             "field when not found",
		"on: { poll: 30s }":                                           "too short",
		"on: { poll: often }":                                         "neither an interval",
	}
	for src, want := range bad {
		_, err := Parse([]byte(src + "\njobs: { a: { steps: [x] } }"))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", src, err, want)
		}
	}
	for in, want := range map[string]string{"5m": "@every 5m0s", "1h": "@every 1h0m0s", "*/10 * * * *": "*/10 * * * *", "@hourly": "@hourly"} {
		if got, err := PollExpr(in); err != nil || got != want {
			t.Errorf("PollExpr(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}
