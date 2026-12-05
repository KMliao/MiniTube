# MiniTube 后端审计报告

> 审计对象：`../MiniTube`。初版基于 `0ca850e`，2026-10-28 复核到 `faf5a4a`，2026-10-29 复核到 `9e10400`。
> 审计视角：MiniTube Web 前端联调、100 条演示数据接入和生产可用性评估。
> 关联文档：[BACKEND_TODO.md](./BACKEND_TODO.md)（产品接口缺口清单）。
> 本文写入前端仓库；审计期间未修改后端仓库。

## 0. 复核状态（`9e10400`）

下文第 3–5 节保留 `faf5a4a` 当时的证据与复现步骤，便于追溯。截至 `9e10400`，已修复的条目如下：

| 条目 | 状态 | 修复提交 | 说明 |
| --- | --- | --- | --- |
| BUG-01 热榜刷新未接线 | 已修复 | `4f953f4` | `cmd/api/main.go` 启动时调用 `StartHotFeedRefresh` |
| BUG-03 Complete/Abort 不可重入 | 已修复 | `e912b21` | 重复请求按最终对象与会话状态恢复；Complete 超时改为 45 秒 |
| BUG-04 MQ 发布失败导致视频卡在 `uploaded` | 已修复 | `8a0034f` | 视频状态与转码事件改为同事务 outbox，后台轮询投递 |
| BUG-06 Feed/List 暴露未 ready 视频 | 已修复 | `59bb585` | Feed / 公开列表 / Hot / 推荐只返回 `ready` |
| BUG-13 Stat 与上传会话错误映射混淆 | 已修复 | `e912b21` | 区分 `NoSuchKey`（对象缺失）与 `NoSuchUpload`（会话缺失） |
| BUG-27 `getme` 路由与 `/:id` 语义重叠 | 已修复 | `9e10400` | 改为显式 `/getme`，并新增公开 `GET /users/:id` |
| BUG-12 上传 Handler 固定 3 秒超时 | 部分修复 | `e912b21` | Complete 改为 45 秒请求上下文；ListParts/Abort/Play 仍为 3 秒 |
| BUG-05 播放量重复计数 | 部分缓解 | `faf5a4a` | 详情读取不再计数；播放签名仍每次 +1，去重与持久化未做 |
| GAP-01 Feed/详情缺互动字段 | 部分修复 | `8f09818` | Feed 已返回 `liked_by_me` / `like_count` / `comment_count` / `view_count`；详情与列表仍缺 |
| GAP-02 用户资料与个人列表 | 部分修复 | `9e10400`、`f452d73` | 公开资料（最小字段）和 `/videos/mine/ready` 已上线；公开用户作品、我的喜欢仍缺 |

仍开放的高优先级问题：BUG-02（Complete 接受分片子集）、BUG-05（播放去重/持久化）、BUG-07（媒体 302 计入限流）、BUG-08（删除不清理对象）、BUG-09（详情缓存不失效）、BUG-10（限流可伪造 XFF）、BUG-12 剩余项、BUG-14（只 remux）、BUG-15（热榜 key 无 TTL）、GAP-03（生产媒体出口）。

## 1. 审计范围与验证口径

### 1.1 范围

本次审计覆盖后端当前对外 API 的完整链路：

- 用户注册、登录、JWT 鉴权。
- 视频创建、分片直传、完成上传、终止上传、播放/封面 302。
- Worker 转码、封面生成、视频状态机。
- Feed 关注流、热榜、推荐流。
- 点赞、评论、关注。
- 对象存储、Redis、RabbitMQ 配置与错误处理。
- 数据库 schema、索引、迁移和工程化能力。

不包含：生产集群压测、渗透测试、SeaweedFS/RabbitMQ 集群故障演练、前端 UI 细节评审。

### 1.2 证据等级

| 等级 | 含义 |
| --- | --- |
| A | 代码路径确认：直接阅读后端源码和 schema 得出，附文件行号。 |
| B | 联调确认：2026-10-28 使用 100 条演示视频、621 个账号完成真实 API/数据库/Redis 联调时确认。 |
| C | 运行确认：本次审计时通过 API、Redis 或日志现场复现。 |

本次审计期间 API、Redis、RabbitMQ、S3 未全部运行，因此大部分结论为 A；涉及上传、429、Feed、评论抽屉的结论同时有 B 级证据。文中会明确标注。

### 1.3 演示数据基线

100 条测试视频全部通过真实分片上传 API 进入 SeaweedFS，并经过 Worker 处理为 `ready`：

| 项目 | 数量 |
| --- | --- |
| 用户 | 621（20 位创作者 + 600 位观众 + `demo`） |
| 视频 | 100（全部 `ready`，ID 1–100） |
| 点赞 | 16,794 |
| 评论 | 2,555 |
| 关注 | 2,743 |
| 浏览量 | 2,231,691（Redis `videos:views`） |
| 热榜 | 50 条（Redis `feed:hot`；`9e10400` 起由后台定时刷新） |

演示账号：`demo / Demo123456`；创作者示例：`linxia / Demo123456`。100 条视频均为 1280×720、约 10 秒、H.264、无音轨。

> `feed:hot` 在 `4f953f4` 之前依赖演示脚本手工写入；`9e10400` 已接线定时刷新，BUG-01 关闭。但 key 仍没有 TTL，见 BUG-15。

### 1.4 总体结论

初版审计认为后端不能直接作为生产服务交付。截至 `9e10400`，上传状态机、outbox、热榜刷新和 Feed 可见性已经补上，Feed 也能一次返回互动统计；但仍有几类问题会阻断生产化：

1. **上传状态机仍有缺口**：Complete 只校验客户端给出的分片存在，不校验分片集合完整（BUG-02）；ListParts / Abort 等 Handler 仍固定 3 秒并脱离请求上下文（BUG-12 剩余项）。
2. **播放量仍会重复计数且只存 Redis**：每次签发播放 URL 都 +1，没有去重，Redis 重启即丢（BUG-05 剩余项）。
3. **Feed/详情的作者与详情统计仍不完整**：Feed 已有计数，但视频详情和公开列表仍不返回作者、点赞/评论/播放数；公开用户作品与“我的喜欢”也仍缺（GAP-01/02 剩余项）。
4. **生产媒体出口与限流仍不可用**：媒体 302 计入 120 次/分钟全局限流，且 302 指向 `127.0.0.1:8333`，HTTPS / 公网部署会失败（BUG-07、GAP-03）。

另外，媒体 302 会计入 120 次/分钟的全局限流，容易触发 429；Worker 仍只做 remux，不校验编码（BUG-14）。

## 2. P0 先修清单

P0 指“不修就不能称为可交付”的问题。产品缺口和工程缺口都列在这里，详细拆解见后文。

| ID | 状态 | 类别 | 问题 | 直接后果 | 关键证据 |
| --- | --- | --- | --- | --- | --- |
| BUG-01 | ✅ 已修复 `4f953f4` | Bug | 热榜定时刷新未接线 | 热榜永久停留在手工数据；新视频不进入 | `cmd/api/main.go:132-138`、`internal/feed/application/feed_service.go:408-433` |
| BUG-02 | ❌ 开放 | Bug | Complete 只校验“客户端给的分片存在”，不校验集合完整 | 客户端传 `[1,3]` 可漏掉分片 2，静默生成残缺视频 | `internal/video/application/video_service.go:454-507` |
| BUG-03 | ✅ 已修复 `e912b21` | Bug | Complete/Abort 不可重入，S3 成功后 DB 失败即卡死 | 视频永久 `uploading`，对象成为孤儿，重试 409 | `internal/video/application/video_service.go:454-560` |
| BUG-04 | ✅ 已修复 `8a0034f` | Bug | MQ 发布失败只记日志并返回成功 | 视频永久 `uploaded`，Worker 永远收不到任务 | `internal/video/application/transcode_outbox_dispatcher.go` |
| BUG-05 | 🟡 部分缓解 `faf5a4a` | Bug | 播放量重复计数、只写 Redis，热榜分数不可信 | 自动播放/预取/重试/爬虫放大分数；Redis 清空即丢失 | `internal/video/application/video_service.go:606-607`、`internal/video/infrastructure/view_counter_redis.go:25-31` |
| BUG-06 | ✅ 已修复 `59bb585` | Bug | Feed/List 暴露 `uploaded`、`processing` | 未生成封面的视频进入 Feed，封面 404 或不可播 | `internal/feed/domain/feed.go`、`internal/video/domain/media.go` |
| BUG-07 | ❌ 开放 | Bug | 播放/封面 302 计入全局限流 | 正常刷 Feed 就触发 429，播放失败 | `internal/router/router.go:36-38`、`internal/video/delivery/http/video_handler.go` |
| GAP-01 | 🟡 部分修复 `8f09818` | 产品缺口 | Feed/详情缺作者、点赞/评论/浏览数、`is_liked` | Feed 已有统计，但热榜/推荐会话复用快照，存在滞后；详情与列表仍缺作者和统计 | `internal/feed/delivery/http/dto.go`、`internal/feed/application/feed_service.go`、`internal/video/delivery/http/video_dto.go` |
| GAP-02 | 🟡 部分修复 `9e10400`/`f452d73` | 产品缺口 | 无公开用户资料、用户作品列表、我的喜欢列表 | 公开资料与自己的 ready 作品已上线；公开作品、我的喜欢仍缺 | [BACKEND_TODO.md](./BACKEND_TODO.md) §3–§4 |
| GAP-03 | ❌ 开放 | 产品缺口 | 无生产可用的媒体出口或同源网关 | 302 指向 `127.0.0.1:8333`，HTTPS/CORS/公网不可用 | `configs/config.yaml:26-35`、`video_handler.go` |

