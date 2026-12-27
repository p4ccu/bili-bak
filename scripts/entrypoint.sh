#!/bin/sh
# =====================================================================
# scripts/entrypoint.sh —— PUID/PGID/UMASK 降权入口
#   - 镜像默认 1000:1000 + UMASK=002；Unraid/NAS 在 Compose 覆盖为 99:100（禁止 0）；
#   - HOME / XDG_CACHE_HOME 强制指向 /app/storage/app：降权后 /root（0700 root:root）不可读，
#     否则 yt-dlp 写缓存/临时文件会 Permission denied；
#   - /data 内做 maxdepth 2 精准属主修正（旧 PHP 迁移遗留的 root/www-data 属主 .sqlite 与
#     -wal/-shm 会被毫秒级修正，避免 SQLite "attempt to write a readonly database"）；
#   - /app/storage/app 与 .cache 仅非递归 chown（严禁 -R，否则扫进 public/ 的 4.25TB）；
#   - 媒体根目录默认只修顶层 + 一级子目录：videos/danmaku/medias 严格修正；
#     images/avatars/comments/emotes 若已具备 o+wx 且无粘滞位则跳过 chown
#     （Unraid shfs 下避免无谓触发大目录元数据锁导致卡死）；
#   - 显式 CHOWN_MEDIA=true 才递归 chown -R；
#   - 自动把 /dev/dri 渲染节点 GID 追加进降权后的附加组（Intel QSV 硬件转码）；
#   - 已由 USER / Compose user: 以非 root 启动时仅补齐目录并直接透传；
#   - 禁止 PUID=0（以 root 跑业务会产出 root 属主文件，破坏 SMB/qBittorrent 权限）；
#   - 所有日志带 [YYYY-MM-DD HH:MM:SS] [entrypoint] 时间戳，chown/find 失败告警不再被静默吞掉。
# =====================================================================
set -eu

log() {
  printf '[%s] [entrypoint] %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*"
}
log_err() {
  printf '[%s] [entrypoint] %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*" >&2
}

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
UMASK="${UMASK:-002}"
CHOWN_MEDIA="${CHOWN_MEDIA:-false}"

DATA_PATH="${DATA_PATH:-/data}"
STORAGE_APP_PATH="${STORAGE_APP_PATH:-/app/storage/app}"
STORAGE_PUBLIC_PATH="${STORAGE_PUBLIC_PATH:-/app/storage/app/public}"
CACHE_PATH="${STORAGE_APP_PATH}/.cache"

# 严格修正组：降权后业务必须可写，属主不一致就一定 chown
MEDIA_STRICT_SUBDIRS="videos danmaku medias"
# 宽容跳过组：已具备 o+wx 且无粘滞位时跳过 chown（并非关键写入路径，避免 shfs 元数据锁卡死）
MEDIA_SKIP_IF_WRITABLE_SUBDIRS="images avatars comments emotes"

# 降权后的业务进程（yt-dlp / ffmpeg / bili-bak）必须以可写目录为 HOME 与缓存根
export HOME="$STORAGE_APP_PATH"
export XDG_CACHE_HOME="$CACHE_PATH"

umask "$UMASK"

# 已由 USER / Compose user: 以非 root 启动 → 仅保证目录存在，直接透传
if [ "$(id -u)" -ne 0 ]; then
  for d in "$DATA_PATH" "$STORAGE_APP_PATH" "$CACHE_PATH" "$STORAGE_PUBLIC_PATH"; do
    mkdir -p "$d" 2>/dev/null || true
  done
  exec "$@"
fi

if [ "$PUID" = "0" ]; then
  log_err "ERROR: 禁止以 root (PUID=0) 运行，请设置 PUID>=1（如 1000 或 Unraid 的 99）"
  exit 1
fi

# 幂等检查：属主一致即跳过（只改目录/文件自身，不递归）
# mode=skip-if-writable：已具备 o+wx 且无粘滞位（01003 掩码等于 3）时不 chown
fix_owner_nonrecursive() {
  target="$1"
  mode="${2:-strict}"
  [ -e "$target" ] || return 0
  current_owner="$(stat -c '%u:%g' "$target" 2>/dev/null || echo '')"
  if [ "$current_owner" = "${PUID}:${PGID}" ]; then
    return 0
  fi
  if [ "$mode" = "skip-if-writable" ]; then
    perm="$(stat -c '%a' "$target" 2>/dev/null || echo '')"
    case "$perm" in
      ''|*[!0-7]*) : ;;
      *)
        if [ $(( 0$perm & 01003 )) -eq 3 ]; then
          log "跳过非关键大目录 chown（已具备 o+wx, perm=${perm}）: $target (${current_owner:-unknown})"
          return 0
        fi
        ;;
    esac
  fi
  log "修正属主(非递归): $target (${current_owner:-unknown} -> ${PUID}:${PGID})"
  if ! chown "${PUID}:${PGID}" "$target"; then
    log_err "WARN: chown 失败: $target"
  fi
}

