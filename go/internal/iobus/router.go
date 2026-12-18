package iobus

import (
	"encoding/json"
	"os"
	"sort"
	"sync"
)

const defaultRoutesJSON = `{
  "routes": [
    {
      "pattern": "core.url.open",
      "outputs": ["broadcast_emitter.sh", "file_sink.py"]
    },
    {
      "pattern": "agent.task.*",
      "outputs": ["notify_tray.sh", "file_sink.py"]
    },
    {
      "pattern": "system.error",
      "outputs": ["notify_tray.sh", "file_sink.py"]
    },
    {
      "pattern": "external.*",
      "outputs": ["file_sink.py"]
    }
  ]
}`

type routesFileSpec struct {
	Routes []struct {
		Pattern string   `json:"pattern"`
		Outputs []string `json:"outputs"`
	} `json:"routes"`
}

// SubscriberRouter matches event names to subscriber destinations using fnmatch wildcards.
type SubscriberRouter struct {
	mu     sync.RWMutex
	routes map[string][]string
}

// NewSubscriberRouter creates a router, loading routes from routesFile if non-empty and present,
// or from embedded defaults if useDefaults is true and routesFile is empty.
func NewSubscriberRouter(routesFile string, useDefaults bool) *SubscriberRouter {
	r := &SubscriberRouter{routes: make(map[string][]string)}
	if routesFile != "" {
		if _, err := os.Stat(routesFile); err == nil {
			_ = r.LoadRoutes(routesFile)
		}
	} else if useDefaults {
		_ = r.loadRoutesBytes([]byte(defaultRoutesJSON))
	}
	return r
}

func (r *SubscriberRouter) loadRoutesBytes(raw []byte) error {
	var spec routesFileSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return err
	}
	for _, entry := range spec.Routes {
		if entry.Pattern != "" {
			r.Subscribe(entry.Pattern, entry.Outputs)
		}
	}
	return nil
}

// LoadRoutes loads route mappings from a JSON file.
func (r *SubscriberRouter) LoadRoutes(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return r.loadRoutesBytes(raw)
}

// Subscribe associates one or more output targets with a wildcard pattern.
func (r *SubscriberRouter) Subscribe(pattern string, outputs []string) {
	if r == nil || pattern == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.routes == nil {
		r.routes = make(map[string][]string)
	}
	cur := r.routes[pattern]
	for _, out := range outputs {
		found := false
		for _, ex := range cur {
			if ex == out {
				found = true
				break
			}
		}
		if !found {
			cur = append(cur, out)
		}
	}
	r.routes[pattern] = cur
}

// GetDestinations returns sorted, deduplicated output targets matching eventType.
func (r *SubscriberRouter) GetDestinations(eventType string) []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	seen := make(map[string]struct{})
	for pat, outs := range r.routes {
		if WildcardMatch(pat, eventType) {
			for _, o := range outs {
				seen[o] = struct{}{}
			}
		}
	}
	r.mu.RUnlock()
	res := make([]string, 0, len(seen))
	for o := range seen {
		res = append(res, o)
	}
	sort.Strings(res)
	return res
}

// WildcardMatch implements fnmatch-style glob matching (* matches any sequence including '/').
func WildcardMatch(pattern, s string) bool {
	pi, si := 0, 0
	starIdx, matchIdx := -1, 0
	for si < len(s) {
		if pi < len(pattern) && (pattern[pi] == '?' || pattern[pi] == s[si]) {
			pi++
			si++
		} else if pi < len(pattern) && pattern[pi] == '*' {
			starIdx = pi
			matchIdx = si
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			si = matchIdx
		} else {
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}
