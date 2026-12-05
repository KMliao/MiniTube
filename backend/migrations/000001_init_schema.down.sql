-- 回滚初始 schema。会删除业务表和 migration 记录。
SET NAMES utf8mb4;

DROP TABLE IF EXISTS comments;
DROP TABLE IF EXISTS follows;
DROP TABLE IF EXISTS video_likes;
DROP TABLE IF EXISTS videos;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS schema_migrations;
