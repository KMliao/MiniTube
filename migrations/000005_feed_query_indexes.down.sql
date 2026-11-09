-- 回滚 Feed 查询索引：移除评论作者兴趣索引，并恢复旧的视频作者单列索引。
ALTER TABLE comments
    DROP INDEX idx_comments_user_video;

ALTER TABLE videos
    ADD KEY idx_videos_user_id (user_id);

DELETE FROM schema_migrations
WHERE version = '000005_feed_query_indexes';
