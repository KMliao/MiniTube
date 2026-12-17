# MiniTube Web

MiniTube 的展示型 Web 前端，界面参考抖音网页端：全屏竖滑 Feed、右侧互动栏、评论抽屉、发布页、登录注册和个人主页。

本项目位于 monorepo 的 `frontend/`，Go 后端位于 `../backend`。前端通过 HTTP API 调用后端，不包含任何后端代码；后端尚未提供的字段和接口由前端的适配层做占位与降级，清单见 [BACKEND_TODO.md](./BACKEND_TODO.md)。

## 技术栈

- Vue 3（`<script setup>` + Composition API）
- Vite 6 + TypeScript
- Vue Router 4
- Pinia
- `@lucide/vue` 图标

## 快速开始

```bash
# 1. 安装依赖
npm install

# 2. （可选）复制环境变量
copy .env.example .env

# 3. 启动开发服务器
npm run dev
# http://localhost:5173
```

默认假设后端通过 Compose + NGINX 运行在 `http://localhost:8080`；如果直接 `go run ./cmd/api`，把 `VITE_API_TARGET` 改成 `http://localhost:8081`。若后端未启动，首页会显示明确的错误态；登录/注册页、用户主页和 404 页仍可正常查看。

演示环境默认开启自动登录：没有本地 token 时会用 `VITE_DEMO_USERNAME` / `VITE_DEMO_PASSWORD` 登录 `demo` 账号。生产构建请把 `VITE_DEMO_AUTO_LOGIN` 设为 `false`。

生产构建：

```bash
npm run build     # vue-tsc 类型检查 + vite build
npm run preview   # 本地预览 dist
```

## 演示数据

当前本地演示数据通过真实 API 写入 SeaweedFS、MySQL 和统计读模型：

- 100 个账号：前 20 个是创作者（含 `demo`），其余是观众账号，密码统一为 `Demo123456`。
- 100 个小视频 + 3 个大视频已完成分片上传、转码和封面生成；另保留 1 个大视频上传任务用于续传测试。
- 视频带有真实标题、简介和评论；发布时间分布在最近一个月，方便演示实时热榜和推荐流。
- 点赞、收藏、评论、关注由大量不同账号随机产生；互动总数和浏览量统一写入 `video_stats`。
- 大视频覆盖：正常分片上传、ListParts 续传、缺片 Complete 409、幂等 Complete。
- 测试素材包含 H.264 MP4；前端使用 `object-fit: contain`，在竖屏 Feed 里可能上下留黑。
- 演示环境默认自动登录 `demo`，该账号有多部作品、收藏、关注和互动记录。

本地重新生成数据可以参考 `backend/scripts/seed_demo.go`（`scripts/` 默认被根目录 `.gitignore` 忽略，只保留在本地）。

演示前如果 mock 数据时间已经比较久，可以刷新视频/互动时间，避免实时热榜（最近 24 小时）和推荐流（最近 30 天）被过滤空：

```powershell
cd backend
powershell -ExecutionPolicy Bypass -File .\tools\refresh-mock-times\refresh-mock-times.ps1
```

说明见 [`../backend/tools/refresh-mock-times/README.md`](../backend/tools/refresh-mock-times/README.md)。

## 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `VITE_API_BASE` | `/api/v1` | 浏览器请求的 API 前缀 |
| `VITE_API_TARGET` | `http://localhost:8080` | Vite 开发代理的 API 目标（直连 `go run` 时改 8081） |
| `VITE_STORAGE_TARGET` | `http://127.0.0.1:8333` | 对象存储 endpoint（SeaweedFS / MinIO），用于分片直传代理 |
| `VITE_STORAGE_PROXY` | `true` | 分片 PUT 是否走 `/s3` 同源代理 |

## 开发代理

`vite.config.ts` 中配置了两条代理：

- `/api` → `VITE_API_TARGET`：开发期同源请求，绕开后端 CORS。
- `/s3` → `VITE_STORAGE_TARGET`：后端签发的是 `http://127.0.0.1:8333/...` 的预签名 URL，浏览器请求 `/s3/...` 时去掉 `/s3` 前缀再转发，`changeOrigin: true` 保持签名的 Host，因此不需要给对象存储桶配置 CORS。
- 后端 `/videos/:id/play`、`/videos/:id/cover` 的 302 响应会被 Vite 代理改写成同源 `/s3/...`，因此视频播放和封面加载也走同一套存储代理。

生产部署时如果对象存储已经配置 CORS，把 `VITE_STORAGE_PROXY` 设为 `false`，前端会直接使用后端返回的绝对 URL；同时需要由网关把 `/api` 反向代理到后端，或把 `VITE_API_BASE` 改成完整地址并让后端开启 CORS。

## 页面与功能

