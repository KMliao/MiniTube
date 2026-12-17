# MiniTube

MiniTube 是一个短视频后端项目。仓库现在按前端、后端和文档分层：

```text
MiniTube/
├── backend/    # Go API、scheduler、worker，以及配置、迁移和部署文件
├── frontend/   # 前端代码（等待拷入）
├── docs/       # 学习文档、设计图（当前被 .gitignore 忽略）
└── .gitignore
```

## 后端

后端入口位于 `backend/`：

```text
backend/
├── cmd/            # api / scheduler / worker 三个进程入口
├── internal/       # user / video / interaction / feed 业务模块
├── configs/        # 本地配置文件（config.yaml 被忽略）
├── migrations/     # 版本化 SQL migration
├── deploy/         # Dockerfile、compose.yaml、NGINX 配置
├── go.mod
└── .env.example
```

本地运行和测试：

```powershell
cd backend
go test ./...
go run ./cmd/api
```

容器部署：

```powershell
cd backend
Copy-Item .env.example .env
# 编辑 .env 中的数据库、Redis、RabbitMQ、S3 和 JWT 配置
docker-compose --env-file .env -f deploy/compose.yaml up --build -d
```

已有数据库升级时，需要按顺序执行 `backend/migrations/` 中尚未应用的 migration。

## 前端

前端位于 `frontend/`，技术栈是 Vue 3 + Vite + TypeScript + Pinia。

```powershell
cd frontend
npm install
npm run dev
```

默认访问 `http://localhost:5173`，开发服务器会把 `/api` 和 `/s3` 代理到本地后端与对象存储。

后端接口都以 `/api/v1` 开头：

- 认证：`/api/v1/users/register`、`/api/v1/users/login`
- 视频：`/api/v1/videos/...`
- 社交：点赞、收藏、评论、关注
- Feed：`/api/v1/feed/following`、`/favorites`、`/hot`、`/recommend`

## 演示前刷新 Mock 数据时间

实时热榜只取最近 24 小时发布的视频，推荐流只取最近 30 天内的候选。演示前建议手动刷新一次 mock 时间：

```powershell
cd backend
powershell -ExecutionPolicy Bypass -File .\tools\refresh-mock-times\refresh-mock-times.ps1
```

脚本会把最新 12 条 ready 视频排到最近 24 小时内、其余视频排到 29 天内，同时刷新互动/关注/用户时间，清理视频详情缓存并重启 scheduler 立即重建热榜。详细说明见 [`backend/tools/refresh-mock-times/README.md`](backend/tools/refresh-mock-times/README.md)。

## 文档

`docs/` 用于放学习笔记和设计文档，目前被根目录 `.gitignore` 忽略，不会进入 Git 提交。
