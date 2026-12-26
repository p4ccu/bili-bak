# Phase 2 测试报告

- 执行环境：Linux 容器，无 gcc（跳过 `-race`）；所有写入测试先复制 `testdata/database_sample.sqlite` / `comments_sample.sqlite` / `comments-db-split.json` 到 `t.TempDir()`。

| 层级 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `go vet ./...` | 通过 |
| 构建 | `CGO_ENABLED=0 GOOS=linux go build -o bin/bili-bak ./cmd/server` | 通过（18M） |
| 全量测试 | `go test ./...` | 全部通过：api/config/logger/service/storage/web 均 ok |

- 补充验证：`TestSystemInfoColdCacheNonBlockingAndSingleBackgroundScan` 验证冷缓存并发请求均 <100ms、后台仅触发一次扫盘（CAS 防重入）、缓存 TTL 约 1h、ctx 取消时中止且不写脏缓存。
- 跳过项：`-race`（当前容器无 gcc，按任务约定跳过）。
- 剩余风险：Cookie 有效性校验与 Telegram/邮件发送依赖外部网络/SMTP，测试使用无效 Cookie 文本与本地 httptest 假服务，未连接真实 B 站/Telegram/SMTP。