> GAP-04（Worker 只 remux、无编码校验）与 BUG-14 是同一问题，按 P1 跟踪，见第 4 节。
>
> P0 不是“全部问题”。P1 见第 4 节，P2 见第 5 节，缺失能力见第 6 节。

## 3. P0 Bug 详情

### BUG-01 热榜刷新从未启动

> **状态：已修复（`4f953f4`）。** 以下保留初版证据与验证步骤。

**证据等级：A + B**

**证据**

- `cmd/api/main.go:132` 只构造了 `feedSvc`，随后 `133-138` 直接构造 Handler 和中间件；HEAD `faf5a4a` 的 `main.go` 中没有 `StartHotFeedRefresh` 调用。
- `internal/feed/application/feed_service.go:408-433` 已经实现了刷新协程：启动时刷新一次，之后按 `interval` 定时刷新。
- `configs/config.yaml:70` 配置了 `feed.refresh_interval: 1m`，`internal/platform/config/config.go:167` 也有默认值，但该配置没有被消费。
- `internal/feed/infrastructure/hot_feed_redis.go:57-86` 的 `Rebuild` 只会在被调用时覆盖 key，没有给 `feed:hot` 设置 TTL。

**现象与影响**

- API 启动后不会主动刷新热榜；Redis 为空时 `GET /api/v1/feed/hot` 长时间返回空数组。
- 新视频即使已经 `ready`，也不会自动进入热榜；删除/下架的视频要等下一次手工重建才会从榜单消失。
- 当前演示页有 50 条热榜，是因为演示脚本手工写入了 `feed:hot`，不能证明后端热榜链路可用。
- 热榜 key 没有 TTL，刷新未接线时旧数据会永久保留，问题不会自愈。

**复现/验证**

1. 启动 MySQL、Redis、API，确认 Redis 中不存在 `feed:hot`。
2. 等待超过 2 分钟，调用 `GET /api/v1/feed/hot`。
3. 预期看到 `{"feed":[]}`，且 API 日志中没有“hot榜单启动时刷新”或“热榜刷新失败”的记录。
4. 执行 `redis-cli TTL feed:hot`，预期为 `-1`（无过期时间）或 key 不存在。

**修复建议**

- 在 `feedSvc` 初始化之后接线，并沿用主进程的退出上下文：

  ```go
  feedCtx, cancelFeed := context.WithCancel(context.Background())
  defer cancelFeed()
  feedapp.StartHotFeedRefresh(feedCtx, feedSvc, cfg.Feed.RefreshInterval, log)
  ```

- 对 `RefreshInterval <= 0` 做兜底（例如 1 分钟），避免 `time.NewTicker` panic。
- `Rebuild` 成功后给 `feed:hot` 设置 TTL（例如 `3 * interval`），让刷新链路故障时旧榜能自然过期。
- 增加启动日志、刷新耗时、候选数、入榜数、失败次数指标；可再补一个仅管理员可调用的手动刷新接口。

**验收**

- 启动 API 后 1 分钟内日志出现一次成功刷新。
- 发布一条新视频并等待 `ready`，下个刷新周期后热榜出现该视频。
- `feed:hot` 的 TTL 大于 0，刷新失败时旧榜不会被永久固化。

---

### BUG-02 Complete 接受分片子集，可能静默生成残缺视频

**证据等级：A**

**证据**

- `internal/video/application/video_service.go:425-445` 先 `ListParts` 得到对象存储里实际存在的分片，再遍历客户端传来的 `partNumbers`；只检查“客户端列出的每个分片存在”，没有检查“对象存储里的每个分片都被列出”。
- `internal/video/application/video_service.go:291-320` 的 `normalizePartNumbers` 只做去重、范围校验和排序，不要求分片号连续。
- `internal/video/infrastructure/object_storage_s3.go:128-147` 直接把客户端声明的分片列表传给 S3 `CompleteMultipartUpload`。

**现象与影响**

- 假设对象存储已有分片 `[1,2,3]`，客户端调用 complete 时传 `part_numbers: [1,3]`，当前代码会通过校验，S3 会按 `[1,3]` 组装，分片 2 被丢弃。
- 结果可能是截断/损坏的 MP4；如果 Worker 的 remux 恰好成功，视频会被标记 `ready`，前端播放到中间卡死或直接无法解码。
- 当前 complete 后只做 `Stat`（只检查对象存在和大小），没有 `ffprobe` 校验，无法发现“对象存在但内容不完整”。

**复现/验证**

1. 创建一个 3 分片的上传任务，依次上传 1、2、3。
2. 调用 `POST /api/v1/videos/:id/complete`，请求体只传 `{"part_numbers":[1,3]}`。
3. 观察接口是否返回 200，以及最终对象是否缺少分片 2。
4. 下载最终对象并用 `ffprobe` 检查时长/解码是否异常。

> 该行为依赖 S3 兼容实现允许“非连续分片列表”。AWS S3 的语义允许分片号不连续，未列出的分片会被丢弃；SeaweedFS 需要在测试环境确认，但当前代码没有任何防御。

**修复建议**

- complete 前做集合校验：`len(partNumbers) == len(uploadedParts)`，且分片号必须覆盖 `1..N`，不能有空洞。
- 校验每个分片的大小：除最后一个分片外，S3 要求至少 5 MiB；总大小应符合业务上限。
- 将缺失分片号返回给客户端，例如 `409 {"message":"缺少分片 2","missing":[2]}`，不要调用 S3 complete。
- complete 后增加 `ffprobe`/媒体探测；至少校验容器可读、时长大于 0、视频流编码在白名单内。
- 为 `[1,3]`、`[1,2,2]`、`[1,2,3,4]` 等边界写单元测试。

**验收**

- `[1,3]` 在分片 2 存在但未声明时返回 409，且不产生最终对象。
- 只有完整、连续、大小合规的分片集合才能进入 Worker。
- 损坏对象不会以 `ready` 状态出现在 Feed。

---

### BUG-03 Complete/Abort 不可重入，S3 成功后 DB 失败会永久卡死

> **状态：已修复（`e912b21`）。** 重复 Complete/Abort 会按最终对象与会话状态恢复，Complete 超时改为 45 秒。以下保留初版证据。

**证据等级：A**

**证据**

- `internal/video/application/video_service.go:447-462` 的顺序是：S3 `CompleteMultipartUpload` → `Stat` → 更新数据库状态为 `uploaded`。
- 如果 S3 已合并成功，但 `repo.Save` 失败、进程崩溃或 handler 超时，数据库仍然是 `uploading`，而 S3 的上传会话已经结束。
- 客户端重试时会再次执行 `ListParts`（`video_service.go:427`）；S3 对已完成的 upload 返回 `NoSuchUpload`，`object_storage_s3.go:49-50` 将其翻译为 `ErrUploadNotFound`，handler `video_handler.go:36-37` 返回 409。
- 视频因此永久停在 `uploading`；`uploadTask`（`video_service.go:325-331`）只允许 `uploading` 操作，重试 abort 也会再次遇到 `NoSuchUpload`；`CanDelete`（`internal/video/domain/media.go:36-42`）又不包含 `uploading`，连删除都做不了。
- `AbortUpload`（`video_service.go:494-496`）对 S3 错误直接返回，没有把 `ErrUploadNotFound` 当作“已终止”处理。对象存储注释 `object_storage_s3.go:151` 声称 service 会按幂等处理，但实际没有。
- Handler 对 complete 使用 3 秒超时（`video_handler.go:312`），大文件 `ListParts`/`CompleteMultipartUpload` 很容易超过 3 秒，直接制造上述窗口。

**影响**

- 用户看到“上传完成”失败，但对象已经存在；重试永远 409，视频无法继续、无法删除。
- S3 中留下孤儿对象，数据库留下永久 `uploading` 行；没有对账任务。
- 失败窗口还会被 3 秒超时放大，文件越大越容易触发。

**修复建议**

- 把 complete 设计成幂等操作：
  - 先判断数据库状态；若已是 `uploaded/processing/ready`，直接返回当前视频。
  - 若 `ListParts` 返回 `ErrUploadNotFound`，先 `Stat(objectKey)`；对象存在则直接推进到 `uploaded`，不要报 409。
  - 记录 `completed_at`/`upload_state`，允许“对象已存在但 DB 未推进”的恢复。
- S3 complete 与 DB 状态更新之间使用可重试的本地事务/事件；至少要有补偿任务扫描“`uploading` 且对象存在”的视频。
- Abort 对 `ErrUploadNotFound` 幂等成功；已经 `aborted` 的视频重复 abort 返回 200/204，而不是 409。
- 增加“孤儿对象/卡死上传”清理任务，并让 `CanDelete` 覆盖 `uploading`、`aborted`。
- 把 complete 的 HTTP 超时从 3 秒提高到可配置的 30–60 秒，并使用请求上下文。

**验收**

- 模拟 S3 complete 成功后 `repo.Save` 失败，再次 complete 能返回 200 并把视频推进到 `ready`。
- 重复 abort 两次，第二次不再返回 409。
- 卡死 `uploading` 的视频可以通过删除或补偿任务清理，S3 对象不残留。

