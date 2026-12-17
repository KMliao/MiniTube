# 后端待补接口清单

> 对照后端 `9e10400`（2026-10-29）。代码级 bug、上传/转码状态机、Feed 可见性和工程能力审计见 [BACKEND_ISSUES.md](./BACKEND_ISSUES.md)（初版基于 `0ca850e`，当前基线 `9e10400`）。
>
> 更新：当前后端已补充收藏关系与收藏流、`video_stats`/`video_daily_stats` 读模型、实时热榜、简单推拉结合关注流，以及 `videos.published_at`。本文档中部分旧缺口已解决，保留作为历史对照。

本文档列出 MiniTube Web 目前**无法从后端获得**、只能用占位或降级实现的能力。按作品集展示优先级分为 P0 / P1 / P2。

## 已落地（`9e10400`）

- Feed（Hot / 关注 / 推荐）已返回 `liked_by_me`、`like_count`、`comment_count`、`view_count`，Hot 支持可选鉴权。
- 公开用户资料 `GET /users/:id` 已上线，返回 `id / username / created_at`；不存在返回 404。
- 当前用户全部 `ready` 作品 `GET /videos/mine/ready` 已上线。
- Feed / 公开列表 / Hot / 推荐只返回 `ready` 视频。
- Complete / Abort 已幂等，热榜定时刷新已接线，转码任务已改为 outbox。

仍缺的能力见下文。头像统一由前端按用户 ID 生成渐变，不再等待头像字段；公开资料也只使用后端现有的最小字段。

约定：

- 前缀统一为 `/api/v1`。
- 鉴权沿用现有 JWT：`Authorization: Bearer <token>`。
- 错误体沿用 `{ "code": 123, "message": "..." }`。
- 标了「需登录」的接口，未登录返回 401；可选登录的接口在带 token 时应返回个性化字段（如 `is_liked`）。
- 时间统一为 RFC3339，例如 `2026-10-28T10:00:00Z`。
- 所有 `*_count` 用整数，缺省为 `0`。

---

## P0：决定 Feed 是否“像个抖音”

### 1. Feed 之外的视频对象补充作者与互动计数（部分落地）

**现状**：Feed 视频已经返回 `liked_by_me`、`like_count`、`comment_count`、`view_count`；但仍没有作者对象和 `is_following`。视频详情 `GET /videos/:id`、公开列表 `GET /videos/` 仍只返回基础字段，前端详情页只能复用 Feed 快照。

**建议**：给 `VideoResponse`（详情、列表、`/videos/mine/ready`）补作者与互动计数，避免前端 N+1 请求，也让详情页不再依赖 Feed 快照。

涉及接口：

- `GET /videos/`
- `GET /videos/:id`
- `GET /videos/mine/ready`

期望的视频对象（在现有 Feed 字段基础上）：

```json
{
  "id": 42,
  "user_id": 7,
  "title": "凌晨四点的城市",
  "description": "一段街头延时摄影",
  "status": "ready",
  "created_at": "2026-10-27T18:20:11Z",
  "updated_at": "2026-10-27T18:21:02Z",
  "author": {
    "id": 7,
    "username": "kmiao"
  },
  "like_count": 128,
  "comment_count": 12,
  "view_count": 2048,
  "liked_by_me": false,
  "is_following_author": false
}
```

字段说明：

| 字段 | 说明 |
| --- | --- |
| `author` | 冗余作者信息；头像仍由前端渐变生成，不需要 `avatar_url` |
| `like_count` | 点赞总数（Feed 已返回） |
| `comment_count` | 评论总数（Feed 已返回） |
| `view_count` | 播放/浏览数（Feed 已返回） |
| `liked_by_me` | 当前登录用户是否点赞；匿名请求省略或返回 `false`（Feed 已返回） |
| `is_following_author` | 当前登录用户是否关注作者；匿名返回 `false`（仍缺） |

前端落点：

- `src/api/types.ts` 的 `VideoLite` / `FeedVideo` 类型。
- `src/views/VideoDetailView.vue` 直接使用详情响应里的统计字段。
- `src/stores/interactions.ts` 用服务端值初始化，localStorage 只作为兜底。

---

### 2. 公开用户资料（已落地最小版本）

**已上线**：`GET /api/v1/users/:id`，公开访问，返回：

```json
{
  "id": 7,
  "username": "kmiao",
  "created_at": "2026-09-01T09:00:00Z"
}
```

