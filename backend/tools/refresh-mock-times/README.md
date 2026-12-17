# 演示前刷新 Mock 数据时间

这个脚本用于在每次演示前，把本地 mock 数据的时间重新拉到“当前时间附近”，避免：

- 实时热榜要求视频发布时间在最近 24 小时内，旧数据会导致热榜为空
- 推荐流候选限制最近 30 天，旧数据会被过滤掉
- Feed/详情里的“几天前发布”看起来过期
- 点赞/收藏/评论时间落在视频发布时间之前或未来

## 使用方法

先确保本地 Compose 已启动（在 `backend/` 目录执行过）：

```powershell
docker compose --env-file .env -f deploy/compose.yaml up -d
```

然后运行：

```powershell
cd backend
powershell -ExecutionPolicy Bypass -File .\tools\refresh-mock-times\refresh-mock-times.ps1
```

也可以从仓库根目录运行：

```powershell
powershell -ExecutionPolicy Bypass -File .\backend\tools\refresh-mock-times\refresh-mock-times.ps1
```

脚本执行后会做四件事：

1. 把 `videos` 中 ready 视频的 `published_at / created_at / updated_at` 重排到当前时间附近
2. 把点赞、收藏、评论、关注、用户的时间一起调整到合理区间
3. 清理 `video:detail:*` 详情缓存
4. 重启 scheduler 立即重建实时热榜，并打印当前热榜候选数量

如果只想执行 SQL、不想重启 scheduler：

```powershell
powershell -ExecutionPolicy Bypass -File .\tools\refresh-mock-times\refresh-mock-times.ps1 -SkipSchedulerRestart
```

## 时间分布规则

脚本会把 ready 视频按 ID 倒序编号：

- 最新 12 条：分布在最近 24 小时内，用于填充实时热榜
- 其余 ready 视频：分布在 1~29 天内，保证 30 天推荐窗口仍有数据
- 非 ready 上传/转码任务：时间改为最近 1~2 小时，不进入 Feed
- 点赞、收藏、评论：时间落在对应视频发布时间和当前时间之间
- 关注、用户、`video_stats.updated_at`：同步刷新

SQL 内容在 [`refresh_mock_times.sql`](./refresh_mock_times.sql)，也可以手动灌入数据库：

```powershell
Get-Content .\tools\refresh-mock-times\refresh_mock_times.sql -Raw |
  docker compose --env-file .env -f deploy/compose.yaml exec -T mysql `
  sh -c 'mysql -uroot -p"$MYSQL_ROOT_PASSWORD" "$MYSQL_DATABASE"'
```

这个操作只修改时间字段，不改标题、简介、作者、关注关系、点赞/收藏/评论内容等业务数据，可以反复执行。
