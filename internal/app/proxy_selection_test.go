package app

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/service"
	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestObservedSelectionPinsProviderMember(t *testing.T) {
	for _, phase := range []string{
		"unchanged", "updated", "updating", "during discovery", "during write",
		"external replacement", "without adapter ID", "unrelated update",
		"other client completed", "other client in flight",
		"ambiguous", "unavailable metadata", "new duplicate",
	} {
		t.Run(phase, func(t *testing.T) {
			a, svc := installedApp(t)
			status := service.Status{State: "active", Active: true, PID: 42, StartTimestampMonotonic: 500}
			a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) { return status, ctx.Err() }}
			id, updated, selected := "adapter-1", "2026-11-06T00:00:00Z", "DIRECT"
			if phase == "without adapter ID" {
				id = ""
			}
			peer := func() *App {
				other, _ := testApp(t)
				other.Home, other.SettingsDir, other.Service = a.Home, a.SettingsDir, a.Service
				return other
			}
			original := a.HTTP.Transport
			writes, reads := 0, 0
			replacing := false
			duplicate, metadataFailed := phase == "ambiguous", phase == "unavailable metadata"
			a.HTTP.Transport = fixtureTransport(func(r *http.Request) (*http.Response, error) {
				reads++
				switch r.Method + " " + r.URL.Path {
				case "GET /proxies":
					if replacing {
						a.beginProxyChange(proxyScope{"provider", "remote"})()
						replacing = false
					}
					members := `"DIRECT","Same"`
					if duplicate {
						members += `,"Same"`
					}
					return proxyTestResponse(r, fmt.Sprintf(`{"proxies":{"Choice":{"type":"Selector","now":"%s","all":[%s]},"DIRECT":{"type":"Direct"}}}`, selected, members)), nil
				case "GET /providers/proxies":
					if metadataFailed {
						return nil, fmt.Errorf("provider metadata unavailable")
					}
					other := ""
					if duplicate {
						other = `{"name":"Same","type":"Socks5","id":"other-adapter"}`
					}
					return proxyTestResponse(r, fmt.Sprintf(`{"providers":{"remote":{"type":"Proxy","name":"remote","vehicleType":"HTTP","updatedAt":"%s","proxies":[{"name":"Same","type":"Socks5","id":"%s"}]},"other":{"type":"Proxy","name":"other","vehicleType":"File","proxies":[%s]}}}`, updated, id, other)), nil
				case "GET /providers/proxies/remote/Same":
					observed := id
					if phase == "other client completed" && id == "adapter-1" {
						// The member response is already on its way when another
						// client replaces the adapter without switching generations.
						other := peer()
						other.HTTP = a.HTTP
						testutil.NoError(t, other.updateProxyProvider(t.Context(), "remote", nil))
					}
					return proxyTestResponse(r, fmt.Sprintf(`{"type":"Socks5","id":"%s","name":"Same"}`, observed)), nil
				case "GET /providers/proxies/remote":
					return proxyTestResponse(r, fmt.Sprintf(`{"name":"remote","updatedAt":"%s"}`, updated)), nil
				case "PUT /providers/proxies/remote", "PUT /providers/proxies/other":
					if phase == "other client completed" {
						id = "adapter-2"
					}
					return proxyTestResponse(r, ""), nil
				case "PUT /proxies/Choice":
					writes++
					if phase == "during write" {
						a.beginProxyChange(proxyScope{"provider", "remote"})()
					}
					selected = "Same"
					return proxyTestResponse(r, ""), nil
				default:
					return original.RoundTrip(r)
				}
			})
			snapshot, err := a.Snapshot(t.Context())
			member, ok := snapshot.ProxyMembers.Lookup(snapshot.Proxies, "Choice", "Same")
			testutil.NoError(t, err)
			if duplicate || metadataFailed {
				if ok || metadataFailed != (snapshot.ProxyMembersDiagnostic != nil) {
					t.Fatal("fixture unexpectedly resolved a member")
				}
			} else if !ok || member.Provider != "remote" || member.Proxy.ID != id || member.ProviderUpdatedAt.IsZero() {
				t.Fatalf("fixture did not resolve the proxy member: %v, %v", err, snapshot.ProxyMembersDiagnostic)
			}
			var finish func()
			switch phase {
			case "other client in flight":
				finish = pendingProxyProviderUpdate(t, peer())
			case "updating":
				finish = a.beginProxyChange(proxyScope{"provider", "remote"})
			case "updated", "unrelated update", "ambiguous", "unavailable metadata", "new duplicate":
				metadataFailed = false
				target := "remote"
				if phase == "unrelated update" || phase == "new duplicate" {
					target = "other"
				}
				testutil.NoError(t, a.UpdateObservedProxyProvider(t.Context(), target, snapshot.Source))
				duplicate = duplicate || phase == "new duplicate"
			case "during discovery":
				replacing = true
			case "external replacement":
				id = "adapter-2"
			case "without adapter ID":
				updated = "2026-11-06T00:01:00Z"
			}
			reads = 0
			err = a.SelectObserved(t.Context(), snapshot.ProxySelection("Choice", "Same"))
			if finish != nil {
				finish()
			}
			if phase == "during write" {
				if writes != 1 || !diag.RequiresAttention(err) {
					t.Fatalf("replacement after dispatch lost an unconfirmed change: %v, PUT=%d", err, writes)
				}
				return
			}
			if phase == "unchanged" || phase == "unrelated update" {
				if err != nil || writes != 1 {
					t.Fatalf("unrelated change affected a valid selection: %v, PUT=%d", err, writes)
				}
				return
			}
			if err == nil || writes != 0 || (phase == "updated" || phase == "updating" || phase == "ambiguous" || phase == "unavailable metadata") && reads != 0 {
				t.Fatalf("stale member reached the controller: %v, requests=%d, PUT=%d", err, reads, writes)
			}
			next, err := a.Snapshot(t.Context())
			if err != nil || next.Source != snapshot.Source {
				t.Fatalf("expected the same process and configuration: %v", err)
			}
			if err := a.SelectObserved(t.Context(), next.ProxySelection("Choice", "Same")); err != nil || writes != 1 {
				t.Fatalf("fresh member unavailable: %v, PUT=%d", err, writes)
			}
		})
	}
}

