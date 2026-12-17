-- 关注流简单推拉结合：每条视频记录投递方式。
-- 存量视频默认 pull，继续走实时拉取；新视频在转码 ready 后按作者粉丝量决定是否推进粉丝收件箱。
ALTER TABLE videos
    ADD COLUMN feed_delivery VARCHAR(16) NOT NULL DEFAULT 'pull' AFTER status,
    ADD KEY idx_videos_user_delivery_status_id (user_id, feed_delivery, status, id);

INSERT INTO schema_migrations (version)
VALUES ('000008_following_feed_delivery')
ON DUPLICATE KEY UPDATE applied_at = CURRENT_TIMESTAMP(3);