- 用户不存在返回 `404`。
- 前端已接入 `src/api/users.ts` 与 `src/lib/userProfile.ts`，并缓存 404，避免重复请求。
- 产品决策：后端不增加头像、简介、粉丝/获赞统计等资料能力；头像统一用前端渐变。

因此本节不再要求扩展字段。若未来确实需要展示简介或统计，再单独立项。

---

### 3. 按用户查询作品（仍缺）

**现状**：当前用户自己的作品已可走 `GET /videos/mine/ready`；但公开用户主页仍只能翻公开视频列表再按 `user_id` 过滤，最多 5 页，用户作品多时会漏。

**接口**：

```http
GET /api/v1/users/:id/videos?cursor=0&limit=20
```

可选登录：用于返回 `is_liked` 等个性化字段。

期望响应（与现有视频列表保持一致）：

```json
{
  "videos": [
    {
      "id": 42,
      "user_id": 7,
      "title": "凌晨四点的城市",
      "description": "一段街头延时摄影",
      "status": "ready",
      "created_at": "2026-10-27T18:20:11Z",
      "updated_at": "2026-10-27T18:21:02Z",
      "author": { "id": 7, "username": "kmiao" },
      "like_count": 128,
      "comment_count": 12,
      "view_count": 2048,
      "liked_by_me": false
    }
  ],
  "next_cursor": 172,
  "has_more": true
}
```

- 默认只返回 `status = ready` 的作品；自己的作品可继续使用现有的 `GET /videos/mine/ready`，或加 `?include_unready=true` 并校验请求者是否为本人。
- 建议按 `created_at DESC, id DESC` 排序并使用与现有列表一致的游标语义。

前端落点：替换 `src/api/videos.ts` 中的 `listVideosByUser`；个人页作品已改用 `listMyReadyVideos`。

---

### 4. 当前用户喜欢的视频列表

**现状**：个人主页的“喜欢”Tab 依赖 localStorage 里记录的点赞 ID，换设备或清缓存后丢失。

**接口**：

```http
GET /api/v1/users/me/likes?cursor=0&limit=20
```

需登录。

期望响应：

```json
{
  "videos": [
    {
      "id": 42,
      "user_id": 9,
      "title": "海边日落",
      "description": "",
      "status": "ready",
      "created_at": "2026-10-20T10:00:00Z",
      "updated_at": "2026-10-20T10:02:00Z",
      "author": { "id": 9, "username": "sunset" },
      "like_count": 88,
      "comment_count": 3,
      "view_count": 900,
      "liked_by_me": true,
      "liked_at": "2026-10-21T08:30:00Z"
    }
  ],
  "next_cursor": 120,
  "has_more": false
}
```

- 按点赞时间倒序。
- 视频被删除后从列表过滤，不要返回空对象。

前端落点：`src/views/ProfileView.vue` 的 `loadLiked`，替换现在逐个 `GET /videos/:id` 的实现。

---

## P1：完善互动与个人资料

### 5. 评论返回作者信息

**现状**：`CommentResponse` 只有 `user_id`，没有作者对象。前端只能按 `user_id` 逐个请求 `GET /users/:id` 补用户名，评论多时会产生 N+1 请求。

**接口**：`GET /videos/:id/comments` 与 `POST /videos/:id/comments`。

期望响应：

```json
{
  "comments": [
    {
      "id": 501,
      "user_id": 7,
      "content": "这个转场很舒服",
      "created_at": "2026-10-27T19:00:00Z",
      "author": {
        "id": 7,
        "username": "kmiao"
      },
      "like_count": 4,
      "liked_by_me": false,
      "reply_to": null
    }
  ],
  "next_cursor": 480,
  "has_more": true
}
```

- `author` 与视频对象保持一致，便于前端复用头像组件。
- `reply_to` 预留给二级回复；暂不实现时可固定为 `null`。

前端落点：`src/components/CommentPanel.vue` / `CommentsDrawer.vue`。

---

### 6. 关注/取关幂等（计数暂不做）

**现状**：`POST/DELETE /users/:id/follow` 返回空体，前端只能用本地记录维持关注态。前端已移除粉丝数展示，因此不再需要 `follower_count`。

**建议**：保持两个接口幂等，重复关注/重复取关不要返回 409；如果未来重新展示粉丝数，再返回：

