-- 0023: «تعویض ربات» — a customer runs their bot under another Telegram token.
--
-- One row per change. The row is written BEFORE the agent is told anything
-- (the saga's rule, as for rollout items): a creatord that dies afterwards
-- sends the same key again and the agent answers what it did the first time.
--
-- The new token is the one secret here. It lives only in new_settings_enc,
-- sealed with the store's settings key exactly like purchases.settings_enc
-- (AAD = the purchase id), only while the change is 'swapping', and is erased
-- the moment the change ends, in every outcome: a rejected token must not
-- outlive the attempt. A change that ends 'done' has copied the new settings
-- onto the purchase in the same transaction; any other ending leaves the
-- purchase's old settings, which is what the agent has put back.
--
-- Expand-only: a new table, indexes and a check; nothing existing changes.

CREATE TABLE token_swaps (
    id          text PRIMARY KEY,
    instance_id text NOT NULL REFERENCES instances(id),
    purchase_id text NOT NULL REFERENCES purchases(id),
    user_id     text NOT NULL CHECK (user_id <> ''),

    state  text NOT NULL DEFAULT 'swapping'
           CHECK (state IN ('swapping', 'done', 'rolled_back', 'failed')),
    phase  text NOT NULL DEFAULT '',
    reason text NOT NULL DEFAULT '',

    from_username text NOT NULL,
    to_username   text NOT NULL CHECK (to_username <> ''),

    -- What the command carries: where the instance runs, the image that
    -- already runs (a settings change keeps the image) and its release name.
    server_id    text NOT NULL CHECK (server_id <> ''),
    artifact_ref text NOT NULL CHECK (artifact_ref <> ''),
    version      text NOT NULL CHECK (version <> ''),

    new_settings_enc bytea,

    attempt      integer NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_sent_at timestamptz,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,

    CONSTRAINT a_running_swap_carries_its_settings
        CHECK ((state = 'swapping') = (new_settings_enc IS NOT NULL)),
    CONSTRAINT a_swap_ends_with_a_time
        CHECK ((state = 'swapping') = (finished_at IS NULL))
);

-- One change of one bot at a time; and one new bot cannot be the target of two.
CREATE UNIQUE INDEX token_swaps_one_open_per_instance ON token_swaps (instance_id) WHERE state = 'swapping';
CREATE UNIQUE INDEX token_swaps_one_open_per_bot ON token_swaps (lower(to_username)) WHERE state = 'swapping';
CREATE INDEX token_swaps_instance_idx ON token_swaps (instance_id, created_at DESC);

CREATE TRIGGER token_swaps_touch_updated_at
    BEFORE UPDATE ON token_swaps
    FOR EACH ROW EXECUTE FUNCTION touch_updated_at();