| 路由 | 页面 | 能力 |
| --- | --- | --- |
| `/` | 首页 Feed | 实时热榜、推荐流、关注流；全屏 scroll-snap 竖滑；当前页自动播放；无限滚动 |
| `/videos/:id` | 视频详情 | 播放、信息、评论、点赞/收藏/关注 |
| `/upload` | 发布视频 | 创建上传任务、按分片大小并发 PUT、断点续传、complete、转码状态轮询 |
| `/tasks` | 上传任务 | 查看进行中的上传/转码任务，断点续传入口，5 秒轮询状态 |
| `/login` | 登录 | JWT 登录，成功后写 localStorage 并回跳 |
| `/register` | 注册 | 注册后自动登录 |
| `/me` | 个人主页 | 当前用户信息、作品列表、收藏列表、关注的人、退出登录 |
| `/u/:id` | 用户主页 | `GET /users/:id` 公开资料、关注/取关、公开作品降级列表 |
| `*` | 404 | NotFound |

### 交互细节

- Feed 使用 `scroll-snap-type: y mandatory`，滚动时只让当前卡片播放，前后各预加载一个。
- Feed 直接使用后端返回的 `liked_by_me`、`favorited_by_me`、`like_count`、`favorite_count`、`comment_count`、`view_count`；热榜允许匿名访问。
- 关注流采用简单推拉结合：低粉作者（默认粉丝数 ≤50）的视频 ready 后写入粉丝 Redis ZSET 收件箱；高粉作者按作者当前粉丝数实时拉取，读取时合并并去重；取关导致作者回落到低粉档时会回填粉丝收件箱。
- 个人视频列表、收藏等数据来自 MySQL `video_stats` 当前统计；视频互动写关系表时同步维护该统计，不再维护日统计表。
- 双击视频点赞并播放心形动画；登录门禁通过全局弹窗拦截。
- 评论抽屉支持分页加载、发送后插入列表顶部，并同步增加 Feed 快照里的评论数。
- 点赞/收藏/关注使用乐观更新，失败自动回滚；401 会触发全局登录失效处理。
- 上传分片大小取 `max(8MB, ceil(fileSize / 100 / MB) * MB)`；创建任务时同时提交 `file_size` 和 `file_sha256`，服务端 `mine/tasks` 可以返回 `can_resume`。
- 刷新页面后可恢复本地任务并跳过已上传分片；取消上传只停止本地任务，不会调用已移除的服务端 abort 接口。

### 分片上传流程

1. `POST /videos/upload` 创建 `uploading` 任务，提交标题、描述、文件大小和 SHA-256，返回 `video_id` 与 `part_size`。
2. 前端按 `max(8MB, ceil(fileSize / 100 / MB) * MB)` 计算分片大小，保证分片数不超过 100；实际分片数还受后端 `part_size` 和 `complete` 分片校验约束。
3. `POST /videos/:id/parts/urls` 按批获取预签名 URL；前端把绝对地址改写成同源 `/s3/...`，绕开对象存储 CORS。
4. 以 3 个并发 worker 对缺失分片执行 `PUT`，每片最多重试 3 次。
5. `GET /videos/:id/parts` 查询对象存储里已存在的分片；任务信息保存在 `localStorage`，刷新后可跳过已完成分片。
6. 全部分片完成后 `POST /videos/:id/complete`，提交 `1..N` 的 `part_numbers`。该接口幂等，服务端最多等待 45 秒，并返回最新视频对象。
7. 根据 Complete 返回的状态收尾：`ready` 直接成功，`processing` / `uploaded` 进入轮询，`failed` 显示终态；只有仍在处理中才每 3 秒轮询任务接口，最长 10 分钟。
8. 取消上传只停止本地上传并清理本地续传记录；服务端未完成任务会保留在任务列表中，可重新选择同一文件续传。

> 后端使用 Redis ZSET 滑动窗口限流，压缩为五类窗口：全局 IP 6000 次/分钟兜底；公开接口（详情/评论/热榜/播放/封面）共用 IP 1200 次/分钟；登录/注册 20 次/分钟；登录用户读 600 次/分钟、写 300 次/分钟（分片 URL 按分片数量计入写窗口）。额度已覆盖 Feed 预加载、封面网格和正常互动频率。

### 视频是否需要在客户端做前处理

**当前结论：不需要，也不建议在前端做转码。**

- 上传页只读取文件名、时长、分辨率并截一帧做预览，视频字节原样分片上传。
- 演示素材是浏览器可直接播放的 H.264 / yuv420p / 1280×720 MP4；后端 worker 只执行 `-c copy -movflags +faststart` 重封装，不改变编码，所以浏览器能直接播放。
- 如果用户上传 HEVC、ProRes、AV1、MOV 或带浏览器不支持的音轨，当前后端不会转码，可能出现“状态 ready 但播放失败”。这需要在后端补齐真实转码或编码校验，而不是靠前端处理。
- 浏览器端 `ffmpeg.wasm` 转码会占用大量 CPU/内存、在移动端和 iOS 上限制很多，还要先完整读入文件，不适合这个项目的上传路径。前端最多做 `canPlayType` 预检和明确报错。