---

### BUG-04 MQ 发布失败被吞掉，视频永久停在 uploaded

> **状态：已修复（`8a0034f`）。** 视频状态与转码事件改为同事务 outbox，由 dispatcher 轮询投递。以下保留初版证据。

**证据等级：A**

**证据**

- `internal/video/application/video_service.go:458-475` 先把视频状态保存为 `uploaded`，再发布转码任务。
- `PublishTranscodeJob` 失败时只执行 `slog.Error`，随后仍然 `return video, nil`。
- 没有 outbox、重试队列、定时补偿或手动重试接口；Worker 也没收到消息。
- `internal/video/domain/media.go:20` 和 `internal/feed/domain/feed.go:21` 又把 `uploaded` 视为可发布状态，所以这个视频可能直接进入 Feed，但封面尚未生成。

**影响**

- RabbitMQ 短暂不可用、发布 confirm 超时或连接断开，都会让视频永久停在 `uploaded`。
- 前端轮询 10 分钟后只能看到“等待转码”，没有重试入口。
- 视频可能出现在 Feed 中，但 `/cover` 返回 404，播放走源文件，用户体验和数据状态都不一致。
- API `/health` 仍然返回 200，监控无法发现队列发布失败。

**修复建议**

- 使用 transactional outbox：在同一数据库事务中写视频状态和 outbox 事件，由后台发布器重试。
- 或在发布失败时返回可重试错误（如 503），并明确视频处于“已上传、待转码”，提供 `POST /videos/:id/transcode` 手动重试。
- 增加定时 reconciler：扫描 `uploaded` 超过 N 分钟的视频，重新发布或标记失败。
- 给发布失败、队列积压、最老未处理消息年龄加指标和告警。

**验收**

- 停掉 RabbitMQ 后 complete，接口不会假装完全成功；恢复后视频能自动进入 `ready` 或明确 `failed`。
- 不存在超过阈值仍停留在 `uploaded` 且没有重试记录的视频。
- 发布失败能在监控中看到。

---

### BUG-05 播放量重复计数、只写 Redis，热榜分数不可信

> **状态：部分缓解。** `faf5a4a` 已把详情读取的 `countView` 移除；播放签名仍每次 +1，且浏览量只写 Redis。以下保留初版证据。

**证据等级：A + B**

**证据**

- `internal/video/application/video_service.go:92-105`：HEAD `faf5a4a` 已从 `Get` 移除 `countView`，详情读取不再增加浏览量；这是对初版 `0ca850e` 问题的修复。
- `internal/video/application/video_service.go:506-528`：`GetPlayURL` 每次签发播放 URL 都 `countView`，不区分用户、IP、时间窗口；播放器预取、重试、切换清晰度、刷新页面都会重复加。
- `internal/video/application/video_service.go:159-163`：计数失败只记日志，不影响请求，也没有补偿。
- `internal/video/infrastructure/view_counter_redis.go:25-31`：只写 Redis ZSet `videos:views`，没有数据库持久化、没有去重。
- `migrations/000001_init_schema.up.sql:22-40`：`videos` 表没有 `view_count` 字段，无法从数据库重建或对外展示。
- 初版 `0ca850e` 中，`src/views/UploadView.vue:489`、`552`、`681` 的上传轮询和 `src/views/ProfileView.vue:53` 的喜欢列表也会通过 `Get` 影响浏览量；`faf5a4a` 已消除这条路径，但播放路径仍未处理。

**现象与影响**

- 打开详情不会再计数（已修复）；但每次请求 `/play` 都会加 1，自动播放、预取、失败重试、切换清晰度都会继续放大。
- 同一用户/同一 IP/同一秒重复请求播放，没有去重，脚本可以无限刷。
- 热榜分数由 `views/likes/comments/time` 计算，浏览量被放大后排序不可信。
- Redis 重启/清空后浏览量丢失，数据库没有 `view_count`，无法恢复或核对。
- 前端没有可信的展示数；热榜与详情可能各用一套口径。

**修复建议**

- 保留“详情读取不计浏览”的修复，并补一条回归测试，防止以后又把 `countView` 放回 `Get`。
- 新增独立上报接口，例如 `POST /api/v1/videos/:id/view`，或只在播放器真正开始播放时上报；不要每次签发 URL 都计数。
- 使用 `SETNX`/Redis 计数键做去重：`view:video:<id>:user:<uid>` 或 `view:video:<id>:ip:<ip>`，TTL 30 分钟；登录用户优先按用户 ID。
- 异步批量落库，增加 `videos.view_count` 字段；Redis 作为加速层，数据库作为真相源。
- Feed/详情响应返回 `view_count`；热榜读取同一个持久化口径。
- 明确“浏览”定义（进入详情/开始播放/播放 3 秒），并在文档和前端埋点统一。

**验收**

- 反复轮询 `GET /videos/:id` 不改变浏览量（`faf5a4a` 已达成）。
- 同一用户/时间窗口内重复 play 只加 1；未登录按 IP 去重。
- 浏览量在 Redis 重启后可从数据库恢复；`view_count` 出现在视频响应中。
- 热榜分数与 `view_count` 口径一致。

---

### BUG-06 Feed/List 暴露 uploaded、processing，未 ready 视频会破图

> **状态：已修复（`59bb585`）。** Feed / 公开列表 / Hot / 推荐只返回 `ready`。以下保留初版证据。

**证据等级：A**

**证据**

- `internal/video/domain/media.go:19-20`：`PublishedStatuses = [uploaded, processing, ready]`，注释明确说这三种状态都可播/可 Get。
- `internal/feed/domain/feed.go:21`：Feed 使用同一组状态。
- Feed 查询在 `internal/feed/infrastructure/mysql_repositories.go:52`、`90`、`116`、`150`、`172` 全部使用这组状态；视频列表在 `internal/video/infrastructure/video_repository.go:56` 也使用它。
- `GetCoverURL`（`internal/video/application/video_service.go:534-541`）要求 `CoverObjectKey != ""`；`uploaded/processing` 阶段通常还没有封面，因此返回 404。

**影响**

- 用户 complete 后、Worker 处理完成前，视频就可能出现在关注流/热榜/推荐/视频列表。
- 封面 404，前端显示破图；播放可能回退源文件，但源文件编码不一定被浏览器支持。
- 热榜/推荐会把未完成视频纳入打分，浪费候选名额。
- 互动 Gate 也会把这些视频视为可见，用户可以对一个尚未 ready 的视频点赞/评论。

**修复建议**

- 拆分状态集合：
  - `FeedVisibleStatuses = [ready]`：公开 Feed、热榜、推荐、公开视频列表。
  - `OwnerVisibleStatuses = [uploading, uploaded, processing, ready, failed, aborted]`：仅 owner 的上传/管理接口。
  - `PlayableStatuses = [ready]`（或明确允许源文件回退的白名单）。
- Feed/List/Hot/Recommend 的 SQL 全部改为 `status = 'ready'`；owner 查询单独走 `FindByID`。
- 上传轮询仍可 `GET /videos/:id`，但该接口对非 owner 只返回 ready。
- 补充 `cover_status`/`playable` 字段，前端可以显示“处理中”占位而不是破图。

**验收**

- 停掉 Worker 后 complete 一条视频，Feed/List/Hot/Recommend 不出现它。
- Owner 仍能通过详情轮询看到 `uploaded/processing`。
- Feed 中不存在封面 404 的卡片。

---

### BUG-07 播放/封面 302 计入全局 120 次/分钟限流

**证据等级：A + B**

**证据**

- `internal/router/router.go:36-38`：`v1 := r.Group("/api/v1")` 后直接 `v1.Use(ratelimit)`，所有 `/api/v1` 路由共享同一个 IP 限流。
- `internal/video/delivery/http/video_handler.go:349-382`：`GET /videos/:id/play` 和 `GET /videos/:id/cover` 都注册在这个组内，并返回 302。
- `internal/platform/web/ratelimit.go:44-63`：按 `c.ClientIP()` + 分钟窗口计数，超过 120 返回 429，并带 `Retry-After`。
- 前端 README `73`、`108` 记录了 302 被 Vite 代理改写，以及批量加载封面触发 429 的联调现象。

**影响**

- 一个包含 50 条视频的热榜页面，即使只加载当前项和前后各一条，快速切换 tab、刷新、播放器重试也会很快消耗额度。
- 封面/播放是媒体请求，不是“API 调用”；把它们计入 JSON API 配额会让正常浏览被误伤。
- 429 时前端播放器直接失败，用户看到“api请求频率超限”，而不是可恢复的媒体错误。
- 反向代理/NAT 后的多个用户共享同一 IP，额度更容易被耗尽。

**修复建议**

- 把限流从 `v1.Use` 移到需要保护的子组：登录/注册、写操作、评论、上传等；`GET /play`、`GET /cover` 不计入全局 JSON 配额。
- 为媒体 302 单独设置更宽松的限流（按用户 ID 优先，未登录按 IP），或者依赖 CDN/对象存储出口限流。
- 对同一视频的 presigned URL 做短时缓存，避免每次播放/封面都重新签发。
- 429 响应保留 `Retry-After`，前端做指数退避；不要自动重试风暴。
- 生产环境把媒体出口放到同源网关/CDN，避免浏览器对 `127.0.0.1:8333` 的跨域/混合内容问题。

**验收**