func TestSlowPollYieldsToNodeCommit(t *testing.T) {
	for _, cancelRead := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel=%v", cancelRead), func(t *testing.T) {
			a, svc := installedApp(t)
			a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
				return service.Status{State: "active", Active: true, PID: 42, StartTimestampMonotonic: 500}, ctx.Err()
			}}
			synctest.Test(t, func(t *testing.T) {
				preparing := make(chan struct{})
				resume := make(chan struct{})
				now := "First"
				a.HTTP.Transport = fixtureTransport(func(req *http.Request) (*http.Response, error) {
					switch req.Method + " " + req.URL.Path {
					case "GET /proxies":
						if now == "First" {
							close(preparing)
							select {
							case <-resume:
							case <-req.Context().Done():
								return nil, req.Context().Err()
							}
						}
						return proxyTestResponse(req, fmt.Sprintf(`{"proxies":{"Choice":{"type":"Selector","now":"%s","all":["First","Next"]}}}`, now)), nil
					case "PUT /proxies/Choice":
						now = "Next"
						return proxyTestResponse(req, ""), nil
					default:
						return nil, fmt.Errorf("unexpected controller path %s", req.URL.Path)
					}
				})
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() { done <- a.Select(ctx, "Choice", "Next") }()
				<-preparing
				start := time.Now()
				poll := make(chan error, 1)
				var observed time.Time
				go func() {
					poll <- a.lockedRuntimePoll(t.Context(), 2*time.Second, func(context.Context) error {
						observed = time.Now()
						time.Sleep(3 * time.Second)
						return nil
					})
				}()
				time.Sleep(300 * time.Millisecond)
				if cancelRead {
					cancel()
				} else {
					close(resume)
				}
				err := <-done
				wait := time.Since(start)
				testutil.NoError(t, <-poll)
				if wait != 300*time.Millisecond || observed.Sub(start) != wait {
					t.Fatalf("selection returned after %v, slow poll started after %v", wait, observed.Sub(start))
				}
				if cancelRead {
					if err == nil || now != "First" {
						t.Fatal("cancelled read changed the selection")
					}
				} else {
					testutil.NoError(t, err)
					if now != "Next" {
						t.Fatal("missing selection")
					}
				}
			})
		})
	}
}