```json
{
  "following": true,
  "follower_count": 341
}
```

- `following` 表示操作后的状态。
- 当前前端落点：`src/stores/interactions.ts` 的 `toggleFollow`；只关心请求成功/失败。

---

### 7. 编辑个人资料与头像（暂不做）

**产品决策**：后端不再增加资料类能力，前端已移除“编辑资料”入口。头像统一使用前端渐变，不提供头像上传。

如果未来重新立项，再补充 `PATCH /users/me` 与头像上传接口；当前不作为待办。

---

### 8. 修改密码（暂不做）

**产品决策**：前端已移除“修改密码”入口，当前不要求后端提供该接口。若未来恢复，建议：

```http
PUT /api/v1/users/me/password
Content-Type: application/json

{
  "old_password": "old-pass",
  "new_password": "new-pass"
}
```

需登录。成功返回 `204`，旧密码错误返回 `400` 或 `401`。

---

### 9. 播放计数（已落地，去重仍可优化）

**现状**：后端在签发播放临时 URL 时累加 `videos:views`，Feed 已返回 `view_count`。前端不需要额外上报播放。

**仍可优化**：

- 同一用户/IP 在短时间窗口内去重，避免刷新或重复加载导致浏览量虚高。
- 如果改为异步批量写入，需要在文档里明确读取延迟。

---

### 10. 热榜分页

**现状**：`GET /feed/hot` 一次返回完整榜单，`has_more` 固定为 `false`。

**建议**：增加 `?cursor=0&limit=20`，响应补 `next_cursor` / `has_more`，与关注流保持一致：

```json
{
  "feed": [{ "video": { "...": "..." }, "score": 987.5 }],
  "next_cursor": 20,
  "has_more": true
}
```

前端 `HomeView.vue` 的热榜分支需要小幅改造以支持无限滚动。

---

### 11. 媒体 302 不应计入全局 API 限流

**现状**：全局中间件按客户端 IP 限制 120 次/分钟，`GET /videos/:id/play` 和 `GET /videos/:id/cover` 也计入。热榜一次 50 条，即使前端只给邻近卡片加载封面，切几次 tab、再翻几页也会收到 429；前端会直接进入 `api请求频率超限` 错误态。

**建议**：

- 把媒体重定向（play/cover）排除在限流之外，或单独给更高的额度。
- 已登录请求按用户 ID 限流，未登录再按 IP，避免 NAT / 代理下所有用户共享同一份额度。
- 429 响应补 `Retry-After`，前端可以据此退避而不是立即重试。

前端已做的缓解：`VideoSlide` 只为当前项和前后各一条加载封面与视频源，避免 50 张封面同时请求。

---

### 12. worker 更新状态后失效视频详情缓存

**现状**：`RedisVideoCache` 缓存 `video:detail:<id>` 10 分钟；worker 在 `media_service.go` 把状态从 `processing` 推进到 `ready` 后没有调用 `Invalidate`。上传页轮询可能收到旧的 `processing`，最长持续约 10 分钟；直接改库补数据时也会遇到同样的陈旧缓存。

**建议**：状态更新成功后 `DEL video:detail:<id>`，或统一走 cache-aside 失效；`rendition_object_key`、`cover_object_key` 的变更也应纳入失效条件。

---

### 13. worker 只做 remux，没有真正的转码

**现状**：`transcoder_ffmpeg.go` 使用 `-c copy -movflags +faststart`，只重封装不转码，也不校验编码、分辨率、帧率。上传 HEVC、ProRes、AV1、损坏文件或浏览器不支持的音轨时，可能状态 `ready` 但播放失败。

**建议**：

- 至少用 ffprobe 校验 H.264/AAC、yuv420p、偶数宽高；不合格直接 `failed` 并返回原因。
- 需要兼容手机素材时做真实转码：H.264/AAC、限制码率和分辨率、生成多档。
- 前端目前不做视频转码，只读取元数据做预览；详细结论见 README。

---

### 14. Feed 互动统计的实时性

**现状**：关注流每次请求实时查 MySQL 点赞/评论数并读取 Redis 浏览量；但另外两条流有快照：

- 热榜：统计值（`like_count` / `comment_count` / `view_count`）随 `feed:hot` 的 ZSet member 一起保存，按 `feed.refresh_interval`（默认 `1m`）重建，最多滞后约一个刷新周期。
- 推荐流：首次请求生成推荐会话时把统计值写进会话快照，后续翻页一直复用；同一会话内点赞/评论/播放变化不会反映，重新进入推荐流才会重建。