- 连续请求 200 次封面/播放不会导致 JSON API 进入 429。
- 正常刷 Feed 时不再出现“api请求频率超限”。
- 滥用媒体请求仍能被单独限流。

## 4. P1 Bug 详情

### BUG-08 删除视频只删数据库行，不清理对象和互动数据

**证据等级：A**

**证据**

- `internal/video/application/video_service.go:252-272` 的 `Delete` 只执行 `repo.Delete` 和缓存失效。
- `internal/video/domain/storage.go:53-75` 的 `ObjectStorage` 接口没有删除对象的方法；S3 实现也没有 `DeleteObject`。
- `migrations/000001_init_schema.up.sql:22-70` 没有外键，也没有 `ON DELETE CASCADE`。
- `internal/video/domain/media.go:36-42` 的 `CanDelete` 不包含 `uploading` 和 `aborted`。

**影响**

- S3 中的源文件、rendition、cover 永久残留，产生存储成本。
- `video_likes`、`comments` 中的记录不会随视频删除，形成孤儿数据；后续统计/推荐可能读到不存在的视频。
- `uploading` 的视频无法通过 DELETE 清理；`aborted` 的视频也无法 DELETE，和注释“除了 uploading 都能删”不一致。
- 没有异步清理/对账任务，删除失败或部分成功时无法恢复。

**修复建议**

- 引入 `DeleteObject(ctx, key)`，删除时按“源文件、rendition、cover”幂等清理；对象不存在视为成功。
- 数据库事务内删除点赞、评论、视频行；或加外键 `ON DELETE CASCADE`，并在迁移中清理历史孤儿。
- 采用软删除 + 后台清理任务，避免请求内同步删除大对象。
- `CanDelete` 覆盖 `uploading`、`aborted`，或单独提供“清理未完成上传”的管理接口。
- 增加孤儿对象扫描：对象存在但数据库无对应行，定期清理。

**验收**

- 删除视频后，S3 中源文件/rendition/cover 均不存在。
- 点赞、评论查询不再返回该视频的数据。
- `uploading`/`aborted` 视频可以被清理。
- 重复删除幂等，不返回 500。

---

### BUG-09 Worker 更新状态后不失效视频详情缓存

**证据等级：A**

**证据**

- `internal/video/application/media_service.go:17-28` 的 `MediaService` 只持有 repo、transcoder、covers，没有 cache。
- `media_service.go:52-57`、`73-79`、`99-102` 在状态变为 `processing/ready/failed` 后直接 `repo.Save`，没有调用 `Invalidate`。
- `internal/video/infrastructure/video_cache_redis.go:40` 使用 `video:detail:<id>`；TTL 来自 `cache.video_ttl`，默认 10 分钟（`internal/platform/config/config.go:163`）。
- `internal/video/application/video_service.go:102-105` 命中缓存时直接返回旧对象。

**影响**

- Worker 已经把视频推进到 `ready`，API 仍可能返回缓存的 `uploaded/processing`，最长约 10 分钟。
- 上传页轮询会一直显示“等待转码”，封面接口 404，用户以为失败。
- 手动改库、后台修数据也不会让缓存失效，排障时容易误判。
- `failed` 状态同样可能被旧缓存掩盖。

**修复建议**

- 给 `MediaService` 注入 `VideoDetailCache`，在每次 `Save` 成功后 `Invalidate(videoID)`；`MarkFailed` 同样处理。
- 状态更新和缓存失效至少做到“先更新数据库，再删缓存”；删除失败只记日志并由 TTL 兜底。
- 更好的做法是发布领域事件，由 API 侧统一消费并失效缓存，避免 worker 直接依赖 Redis。
- 缓存 value 中带状态版本，读取时校验；或在 `Get` 对非 ready 状态不做长缓存。

**验收**

- Worker 完成一条视频后，紧接着 `GET /videos/:id` 返回 `ready`，不需要等 10 分钟。
- 上传轮询在 Worker 完成后 1 次轮询内结束。
- 手动把状态改为 `failed` 后，详情接口及时反映。

---

### BUG-10 全局限流可被伪造 X-Forwarded-For 绕过

**证据等级：A**

**证据**

- `internal/router/router.go:25` 使用 `gin.New()`；`cmd/api/main.go:142` 构造路由后没有调用 `SetTrustedProxies`。
- `internal/platform/web/ratelimit.go:46` 直接使用 `c.ClientIP()` 作为 key。
- 后端使用 Gin `v1.10.1`（`go.mod:10`）。Gin 默认 `ForwardedByClientIP=true`，且默认信任 `0.0.0.0/0`、`::/0`；没有显式配置可信代理时，客户端可伪造 `X-Forwarded-For`。
- 仓库中没有反向代理配置或“只信任内网代理”的代码/SOP。

**影响**

- 攻击者每次请求换一个 `X-Forwarded-For`，就能拿到新的限流 key，120 次/分钟形同虚设。
- 日志中的客户端 IP 也会被污染，增加溯源难度。
- 如果服务直接暴露在公网，登录、评论、上传等接口都缺少有效的基础限流。

**修复建议**

- 启动时显式调用 `SetTrustedProxies`，只信任实际的反向代理网段；不要信任任意来源。
- 如果直接暴露，禁用 `ForwardedByClientIP` 或只接受由可信代理写入的头。
- 登录用户优先按 `user_id` 限流，未登录再按真实 IP；媒体和 JSON API 分开限流。
- 在网关层做第一道限流，应用层作为兜底。
- 增加伪造 XFF 的测试用例。

**验收**

- 直接请求时伪造不同的 `X-Forwarded-For` 不会获得新的额度。
- 经过可信代理时，真实客户端 IP 能正确识别。
- 登录用户的限流不因 NAT 共享 IP 被误伤。

---

### BUG-11 RabbitMQ 发布者无重连，DLQ 失败会让消费者停摆

**证据等级：A**

**证据**

- `internal/video/infrastructure/rabbitmq_media.go:70-98` 的 `RabbitMQMediaPublisher` 只持有一个 `*amqp.Channel`，没有 `NotifyClose`、重连协程或重新声明拓扑。
- `rabbitmq_media.go:102-140` 每次发布直接使用这个 channel；broker 重启/网络抖动后 channel 关闭，后续所有发布都会失败。
- API `/health` 只检查进程（`internal/router/router.go:30-33`），不会发现 MQ channel 已死。
- 消费者在死信投递失败时直接 `return`，没有 Ack/Nack（`rabbitmq_media.go:256-260`、`297-299`）；`Qos(1)` 在 `rabbitmq_media.go:321`，未确认消息会阻塞后续投递。

**影响**

- RabbitMQ 重启后，API 仍显示健康，但所有新视频都无法入队，永久停在 `uploaded`。
- DLQ 投递失败时，消费者可能停在一条未确认消息上，队列不再前进。
- 生产环境没有队列深度、未确认数、发布失败率监控，故障发现滞后。

**修复建议**

- 增加连接/通道 supervisor：监听 `NotifyClose`，指数退避重连，重新声明 exchange/queue/binding，再恢复发布。
- `PublishTranscodeJob` 失败时返回可重试错误，由上层 outbox/重试器处理；不要只记日志。
- DLQ 投递失败时显式 `Nack(false, true)` 或进入 parked 状态，并记录指标；不要让消息悬空。
- 健康检查增加“MQ channel 可用、队列可声明、最近发布成功时间”。
- 增加队列积压、DLQ 深度、最老消息年龄告警。

**验收**

- 重启 RabbitMQ 后，API 自动恢复发布，不需要重启进程。
- DLQ 不可用时，消费者不会永久卡在 Qos(1)。
- `/health/ready` 能反映 MQ 故障。

---

### BUG-12 上传相关 Handler 固定 3 秒超时且脱离请求上下文

> **状态：部分修复（`e912b21`）。** Complete 已改为 45 秒并绑定请求上下文；ListParts、Abort、Play 等仍为 3 秒 `context.Background()`。

**证据等级：A**

**证据**

- `internal/video/delivery/http/video_handler.go:262`、`284`、`312`、`336`、`355` 对分片 URL、ListParts、Complete、Abort、Play 使用 `context.WithTimeout(context.Background(), 3*time.Second)`。
- `context.Background()` 不会随客户端断开而取消；客户端已经走了，S3/DB 操作还会继续。
- Complete 内部要执行 `ListParts`、`CompleteMultipartUpload`、`Stat`、`repo.Save`（`video_service.go:427-463`），3 秒对大文件明显不足。
- 对比 `Cover` 使用 `c.Request.Context()`（`video_handler.go:375`），说明代码里已有正确写法。

**影响**

- 大文件完成上传时 API 先超时，S3 可能已经成功，形成 BUG-03 的孤儿/卡死状态。
- 客户端断开后继续消耗 S3/DB 连接，重试会叠加负载。
- Play 的 3 秒超时也可能让冷启动/网络抖动下的播放失败。

**修复建议**

- 统一使用 `context.WithTimeout(c.Request.Context(), timeout)`，让客户端断开会取消下游。
- 上传类操作单独配置更长超时（例如 30–60 秒），不要复用普通 JSON 请求的 3 秒。
- 对 Complete 做幂等和补偿（见 BUG-03），不能只靠加超时。
- 将超时写入配置，按环境调整；记录超时指标。

**验收**

- 客户端断开后，服务端 S3/DB 操作能及时取消。
- 大文件 complete 不因 3 秒超时误报失败。
- 超时日志能区分“客户端取消”和“服务端超时”。

