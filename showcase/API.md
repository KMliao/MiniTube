# MiniTube HTTP API

[首页](../README.md) · [演示指南](DEMO.md) · [路由入口](../backend/internal/router/router.go)

服务地址为 `http://localhost:8188`。健康检查为 `GET /health`。下表路径统一加 `/api/v1`，请求体使用 JSON。登录后把返回的 token 放入 `Authorization: Bearer <token>`。限流返回 429 时按 Retry-After 等待。

## 用户与订阅

| 方法 | 路径 | 权限 | 用途 |
|---|---|---|---|
| POST | /users/register | 公开 | username、password 注册 |
| POST | /users/login | 公开 | 登录，返回 token 和 user |
| GET | /users/getme | 登录 | 当前账号 |
| GET | /users/:id | 公开 | 作者资料 |
| GET | /users/following | 登录 | 我的关注列表 |
| POST / DELETE | /users/:id/follow | 登录 | 关注 / 取消关注 |

## 视频与上传

| 方法 | 路径 | 权限 | 用途 |
|---|---|---|---|
| GET | /videos/ | 公开 | 可见视频，cursor、limit |
| GET | /videos/:id | 公开 | 视频详情 |
| GET | /videos/:id/play | 公开 | 302 跳转播放地址 |
| GET | /videos/:id/cover | 公开 | 302 跳转封面地址 |
| GET | /videos/mine/ready | 登录 | 已发布作品 |
| GET | /videos/mine/tasks | 登录 | 上传及处理中的任务 |
| POST | /videos/upload | 登录 | title、description，以及成对的 file_size 和 file_sha256 |
| POST | /videos/:id/parts/urls | 作者 | 用 part_numbers 数组批量签名 |
| GET | /videos/:id/parts | 作者 | 查询已完成分片 |
| POST | /videos/:id/complete | 作者 | 提交完整的 part_numbers 列表，合并并触发转码 |
| PATCH | /videos/:id | 作者 | 修改 title 或 description |

创建任务后按 part_size 切分文件，片号从 1 开始。签名请求示例为 `{"part_numbers":[1,2]}`。用 PUT 发送原始分片字节。演示页面把预签名 URL 的路径和查询串接到同源 `/s3` 下，NGINX 恢复存储主机头。调用完成接口后可通过任务列表和已发布作品查看进度。

## Feed 与互动

| 方法 | 路径 | 权限 | 用途 |
|---|---|---|---|
| GET | /feed/recommend | 登录 | 个性化推荐，首屏省略 cursor，续页原样传回 next_cursor |
| GET | /feed/following | 登录 | 关注动态，数字游标 |
| GET | /feed/favorites | 登录 | 收藏列表，游标为收藏关系 ID |
| GET | /feed/hot | 公开，可带 token | 滚动热榜及分数 |
| POST / DELETE | /videos/:id/like | 登录 | 点赞 / 取消 |
| POST / DELETE | /videos/:id/favorite | 登录 | 收藏 / 取消 |
| GET | /videos/:id/comments | 公开 | 评论列表，cursor、limit |
| POST | /videos/:id/comments | 登录 | 发表评论，字段 content |

## PowerShell 示例

```powershell
$base = 'http://localhost:8188/api/v1'
$session = Invoke-RestMethod "$base/users/login" -Method Post -ContentType 'application/json' -Body '{"username":"demo","password":"Demo123456"}'
$auth = @{ Authorization = "Bearer $($session.token)" }
$page = Invoke-RestMethod "$base/feed/recommend?limit=3" -Headers $auth
$page.feed.video | Select-Object id,title,like_count
```
