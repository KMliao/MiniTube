-- 为转码任务增加数据库领取令牌和过期时间，避免多个 worker 并发处理同一视频。
ALTER TABLE videos
    ADD COLUMN transcode_claim_token CHAR(32) NULL AFTER status,
    ADD COLUMN transcode_lease_until DATETIME(3) NULL AFTER transcode_claim_token;

INSERT INTO schema_migrations (version)
VALUES ('000006_video_transcode_claim_lease')
ON DUPLICATE KEY UPDATE applied_at = CURRENT_TIMESTAMP(3);
