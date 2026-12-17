SET NAMES utf8mb4;
SET @now = UTC_TIMESTAMP(3);

-- 1. ready 视频重新排到相对当前时间的时间线上：
--    最新 12 条分布在最近 24 小时内（给实时热榜提供候选），
--    其余 ready 视频分布在 1~29 天内（保证 30 天推荐窗口能取到）。
WITH ranked AS (
    SELECT id,
           ROW_NUMBER() OVER (ORDER BY id DESC) AS rn,
           COUNT(*) OVER () AS total
    FROM videos
    WHERE status = 'ready'
),
planned AS (
    SELECT id,
           CASE
               WHEN rn <= 12 THEN (rn - 1) * 2 + 1
               ELSE 25 + FLOOR((rn - 13) * (696 - 25) / GREATEST(total - 12, 1))
           END AS hours_ago
    FROM ranked
)
UPDATE videos v
JOIN planned p ON p.id = v.id
SET v.published_at = DATE_SUB(@now, INTERVAL p.hours_ago HOUR),
    v.created_at = DATE_SUB(@now, INTERVAL (p.hours_ago + 1) HOUR),
    v.updated_at = DATE_SUB(@now, INTERVAL p.hours_ago HOUR);

-- 2. 非 ready 上传/转码任务保持“最近的任务”观感，不进入 Feed。
UPDATE videos
SET created_at = DATE_SUB(@now, INTERVAL 2 HOUR),
    updated_at = DATE_SUB(@now, INTERVAL 1 HOUR)
WHERE status <> 'ready';

-- 3. 互动时间落在视频发布时间和当前时间之间，避免出现“互动早于发布”或未来时间。
UPDATE video_likes l
JOIN videos v ON v.id = l.video_id
SET l.created_at = TIMESTAMPADD(
    SECOND,
    FLOOR(TIMESTAMPDIFF(SECOND, v.published_at, @now) * ((l.id * 37) % 100) / 100.0),
    v.published_at
)
WHERE v.status = 'ready';

UPDATE video_favorites f
JOIN videos v ON v.id = f.video_id
SET f.created_at = TIMESTAMPADD(
    SECOND,
    FLOOR(TIMESTAMPDIFF(SECOND, v.published_at, @now) * ((f.id * 53) % 100) / 100.0),
    v.published_at
)
WHERE v.status = 'ready';

UPDATE comments c
JOIN videos v ON v.id = c.video_id
SET c.created_at = TIMESTAMPADD(
    SECOND,
    FLOOR(TIMESTAMPDIFF(SECOND, v.published_at, @now) * ((c.id * 71) % 100) / 100.0),
    v.published_at
)
WHERE v.status = 'ready';

-- 4. 其他展示时间也刷新到相对当前时间。
UPDATE follows
SET created_at = DATE_SUB(@now, INTERVAL (id % 30) DAY);

UPDATE users
SET created_at = DATE_SUB(@now, INTERVAL (id * 4) DAY);

UPDATE video_stats
SET updated_at = @now;

-- 输出刷新后的时间覆盖情况，便于确认 Feed 候选可用。
SELECT
    COUNT(*) AS ready_videos,
    COALESCE(SUM(published_at >= DATE_SUB(@now, INTERVAL 24 HOUR)), 0) AS ready_last_24h,
    COALESCE(SUM(published_at >= DATE_SUB(@now, INTERVAL 30 DAY)), 0) AS ready_last_30d,
    COALESCE(MAX(published_at), @now) AS latest_published_at
FROM videos
WHERE status = 'ready';
