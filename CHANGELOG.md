# Changelog

本文件记录 bili-bak 的主要变更。版本号遵循 SemVer（`X.Y.Z`）；Git 标签为 `vX.Y.Z`，容器镜像标签为 `X.Y.Z` / `X.Y` / `latest`（不带 `v` 前缀）。

## [1.1.0] - 2026-12-30

### Added

- **全站中英文与 CI 门禁**：补齐 `zh-CN` / `en-US` 对称词条与占位符校验，新增 `check:i18n` 门禁；CI 与 Release 统一执行 i18n、TypeScript、Vite 构建、Go vet/build/race test、hadolint 与 shellcheck。
- **4 级深色视觉规范**：统一 `zinc` 中性四级层级（L0 画布/内凹 → L1 基础表面 → L2 嵌套抬升 → L3 浮层）与边框/分割线透明层级，全站深浅主题视觉一致。
- **SQLite 索引与缓存优化**：为 `go_jobs` / `go_cache` / `go_locks` 及高频关联表补充索引；双库读写连接池分离并调优 `WAL`、`query_only`、`cache_size`、`mmap_size`；系统统计与媒体大小接入 `go_cache` 批量读写、TTL 与 stale-while-revalidate 缓存。
- **进度页「已下载 / 未下载」维度重构**：以 `page` 与 `video_downloaded_num + audio_downloaded_num` 为单一完整缓存口径，新增 `undownloaded` 统计、`status=downloaded|undownloaded` 筛选与 `is_downloaded` 字段；保留 `invalid` / `frozen` 标识与旧 API 字段兼容。
- **定时任务 Cron 表达式与手动执行**：支持标准 5 位 Cron 表达式（`分 时 日 月 周`）与旧 7 个频率预设透明映射；进度页整合单页配置（实时校验、草稿保护、紧凑卡片）；新增 `POST /api/system/scheduled-tasks/{key}/run` 手动执行接口与 409/404/503 语义。
- **SMTP 邮件通知独立开关**：新增 `settings.mail_enabled`（JSON 字符串 `"on"`/`"off"`），缺失时按存量有效 SMTP 配置兼容默认启用；自动通知入队与 mail 队列 worker 双门禁；设置页邮件卡片与 Telegram 卡片统一交互。
- **苹果风格订阅创建弹窗**：订阅类型改为等宽分段滑块（`role=radiogroup`、方向键切换、纯 CSS transform 位移）；输入框 placeholder 与「支持格式」示例随类型联动；弹窗采用固定响应式高度、头尾固定、中间表单区滚动与小屏内部滚动。
- **自动化发布流水线**：推送 `v*` 标签或手动触发时执行完整 CI 门禁，构建并同步推送 GHCR 与 Docker Hub 镜像（`X.Y.Z`、`X.Y`、`latest`），自动生成包含 CHANGELOG 段落与拉取命令的正式 GitHub Release。

### Changed

- **macOS / iPad 紧凑单行连播与无缝切集**：移动端视频页重做，播放器置顶、标题单行截断、简介折叠、简介/评论切换与悬浮返回顶部；播放清单按来源（收藏夹/订阅/进度页）排序并高亮当前项，手动切集保持清单稳定；自动连播下一视频 Range 预加载。
- **界面精简与布局统一**：设置页移除定时任务入口并合并通知渠道卡片；进度页卡片底部「发布 / 收藏」时间栏按首页同款左右贴边并在等高卡片内锚定底部；导航、弹窗与表单控件统一响应式与移动端字号。
- **油猴脚本版本同步**：脚本 `@version` 与 `APP_VERSION` / `.env` 版本保持一致，构建与 Go 运行期双重兜底重写。
- **文档与许可证**：重做中文 README、补充英文 README；协议调整为 `MIT-NC`（MIT + No Claude），统一 OCI 许可证标签。

### Fixed

- 修复移动端评论图片放大预览点击空白区域不关闭：补齐 PhotoSwipe 图片尺寸热区并区分触摸轻点与滑动/双指缩放，空白区域点击即关闭、点图切换控件不误关。
- 修复进度页深色模式下封面/卡片尺寸偏移、标题 `block` 与 `line-clamp-2` 冲突导致超长标题未截断，以及时间栏未贴齐卡片底部的问题。
- 修复长视频下载单次超时/服务中断直接失败的问题：归还下载槽位并保留 `.part` 分片断点续传；`HTTP 416/424` 自动清理损坏分片；B 站不可访问视频直接失败并保留可读错误。
- 修复 B 站 412 风控雪崩（全局熔断与指数退避）、Cookie 校验无法区分格式有效与风控暂停、油猴脚本推送地址误填兼容与 HttpOnly Cookie 权限引导。
- 修复接口/同步链路健壮性：`nav` 金额小数容错、WBI 取键降级、订阅封面与播放量同步、封面 URL 变化刷新、B 站布尔字段容错与分 P 下载/弹幕自动链路补齐。

### Performance

- 双 SQLite 存储层缓存与索引优化，降低大表 `COUNT(*)`、进度聚合与队列轮询延迟；`/api/progress` 引入快照缓存、分块返回与后台异步刷新。
- 视频详情/进度页请求合并与预取：自动连播下一视频低优先级 Range 预加载，减少切集等待。
- Dockerfile 按变更频率重排分层并使用 BuildKit 缓存挂载：版本号变化不重建 apt/pip 依赖层，发版构建显著提速。
