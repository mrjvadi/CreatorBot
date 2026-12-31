package botdb

import "fmt"

// Shard is one bots-Postgres cluster (or Dragonfly cluster) in one
// region, as recorded in the shard registry with its capacity.
type Shard struct {
	ID        string
	Region    string
	Kind      string // "postgres" or "dragonfly"
	Endpoint  string // pooler/gateway endpoint, never a node
	Capacity  int    // max instances
	Used      int
	State     string // accepting, full, draining, failed
	ReplicaOK bool   // same-region replica healthy
}

// PickShard chooses a shard in the instance's own region with free
// capacity. Full, draining or failed shards refuse; cross-region
// shards are never picked.
func PickShard(shards []Shard, in Instance, kind string) (Shard, error) {
	if _, _, err := in.names(); err != nil {
		return Shard{}, err
	}
	var best *Shard
	for i := range shards {
		s := &shards[i]
		if s.Region != in.Region || s.Kind != kind || s.State != "accepting" {
			continue
		}
		if s.ID == "" || s.Endpoint == "" || s.Capacity <= 0 || s.Used < 0 {
			continue
		}
		if s.Used >= s.Capacity {
			continue
		}
		if best == nil || s.Used < best.Used {
			best = s
		}
	}
	if best == nil {
		return Shard{}, fmt.Errorf("%w: no %s shard with free capacity in %s; add a shard in this region", ErrInvalid, kind, in.Region)
	}
	return *best, nil
}

// FailoverPlan is the same-region failover decision: promote the
// same-region replica behind the same endpoint and restart the bot
// on another server in the same region. Never another region.
type FailoverPlan struct {
	Region         string
	PromoteReplica bool
	RestartRegion  string
	Endpoint       string
}

func PlanFailover(s Shard, in Instance) (FailoverPlan, error) {
	if s.Region != in.Region {
		return FailoverPlan{}, fmt.Errorf("%w: failover stays in %s, shard is %s", ErrWrongRegion, in.Region, s.Region)
	}
	if s.Kind != "postgres" || s.Endpoint == "" {
		return FailoverPlan{}, fmt.Errorf("%w: failover needs a postgres shard with an endpoint", ErrInvalid)
	}
	if !s.ReplicaOK {
		return FailoverPlan{}, fmt.Errorf("%w: no healthy same-region replica; restore from the Telegram backup file with hash verified", ErrInvalid)
	}
	return FailoverPlan{Region: in.Region, PromoteReplica: true, RestartRegion: in.Region, Endpoint: s.Endpoint}, nil
}