---

### BUG-13 Stat 的“对象不存在”被映射成“上传任务不存在”，分支不可达

> **状态：已修复（`e912b21`）。** `NoSuchKey` 与 `NoSuchUpload` 已分别映射为不同领域错误。以下保留初版证据。

**证据等级：A**

**证据**

- `internal/video/infrastructure/object_storage_s3.go:43-55` 的 `storageError` 把 `NoSuchKey`、`NotFound` 和 `NoSuchUpload` 全部映射为 `ErrUploadNotFound`。
- `object_storage_s3.go:165-171` 的 `Stat` 调用 `HeadObject`，对象不存在时返回 `NotFound`，因此也被映射为 `ErrUploadNotFound`。
- `internal/video/application/video_service.go:451-456` 期望 `Stat` 返回 `ErrObjectNotFound` 后再翻译成 `ErrUploadObjectMissing`；这个分支永远不会命中。
- Handler 对 `ErrUploadObjectMissing` 的 409 文案（`video_handler.go:40-41`）也因此无法触达。

**影响**

- complete 后对象丢失时，客户端收到“上传任务不存在”，而不是“最终视频对象缺失”，排障方向被误导。
- 与 BUG-03 叠加：重试逻辑无法区分“上传会话没了”和“对象没生成”，无法做正确的幂等恢复。
- 领域错误 `ErrObjectNotFound`、`ErrUploadObjectMissing` 实际是死代码。

**修复建议**

- 拆分错误映射：`NoSuchKey`/`NotFound` → `ErrObjectNotFound`；`NoSuchUpload` → `ErrUploadNotFound`。
- `Stat` 只返回对象层错误；complete 流程在 `Stat` 返回 `ErrObjectNotFound` 时再翻译成 `ErrUploadObjectMissing`。
- 为 `HeadObject`、`ListParts`、`CompleteMultipartUpload` 分别写错误映射测试。
- 保留原始 operation 和 S3 request id 到日志，便于定位。

**验收**

- 删除最终对象后 complete，返回 409“未找到最终视频对象”，不是“上传任务不存在”。
- `ErrUploadObjectMissing` 分支有测试覆盖。
- S3 错误日志能区分 404 和 NoSuchUpload。

---

### BUG-14 Worker 只做 remux，不做编码校验或真实转码

**证据等级：A + B**

**证据**

- `internal/video/infrastructure/transcoder_ffmpeg.go:121-122` 的 FFmpeg 参数是 `-y -i input -c copy -movflags +faststart output`，只重封装，不改变编码。
- `internal/video/application/media_service.go:73-79` 在 remux 和封面生成成功后直接把状态设为 `ready`，没有 `ffprobe` 校验。
- 没有检查容器、视频编码、像素格式、音频编码、分辨率、时长、帧率。
- 演示数据能播放，是因为 100 条源视频本身就是 H.264/MP4；这不代表任意上传文件都能播放。

**影响**

- 用户上传 HEVC、ProRes、AV1、MKV 等浏览器不支持或容器不兼容的文件，remux 可能成功，但视频被标记 `ready`，前端无法播放。
- 音频编码不兼容、像素格式异常、无音轨/多音轨等场景没有校验。
- 失败时没有明确原因，前端只能显示“转码失败”；没有手动重试。
- 生产环境缺少多码率/多分辨率能力，移动端体验不可控。

**修复建议**

- Worker 先用 `ffprobe` 校验：容器、视频编码、像素格式、音频编码、时长、分辨率、帧率。
- 不在白名单内的源文件直接标记 `failed`，返回可读的失败原因；或进入真实转码。
- 至少转成 H.264/AAC/yuv420p/MP4；需要多端体验时生成多码率 ladder。
- 保存 `duration_ms`、`width`、`height`、`bitrate`、`failure_reason` 等元数据。
- 增加 `POST /videos/:id/transcode` 手动重试和 `transcode_progress` 字段。
- 用一批不同编码/容器的测试素材做回归。

**验收**

- HEVC/ProRes/AV1 测试文件不会被标记 `ready` 后无法播放。
- 失败视频有明确 `failure_reason` 和重试入口。
- 生产素材统一输出浏览器可播放的 H.264/AAC MP4。

---

### BUG-15 热榜 key 无 TTL，ticker 无 interval 防御

**证据等级：A**

**证据**

- `internal/feed/infrastructure/hot_feed_redis.go:57-86` 的 `Rebuild` 使用 `Rename` 替换 `feed:hot`，没有 `Expire`。
- `internal/feed/application/feed_service.go:415` 直接 `time.NewTicker(interval)`；如果配置为 0 或负数，会在 goroutine 中 panic，导致进程退出。
- 当前 `StartHotFeedRefresh` 未接线（BUG-01），但一旦接线，这两个问题会立即暴露。

**影响**

- 刷新失败或未接线时，旧热榜永久保留，用户看到过期内容。
- 配置错误（`feed.refresh_interval: 0`）会让 API 进程崩溃，而不是降级。
- 没有“榜单身龄”指标，无法发现刷新停摆。

**修复建议**

- `RefreshInterval <= 0` 时使用默认值并记录 warning；不要直接 `NewTicker`。
- `Rebuild` 成功后设置 TTL（建议 `3 * interval`），并在读取时检查 key 是否存在/年龄。
- 刷新失败保留旧榜，但记录 `last_success_at` 指标；超过阈值告警。
- 增加手动刷新接口和“热榜最后更新时间”字段。

**验收**

- `refresh_interval: 0` 不会导致进程崩溃。
- 刷新停摆超过 TTL 后热榜为空或返回明确降级，而不是永久旧数据。
- 监控能看到最后一次成功刷新时间。

## 5. P2 问题表

以下问题不阻断演示，但会影响 API 正确性、性能和可维护性。

| ID | 问题 | 证据 | 影响 / 建议 |
| --- | --- | --- | --- |
| BUG-16 | `GET /videos?cursor=-1` 返回 500 | `internal/video/application/video_service.go:181-182`；`internal/video/delivery/http/video_handler.go:24-51` 没有 `ErrVideoCursorInvalid` 分支 | 客户端参数错误被当成服务端错误。增加 400 映射和测试。 |
| BUG-17 | 评论分页忽略非法 `cursor`/`limit` | `internal/interaction/delivery/http/handler.go:188-189` 使用 `cursor, _ :=`、`limit, _ :=` | 非法值静默回到第一页，客户端以为翻页成功。应返回 400。 |
| BUG-18 | `PATCH /videos/:id` 允许把标题改成空字符串 | `internal/video/delivery/http/video_dto.go:24-29` 只有 `omitempty,max=128`，没有 `min=1`；`video_service.go:233-235` 直接赋值 | 出现空标题视频。增加 `min=1` 并在 service 层再校验。 |
| BUG-19 | 密码 `max=72` 按字符校验，bcrypt 按字节限制 | `internal/user/delivery/http/user_dto.go:14`；`internal/user/application/user_service.go:35-38` | 25 个中文字符约 75 字节，能过校验但 bcrypt 报错，接口返回 500。应按字节校验或返回 400。 |
| BUG-20 | 配置默认值 key 写错 | `internal/platform/config/config.go:141` 写成 `v.SetDefault("ttl", "24h")`，应为 `jwt.ttl`；`internal/platform/token/token.go:34-37` 会拒绝 `ttl <= 0` | 没有配置文件/环境变量时 JWT TTL 为 0，应用启动失败。修正 key 并加配置测试。 |
| BUG-21 | 封面 302 没有 `Cache-Control: no-store` | 播放有 `video_handler.go:362-363`；封面的 `382` 没有 | 带时效的 presigned URL 可能被浏览器缓存，过期后破图。与播放保持一致。 |
| BUG-22 | `GET /api/v1/videos` 无尾斜杠会 301/308 | `internal/video/delivery/http/video_handler.go:97` 只注册 `GET("/")` | 客户端/监控容易把重定向当失败。统一路由或文档明确尾斜杠。 |
| BUG-23 | `videos.object_key` 没有唯一约束 | `migrations/000001_init_schema.up.sql:29` 只有普通列；`internal/video/domain/storage.go:80` 注释声称数据库有 unique | 随机 key 碰撞概率低，但约束与注释不一致；迁移/对账时缺少最后防线。 |
| BUG-24 | `comments` 缺 `user_id` 索引 | `migrations/000001_init_schema.up.sql:62-70` 只有 `(video_id, id)`；推荐兴趣查询 `internal/feed/infrastructure/mysql_repositories.go:221-225` 按 `c.user_id` 过滤 | 数据量上来后推荐兴趣查询全表扫。增加 `(user_id, id)` 或 `(user_id, created_at)`。 |
| BUG-25 | Hot/Recommend 候选 SQL 每个视频两个相关子查询 | `internal/feed/infrastructure/mysql_repositories.go:86-89`、`145-149` | 1000 个候选约 2000 次计数子查询，刷新变慢。改为 `LEFT JOIN` 聚合或预聚合计数表。 |
| BUG-26 | `GetPlayURL` 每次直接查 DB，不走视频缓存 | `internal/video/application/video_service.go:507-511` | 热门视频播放每次都打 MySQL。可复用 `VideoDetailCache`，但注意状态/URL 的时效。 |
| BUG-27 | ✅ 已修复（`9e10400`）：`/getme` 改为显式路由，并新增公开 `GET /users/:id` | `internal/user/delivery/http/user_handler.go` | 静态 `/getme` 与 `/:id` 在 Gin 中可以共存；后续如要统一 REST 风格可再迁 `/users/me`。 |
| BUG-28 | 没有 CORS、请求体大小限制、安全头、request ID | `internal/router/router.go:25-49`；`cmd/api/main.go:143-150` | 前端只能靠 Vite 代理；生产直连会被 CORS/大 body/慢连接影响。见 6.2。 |
| BUG-29 | 没有上传大小/类型/时长/分辨率校验，也没有配额和生命周期 | `internal/video/delivery/http/video_dto.go:12-16`；`video_service.go:62-87` | 任意大文件、任意类型都能创建上传任务；没有用户配额；未完成分片无清理。见 6.2。 |

