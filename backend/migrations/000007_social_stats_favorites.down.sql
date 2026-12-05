-- 回滚读模型、收藏关系和发布时间字段。
ALTER TABLE videos
    DROP INDEX idx_videos_status_published,
    DROP COLUMN published_at;

DROP TABLE IF EXISTS video_daily_stats;
DROP TABLE IF EXISTS video_stats;
DROP TABLE IF EXISTS video_favorites;

DELETE FROM schema_migrations
WHERE version = '000007_social_stats_favorites';
