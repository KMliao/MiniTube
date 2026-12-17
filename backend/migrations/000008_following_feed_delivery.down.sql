ALTER TABLE videos
    DROP INDEX idx_videos_user_delivery_status_id,
    DROP COLUMN feed_delivery;
