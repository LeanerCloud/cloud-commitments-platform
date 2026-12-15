-- Revert migration 000180 (T33): drop quantity_override audit column.
ALTER TABLE purchase_executions
    DROP COLUMN IF EXISTS quantity_override;
