# MiniTube 本地演示

[项目首页](../README.md) · [接口列表](API.md)

## 开始前

启动 Docker Desktop，在项目根目录双击 `demo.cmd` ，macOS / Linux 运行 `sh demo.sh`。第一次需要下载镜像和编译，建议提前完成。服务凭据首次启动时自动生成，保存在 `backend/deploy/.env.demo`，后续启动复用，请与数据卷一起保留。浏览器使用 [localhost:8188](http://localhost:8188)。演示环境独立于 backend/deploy 下的常规服务。

- 全新环境自动创建 demo、orbit、prism 三个账户，演示密码均为 `Demo123456`。打开页面时默认登录 demo，已有有效会话会保留。主动退出后可切换账号，重新加载无会话页面会自动登录 demo。
- 首次生成六段视频。再次启动会复用相同作者和标题的作品，刷新内置作品的发布时间，并补充默认关注、点赞、收藏及示例评论。
- 服务持续运行多天后，在根目录运行下面的命令。刷新脚本只匹配样例作者、标题和描述。等待约 10 秒再刷新页面，推荐页会重新创建会话。

```bash
docker compose run --rm --no-deps refresh
```

## 三分钟游览

| 时间 | 操作 | 观察 |
|---|---|---|
| 0:00 | 打开首页，滚轮切换视频 | 全屏播放、作者与实时热榜排名 |
| 0:30 | 切换推荐和关注 | 同一份视频库形成不同的排序与候选集合 |
| 1:00 | 点赞、收藏、评论，进入 [个人主页](http://localhost:8188/me) | 收藏记录、作品与订阅 |
| 1:30 | 到 [发布页](http://localhost:8188/upload) 选择一段短 MP4，输入标题提交 | 分片上传进度、合并、后台处理和封面 |
| 2:30 | 打开 [任务页](http://localhost:8188/tasks) 或个人作品 | 完成后作品从处理任务转入已发布列表 |

需要现成文件时，可在 PowerShell 中从演示服务下载一条视频。

```powershell
$v = (Invoke-RestMethod 'http://localhost:8188/api/v1/videos/?limit=1').videos[0]
Invoke-WebRequest "http://localhost:8188/api/v1/videos/$($v.id)/play" -OutFile "$env:TEMP\MiniTube.mp4"
```

演示断点续传可选一段几十 MiB 的 MP4，在浏览器开发者工具的网络面板设置上传限速。至少一片 PUT 成功后刷新页面，从任务页选择原文件，观察已完成分片和剩余上传进度。

## 常用命令

```bash
docker compose ps -a
docker compose logs --tail 30 seed refresh clips
docker compose logs -f scheduler worker
docker compose down
```

clips、refresh、seed 是一次性任务，成功后显示 Exited (0)。启动命令等待样例检查通过才启动网页入口。若首次下载依赖中断，恢复网络后重新运行启动命令。端口 8188 需空闲。普通 down 保留本地数据卷。
