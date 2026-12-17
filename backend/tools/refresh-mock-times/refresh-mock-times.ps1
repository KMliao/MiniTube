param(
    [switch]$SkipSchedulerRestart,
    [string]$BaseUrl = ""
)

$ErrorActionPreference = "Stop"

$backendDir = (Resolve-Path (Join-Path $PSScriptRoot "../..")).Path
$sqlFile = Join-Path $PSScriptRoot "refresh_mock_times.sql"
$envFile = Join-Path $backendDir ".env"
$composeFile = Join-Path $backendDir "deploy/compose.yaml"

if (-not (Test-Path $envFile)) {
    throw "找不到 $envFile，请先复制 .env.example 为 .env 并启动 Compose。"
}
if (-not (Test-Path $sqlFile)) {
    throw "找不到 SQL 脚本：$sqlFile"
}

$httpPort = "8080"
$redisPassword = ""
Get-Content $envFile | ForEach-Object {
    if ($_ -match '^\s*HTTP_PORT\s*=\s*(.+?)\s*$') { $httpPort = $Matches[1] }
    if ($_ -match '^\s*REDIS_PASSWORD\s*=\s*(.+?)\s*$') { $redisPassword = $Matches[1] }
}
if ([string]::IsNullOrWhiteSpace($BaseUrl)) {
    $BaseUrl = "http://localhost:$httpPort"
}

Push-Location $backendDir
try {
    Write-Host "1/4 刷新 MySQL 中的 mock 时间..." -ForegroundColor Cyan
    $sql = Get-Content -Raw -Encoding utf8 $sqlFile
    $sql | docker compose --env-file $envFile -f $composeFile exec -T mysql `
        sh -c 'mysql -uroot -p"$MYSQL_ROOT_PASSWORD" "$MYSQL_DATABASE"'
    if ($LASTEXITCODE -ne 0) {
        throw "执行 SQL 失败，请确认 mysql 容器正在运行。"
    }

    Write-Host "2/4 清理视频详情缓存中的旧时间..." -ForegroundColor Cyan
    if (-not [string]::IsNullOrWhiteSpace($redisPassword)) {
        $clearCache = "redis-cli -a '$redisPassword' --no-auth-warning --scan --pattern 'video:detail:*' | xargs -r redis-cli -a '$redisPassword' --no-auth-warning DEL"
        docker compose --env-file $envFile -f $composeFile exec -T redis sh -c $clearCache | Out-Null
    }

    Write-Host "3/4 刷新实时热榜快照..." -ForegroundColor Cyan
    if ($SkipSchedulerRestart) {
        Write-Host "已跳过 scheduler 重启；热榜会在下一次定时刷新后生效。"
    } else {
        docker compose --env-file $envFile -f $composeFile restart scheduler | Out-Null
        Start-Sleep -Seconds 3
    }

    Write-Host "4/4 检查接口..." -ForegroundColor Cyan
    try {
        $hot = Invoke-RestMethod -Uri "$BaseUrl/api/v1/feed/hot" -TimeoutSec 5
        Write-Host "刷新完成：实时热榜当前有 $($hot.feed.Count) 条候选。" -ForegroundColor Green
    } catch {
        Write-Warning "数据已刷新，但暂时无法读取热榜接口：$($_.Exception.Message)"
    }
} finally {
    Pop-Location
}
