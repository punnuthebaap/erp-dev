-- 000001 defined ensure_monthly_partitions() but nothing called it, so every audit
-- row landed in audit_log_default — partitioning that did no partitioning.
-- 000001 now creates the partitions up front; this migration repairs any database
-- created before that change.
--
-- The repair cannot be a plain "create the partitions" call: Postgres validates a
-- new partition's range against rows already in the DEFAULT partition and refuses
-- with SQLSTATE 23514 if any would move. The default has to be detached first,
-- its rows re-routed through the parent, then reattached.
--
-- On a fresh database this is a no-op dance over an empty table.
DO $$
DECLARE
    moved bigint := 0;
BEGIN
    ALTER TABLE audit_log DETACH PARTITION audit_log_default;

    PERFORM ensure_monthly_partitions('audit_log', 3);

    -- Re-inserting through the parent routes each row to its month.
    INSERT INTO audit_log
    SELECT * FROM audit_log_default;
    GET DIAGNOSTICS moved = ROW_COUNT;

    TRUNCATE audit_log_default;
    ALTER TABLE audit_log ATTACH PARTITION audit_log_default DEFAULT;

    RAISE NOTICE 'audit_log: re-routed % row(s) out of the default partition', moved;
END $$;

-- NOTE (R2): keeping partitions ahead of now() is an ongoing job. The Asynq
-- scheduler must call ensure_monthly_partitions('audit_log', 3) monthly. Until
-- then the DEFAULT partition catches overflow, so a missed run costs performance
-- rather than writes — but it also recreates the situation this migration had to
-- repair, so do not leave it unscheduled indefinitely.
