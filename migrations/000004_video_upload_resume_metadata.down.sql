-- 回滚上传恢复字段及任务列表索引。
ALTER TABLE videos
    DROP INDEX idx_videos_user_status_id,
    DROP COLUMN upload_part_size,
    DROP COLUMN file_sha256,
    DROP COLUMN file_size;

DELETE FROM schema_migrations
WHERE version = '000004_video_upload_resume_metadata';