点赞、评论、关注接口也不会主动更新这两份快照。

**建议**：

- 热榜和推荐会话只保存视频 ID、分数和推荐理由，分页回源时按当前页 ID 批量读取点赞/评论数（MySQL）和浏览量（Redis），与关注流保持同一口径。
- 如果坚持快照，至少在点赞/评论/播放后更新对应 member，或显著缩短热榜刷新周期；推荐会话则需要在每次翻页时刷新当前页统计。
- 明确 `view_count` 的读取延迟和去重口径。

**前端约定**：不做补偿，不轮询统计，也不在前端重算；直接展示后端返回值。当前用户点赞/评论后的本地更新只用于即时操作反馈。

---

## P2：锦上添花

| 能力 | 建议接口 | 说明 |
| --- | --- | --- |
| 搜索视频/用户 | `GET /search?q=&type=video|user&cursor=` | 顶部搜索框目前是装饰 |
| 评论点赞 | `POST/DELETE /comments/:id/like` | 返回 `{ liked, like_count }` |
| 二级回复 | `POST /comments/:id/replies` | 评论对象增加 `reply_to` / `reply_count` |
| 通知 | `GET /notifications?cursor=` | 点赞、评论、关注通知；需要未读数 |
| 分享计数 | `POST /videos/:id/share` | 返回 `{ share_count }` |
| 转码进度 | `GET /videos/:id` 增加 `transcode_progress` | 发布页现在只能轮询 `status`，进度条是模拟的 |
| 视频元数据 | 视频对象增加 `duration_ms`、`width`、`height`、`cover_status` | 网格卡片可显示时长、避免封面 404 |
| 关注/粉丝列表 | `GET /users/:id/followers`、`/following` | 主页计数点击后展示 |
| 举报/拉黑 | `POST /videos/:id/report` 等 | 内容安全相关 |

---

## 已修问题（无需再跟）

1. ~~热榜刷新任务没有被启动~~：`4f953f4` 已在 `cmd/api/main.go` 接线 `StartHotFeedRefresh`。
2. ~~`GET /users/getme` 少了前导斜杠~~：`9e10400` 已改为 `/getme`，并新增公开 `GET /users/:id`。
3. ~~转码任务与视频状态不同事务~~：`8a0034f` 已改为 outbox。
4. ~~Complete / Abort 不幂等~~：`e912b21` 已支持幂等重入，Complete 超时 45 秒并返回最新视频对象。
5. ~~非 `ready` 视频进入 Feed~~：`59bb585` 已限制 Feed / 列表只暴露 `ready`。
6. ~~缺少当前用户 ready 作品列表~~：`f452d73` 已新增 `GET /videos/mine/ready`。
7. ~~Feed 缺少互动统计~~：`8f09818` 已补充 `liked_by_me` / `like_count` / `comment_count` / `view_count`。
8. ~~没有公开用户资料~~：`9e10400` 已新增 `GET /users/:id`（仅最小字段）。

## 仍可顺手修的小问题

1. `GET /videos/` 必须带尾斜杠，`GET /videos` 会 301/404；建议统一路由风格，或在网关层做重写。
2. `POST /videos/:id/complete` 的 `part_numbers` 有 `max=100` 限制，前端已适配；如果未来支持大文件，建议后端改为分页 complete 或去掉 100 上限。
3. 建议给 Feed/详情响应加 `Cache-Control: no-store`，避免 302 播放地址被浏览器缓存后过期。
4. 生产环境需要配置 CORS（允许前端域名、`Authorization` 头），或由同域网关统一代理 `/api`；如果前端是 HTTPS，后端 302 到 `http://127.0.0.1:8333` 会触发混合内容拦截，需要让存储也走同源反向代理。

---

## 优先级建议

如果只做一轮后端迭代，按这个顺序收益最高：

1. **视频详情/列表补作者与互动字段** —— 详情页不再依赖 Feed 快照，网格和详情都能直接展示统计。
2. **`GET /users/:id/videos`** —— 公开用户主页从列表过滤降级变成真实分页列表。
3. **评论补 `author`** —— 评论区可读性直接提升。
4. **`GET /users/me/likes`** —— 喜欢 Tab 不再依赖 localStorage。
5. 其余按 P1/P2 推进。
