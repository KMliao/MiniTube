<div align="center">

# MiniTube

**从一段本地视频，到一条可以刷到的动态。**

[![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)](backend/go.mod)
[![Vue](https://img.shields.io/badge/Vue-3-42B883?logo=vuedotjs&logoColor=white)](frontend/package.json)
[![Docker](https://img.shields.io/badge/Docker-Compose-2496ED?logo=docker&logoColor=white)](compose.yaml)

[快速启动](#快速启动) · [架构](#架构) · [API 参考](showcase/API.md) · [演示指南](showcase/DEMO.md)

![MiniTube 全屏播放与互动](showcase/feed.jpg)

</div>

MiniTube 是一个基于 Go 和 Vue 的短视频平台。创作者可以分片上传视频、恢复中断的任务，在后台完成转码和封面生成。观众可以连续浏览个性化推荐、关注动态和滚动热榜，收藏作品并参与讨论。

## 快速启动

安装 Docker Desktop 或 Docker Engine 与 Docker Compose v2.24.4+，在仓库根目录运行：

```bash
git clone https://github.com/KMliao/MiniTube.git
cd MiniTube
# Windows
.\demo.cmd

# macOS / Linux
sh demo.sh
```

打开 **[localhost:8188](http://localhost:8188)**，页面自动登录 `demo`。首次启动会初始化数据库，使用 FFmpeg 生成六段动态影像，再通过上传、转码和发布接口填充首页。Windows 可直接双击 [demo.cmd](demo.cmd)。启动器首次运行时生成独立的随机服务凭据并保存在本机，后续也可直接执行 `docker compose up -d --build`。

| 发布工作台 | 创作者主页 |
| :---: | :---: |
| ![选择视频和编辑信息](showcase/upload.jpg) | ![管理作品与收藏](showcase/me.jpg) |

## 三种浏览体验

| 入口 | 内容组织 | 更新方式 |
| --- | --- | --- |
| 推荐 | 作者兴趣、互动热度与新鲜度共同打分 | Redis 保存用户会话排名，连续翻页沿用同一份顺序 |
| 关注 | 普通作者写粉丝收件箱，高粉作者读时拉取 | 两路共用视频 ID 游标，按序归并去重 |
| 实时 | 最近 24 小时发布的作品按时间衰减热度排序 | Scheduler 周期计算前 50 名，原子替换榜单 |

## 架构

```mermaid
flowchart LR
  V[Vue 3] --> N[NGINX]
  N --> A[Go API]
  N -->|签名分片 / 媒体| S[(SeaweedFS)]
  A -->|视频与互动| D[(MySQL)]
  A -->|Feed / 缓存 / 限流| R[(Redis)]
  D -->|Outbox| T[Scheduler]
  T -->|刷新热榜| R
  T --> Q[RabbitMQ]
  Q --> W[FFmpeg Worker]
  W <-->|源文件与产物| S
  W -->|发布状态| D
  W -->|关注收件箱| R
```

- **上传与续传** · API 签发分片 URL，浏览器经同源代理直达对象存储。续传时查询已完成分片，合并结果不明确时核实最终对象。
- **异步处理** · 上传状态和转码事件在同一事务中提交。调度器确认投递后标记事件，Worker 通过租约领取任务，按版本保存转码结果。
- **互动与缓存** · 关系记录和展示计数同步更新。视频详情采用 Cache-Aside、短期空值缓存、singleflight 合并回源和过期时间抖动。
- **访问控制** · JWT 标识登录用户。Redis Lua 执行滑动窗口限流，批量分片签名按片数扣减额度。

## 开发入口

| 目录 | 职责 |
| --- | --- |
| [backend/cmd](backend/cmd) | API、Scheduler、Worker 三个可独立运行的进程 |
| [backend/internal](backend/internal) | 用户、视频、互动、Feed 与基础设施 |
| [backend/migrations](backend/migrations) | MySQL 表结构与版本迁移 |
| [frontend/src](frontend/src) | Vue、Pinia、TypeScript 播放和发布界面 |
| [backend/deploy](backend/deploy) | Docker 镜像、NGINX、独立后端部署及本地演示配置 |

```bash
# 验证服务与热榜
curl http://localhost:8188/health
curl http://localhost:8188/api/v1/feed/hot

# 刷新示例作品的发布时间
docker compose run --rm --no-deps refresh

# 停止服务，保留作品与数据库
docker compose down
```

本地演示使用独立数据卷和公开示例账号，仅监听本机回环地址。需要自定义服务凭据、对象存储端点或扩展 API 副本时，请参阅 [独立部署配置](backend/deploy/README.md)。
