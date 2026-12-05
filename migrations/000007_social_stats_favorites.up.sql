-- 视频互动读模型、收藏关系和榜单所需的发布时间字段。
-- 设计原则：
--   1. video_likes/comments/video_favorites 仍是写模型，负责“谁做了什么”；
--   2. video_stats 保存当前展示总数，避免 Feed 每次 COUNT(*)；
--   3. video_daily_stats 保存按自然日累计的行为增量，供日榜/周榜聚合。
SET NAMES utf8mb4;

-- 收藏是用户与视频之间的去重关系，和点赞一样使用唯一键实现幂等。
CREATE TABLE IF NOT EXISTS video_favorites (
    id         BIGINT      NOT NULL AUTO_INCREMENT,
    user_id    BIGINT      NOT NULL,
    video_id   BIGINT      NOT NULL,
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    PRIMARY KEY (id),
    UNIQUE KEY uk_video_favorites_user_video (user_id, video_id),
    KEY idx_video_favorites_user_id_id (user_id, id),
    KEY idx_video_favorites_video_id (video_id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_unicode_ci;

-- 当前总数：Feed 卡片、详情页和榜单展示只读这一张表，不再扫描关系表。
CREATE TABLE IF NOT EXISTS video_stats (
    video_id       BIGINT      NOT NULL,
    like_count     BIGINT      NOT NULL DEFAULT 0,
    favorite_count BIGINT      NOT NULL DEFAULT 0,
    comment_count  BIGINT      NOT NULL DEFAULT 0,
    view_count     BIGINT      NOT NULL DEFAULT 0,
    updated_at     DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
                               ON UPDATE CURRENT_TIMESTAMP(3),
    PRIMARY KEY (video_id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_unicode_ci;

-- 行为增量：点赞用 add/remove 两个方向记录，取消点赞不会抹掉历史行为。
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

-- published_at 是真正可被 Feed 消费的时间；created_at 只是上传任务创建时间。
ALTER TABLE videos
    ADD COLUMN published_at DATETIME(3) NULL AFTER status,
    ADD KEY idx_videos_status_published (status, published_at, id);

UPDATE videos
SET published_at = updated_at
WHERE status = 'ready' AND published_at IS NULL;

-- 老库回填当前点赞/评论总数；浏览量无法从 MySQL 还原，由 scheduler 启动时
-- 从旧 Redis ZSet `videos:views` 做一次增量迁移。
INSERT INTO video_stats (video_id, like_count, favorite_count, comment_count, view_count)
SELECT v.id,
       (SELECT COUNT(*) FROM video_likes l WHERE l.video_id = v.id),
       0,
       (SELECT COUNT(*) FROM comments c WHERE c.video_id = v.id),
       0
FROM videos v
ON DUPLICATE KEY UPDATE
    like_count = VALUES(like_count),
    comment_count = VALUES(comment_count);

-- 历史日统计只能按当前仍存在的点赞/评论回填；取消点赞的历史行为无法还原，
-- 新数据从 000007 之后开始完整记录 add/remove。
INSERT INTO video_daily_stats (stat_date, video_id, like_add_count, comment_count)
SELECT DATE(l.created_at), l.video_id, COUNT(*), 0
FROM video_likes l
GROUP BY DATE(l.created_at), l.video_id
ON DUPLICATE KEY UPDATE like_add_count = VALUES(like_add_count);

INSERT INTO video_daily_stats (stat_date, video_id, like_add_count, comment_count)
SELECT DATE(c.created_at), c.video_id, 0, COUNT(*)
FROM comments c
GROUP BY DATE(c.created_at), c.video_id
ON DUPLICATE KEY UPDATE comment_count = VALUES(comment_count);

INSERT INTO schema_migrations (version)
VALUES ('000007_social_stats_favorites')
ON DUPLICATE KEY UPDATE applied_at = CURRENT_TIMESTAMP(3);
