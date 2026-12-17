# MiniTube 容器化与 NGINX 负载均衡

## 配置文件布局

```text
backend/
├── .dockerignore       # 控制发送给 Docker daemon 的构建上下文
├── .env.example        # 本地部署环境变量模板，复制为 .env 后填写
└── deploy/
    ├── compose.yaml    # API、scheduler、worker、依赖服务与 NGINX 编排
    ├── Dockerfile      # 构建三个 Go 服务镜像
    ├── nginx/
    │   └── default.conf
    └── README.md       # 本部署说明
```

## 组件怎么协作

```mermaid
flowchart LR
    Browser[浏览器] -->|HTTP :8080| NGINX[NGINX 容器]
    NGINX --> API1[API 容器 1]
    NGINX --> API2[API 容器 2]
    NGINX --> APIN[API 容器 N]

    API1 --> MySQL[(MySQL)]
    API2 --> MySQL
    APIN --> MySQL
    API1 --> Redis[(Redis)]
    API2 --> Redis
    APIN --> Redis
    API1 --> Storage[(S3 兼容对象存储)]
    API2 --> Storage
    Scheduler[单实例 scheduler] --> MySQL
    Scheduler --> Redis
    Scheduler --> MQ
    MQ --> Worker1[转码 worker 1]
    MQ --> WorkerN[转码 worker N]
    Worker1 --> MySQL
    Worker1 --> Redis
    Worker1 --> Storage
    WorkerN --> MySQL
    WorkerN --> Redis
    WorkerN --> Storage
    Browser -->|预签名直传 :8333| Storage
```

API 实例把转码事件和视频状态一起写入 MySQL outbox；scheduler 扫描 outbox 后才向 RabbitMQ 投递。API 实例不保存必须跨请求共享的业务状态。MySQL、Redis、RabbitMQ 和对象存储由同一 Docker 网络中的服务提供。浏览器只访问 NGINX 的 HTTP 端口，以及预签名 URL 指向的对象存储公开地址。

## NGINX 在这里做什么

NGINX 是一个独立的反向代理和负载均衡器。它运行在官方 `nginx:1.28-alpine` 镜像中，配置文件通过只读挂载放到容器的 `/etc/nginx/conf.d/default.conf`，不需要把 NGINX 安装到 Go API 镜像里。

一次 API 请求按这个顺序流动：

1. Docker 把宿主机的 `HTTP_PORT`（默认 `8080`）转发到 NGINX 容器的 `80` 端口。
2. NGINX 根据 `location /` 把请求送到 `upstream minitube_api`。
3. upstream 指向 Compose 服务名 `api:8081`。Docker 内置 DNS 把服务名解析到正在运行的 API 容器。
4. NGINX 默认轮询选择一个可用实例，把 HTTP 请求转发过去。
5. API 的响应沿原连接返回浏览器。

API 容器本身不发布宿主机端口，因此外部请求只能从 NGINX 进入。配置中的 `resolver 127.0.0.11` 和 `server api:8081 resolve` 让 NGINX 定期重新读取 Docker DNS；扩缩容后，新容器地址可以被加入 upstream。NGINX 通过连接失败情况做被动摘除，不会主动调用每个实例的健康检查接口。

NGINX 也转发 `Host`、客户端 IP 和协议头。它会覆盖客户端传入的 `X-Forwarded-For`，避免用户伪造这个头绕过基于 IP 的限流。API 只信任 Compose 网络中固定地址为 `172.30.0.254` 的 NGINX 容器。若修改了网络子网或 NGINX 地址，要同步调整 `.env` 中的 `APP_TRUSTED_PROXIES`。

## 对象存储的两个地址

Compose 固定使用 SeaweedFS 4.48，避免 `latest` 在不同部署时间指向不同 S3 实现。容器内服务通过 `http://storage:8333` 访问对象存储；浏览器无法解析 Docker 服务名，所以预签名 URL 使用 `STORAGE_PUBLIC_ENDPOINT`。本机 Compose 默认值是 `http://localhost:8333`，并将对象存储的 S3 端口发布到宿主机。

远程部署时，`STORAGE_PUBLIC_ENDPOINT` 必须换成浏览器能访问的域名，例如 `https://s3.example.com`，并保证这个域名转发到同一个 S3 服务。不能只把 URL 中的主机名替换掉：主机名参与 S3 签名，签发地址与实际访问地址必须一致。

## 启动和扩容

以下命令在 `backend/` 目录执行。

首次启动：

```powershell
Copy-Item .env.example .env
# 编辑 .env，至少替换数据库、Redis、RabbitMQ、S3 和 JWT 密钥
docker-compose --env-file .env -f deploy/compose.yaml up --build -d
```

将 API 扩为 3 个实例，同时将转码 worker 扩为 2 个：

```powershell
docker-compose --env-file .env -f deploy/compose.yaml up --build --scale api=3 --scale worker=2 -d
```

查看容器与日志：

```powershell
docker-compose --env-file .env -f deploy/compose.yaml ps
docker-compose --env-file .env -f deploy/compose.yaml logs -f nginx api scheduler worker
```

服务入口默认为 `http://localhost:8080`。对象存储 S3 端口默认为 `8333`。MySQL、Redis 和 RabbitMQ 都没有映射到宿主机端口，只能由 Docker 网络中的服务访问。

`scheduler` 保持一个副本，因为它负责单实例 outbox 投递和实时热榜定时刷新。多个 API 实例不会启动这两个后台循环。转码 worker 使用 RabbitMQ 消费队列，可以独立扩容；视频 ready 后会连接 Redis，按 `FEED_FANOUT_THRESHOLD` 决定写入低粉作者粉丝收件箱还是保留实时拉取。扩容后 MySQL 和 Redis 连接总量也会随之增加。

连接数估算时，应把所有副本的上限相加：

```text
MySQL 连接上限 ≈ API 副本数 × API_MAX_OPEN_CONNS
               + worker 副本数 × WORKER_MAX_OPEN_CONNS
               + SCHEDULER_MAX_OPEN_CONNS
```

Compose 中三个角色分别使用 `API_MAX_OPEN_CONNS`、`WORKER_MAX_OPEN_CONNS`、`SCHEDULER_MAX_OPEN_CONNS` 设置连接池上限，并各自提供对应的 `*_MAX_IDLE_CONNS`。扩容前应确认 MySQL 的 `max_connections` 能承受总量。

## 数据库迁移

首次启动时，MySQL 容器会在空数据卷初始化期间按顺序执行 `backend/migrations/` 中的九个 `.up.sql` 文件，再报告健康状态；API、scheduler 和 worker 会等数据库健康后启动。MySQL 只会对空数据卷执行初始化脚本，已有数据卷不会重复执行。

已有数据库需要升级时，应先备份，再按版本顺序应用尚未执行的 migration；不要对已有数据卷使用 `down -v`，这会连同数据库数据一起删除。

## 数据持久化和清理

MySQL、Redis、RabbitMQ 和对象存储的数据分别写入命名卷。普通的 `docker-compose --env-file .env -f deploy/compose.yaml down` 会保留数据；追加 `-v` 会删除这些卷，适合明确要清空本地环境时使用。

本地示例使用 HTTP 和 `.env.example` 中的学习用密码。对外部署时应配置 HTTPS、替换全部密钥，并把对象存储公开地址设置为 HTTPS 域名。
