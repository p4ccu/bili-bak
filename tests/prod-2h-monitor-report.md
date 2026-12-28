# 生产 2 小时自动监控/测试报告

- 监控开始：2026-12-28 02:28:31 CST
- 实际执行：2026-12-28 04:28:31 CST
- 容器：image=llllalex/bili-bak version=1.0.6 started=2026-12-27T17:47:13.474701676Z

## 1) B 站风控与任务失败检查（监控窗口内）
- 窗口日志行数：1438
- ⚠️ WARN: 窗口内出现 12 条 412/熔断日志（可能已自动恢复，详见证据）
- ✅ PASS: 监控窗口内无“任务最终失败”日志
  - 风控日志样本：
    `{"time":"2026-12-28T04:00:35.648084652+08:00","level":"warn","message":"queue: 任务延后（风控暂停）","attrs":{"job_id":26568,"job_type":"fix_invalid_fav_videos","reason":"bilibili circuit breaker open: HTTP 412 (source=/x/v3/fav/resource/list, retry after 1h59m59s)","until":"2026-12-28 06:00:34"}}`
    `{"time":"2026-12-28T04:00:35.850583041+08:00","level":"warn","message":"queue: 任务延后（风控暂停）","attrs":{"job_id":26602,"job_type":"fix_invalid_fav_videos","reason":"bilibili circuit breaker open: HTTP 412 (source=/x/v3/fav/resource/list, retry after 1h59m58s)","until":"2026-12-28 06:00:34"}}`
    `{"time":"2026-12-28T04:00:36.066167052+08:00","level":"warn","message":"queue: 任务延后（风控暂停）","attrs":{"job_id":26567,"job_type":"fix_invalid_fav_videos","reason":"bilibili circuit breaker open: HTTP 412 (source=/x/v3/fav/resource/list, retry after 1h59m58s)","until":"2026-12-28 06:00:34"}}`
- `bilibili:suspend` 缓存：active=1 rows=[('bilibili:suspend', b'1798408834', 1798408834)] now=1798403311
- ⚠️ WARN: 当前存在生效中的 B 站 suspend 缓存（风控暂停未结束）

## 2) 受控 B 站接口探针（仅 1 个 update_fav_videos page=1 任务）
- CLI 入队输出：`[2026-12-28 04:28:32] [entrypoint] 降权启动: uid=1000 gid=100 groups=18（/dev/dri 附加组）
已派发收藏视频同步任务 1 个（收藏夹 1 个）`
- 探针 job_id：27232
- ⚠️ WARN: 探针任务 60s 内未完成（可能排队/风控暂停）：pending|0|bilibili suspend active

## 3) 视频下载/自动转码端到端测试（动态选择最短待下载存量视频）
- 本轮测试视频 id：117845581111128
- 测试前状态：`part=29826|path=|mobile=|file=0|mfile=0|dq=|retry=|dlnum=0`
- 触发下载检查输出：`[2026-12-28 04:29:32] [entrypoint] 降权启动: uid=1000 gid=100 groups=18（/dev/dri 附加组）
已检查分 P 本地文件并尝试入队下载：1 个`
- ❌ FAIL: 视频下载未在测试窗口内完成：`part=29826|path=|mobile=|file=0|mfile=0|dq=pending|retry=0|dlnum=0`
- 最终下载/转码状态：`part=29826|path=|mobile=|file=0|mfile=0|dq=pending|retry=0|dlnum=0`
- ⚠️ WARN: 自动转码产物尚未出现（可能转码排队/未开启/失败）：missing||
- 最近相关任务：
  - `26012 download_comments done attempts=1 err=`

## 4) 当前部署版本功能核对
- ⚠️ WARN: GET /api/progress/downloads = 404（当前镜像未含本轮新进度接口，需重建部署）
- ⚠️ WARN: 详情 UP 头像 cover_info.image_url 为空（当前镜像未包含 u.Mid 修复）
- ✅ PASS: GET /api/settings = 200，返回 22 键（预期 22）
- ⚠️ WARN: 存量“有分 P / 无下载 / 无活动队列”视频 = 9（新镜像每小时 no_parts_valid 会自动补偿；也可执行 app:update-no-parts-valid-video --force）

## 结论汇总
- PASS=2，WARN=7，FAIL=1
- 总体：存在 FAIL，请查看上文明细
- 后台监控日志：`/tmp/bili-bak-prod-2h-monitor.log`
