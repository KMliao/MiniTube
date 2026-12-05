DROP TABLE IF EXISTS transcode_outbox;

DELETE FROM schema_migrations
WHERE version = '000002_transcode_outbox';
