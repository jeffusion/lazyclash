package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/nelvko/lazyclash/internal/diag"
)

// Rule is one entry in Mihomo's effective matching order. Index is the core's
// zero-based position; Size is -1 when a record count does not apply.
type Rule struct {
	Index   int        `json:"index"`
	Type    string     `json:"type"`
	Payload string     `json:"payload"`
	Proxy   string     `json:"proxy"`
	Size    int        `json:"size"`
	Extra   *RuleExtra `json:"extra,omitempty"`
}

// RuleExtra is optional information supplied by a core's rule wrapper. Its
// absence does not imply a disabled rule or a known zero hit count.
type RuleExtra struct {
	Disabled  bool      `json:"disabled"`
	HitCount  uint64    `json:"hitCount"`
	HitAt     time.Time `json:"hitAt"`
	MissCount uint64    `json:"missCount"`
	MissAt    time.Time `json:"missAt"`
}

// Rules reads the effective rules without editing, sorting or expanding rule
// providers. Equal rules at different positions remain separate entries.
func (c Client) Rules(ctx context.Context) ([]Rule, error) {
	response, err := c.FetchRules(ctx)
	if err != nil {
		return nil, err
	}
	return response.Decode()
}

// RuleResponse owns a complete response, independent of the controller
// connection. Its decoding can overlap a local check of the source.
type RuleResponse struct{ raw []byte }

func (c Client) FetchRules(ctx context.Context) (RuleResponse, error) {
	raw, err := c.request(ctx, http.MethodGet, "/rules", nil)
	return RuleResponse{raw}, err
}

type wireRule struct {
	Index   *int       `json:"index"`
	Type    *string    `json:"type"`
	Payload *string    `json:"payload"`
	Proxy   *string    `json:"proxy"`
	Size    *int       `json:"size"`
	Extra   *RuleExtra `json:"extra,omitempty"`
}

type ruleList []wireRule

// A repeated field replaces the previous list. Reusing the slice would
// let entries inherit missing fields and metadata from an older array.
func (list *ruleList) UnmarshalJSON(raw []byte) error {
	// Bound speculative allocation for responses with large payloads.
	const estimatedRowBytes, maxPrealloc = 96, 32768
	entries := make([]wireRule, 0, min(len(raw)/estimatedRowBytes, maxPrealloc))
	if err := json.Unmarshal(raw, &entries); err != nil {
		return err
	}
	*list = entries
	return nil
}

func (r RuleResponse) Decode() ([]Rule, error) {
	invalid := diag.New("diagnostic.api.rulesResponse", "invalid Mihomo rules response")
	var response struct {
		Rules ruleList `json:"rules"`
	}
	// An empty array decodes to a non-nil slice. Missing and null are invalid.
	if json.Unmarshal(r.raw, &response) != nil || response.Rules == nil {
		return nil, invalid
	}
	rules := make([]Rule, 0, len(response.Rules))
	seen := make(map[int]bool, len(response.Rules))
	for _, entry := range response.Rules {
		if entry.Index == nil || *entry.Index < 0 || seen[*entry.Index] || entry.Type == nil || strings.TrimSpace(*entry.Type) == "" || entry.Payload == nil || entry.Proxy == nil || entry.Size == nil || *entry.Size < -1 {
			return nil, invalid
		}
		seen[*entry.Index] = true
		rules = append(rules, Rule{Index: *entry.Index, Type: *entry.Type, Payload: *entry.Payload, Proxy: *entry.Proxy, Size: *entry.Size, Extra: entry.Extra})
	}
	return rules, nil
}
