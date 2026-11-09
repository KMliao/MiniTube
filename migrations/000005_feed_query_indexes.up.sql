-- 推荐流会按 user_id 查找用户评论过的视频，再关联视频作者。
-- 复合索引让 user_id 过滤和 video_id 关联列都能从同一棵索引中读取。
ALTER TABLE comments
    ADD KEY idx_comments_user_video (user_id, video_id);

-- videos(user_id, status, id) 已覆盖当前所有按作者查询视频的场景；
-- 删除旧单列索引，避免写入、删除或作者字段变化时重复维护两棵以 user_id 开头的索引。
ALTER TABLE videos
    DROP INDEX idx_videos_user_id;

INSERT INTO schema_migrations (version)
VALUES ('000005_feed_query_indexes')
ON DUPLICATE KEY UPDATE applied_at = CURRENT_TIMESTAMP(3);