# ---------- 1. 目录就绪 ----------
mkdir -p "$DATA_PATH" "$STORAGE_APP_PATH" "$CACHE_PATH" "$STORAGE_PUBLIC_PATH"

# ---------- 2. /data：maxdepth 2 精准修正（旧 PHP 迁移遗留属主）----------
# 双库（database.sqlite / comments.sqlite）与其 -wal/-shm 都在 /data 顶层或一层子目录内，
# 只扫两层即毫秒级完成；find/chown 失败（如挂载点不可遍历）才回落 chown -R。
if ! find "$DATA_PATH" -maxdepth 2 \
      \( ! -uid "$PUID" -o ! -gid "$PGID" \) ! -type l \
      -exec chown "${PUID}:${PGID}" {} +; then
  log_err "WARN: find 修正 /data 属主失败，回落 chown -R: $DATA_PATH"
  if ! chown -R "${PUID}:${PGID}" "$DATA_PATH"; then
    log_err "WARN: chown -R 失败: $DATA_PATH"
  fi
fi
fix_owner_nonrecursive "$DATA_PATH"

# ---------- 3. /app/storage/app 与 .cache：仅非递归，供 yt-dlp 落 cookie.txt / 缓存 ----------
fix_owner_nonrecursive "$STORAGE_APP_PATH"
fix_owner_nonrecursive "$CACHE_PATH"

# ---------- 4. 媒体根目录：默认只修顶层 + 一级子目录（4.25TB 不卡启动）----------
fix_owner_nonrecursive "$STORAGE_PUBLIC_PATH"
for sub in $MEDIA_STRICT_SUBDIRS; do
  fix_owner_nonrecursive "${STORAGE_PUBLIC_PATH}/${sub}"
done
for sub in $MEDIA_SKIP_IF_WRITABLE_SUBDIRS; do
  fix_owner_nonrecursive "${STORAGE_PUBLIC_PATH}/${sub}" "skip-if-writable"
done
if [ "$CHOWN_MEDIA" = "true" ]; then
  log "CHOWN_MEDIA=true：递归修正媒体目录属主（4.25TB 场景耗时较长）: $STORAGE_PUBLIC_PATH"
  if ! chown -R "${PUID}:${PGID}" "$STORAGE_PUBLIC_PATH"; then
    log_err "WARN: chown -R 失败: $STORAGE_PUBLIC_PATH"
  fi
fi

# ---------- 5. 收集 /dev/dri 渲染节点 GID（降权后 QSV 需要附加组）----------
EXTRA_GIDS=""
if [ -d /dev/dri ]; then
  for dev in /dev/dri/renderD* /dev/dri/card*; do
    [ -e "$dev" ] || continue
    gid="$(stat -c '%g' "$dev" 2>/dev/null || echo '')"
    case "$gid" in
      ''|*[!0-9]*) continue ;;
    esac
    [ "$gid" = "0" ] && continue
    [ "$gid" = "$PGID" ] && continue
    case ",${EXTRA_GIDS}," in
      *",${gid},"*) continue ;;
    esac
    EXTRA_GIDS="${EXTRA_GIDS:+${EXTRA_GIDS},}${gid}"
  done
fi

# ---------- 6. 降权 exec ----------
# setpriv 最高优先级：EXTRA_GIDS 非空用 --groups（携带 /dev/dri 附加组，不能与 --clear-groups 同用），
# EXTRA_GIDS 为空才用 --clear-groups（容器内无该 UID 的 passwd 条目，禁用 init-groups 模式）。
if command -v setpriv >/dev/null 2>&1; then
  if [ -n "$EXTRA_GIDS" ]; then
    log "降权启动: uid=${PUID} gid=${PGID} groups=${EXTRA_GIDS}（/dev/dri 附加组）"
    exec setpriv --reuid="$PUID" --regid="$PGID" --groups="$EXTRA_GIDS" "$@"
  fi
  log "降权启动: uid=${PUID} gid=${PGID} (clear-groups)"
  exec setpriv --reuid="$PUID" --regid="$PGID" --clear-groups "$@"
elif command -v su-exec >/dev/null 2>&1; then
  exec su-exec "${PUID}:${PGID}" "$@"
elif command -v gosu >/dev/null 2>&1; then
  exec gosu "${PUID}:${PGID}" "$@"
else
  log_err "ERROR: 缺少降权工具 (setpriv / su-exec / gosu)"
  exit 1
fi
