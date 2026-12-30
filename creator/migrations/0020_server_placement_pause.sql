ALTER TABLE servers ADD COLUMN placement_paused boolean NOT NULL DEFAULT false;

CREATE TABLE server_placement_audit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    server_id text NOT NULL,
    operator_id text NOT NULL,
    paused boolean NOT NULL,
    reason text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