## 6. 缺失能力

### 6.1 产品能力（与 BACKEND_TODO 对应）

这些是前端目前只能占位/降级的产品能力。详细请求/响应示例见 [BACKEND_TODO.md](./BACKEND_TODO.md)，这里给出审计角度的优先级和影响。

| 能力 | 优先级 | 现状与影响 | 对应 |
| --- | --- | --- | --- |
| 视频对象补作者与互动计数 | P0 | Feed 已有 `liked_by_me` / `like_count` / `comment_count` / `view_count`；详情与公开列表仍只有基础字段，且都缺作者对象 | [§1](./BACKEND_TODO.md) |
| 公开用户资料 | ✅ 已落地最小版 | `GET /users/:id` 返回 `id/username/created_at`；按产品决策不扩展头像/简介/统计 | [§2](./BACKEND_TODO.md) |
| 按用户查询作品 | P0 | 自己的作品已有 `GET /videos/mine/ready`；仍没有 `GET /users/:id/videos`，公开主页只能拉全局列表过滤 | [§3](./BACKEND_TODO.md) |
| 当前用户喜欢的视频 | P0 | 没有 `GET /users/me/likes`；前端用 localStorage 记录点赞 ID，换设备丢失 | [§4](./BACKEND_TODO.md) |
| 评论作者信息 | P1 | `CommentResponse` 只有 `id,user_id,content,created_at`；前端需按 `user_id` 逐个查公开资料，存在 N+1 | [§5](./BACKEND_TODO.md) |
| 评论点赞、回复、删除 | P1 | schema 没有评论点赞/回复表；用户无法管理自己的评论 | [§5](./BACKEND_TODO.md)、P2 |
| 关注/取关返回状态 | P2 | 两个接口只返回 204；前端已移除粉丝数展示，关注态仍靠 localStorage | [§6](./BACKEND_TODO.md) |
| 编辑资料与头像上传 | 暂不做 | 产品决策不扩展资料能力；前端已移除入口，头像统一渐变 | [§7](./BACKEND_TODO.md) |
| 修改密码 | 暂不做 | 前端已移除入口；如恢复再补接口与旧 token 失效 | [§8](./BACKEND_TODO.md) |
| 播放计数去重与持久化 | P1 | 播放签名时已累加 Redis `videos:views`，Feed 返回 `view_count`；仍无去重、无数据库持久化 | [§9](./BACKEND_TODO.md)、BUG-05 |
| 热榜分页 | P1 | `GET /feed/hot` 一次返回 50 条，`has_more` 固定 false；客户端无法分页 | [§10](./BACKEND_TODO.md) |
| 媒体 302 排除全局限流 | P1 | 已作为 BUG-07 处理 | [§11](./BACKEND_TODO.md) |
| Worker 更新后失效缓存 | P1 | 已作为 BUG-09 处理 | [§12](./BACKEND_TODO.md) |
| 真实转码/编码校验 | P1 | 已作为 BUG-14 处理 | [§13](./BACKEND_TODO.md) |
| 搜索 | P2 | 没有 `/search`，前端只能本地过滤 | [P2](./BACKEND_TODO.md) |
| 通知 | P2 | 没有点赞/评论/关注通知 | [P2](./BACKEND_TODO.md) |
| 分享计数 | P2 | 没有分享接口/字段 | [P2](./BACKEND_TODO.md) |
| 转码进度/手动重试 | P2 | 只有 `status`，没有 `transcode_progress`/重试接口 | [P2](./BACKEND_TODO.md) |
| 视频时长/分辨率元数据 | P2 | schema 没有 `duration_ms/width/height`，前端只能等 `loadedmetadata` | [P2](./BACKEND_TODO.md) |
| 粉丝/关注列表 | P2 | 没有 `GET /users/:id/followers`、`GET /users/:id/following` | [P2](./BACKEND_TODO.md) |
| 举报/审核 | P2 | 没有举报接口和后台审核 | [P2](./BACKEND_TODO.md) |
| refresh token / logout / token 失效 | P1 | 只有单 JWT，TTL 24h；没有刷新、登出、撤销、改密后失效 | 安全加固 |
| OpenAPI/错误码规范 | P2 | 没有机器可读契约；错误消息和状态码不统一 | 工程化 |

### 6.2 工程能力缺口

#### GAP-ENG-01 生产媒体出口/CDN/同源网关

**证据**

- `configs/config.yaml:26-35` 的对象存储 endpoint 是 `http://127.0.0.1:8333`。
- `video_handler.go:365`、`382` 直接把 presigned S3 URL 作为 302 Location 返回。
- 前端 README `73` 记录了用 Vite `/s3` 代理改写 302 的做法；这是开发期 workaround。

**影响**

- 生产 HTTPS 页面跳转到 `http://127.0.0.1:8333` 会触发混合内容拦截。
- 浏览器直连对象存储需要 CORS、预检、Range、签名字典等配置；当前没有统一网关。
- presigned URL 暴露对象存储域名，难以做防盗链、限速、灰度、缓存。

**建议**

- 提供同源媒体网关（如 `/media/*`）或 CDN，由后端/边缘签名并代理 Range 请求。
- 配置公开的媒体域名、HTTPS、CORS、缓存头和限流；不要把内网 endpoint 返回给客户端。
- 播放/封面 302 只跳转到网关 URL，不暴露 SeaweedFS 地址。

#### GAP-ENG-02 上传校验、配额与生命周期

**证据**

- `CreateUploadRequest` 只有 `title`、`description`（`video_dto.go:12-16`），没有文件大小、类型、时长、分辨率。
- `CreateUpload` 只创建 S3 multipart 和数据库行（`video_service.go:62-87`），没有配额检查。
- 没有 S3 lifecycle 规则清理未完成 multipart；没有“用户每日上传数/总存储”配额。
- 演示数据中的 100 条视频是受控素材；真实用户可能上传任意文件。

**影响**

- 用户可以创建无限上传任务，占用 S3 分片和数据库行。
- 超大文件/错误类型要等 Worker 才失败，浪费带宽和转码资源。
- 未完成上传可能永久残留，和 BUG-03/BUG-08 叠加。

**建议**

- 创建上传任务时校验声明的大小/类型/时长；complete 后再次校验实际对象。
- 增加用户配额：每日上传数、并发上传数、总存储/总时长。
- 配置 S3 lifecycle：未完成 multipart N 天后自动 abort；孤儿对象定期清理。
- 为上传任务增加过期时间，超时自动 abort。

#### GAP-ENG-03 测试、CI 与迁移

**证据**

- `go test ./...` 输出所有包 `[no test files]`；`go vet ./...` 无输出。
- 仓库没有 `.github/` CI 配置；只有 `scripts/smoke_*.ps1` 手工脚本。
- `migrations/` 在当前 HEAD 是未跟踪目录（`git status` 显示 `?? migrations/`）；启动代码不执行 migration。
- 没有 migration runner、版本校验或 schema diff。

**影响**

- 上传状态机、错误映射、限流、缓存失效等高风险逻辑没有自动化保护。
- 新环境无法仅靠仓库启动数据库；schema 变更靠手工，容易漂移。
- 回归依赖人工脚本，无法在合并前发现破坏。

**建议**

- 为 application/service 写单测：complete 分片集合、abort 幂等、错误映射、浏览量去重、Feed 状态过滤。
- 用 testcontainers 或 docker-compose 写集成测试：MySQL/Redis/RabbitMQ/SeaweedFS。
- 把 migrations 纳入版本控制，使用 goose/golang-migrate，在启动或部署流水线执行；CI 校验 schema。
- GitHub Actions：`go vet`、`go test -race`、构建、迁移 dry-run、前端 build。

#### GAP-ENG-04 可观测性与 readiness

**证据**

- `/health` 只返回 `{"status":"ok"}`（`router.go:30-33`），不检查 MySQL/Redis/MQ/S3。
- 没有 metrics、tracing、request ID；访问日志是 Gin 默认格式。
- 没有上传成功率、转码时长、队列积压、DLQ 深度、缓存命中率指标。

**影响**

- MQ 断线、Redis 故障、S3 不可用时 API 仍显示健康，负载均衡继续打流量。
- 线上排障只能翻文本日志，无法关联一次上传的 API → S3 → MQ → Worker 链路。

**建议**

- 增加 `/health/live` 与 `/health/ready`；readiness 检查关键依赖和 migration 版本。
- 接入 Prometheus metrics、OpenTelemetry tracing、request ID 中间件。
- 为上传、转码、Feed、限流、缓存、MQ 增加核心指标和告警。
- 结构化日志统一字段：request_id、user_id、video_id、event_id、duration、error_code。

