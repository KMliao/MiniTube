-- 保存上传文件身份和固定分片大小，供用户登录后恢复尚未完成的上传。
ALTER TABLE videos
    ADD COLUMN file_size BIGINT NOT NULL DEFAULT 0 AFTER storage_upload_id,
    ADD COLUMN file_sha256 CHAR(64) NOT NULL DEFAULT '' AFTER file_size,
    ADD COLUMN upload_part_size BIGINT NOT NULL DEFAULT 0 AFTER file_sha256,
    ADD KEY idx_videos_user_status_id (user_id, status, id);

INSERT INTO schema_migrations (version)
VALUES ('000004_video_upload_resume_metadata')
ON DUPLICATE KEY UPDATE applied_at = CURRENT_TIMESTAMP(3);
