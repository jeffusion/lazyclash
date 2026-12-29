package tun

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestNormalizeExclusions(t *testing.T) {
	if got, err := NormalizeExclusions(nil); err != nil || got != nil {
		t.Fatal(got, err)
	}
	got, err := NormalizeExclusions([]string{" 2001:DB8::/32 ", "10.0.0.0/8", "2001:db8::/32"})
	if err != nil || !slices.Equal(got, []string{"2001:db8::/32", "10.0.0.0/8"}) {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"", "10.0.0.1", "10.0.0.1/8", "2001:db8::1/64", "0.0.0.0/0", "::/0", "::ffff:192.0.2.0/120", "198.18.0.2/32", "198.18.0.0/15", "fdfe:dcba:9876::2/128", "fc00::/7"} {
		if _, err := NormalizeExclusions([]string{bad}); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	var values []string
	for i := range 17 {
		values = append(values, fmt.Sprintf("192.0.2.%d/32", i))
	}
	if !validExclusions(values[:16]) || validExclusions(values) {
		t.Fatal("wrong exclusion limit")
	}
}

func TestExclusionsRequireAwareHelper(t *testing.T) {
	for _, values := range [][]string{nil, {"10.0.0.0/8"}} {
		client := Client{ExcludeCIDRs: values}
		raw, err := json.Marshal(client.identity())
		testutil.NoError(t, err)
		var legacy struct {
			Verb, Service, Instance, Key, Operation string
			PID                                     int
			StartTicks                              uint64
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&legacy); (err == nil) != (len(values) == 0) {
			t.Fatal("unexpected old helper result", err)
		}
	}
}

func TestDestinationRules(t *testing.T) {
	for _, uid := range []int{501, 0} {
		l, n := tunFixture(t, uid)
		l.excludeCIDRs = []string{"10.0.0.0/8", "192.0.2.1/32", "2001:db8::/48", "2001:db8::1/128"}
		n.policy.ExcludeCIDRs = l.excludeCIDRs
		ctx := t.Context()
		testutil.NoError(t, l.Prepare(ctx))
		testutil.NoError(t, l.Commit(ctx))
		base := n.policy.Resources.Rule
		for i, family := range families {
			rules := n.policy.policy(family)
			if !slices.Equal(rules[0].args, []string{"priority", fmt.Sprint(base + 10), "nop"}) {
				t.Fatal("missing jump target")
			}
			start, offset, owner := 1, 1, " uidrange 501-501"
			if uid == 0 {
				start, offset, owner = 2, 1, ""
				if !strings.Contains(strings.Join(rules[1].args, " "), "uidrange 992-992 goto") {
					t.Fatal("core exception changed")
				}
			}
			for j, rule := range rules[start : start+2] {
				dst := l.excludeCIDRs[2*i+j]
				want := fmt.Sprintf("priority %d iif lo to %s%s goto %d", base+offset, dst, owner, base+10)
				if strings.Join(rule.args, " ") != want {
					t.Fatal(rule.args, want)
				}
				addr, bits, _ := strings.Cut(dst, "/")
				if !strings.Contains(string(rule.fingerprint), `"dst":"`+addr+`"`) || strings.Contains(string(rule.fingerprint), `"dstlen":`+bits) != (j == 0) {
					t.Fatal(string(rule.fingerprint))
				}
			}
			if rules[start+2].args[1] != fmt.Sprint(base+offset+1) {
				t.Fatal("capture must follow exclusions")
			}
		}
		testutil.NoError(t, l.Withdraw(ctx))
		testutil.NoError(t, l.Commit(ctx))
		testutil.NoError(t, l.Cleanup(ctx))
	}
}

func TestExclusionRecovery(t *testing.T) {
	for _, scenario := range []string{"partial", "duplicate", "foreign", "changed", "invalid"} {
		t.Run(scenario, func(t *testing.T) {
			l, n := tunFixture(t, 501)
			ctx := t.Context()
			l.excludeCIDRs = []string{"10.0.0.0/8", "172.16.0.0/12"}
			n.policy.ExcludeCIDRs = l.excludeCIDRs
			testutil.NoError(t, l.Prepare(ctx))
			if scenario == "partial" {
				n.fail = "-4 rule add " + strings.Join(n.policy.policy("-4")[2].args, " ")
				if l.Commit(ctx) == nil || len(n.rules["-4"]) != 2 {
					t.Fatal("expected interrupted publication")
				}
			} else {
				testutil.NoError(t, l.Commit(ctx))
			}
			before := len(n.mutations)
			switch scenario {
			case "duplicate":
				n.rules["-4"][2] = n.rules["-4"][1]
			case "foreign":
				n.rules["-4"][1] = bytes.ReplaceAll(n.rules["-4"][1], []byte("10.0.0.0"), []byte("11.0.0.0"))
			case "invalid":
				c, old, err := l.claim()
				testutil.NoError(t, err)
				c.ExcludeCIDRs = []string{"::/0"}
				testutil.NoError(t, l.save(c, old))
			case "changed", "partial":
				l.excludeCIDRs = nil // recovery must use the persisted claim
				if !errors.Is(l.CheckConflict(ctx), errExclusionsChanged) || !errors.Is(l.Prepare(ctx), errExclusionsChanged) || !errors.Is(l.Commit(ctx), errExclusionsChanged) || l.Verify(ctx) == nil || len(n.mutations) != before {
					t.Fatal("reused session with different exclusions")
				}
				testutil.NoError(t, l.Cleanup(ctx))
				return
			}
			if l.Verify(ctx) == nil || l.Cleanup(ctx) == nil || len(n.mutations) != before {
				t.Fatal("accepted changed policy")
			}
		})
	}
}
