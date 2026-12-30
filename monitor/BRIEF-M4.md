# M4 «test bot»: the change needed in creator

Built 2026-12-23 (creator/internal/api/support.go); `.find` and `.restart` came with it. creator holds the token, so creator does the checking and returns
only verdicts.

## Operation
- Subject: `svc.v1.creator.instance.check` (new, `platform-contracts/creator/v1`)
- Served by: creator, queue `creator-workers`
- Asked by: `monitor` (and `panel` for M6): add to `monitor()` publish and to
  `consoleCreatorSubjects` in `platform-nats`
- Authorisation: any caller with a valid service key (`a.service`), with
  `User` set it must own the instance (as `svc.v1.creator.instance`)

```go
type CheckRequest struct { Caller Caller; Instance string; User string }
type CheckStep struct {
    Step   string // container | health | telegram | updates | database | activity
    Result string // ok | bad | unknown
    Code   string // fixed word, e.g. "exited", "unauthorized", "timeout"; never free text
}
type CheckReply struct { Instance string; At time.Time; Steps []CheckStep; LastActivity time.Time }
```

## Steps
| step | how creator knows | unknown when |
|---|---|---|
| container | the agent's last heartbeat for the instance | heartbeat older than a minute |
| health | the agent's health probe of the product | the product has no health probe |
| telegram | `getMe` with the stored token: 401 is bad | Telegram not reachable |
| updates | `getWebhookInfo`: recent `last_error`, growing `pending_update_count` | the bot polls |
| database | the product's readiness answer | it has none |
| activity | the product's last handled update | no source today |

## Rules
- The token, webhook URL and any Telegram error text never leave creator.
- Nothing is sent to the bot's users or chats; no `getUpdates` (it would steal
  updates from a polling bot).
- At most one check per instance per minute; 10 s for the whole operation,
  a step that did not finish is `unknown`.

## Acceptance
Fake Telegram: good token, revoked token (401), timeout; stopped instance;
someone else's instance is `not_found`; the reply contains no token; no send
method is called.

## Then in monitor
Add `Check` to `groupbot.Directory`, a "Test" button on the bot card, and one
line per step in the answer.
