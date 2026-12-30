# creator/internal/store

Postgres, pgx, hand-written SQL. No ORM — same reason as the wallet's store:
the invariants here are constraints, triggers and partial unique indexes, and
an `AutoMigrate` that does not know about them can drop them.

`migrations/0001_creator.sql` through `0008_domain_preference.sql` (`0005` adds
the images a server holds, `0006` the per-version memory and per-plan region,
`0007` the hosts an instance answers on, `0008` the owner's main address and the per-plan domain limit)
are the source of truth for the schema. This package writes to it; it never defines it.

## The three things worth reading closely

**A state change is a guarded UPDATE.** Every purchase transition is
`update ... where id = $1 and state = $from`. Never a read in Go followed by a
blind write. Two saga runners that both picked up the same `held` purchase would
otherwise both believe they were the one provisioning it; with the guard, one
update matches and the other is told `ErrStateMoved`, which is not a failure —
it is the answer that someone else got there first.

**Completion is one transaction.** `Complete` writes the subscription, the
instance and the purchase's final state together. Splitting them creates states
nobody can recover from: a completed purchase with no subscription is a customer
who paid and holds nothing; a subscription with no purchase pointing at it is
revenue nobody can explain. The schema refuses the first outright, and this
transaction is what stops the service from trying. Its arguments are also
checked against each other *before* the transaction opens, because three objects
that disagree about which purchase they belong to would otherwise be written
down and believed.

**The placement is pinned, not re-derived.** `0002_placement.sql` added
`purchases.server_id` because the saga's safety rests on a resumed step
re-sending a request identical to the one that may already have arrived. The
wallet keys are derived from the purchase id for exactly this reason. The
provision request was not: its server came from running placement, and placement
run a second time — against a fleet that has moved — can legitimately answer
with a different machine. A provisioner that deduplicates on the request rather
than on the key would then start a second container, on a second server, for one
purchase. Nobody would be billed for it and nothing would tear it down.

## Smaller decisions, and why

- **`used` is counted, not kept.** `Servers` derives each machine's load from
  the instances table. A counter the service increments is a counter that drifts
  the first time a process dies between starting an instance and bumping it.
- **A stale report is dropped in the WHERE clause**, not in Go. Reports arrive
  out of order; a read-then-write would let the older one win by arriving
  second. `Report` returns `applied=false` for a dropped report and an error for
  an instance nobody knows about — those are different things.
- **`observed = 'unknown'` cannot be reported.** "I have heard nothing" is the
  absence of a report, not a report, and the schema ties the two together.
- **Silence counts as unhealthy.** An instance nobody has heard from is not a
  running instance, and treating it as one is how a dead container keeps being
  billed.
- **`SavePlan` writes the price on update even though it cannot change it.**
  That puts it in front of the trigger that refuses to move it, so a caller
  trying to reprice a published plan gets an error instead of a success that
  changed nothing.
- **Go's zero time is SQL NULL.** A zero `time.Time` is "no time", not "the
  beginning of time". Written as `0001-01-01` a never-cancelled subscription
  would look cancelled a very long time ago, and every comparison against it
  would quietly succeed.
- **There is no public `CreateSubscription`.** A subscription is only ever born
  from a completed purchase, inside `Complete`'s transaction. A public
  constructor here would be an invitation to do it the other way.

## Tests

They run against a real Postgres, because half of what is tested lives in the
schema:

```
CREATOR_TEST_DSN='postgres://user:pass@localhost:5432/creator_test' go test ./internal/store/
```

Without the variable they skip. Apply all the migrations to that database first.
