#!/bin/sh
# =====================================================================
# scripts/entrypoint.sh —— PUID/PGID/UMASK 降权入口
#   - 镜像默认 1000:1000 + UMASK=002；Unraid/NAS 在 Compose 覆盖为 99:100；
#   - 需要写 NAS 挂载目录（/data 双库、/app/storage/app/public 视频/图片）才能工作；
#   - 已由 USER / Compose user: 以非 root 启动时仅补齐目录并直接透传；
#   - 禁止 PUID=0（以 root 跑业务会产出 root 属主文件，破坏 SMB/qBittorrent 权限）。
# =====================================================================
set -eu

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
UMASK="${UMASK:-002}"
APP_DIRS="${APP_DIRS:-/data /app/storage/app/public}"

umask "$UMASK"

# 已由 USER / Compose user: 以非 root 启动 → 仅保证目录存在，直接透传
if [ "$(id -u)" -ne 0 ]; then
  for d in $APP_DIRS; do
    mkdir -p "$d" 2>/dev/null || true
  done
  exec "$@"
fi

if [ "$PUID" = "0" ]; then
  echo "[entrypoint] ERROR: 禁止以 root (PUID=0) 运行，请设置 PUID>=1（如 1000 或 Unraid 的 99）" >&2
  exit 1
fi

for d in $APP_DIRS; do
  mkdir -p "$d"
  # 幂等检查：属主一致即跳过递归 chown（4.25TB 媒体目录场景避免每次启动全量 chown）
  current_owner="$(stat -c '%u:%g' "$d" 2>/dev/null || echo '')"
  if [ "$current_owner" != "${PUID}:${PGID}" ]; then
    echo "[entrypoint] 修正目录属主: $d (${current_owner:-unknown} -> ${PUID}:${PGID})"
    chown -R "${PUID}:${PGID}" "$d"
  fi
done

if command -v su-exec >/dev/null 2>&1; then
  exec su-exec "${PUID}:${PGID}" "$@"
elif command -v gosu >/dev/null 2>&1; then
  exec gosu "${PUID}:${PGID}" "$@"
elif command -v setpriv >/dev/null 2>&1; then
  # Debian/Ubuntu：GNU util-linux setpriv；--clear-groups 必需（容器内无该 UID 的 passwd 条目）
  exec setpriv --reuid="$PUID" --regid="$PGID" --clear-groups "$@"
else
  echo "[entrypoint] ERROR: 缺少降权工具 (su-exec / gosu / setpriv)" >&2
  exit 1
fi
