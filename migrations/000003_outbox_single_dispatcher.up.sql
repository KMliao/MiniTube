-- 当前按单 API 实例运行，移除仅用于多投递器抢占的租约字段和索引。
ALTER TABLE transcode_outbox
    DROP INDEX idx_transcode_outbox_dispatch,
    DROP COLUMN locked_until,
    DROP COLUMN claim_token,
    ADD KEY idx_transcode_outbox_pending (published_at, available_at, id);

INSERT INTO schema_migrations (version)
VALUES ('000003_outbox_single_dispatcher')
ON DUPLICATE KEY UPDATE applied_at = CURRENT_TIMESTAMP(3);
