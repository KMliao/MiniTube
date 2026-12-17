CREATE TABLE IF NOT EXISTS video_daily_stats (
    stat_date             DATE   NOT NULL,
    video_id              BIGINT NOT NULL,
    like_add_count        BIGINT NOT NULL DEFAULT 0,
    like_remove_count     BIGINT NOT NULL DEFAULT 0,
    favorite_add_count    BIGINT NOT NULL DEFAULT 0,
    favorite_remove_count BIGINT NOT NULL DEFAULT 0,
    comment_count         BIGINT NOT NULL DEFAULT 0,
    view_count            BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (stat_date, video_id),
    KEY idx_video_daily_stats_video_date (video_id, stat_date)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_unicode_ci;

ALTER TABLE videos
    ADD COLUMN feed_delivery VARCHAR(16) NOT NULL DEFAULT 'pull' AFTER status,
    ADD KEY idx_videos_user_delivery_status_id (user_id, feed_delivery, status, id);
