-- 回滚转码领取能力；执行前应确认没有 worker 正在依赖这两个字段。
ALTER TABLE videos
    DROP COLUMN transcode_lease_until,
    DROP COLUMN transcode_claim_token;

DELETE FROM schema_migrations
WHERE version = '000006_video_transcode_claim_lease';
