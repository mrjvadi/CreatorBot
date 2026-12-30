-- 0024: a public id for every instance.
--
-- instances.id ("inst:pur_…") is the platform's own key: it is bound into the
-- signed panel identity and used between services. The customer must never be
-- shown it, so every instance also carries a random uuid that is the only name
-- the customer's browser, links and bot buttons use. The panel translates it
-- back to the internal id after checking ownership.
--
-- Expand-only: one new column; existing rows get their own random value from
-- the default, and the default keeps every existing INSERT working. The id
-- never changes: an update that tries is refused.

ALTER TABLE instances ADD COLUMN public_id uuid NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE instances ADD CONSTRAINT instances_public_id_key UNIQUE (public_id);

CREATE FUNCTION instances_public_id_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.public_id IS DISTINCT FROM OLD.public_id THEN
        RAISE EXCEPTION 'instances.public_id never changes';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER instances_public_id_immutable
    BEFORE UPDATE OF public_id ON instances
    FOR EACH ROW EXECUTE FUNCTION instances_public_id_immutable();
