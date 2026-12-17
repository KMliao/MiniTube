-- 实时热榜候选都发布在最近 24 小时内，直接读取 video_stats 当前总数即可，
-- 不再需要按自然日聚合的 video_daily_stats。
DROP TABLE IF EXISTS video_daily_stats;

-- 关注流改为按作者当前粉丝数实时判断推/拉，不再为每条视频保存 feed_delivery。
ALTER TABLE videos
    DROP INDEX idx_videos_user_delivery_status_id,
    DROP COLUMN feed_delivery;

INSERT INTO schema_migrations (version)
VALUES ('000009_drop_daily_stats_and_feed_delivery')
ON DUPLICATE KEY UPDATE applied_at = CURRENT_TIMESTAMP(3);