#### GAP-ENG-05 数据库完整性与性能

**证据**

- schema 没有外键/级联（`migrations/000001_init_schema.up.sql:22-70`）。
- `comments` 缺 `user_id` 索引；`videos.object_key` 缺唯一约束。
- Hot/Recommend 候选 SQL 使用相关子查询（`mysql_repositories.go:86-89`、`145-149`）。
- 没有 `view_count`、`duration_ms`、`width`、`height` 等字段。

**影响**

- 删除视频/用户后孤儿数据累积；统计口径不一致。
- 数据量增长后推荐/热榜刷新变慢。
- 媒体元数据缺失，前端只能运行时探测。

**建议**

- 补外键/级联或应用层事务清理；先清理历史孤儿再上约束。
- 增加 `comments(user_id, id)`、`videos(object_key)` 唯一索引；用 `EXPLAIN` 验证推荐查询。
- 预聚合点赞/评论/浏览计数，或使用覆盖索引 + 批量查询。
- 增加 `view_count`、`duration_ms`、`width`、`height`、`failure_reason`、`transcode_progress`。

#### GAP-ENG-06 HTTP 边界与鉴权生命周期

**证据**

- `router.go:25-49` 没有 CORS、请求体大小限制、安全头、request ID。
- `main.go:143-150` 只设置 `ReadTimeout: 5s`，没有 `ReadHeaderTimeout`、`WriteTimeout`、`IdleTimeout`。
- 鉴权只有 JWT（`internal/platform/web/auth.go`），没有 refresh token、logout、撤销列表。
- 登录/注册也在全局限流内，但没有针对账号的失败次数/锁定策略。

**影响**

- 生产直连前端会遇到 CORS；大 body/慢连接可消耗连接资源。
- token 泄露后 24 小时内无法撤销；改密后旧 token 仍有效。
- 暴力破解/撞库缺少账号维度保护。

**建议**

- 增加 CORS 白名单、`http.MaxBytesReader`、安全响应头、request ID。
- 设置 `ReadHeaderTimeout`、`WriteTimeout`、`IdleTimeout`，并配置反向代理超时。
- 引入 refresh token + 撤销/登出；JWT 加 `jti`/token version，改密后递增。
- 登录失败按账号+IP 限速，必要时验证码/锁定。

#### GAP-ENG-07 补偿、对账与运维工具

**证据**

- outbox 已有（`8a0034f`），但仍缺卡死上传扫描、孤儿对象清理、DLQ 重放工具。
- `uploaded` 永久停留、`uploading` 永久卡死仍没有管理入口。
- 没有后台任务查看某条视频的 S3 key、MQ event、状态变更历史。

**影响**

- 线上出现状态不一致只能手工改库/删 Redis，风险高。
- 无法回答“这条视频为什么没转码”“对象为什么还在”。

**建议**

- 增加 outbox 表和发布器；增加 `uploaded` 超时扫描、`uploading` 超时 abort、孤儿对象清理。
- 提供管理员接口：查看视频状态机、重试转码、重放 DLQ、删除孤儿对象。
- 记录状态变更审计日志（video_id、from、to、reason、operator）。

## 7. 建议排期

不按“先易后难”排，而按“是否会制造不可恢复的数据”排。

| 批次 | 范围 | 完成标准 |
| --- | --- | --- |
| 第一批（发布阻断，剩余） | BUG-02、BUG-05 剩余项、BUG-07；GAP-01 剩余项、GAP-03 | Complete 校验分片集合完整；播放量去重并落库；媒体 302 不再吃 JSON 限流；详情/列表补作者与互动字段；生产媒体出口可用。BUG-01/03/04/06 已完成 |
| 第二批（稳定性） | BUG-08～BUG-12、BUG-14～BUG-15；GAP-ENG-01～GAP-ENG-04、GAP-ENG-06、GAP-ENG-07 | 删除清理完整；Worker 失效缓存；XFF 不可绕过；MQ 可重连；上传超时合理；转码有编码校验；热榜 key 有 TTL；有测试/CI/迁移/readiness。BUG-13 已完成 |
| 第三批（体验与工程） | P2 表；GAP-ENG-05；BACKEND_TODO 的 P1/P2 产品能力 | 搜索/通知/分享/举报等按产品优先级推进；DB 索引/外键/对账工具补齐；OpenAPI 可交付 |

产品 P0 和工程 P0 可以并行：如果只修上传状态机，但 Feed 仍然只有 `user_id` 和标题，前端依然做不出可展示的抖音式 Feed。

## 8. 验收清单

### 8.1 上传与转码

- [ ] `complete` 传 `[1,3]` 且分片 2 存在但未声明时返回 409，不生成最终对象。（BUG-02 仍开放）
- [x] 模拟 S3 complete 成功后 DB 保存失败，重试 complete 返回 200 并推进到 `ready`。（`e912b21`）
- [x] `abort` 连续调用两次，第二次不再返回 409；`aborted` 视频可删除。（`e912b21`）
- [x] RabbitMQ 停止时 complete，不出现“接口成功但永久 uploaded”；恢复后能自动/手动补发。（`8a0034f` outbox）
- [ ] 客户端断开后，服务端 S3/DB 操作能取消，不继续占用资源。
- [x] complete 的 HTTP 超时足够大文件使用，且失败可重试。（`e912b21` 改为 45 秒；ListParts 等仍 3 秒）
- [ ] HEVC/ProRes/AV1 测试文件不会被标记 `ready` 后无法播放。
- [ ] 删除视频后 S3 源文件/rendition/cover、点赞、评论均被清理。

### 8.2 Feed 与媒体

- [x] API 启动后 1 分钟内热榜完成一次刷新。（`4f953f4`）
- [ ] `feed:hot` TTL 大于 0。（BUG-15 仍开放）
- [x] 新视频 `ready` 后下个刷新周期进入热榜；未 ready 视频不进入 Feed/List/Hot/Recommend。（`59bb585`）
- [ ] Feed/详情返回 `author`、`like_count`、`comment_count`、`view_count`、`is_liked`、`is_following_author`。（Feed 已有计数；作者、详情、关注态仍缺）
- [ ] 连续请求 200 次封面/播放不会导致 JSON API 429；正常刷 Feed 不再出现“api请求频率超限”。
- [ ] 封面 302 和播放 302 都带 `Cache-Control: no-store`。
- [ ] 生产环境 302 指向 HTTPS 同源/CDN 地址，不指向 `127.0.0.1:8333`。

### 8.3 浏览量

- [x] 反复轮询 `GET /videos/:id` 不改变浏览量。（`faf5a4a`）
- [ ] 同一用户/时间窗口内重复 play 只加 1；未登录按 IP 去重。
- [ ] 浏览量落库，Redis 重启后可恢复；`view_count` 出现在视频响应中。（Feed 已返回 `view_count`；仍未落库）
- [ ] 热榜分数和 `view_count` 使用同一口径。

### 8.4 安全与工程化

- [ ] 伪造 `X-Forwarded-For` 不会获得新的限流额度；只信任配置的反向代理。
- [ ] 有 CORS 白名单、请求体大小限制、安全响应头、request ID。
- [ ] `/health/ready` 能反映 MySQL/Redis/MQ/S3 状态。
- [ ] `go test ./...` 不再全部 `[no test files]`；CI 执行 `go vet`、`go test -race`、迁移 dry-run。
- [ ] `migrations/` 纳入版本控制，部署时自动执行；新环境可仅靠仓库启动。
- [ ] `comments(user_id, id)`、`videos(object_key)` 等索引/约束补齐，并有 `EXPLAIN` 验证。

## 9. 前端临时缓解（不等于后端修复）

前端仓库已经做了以下降级，目的是让演示可用；后端修复后应逐步移除。

| 措施 | 位置 | 说明 |
| --- | --- | --- |
| `/api` 代理到 8081，`/s3` 代理到 8333 | `vite.config.ts`；README `73` | 绕开开发期 CORS 和 302 指向内网 S3 的问题；生产不能依赖这个代理 |
| 只为当前项和前后各一条加载封面/视频源 | Feed 组件；README `108` | 避免 50 条热榜同时拉封面触发 429；根因仍是 BUG-07 |
| 429 错误提示与退避 | 前端 API 层 | 读取 `Retry-After`，避免自动重试风暴；后端仍应把媒体请求移出 JSON 限流 |
| 上传轮询 3 秒、最多 10 分钟 | `src/views/UploadView.vue` | 轮询详情在 `faf5a4a` 后不再影响浏览量；Complete/Abort 已幂等，前端直接按返回状态收尾，减少无效轮询 |
| 断点续传任务写入 localStorage | `src/views/UploadView.vue` | 刷新后可恢复；ListParts 返回 409 时会尝试用 Complete 按最终对象恢复 |
| 作者名使用公开资料 | `src/lib/userProfile.ts` | `GET /users/:id` 只提供用户名；头像统一用用户 ID 生成渐变 |
| 公开作品列表降级 | `src/views/UserProfileView.vue`、`src/api/videos.ts` | 后端仍缺 `GET /users/:id/videos`，前端最多翻 5 页公开列表按 `user_id` 过滤 |
| 喜欢/关注状态本地持久化 | `src/stores/interactions.ts` | 后端仍缺“我的喜欢”和 `is_following`；Feed 的 `liked_by_me` 会覆盖点赞状态 |
| 不使用 `ffmpeg.wasm` 做客户端转码 | README | 移动端性能/内存不可控；转码必须由后端完成，见 BUG-14 |

