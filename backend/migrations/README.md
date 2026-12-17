# Migrations

当前项目使用普通版本化 SQL，没有引入额外 migration 工具。

- `000001_init_schema.up.sql`：空库初始化 users / videos / video_likes / follows / comments。
- `000002_transcode_outbox.up.sql`：新增转码 outbox 表；已有数据库也需要单独应用。
- `000003_outbox_single_dispatcher.up.sql`：移除单 API 实例不需要的租约字段。
- `000004_video_upload_resume_metadata.up.sql`：保存文件大小、SHA-256 和固定分片大小，支持登录后恢复上传。
- `000005_feed_query_indexes.up.sql`：为推荐流的评论作者兴趣查询增加复合索引，并删除被视频复合索引覆盖的旧单列索引。
- `000006_video_transcode_claim_lease.up.sql`：增加 worker 转码任务的领取令牌和到期租约，避免重复消息并发转码，并允许崩溃任务过期后重新领取。
- `000007_social_stats_favorites.up.sql`：新增收藏关系、`video_stats` 当前统计、`video_daily_stats` 日统计，以及 `videos.published_at`；为实时热榜、互动统计和 Feed 展示提供读模型。
- `000008_following_feed_delivery.up.sql`：新增 `videos.feed_delivery` 及复合索引，支持关注流简单推拉结合；存量视频默认 `pull`。
- `000009_drop_daily_stats_and_feed_delivery.up.sql`：移除 `video_daily_stats` 日统计表和 `videos.feed_delivery`；实时热榜改读 `video_stats`，关注流按作者当前粉丝数判断推/拉。
- 对应的 `.down.sql`：按版本回滚。

## 执行

先确保数据库和应用账号存在：

```powershell
Get-Content scripts\local-mysql-init.sql -Raw | mysql -h 127.0.0.1 -u root -p
```

初始化业务表（空库按顺序执行全部 up migration）：

```powershell
Get-Content migrations\000001_init_schema.up.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000002_transcode_outbox.up.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000003_outbox_single_dispatcher.up.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000004_video_upload_resume_metadata.up.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000005_feed_query_indexes.up.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000006_video_transcode_claim_lease.up.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000007_social_stats_favorites.up.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000008_following_feed_delivery.up.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000009_drop_daily_stats_and_feed_delivery.up.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
```

已有数据库需要按版本顺序补齐尚未应用的 migration。回滚时先回滚较新的版本：

```powershell
Get-Content migrations\000009_drop_daily_stats_and_feed_delivery.down.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000008_following_feed_delivery.down.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000007_social_stats_favorites.down.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000006_video_transcode_claim_lease.down.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000005_feed_query_indexes.down.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000004_video_upload_resume_metadata.down.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000003_outbox_single_dispatcher.down.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000002_transcode_outbox.down.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
Get-Content migrations\000001_init_schema.down.sql -Raw | mysql -h 127.0.0.1 -u minitube -pminitube minitube
```

> 注意：`CREATE TABLE IF NOT EXISTS` 只适合空库或已有同名表且结构与当前版本一致的场景。已有库需要新增字段、修改字段或改索引时，不要改历史 migration，另写下一个编号的增量 migration。
