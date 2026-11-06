ALTER TABLE transcode_outbox
    DROP INDEX idx_transcode_outbox_pending,
    ADD COLUMN locked_until DATETIME(3) NULL AFTER available_at,
    ADD COLUMN claim_token CHAR(32) NULL AFTER locked_until,
    ADD KEY idx_transcode_outbox_dispatch (published_at, available_at, locked_until, id);

DELETE FROM schema_migrations
WHERE version = '000003_outbox_single_dispatcher';