前端当前状态：`npm run build` 通过；`verify100.mjs` 39 项检查通过；CDP 冒烟覆盖热榜 50、推荐/关注各 10、评论抽屉、详情、上传、个人页。详细演示数据说明见 README。`9e10400` 之后前端已适配 Feed 统计、公开资料、`/videos/mine/ready` 和 Complete/Abort 幂等返回。

## 10. 复现与验证记录

### 10.1 环境

| 组件 | 地址/版本 |
| --- | --- |
| API | `http://127.0.0.1:8081/api/v1` |
| MySQL | `127.0.0.1:3306`，库 `minitube` |
| Redis | `127.0.0.1:6379` |
| RabbitMQ | `127.0.0.1:5672` |
| S3/SeaweedFS | `http://127.0.0.1:8333`，桶 `minitube` |
| 后端 | Go，审计初版 `faf5a4a`，当前复核 `9e10400` |
| 前端 | Vue 3 + Vite，基线 `77900fa` + 本次适配改动 |

### 10.2 已执行检查

```bash
# 后端
go test ./...    # 所有包均为 [no test files]
go vet ./...     # 无输出

# 前端
npm run build    # vue-tsc + vite build 通过
node verify100.mjs   # 39 项演示数据/API 检查通过
node cdp-test.mjs    # 热榜/推荐/关注/评论/详情/上传/个人页冒烟通过
```

另外对第 85 条视频单独下载后执行 `ffprobe`，确认是完整的 H.264 / 1280×720 / 10 秒 MP4。这说明“真实分片上传 + 对象存储 + Worker remux”在受控素材上链路可用；不证明任意编码都能处理（见 BUG-14）。

### 10.3 关键复现命令

**热榜刷新（已修复，命令保留）**

```bash
redis-cli DEL feed:hot
# 等待 2 分钟以上
curl -s http://127.0.0.1:8081/api/v1/feed/hot
redis-cli TTL feed:hot
```

当前预期：热榜会自动重建；但 `TTL` 仍为 `-1`（BUG-15 未修）。

**非法游标返回 500**

```bash
curl -i "http://127.0.0.1:8081/api/v1/videos?cursor=-1"
```

预期：当前代码返回 500；修复后应为 400。

**评论非法分页被静默忽略**

```bash
curl -i "http://127.0.0.1:8081/api/v1/videos/100/comments?cursor=abc&limit=abc"
```

预期：当前代码返回 200 和第一页；修复后应为 400。

**浏览量口径**

```bash
# 先记录当前值
redis-cli ZSCORE videos:views 100

# 连续请求详情两次（第二次通常命中缓存）；faf5a4a 后不应改变浏览量
curl -s http://127.0.0.1:8081/api/v1/videos/100 > /dev/null
curl -s http://127.0.0.1:8081/api/v1/videos/100 > /dev/null

# 再连续请求播放两次，模拟预取/重试
curl -s -o /dev/null http://127.0.0.1:8081/api/v1/videos/100/play
curl -s -o /dev/null http://127.0.0.1:8081/api/v1/videos/100/play

redis-cli ZSCORE videos:views 100
```

预期：详情请求不改变浏览量；两次播放请求会让 Redis 分数增加 2，即使同一用户、同一秒也没有去重。

**媒体 302 触发 429**

```bash
for i in $(seq 1 130); do
  curl -s -o /dev/null "http://127.0.0.1:8081/api/v1/videos/100/cover"
done
```

预期：超过 120 次/分钟后返回 429；如果同时请求 JSON API，会一起被限流。

**XFF 绕过**

```bash
for i in $(seq 1 130); do
  curl -s -o /dev/null \
    -H "X-Forwarded-For: 10.0.0.$i" \
    "http://127.0.0.1:8081/api/v1/videos/100/cover"
done
```

预期：当前代码每次都是新 key，不会触发 429；修复后只信任可信代理。

**complete 分片子集**

需要先创建 3 分片上传任务并上传 1、2、3，然后：

```bash
curl -X POST "http://127.0.0.1:8081/api/v1/videos/<id>/complete" \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"part_numbers":[1,3]}'
```

预期：当前代码可能返回 200 并生成缺分片的视频；修复后应返回 409，且不调用 S3 complete。

## 11. 证据索引

| 文件 | 关键行 | 用途 |
| --- | --- | --- |
| `cmd/api/main.go` | `132-150` | `feedSvc` 构造；没有热榜启动调用；HTTP server 只设置 `ReadTimeout` |
| `internal/feed/application/feed_service.go` | `408-433` | 已实现 `StartHotFeedRefresh`，但无人调用；`415` 无 interval 防御 |
| `internal/feed/infrastructure/hot_feed_redis.go` | `57-86` | 热榜 Rebuild，无 TTL |
| `internal/feed/domain/feed.go` | `21` | Feed 状态集合含 `uploaded/processing` |
| `internal/feed/infrastructure/mysql_repositories.go` | `52`、`86-89`、`90`、`116`、`145-149`、`150`、`172` | Feed 状态过滤与相关子查询 |
| `internal/video/application/video_service.go` | `62-87`、`92-163`、`178-212`、`252-272`、`291-320`、`397-551` | 上传、缓存、分页、删除、complete/abort、播放、浏览量 |
| `internal/video/application/media_service.go` | `37-106` | Worker 状态推进，无缓存失效 |
| `internal/video/delivery/http/video_handler.go` | `24-55`、`105-382` | 错误映射、3 秒超时、302、上传/删除路由 |
| `internal/video/delivery/http/video_dto.go` | `12-29`、`35-47` | 上传/更新校验、视频响应字段 |
| `internal/video/domain/media.go` | `19-42` | `PublishedStatuses`、`CanDelete` |
| `internal/video/domain/storage.go` | `53-80` | `ObjectStorage` 无删除方法；object key unique 注释 |
| `internal/video/infrastructure/object_storage_s3.go` | `43-55`、`95-179` | 错误映射、ListParts/Complete/Abort/Stat |
| `internal/video/infrastructure/transcoder_ffmpeg.go` | `104-154` | 仅 `-c copy` remux |
| `internal/video/infrastructure/video_cache_redis.go` | `40-113` | `video:detail` 缓存与 TTL |
| `internal/video/infrastructure/rabbitmq_media.go` | `70-140`、`250-322` | 发布者单 channel、DLQ、Qos |
| `internal/router/router.go` | `25-49` | `gin.New`、全局限流、`/health` 只检查进程 |
| `internal/platform/web/ratelimit.go` | `44-63` | `c.ClientIP()` + 分钟窗口 |
| `internal/interaction/delivery/http/handler.go` | `126`、`147`、`188-189` | 关注 204；评论分页忽略错误 |
| `internal/interaction/delivery/http/dto.go` | `24-38` | 评论响应只有 `user_id` |
| `internal/user/delivery/http/user_dto.go` | `12-19` | 密码 `max=72`、`UserResponse` 字段 |
| `internal/user/application/user_service.go` | `32-46` | bcrypt 注册 |
| `internal/platform/config/config.go` | `141`、`163`、`167` | 默认 key 写错；缓存 TTL；热榜间隔 |
| `migrations/000001_init_schema.up.sql` | `22-70` | 无外键、无 view_count、comments 索引缺失、object_key 无 unique |
| `README.md`（前端） | `73`、`100-108`、`125-131` | `/s3` 代理、分片上传流程、429 说明 |

## 12. 审计限制

- 本次审计时 API、Redis、RabbitMQ、S3 未全部运行，因此部分结论是代码路径确认（A），不是现场复现（C）；100 条演示数据的联调结论为 B。
- 没有做生产级压测、故障注入、安全渗透；限流、MQ 重连、S3 错误映射的结论来自代码和局部联调，建议按第 8 节做故障演练。
- SeaweedFS 对“非连续分片 complete”的具体行为需要在测试环境确认；AWS S3 语义允许非连续，当前代码没有防御，这是确定的风险。
- 演示素材都是 H.264/MP4/无音轨，不能代表真实用户编码分布；BUG-14 的严重性会随素材复杂度上升。
- `migrations/` 在当前后端 HEAD 未跟踪；如果交付时仍不纳入版本控制，新环境无法仅靠仓库重建 schema。
- 前端临时缓解只保证演示可用，不能替代后端修复；尤其 429、浏览量、热榜、上传卡死会随数据量/使用频率放大。

## 13. 交付说明

- 本文是后端可直接执行的审计清单：先看第 2 节 P0 表，再按 BUG 编号逐项修复；产品接口细节看 [BACKEND_TODO.md](./BACKEND_TODO.md)。
- 建议后端在合并修复时同步补：单元测试、集成测试、迁移、readiness、指标；否则同类状态机问题很容易回归。
- 审计期间没有修改后端仓库；后端 `git status` 仅保留既有未跟踪文件 `FRONTEND_GUIDE.md`、`migrations/`。
- 变更记录：2026-10-28 初版基于后端 `0ca850e`；同日复核 `faf5a4a`（修复 `Get` 重复计数），前端 `e5a8060`。2026-10-29 复核到 `9e10400`：关闭 BUG-01/03/04/06/13/27，部分关闭 BUG-05/12 与 GAP-01/02；前端同步适配 Feed 统计、公开资料、`/videos/mine/ready` 和幂等上传收尾。