## 已对接的后端接口

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| POST | `/api/v1/users/register` | 注册 |
| POST | `/api/v1/users/login` | 登录 |
| GET | `/api/v1/users/getme` | 当前用户 |
| GET | `/api/v1/users/following` | 当前登录用户关注的用户列表 |
| GET | `/api/v1/users/:id` | 公开用户资料（`id / username / created_at`） |
| GET | `/api/v1/videos/` | 公开视频列表（注意尾斜杠，仅 `ready`） |
| GET | `/api/v1/videos/mine/ready` | 当前用户全部 `ready` 视频（需登录，不分页） |
| GET | `/api/v1/videos/mine/tasks` | 当前用户进行中的上传/转码任务（需登录） |
| GET | `/api/v1/videos/:id` | 视频详情 |
| POST | `/api/v1/videos/upload` | 创建上传任务 |
| POST | `/api/v1/videos/:id/parts/urls` | 获取分片预签名 URL |
| GET | `/api/v1/videos/:id/parts` | 查询已上传分片 |
| POST | `/api/v1/videos/:id/complete` | 完成上传 |
| PATCH | `/api/v1/videos/:id` | 修改视频信息 |
| GET | `/api/v1/videos/:id/play` | 播放（302 到临时对象存储 URL） |
| GET | `/api/v1/videos/:id/cover` | 封面（302） |
| POST/DELETE | `/api/v1/videos/:id/like` | 点赞/取消点赞 |
| POST/DELETE | `/api/v1/videos/:id/favorite` | 收藏/取消收藏 |
| GET/POST | `/api/v1/videos/:id/comments` | 评论分页/发表评论 |
| POST/DELETE | `/api/v1/users/:id/follow` | 关注/取关 |
| GET | `/api/v1/feed/hot` | 实时热榜（最近 24 小时发布） |
| GET | `/api/v1/feed/favorites` | 收藏流（需登录） |
| GET | `/api/v1/feed/following` | 关注流（需登录，推拉结合） |
| GET | `/api/v1/feed/recommend` | 推荐流（需登录） |

## 后端缺口与降级策略

后端已提供公开用户资料、Feed 互动统计、当前用户 `ready` 作品列表和关注列表；仍未提供的能力在前端做如下降级：

| 缺口 | 前端表现 | 补齐后 |
| --- | --- | --- |
| 头像 / 简介 | 统一使用按用户 ID 生成的渐变头像，不显示简介 | 不再计划，后端不扩展资料字段 |
| 按用户查作品 | 公开主页翻公开视频列表并按 `user_id` 过滤（最多 5 页） | 替换 `src/api/videos.ts` 中的 `listVideosByUser` |
| 视频详情的互动统计 | 只在从 Feed 带入快照时显示点赞/评论/播放数 | 详情接口直接返回统计字段 |
| 粉丝 / 获赞统计 | 不展示，避免占位数字 | 不再计划，如产品需要再立项 |
| 修改密码 / 编辑资料 | 产品决策不做，不提供入口 | 不再计划 |

完整接口清单、优先级和期望响应结构见 [BACKEND_TODO.md](./BACKEND_TODO.md)。

## 目录结构

```
src/
├─ api/            # 请求封装与后端接口
│  ├─ client.ts    # token、超时、错误体、401 事件
│  ├─ auth.ts
│  ├─ users.ts
│  ├─ videos.ts
│  ├─ feed.ts
│  ├─ interactions.ts
│  └─ types.ts
├─ components/     # 布局、视频卡片、评论抽屉、Toast 等
├─ composables/    # useToast
├─ lib/            # media URL、格式化、公开用户资料缓存、上传工具
├─ router/         # 路由与登录守卫
├─ stores/         # auth / interactions / ui
├─ styles/         # 全局主题
├─ views/          # 页面
├─ App.vue
└─ main.ts
```

## 已知限制

- 后端没有 refresh token，JWT 过期后需要重新登录。
- 播放和封面有独立限流：播放 120 次/分钟、封面 600 次/分钟，全站 IP 1800 次/分钟兜底。极快速连续刷 Feed 仍可能出现播放 429；前端已对封面/视频源做邻近懒加载缓解。
- 热榜接口一次返回完整列表，没有分页。
- 视频详情接口仍不返回作者、点赞/评论/播放统计；详情页只在从 Feed 带入快照时显示互动数。
- 公开用户作品接口 `GET /users/:id/videos` 仍缺失，公开主页的作品列表是列表过滤降级结果。
- worker 只做 remux，不做转码；上传源必须是浏览器可播放的 H.264/AAC 封装。演示素材为横屏、无音轨，竖屏 Feed 中会留黑。
- worker 更新状态后不会主动失效 `video:detail:<id>` 缓存，上传页轮询可能短暂看到旧状态（最长约 10 分钟）。
- 无后端时无法看到真实视频画面；开发时可先启动后端依赖（MySQL / Redis / RabbitMQ / SeaweedFS）再访问。
