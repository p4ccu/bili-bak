# Phase 2 系统/设置/Cookie/队列/Auth 测试点

| 范围 | 测试点 | 用例文件 |
| --- | --- | --- |
| 设置 | GET /api/settings 22 键/排除 cookies_content 与 installed_datetime/PHP 真值回落 | `internal/api/system_tools_handler_test.go` |
| 设置 | POST /api/settings JSON 双引号编码、text/plain 裸 JSON 容错、只 upsert 请求键、422 校验、只读 403 | 同上 |
| 安全 | security/status 布尔；api-key 首次生成/0600/绝对路径/rotate 旧 key 失效；禁用 404 | 同上 |
| 密码 | password-login 成功原子改密、当前密码错误 422、长度校验 422 | 同上 |
| Cookie | exist/status、multipart text/plain 上传、JSON 字符串入库、只读 403 | 同上 |
| 系统 | system/info 主库计数 + CommentReadDB 评论/表情计数 + 弹幕文件合计 + PRAGMA db_size + 媒体大小；冷缓存限时<100ms、后台单次扫盘/1h TTL/取消退出 | `internal/api/system_tools_ops_test.go` |
| 定时 | scheduled-tasks 7 频率/18 任务/默认值与 DB 当前值回落 | 同上 |
| 日志 | laravel.log 末 1000 行、未知 type 200 提示、clear 截断/缺失 404、logger 环形缓冲 + SSE | 同上 |
| 队列统计 | queue-stats go_jobs pending 分组、maintenance metadata 下拉/队列 | 同上 |
| 运维 | run-command 未知 400、clear-queue 白名单 500/成功、calc-stats 写 go_cache | 同上 |
| 通知 | test-mail 未配置 HTTP200 code=1；test-telegram 缺参 422/本地假服务成功 | 同上 |
| 下载队列 | 列表 14 键/cover+pivot/image_url、stat 五键、cancel/retry/priority 状态与 422 | `internal/api/download_queue_handler_test.go` |
| SSO | redirect 302/state cookie、callback 校验 400/换 token+userinfo 签发 sso_ticket secure+Lax、logout end_session+清 cookie、缺 client_id 500 | `internal/api/auth_routes_test.go` |
| 密码/本地登录 | 登录页/密码生成 0600、错误 302/限流 Retry-After、成功 signed ticket、logout 清 cookie；local 路由无开关限制 | 同上 |
| 路由验收 | buildAPIRouter 45 条 /api 路由、Auth 8 条路由、NewRouter /up、/storage 无鉴权 Range、media-usage 404 | `internal/api/router_routes_test.go` |
