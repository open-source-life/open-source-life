package mesh

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

const hlcTimeFormat = "2006-01-02T15:04:05.000000000Z"

// Clock generates fixed-width Hybrid Logical Clock timestamps whose ASCII
// lexicographical order is a strict total order across all nodes.
// Format: <YYYY-MM-DDTHH:MM:SS.nnnnnnnnnZ>-<4-hex-counter>-<nodeID>
type Clock struct {
	mu      sync.Mutex
	nodeID  string
	lastNs  int64
	counter uint16
	nowFn   func() time.Time
}

func NewClock(nodeID string) *Clock {
	return &Clock{nodeID: nodeID, nowFn: time.Now}
}

func (c *Clock) Next() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	nowNs := c.nowFn().UTC().UnixNano()
	if nowNs > c.lastNs {
		c.lastNs = nowNs
		c.counter = 0
	} else {
		c.counter++
	}
	return formatHLC(c.lastNs, c.counter, c.nodeID)
}

// Observe advances the local clock past a remote HLC so causal writes sort after it.
func (c *Clock) Observe(remote string) {
	remoteNs, remoteCounter, ok := parseHLC(remote)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	nowNs := c.nowFn().UTC().UnixNano()
	maxNs := nowNs
	if c.lastNs > maxNs {
		maxNs = c.lastNs
	}
	if remoteNs > maxNs {
		maxNs = remoteNs
	}
	switch {
	case maxNs == c.lastNs && maxNs == remoteNs:
		if remoteCounter > c.counter {
			c.counter = remoteCounter
		}
		c.counter++
	case maxNs == c.lastNs:
		c.counter++
	case maxNs == remoteNs:
		c.lastNs = remoteNs
		c.counter = remoteCounter + 1
	default:
		c.lastNs = maxNs
		c.counter = 0
	}
}

func formatHLC(ns int64, counter uint16, nodeID string) string {
	return fmt.Sprintf("%s-%04x-%s", time.Unix(0, ns).UTC().Format(hlcTimeFormat), counter, nodeID)
}

func parseHLC(s string) (int64, uint16, bool) {
	if len(s) < len(hlcTimeFormat)+6 {
		return 0, 0, false
	}
	t, err := time.Parse(hlcTimeFormat, s[:len(hlcTimeFormat)])
	if err != nil {
		return 0, 0, false
	}
	rest := s[len(hlcTimeFormat):]
	if !strings.HasPrefix(rest, "-") {
		return 0, 0, false
	}
	rest = rest[1:]
	dash := strings.IndexByte(rest, '-')
	if dash != 4 {
		return 0, 0, false
	}
	var counter uint16
	if _, err := fmt.Sscanf(rest[:4], "%04x", &counter); err != nil {
		return 0, 0, false
	}
	return t.UTC().UnixNano(), counter, true
}
