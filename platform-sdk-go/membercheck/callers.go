package membercheck

import "time"

// maxCallers bounds the per-caller bucket map. A caller is a name the asker
// chose, so without a bound a flood of distinct names is a memory leak.
const maxCallers = 10_000

// callerAllowed takes one token from the caller's bucket. With no per-caller
// rate configured everything is allowed.
func (c *Checker) callerAllowed(caller string, now time.Time) bool {
	if c.cfg.CallerRate <= 0 {
		return true
	}
	return c.callerBucket(caller, now).allow(now)
}

func (c *Checker) callerBucket(caller string, now time.Time) *bucket {
	c.callerMu.Lock()
	defer c.callerMu.Unlock()
	if b, ok := c.callers[caller]; ok {
		return b
	}
	if len(c.callers) >= maxCallers {
		for name, b := range c.callers {
			if b.idle(now) {
				delete(c.callers, name)
			}
		}
	}
	rate, burst := c.cfg.CallerRate, c.cfg.CallerBurst
	if r, ok := c.cfg.CallerRates[caller]; ok && r > 0 {
		rate = r
		if scaled := int(float64(c.cfg.CallerBurst) * r / c.cfg.CallerRate); scaled > burst {
			burst = scaled
		}
	}
	b := newBucket(rate, burst, now)
	c.callers[caller] = b
	return b
}
