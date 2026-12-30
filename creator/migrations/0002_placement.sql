-- 0002_placement.sql — remember where a purchase was placed.
--
-- 0001 let a purchase enter provisioning carrying an instance id and nothing
-- about the machine it was asked for. That is one fact short.
--
-- The saga's safety rests on a resumed step re-sending a request identical to
-- the one that may already have been received. The wallet keys are derived from
-- the purchase id for exactly this reason. The provision request was not: its
-- server came from running placement, and placement run a second time — a
-- minute later, against a fleet that has moved — can legitimately answer with a
-- different machine. A provisioner that deduplicates on the request rather than
-- on the key would then start a second container, on a second server, for one
-- purchase. Nobody would be billed for it and nothing would tear it down.
--
-- So the placement is pinned here at the moment it is chosen, and the resumed
-- step reads it back instead of choosing again.

begin;

alter table purchases
    add column server_id text references servers(id);

-- A purchase past the point of asking has been placed somewhere. Before that
-- point it has not, and claiming otherwise would hold capacity nothing is
-- using.
alter table purchases
    add constraint provisioned_purchases_carry_a_server
        check (state not in ('provisioning', 'completed') or server_id is not null),
    add constraint unasked_purchases_have_no_server
        check (state in ('provisioning', 'completed', 'failed') or server_id is null);

-- A failed purchase keeps its server so an operator can find the container that
-- may have been left behind on it. That is the one case where the placement
-- outlives the reason for it.

commit;
