# 生产 16:03 风控恢复复核（自动监视）

- 复核时间：2026-12-28 16:04:46 CST
- 自动清理日志（16:02:35）：`/tmp/bili-bak-prod-dedupe-preresume.log`
- 412/熔断相关日志命中数：0
- “B 站风控暂停已结束”日志命中数：1

## 预清理日志
```
[dedupe] now=2026-12-28 16:02:36 suspend_until=2026-12-28 16:03:17 base=2026-12-28 16:03:20 pending=1160 apply=True
  before pull_video_info: rows=648 distinct=648
  before download_comments: rows=202 distinct=202
  before update_fav_videos: rows=185 distinct=56
  before update_subscription: rows=92 distinct=23
  before fix_invalid_fav_videos: rows=20 distinct=20
  before download_danmaku: rows=9 distinct=9
  before update_fav_list: rows=4 distinct=1
[dedupe] cancelled=201 spread=959 gap=1.877s first=2026-12-28 16:03:20 last=2026-12-28 16:33:18
  after pending pull_video_info=648
  after pending download_comments=202
  after pending update_fav_videos=56
  after pending update_subscription=23
  after pending fix_invalid_fav_videos=20
  after pending download_danmaku=9
  after pending update_fav_list=1
  after cancelled update_fav_videos=2839
  after cancelled update_subscription=1590
  after cancelled update_fav_list=69
```

## 16:02:30 起关键日志
```
{"time":"2026-12-28T16:03:00.001037592+08:00","level":"info","message":"queue: 定时任务已触发","attrs":{"task":"horizon_snapshot"}}
{"time":"2026-12-28T16:03:00.026180761+08:00","level":"info","message":"jobs: 处于 suspend 状态，跳过 download_queue 处理"}
{"time":"2026-12-28T16:03:00.026601358+08:00","level":"info","message":"queue: 定时任务已触发","attrs":{"task":"download_queue"}}
{"time":"2026-12-28T16:03:13.981037811+08:00","level":"info","message":"queue: 定时调度表已重载","attrs":{"enabled":18,"tasks":18}}
{"time":"2026-12-28T16:03:17.017315147+08:00","level":"info","message":"jobs: B 站风控暂停已结束，熔断器与 suspend 缓存已恢复"}
{"time":"2026-12-28T16:04:00.001736886+08:00","level":"info","message":"queue: 定时任务已触发","attrs":{"task":"horizon_snapshot"}}
{"time":"2026-12-28T16:04:00.006446392+08:00","level":"info","message":"queue: 定时任务已触发","attrs":{"task":"download_queue"}}
{"time":"2026-12-28T16:04:13.981289061+08:00","level":"info","message":"queue: 定时调度表已重载","attrs":{"enabled":18,"tasks":18}}
```

## 16:04:45 数据库快照
```
now 2026-12-28 16:04:45
suspend_cache []
resume_jobs [(31768, 'done', '2026-12-28 16:03:17', '2026-12-28 16:03:17', ''), (27183, 'done', '2026-12-28 14:02:36', '2026-12-28 14:02:56', '')]
pending_by_type [('pull_video_info', 648), ('download_comments', 204), ('update_fav_videos', 34), ('fix_invalid_fav_videos', 20), ('download_danmaku', 9)]
pending_run_at [('2026-12-28 16:03', 2), ('2026-12-28 16:04', 8), ('2026-12-28 16:05', 32), ('2026-12-28 16:06', 32), ('2026-12-28 16:07', 32), ('2026-12-28 16:08', 32), ('2026-12-28 16:09', 32), ('2026-12-28 16:10', 32), ('2026-12-28 16:11', 32), ('2026-12-28 16:12', 32), ('2026-12-28 16:13', 31), ('2026-12-28 16:14', 32), ('2026-12-28 16:15', 32), ('2026-12-28 16:16', 32), ('2026-12-28 16:17', 32), ('2026-12-28 16:18', 32), ('2026-12-28 16:19', 32), ('2026-12-28 16:20', 32), ('2026-12-28 16:21', 32), ('2026-12-28 16:22', 32)]
done_since_1603 [('update_subscription', 23), ('update_fav_videos', 22), ('download_video', 12), ('trigger_process_download_queue', 10), ('notify_video_downloaded', 9), ('download_video_tags', 9), ('transcode_video', 8), ('download_comments', 5), ('update_fav_list', 1), ('bilibili_suspend_resume', 1)]
failed_since_1603 []
download_queue [('done', 117), ('failed', 7)]
```

## 结论：PASS（恢复后未见 412/熔断，恢复任务已执行）
