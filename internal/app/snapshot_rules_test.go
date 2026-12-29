package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nelvko/lazyclash/internal/service"
	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestSnapshotRulesOnFirstReadAndSourceChange(t *testing.T) {
	a, svc := installedApp(t)
	serveConfigReadback(a, `{"mode":"rule","tun":{"enable":false}}`)
	var checks, reads int
	a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
		checks++
		return svc.Inspect(ctx)
	}}
	base := a.HTTP.Transport
	a.HTTP = &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/rules" {
			return base.RoundTrip(r)
		}
		reads++
		return proxyTestResponse(r, `{"rules":[{"index":0,"type":"Domain","payload":"live.example.invalid","proxy":"DIRECT","size":-1}]}`), nil
	})}

	s, err := a.SnapshotWithInitialRules(t.Context(), ConfigSource{})
	testutil.NoError(t, err)
	if s.InitialRules != nil || reads != 0 {
		t.Fatal("a stopped selection queried the controller")
	}
	svc.active = true
	s, err = a.Snapshot(t.Context())
	testutil.NoError(t, err)
	if s.InitialRules != nil || reads != 0 {
		t.Fatal("an ordinary status read fetched rules")
	}
	s, err = a.SnapshotWithInitialRules(t.Context(), s.Source)
	testutil.NoError(t, err)
	if s.InitialRules != nil || reads != 0 {
		t.Fatal("an unchanged source fetched rules")
	}
	checks = 0
	s, err = a.SnapshotWithInitialRules(t.Context(), ConfigSource{})
	testutil.NoError(t, err)
	rules := s.InitialRules
	if reads != 1 || checks != 2 || rules == nil || rules.Source != s.Source || rules.ObservedAt.IsZero() ||
		rules.State != "ready" || len(rules.Rules) != 1 || rules.Rules[0].Payload != "live.example.invalid" {
		t.Fatalf("startup read %d rule sets with %d checks, rules=%+v", reads, checks, rules)
	}
	raw, err := json.Marshal(s)
	testutil.NoError(t, err)
	if strings.Contains(string(raw), "live.example.invalid") || strings.Contains(string(raw), "InitialRules") {
		t.Fatal("rule data leaked into the status response")
	}
	previous := s.Source
	previous.Generation = "before-switch"
	s, err = a.SnapshotWithInitialRules(t.Context(), previous)
	testutil.NoError(t, err)
	if reads != 2 || s.InitialRules == nil || s.InitialRules.Source != s.Source {
		t.Fatal("a hot reload on the same process did not refresh the rules")
	}
}

func TestSnapshotRulesFollowRecheckedSource(t *testing.T) {
	a, _ := runningApp(t)
	serveConfigReadback(a, `{"mode":"rule","tun":{"enable":false}}`)
	base := a.HTTP.Transport
	var generation string
	var reads int
	a.HTTP = &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/rules" {
			return base.RoundTrip(r)
		}
		reads++
		if reads == 1 {
			generation = switchRuntimeGeneration(t, a)
			return proxyTestResponse(r, `{"rules":[{"index":0,"type":"Match","payload":"","proxy":"DIRECT","size":-1}]}`), nil
		}
		return proxyTestResponse(r, `{"rules":[]}`), nil
	})}
	s, err := a.SnapshotWithInitialRules(t.Context(), ConfigSource{})
	testutil.NoError(t, err)
	if reads != 2 || s.Source.Generation != generation || s.InitialRules == nil || s.InitialRules.Source != s.Source ||
		s.InitialRules.Rules == nil || len(s.InitialRules.Rules) != 0 {
		t.Fatalf("rules did not follow the fresh empty generation: reads=%d rules=%+v", reads, s.InitialRules)
	}
}

func TestSnapshotRulesKeepStatusAvailable(t *testing.T) {
	for _, mode := range []string{"slow", "malformed", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := runningApp(t)
			serveConfigReadback(a, `{"mode":"rule","tun":{"enable":false}}`)
			base := a.HTTP.Transport
			var reads int
			a.HTTP = &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/rules" {
					return base.RoundTrip(r)
				}
				reads++
				switch mode {
				case "slow":
					time.Sleep(150 * time.Millisecond)
					return proxyTestResponse(r, `{"rules":[]}`), r.Context().Err()
				case "timeout":
					<-r.Context().Done()
					return nil, r.Context().Err()
				}
				return proxyTestResponse(r, `{"rules":null}`), nil
			})}
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				s, err := a.SnapshotWithInitialRules(t.Context(), ConfigSource{})
				testutil.NoError(t, err)
				if reads != 1 || (s.InitialRules != nil) != (mode == "slow") || s.APIError != "" || s.Mode.Actual != "rule" || len(s.Groups) == 0 {
					t.Fatalf("unexpected snapshot: reads=%d rules=%v api=%q mode=%q groups=%d", reads, s.InitialRules != nil, s.APIError, s.Mode.Actual, len(s.Groups))
				}
				if elapsed := time.Since(start); elapsed > rulePrefetchTimeout {
					t.Fatalf("slow rule query delayed the switch by %s", elapsed)
				}
			})
		})
	}
}
