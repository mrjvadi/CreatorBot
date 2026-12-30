-- 0016: top-up memos become short. New rows carry "TP-" + 8 upper-case Crockford
-- base32 characters (alphabet 0-9 A-H J K M N P-T V-Z; no I, L, O, U), e.g.
-- TP-7K3Q9MXA. Rows that already exist keep their "TP-<uuid>" memo untouched;
-- the watcher still matches those exactly.
--
-- The old check allowed only the uuid shape. Replace it with one that allows
-- either shape. The canonical form is the only one the column accepts, so two
-- spellings of one code cannot both be stored: the existing unique index on
-- memo is therefore also unique over the normalised form (the alphabet has one
-- canonical character per Crockford equivalence class).
alter table topups drop constraint topups_memo_shape;
alter table topups add constraint topups_memo_shape
    check (memo ~ '^TP-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
        or memo ~ '^TP-[0-9A-HJKMNP-TV-Z]{8}$');
