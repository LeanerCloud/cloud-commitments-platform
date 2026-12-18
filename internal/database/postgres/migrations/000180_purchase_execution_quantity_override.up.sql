-- Audit metadata recorded when a web purchase explicitly overrides the
-- recommended commitment count with a typed confirmation phrase (T33).
-- NULL on every normal execution and on ladder/scheduled runs.
ALTER TABLE purchase_executions
    ADD COLUMN IF NOT EXISTS quantity_override JSONB;
