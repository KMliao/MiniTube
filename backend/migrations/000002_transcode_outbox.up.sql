-- 转码 outbox：视频进入 uploaded 状态与持久化待发送事件由同一 MySQL 事务提交。
SET NAMES utf8mb4;

CREATE TABLE IF NOT EXISTS transcode_outbox (
    id           BIGINT        NOT NULL AUTO_INCREMENT,
    event_id     CHAR(32)      NOT NULL,
    video_id     BIGINT        NOT NULL,
    source_key   VARCHAR(255)  NOT NULL,
    attempts     INT UNSIGNED  NOT NULL DEFAULT 0,
    available_at DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    locked_until DATETIME(3)   NULL,
    claim_token  CHAR(32)      NULL,
    published_at DATETIME(3)   NULL,
    last_error   VARCHAR(1024) NOT NULL DEFAULT '',
    created_at   DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    PRIMARY KEY (id),
    UNIQUE KEY uk_transcode_outbox_event_id (event_id),
    KEY idx_transcode_outbox_dispatch (published_at, available_at, locked_until, id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_unicode_ci;

INSERT INTO schema_migrations (version)
VALUES ('000002_transcode_outbox')
ON DUPLICATE KEY UPDATE applied_at = CURRENT_TIMESTAMP(3);
