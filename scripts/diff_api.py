#!/usr/bin/env python3
import json
import os
import sys
import urllib.error
import urllib.request

# 用法: diff_api.py [PHP_BASE] [GO_BASE]
# 未传参数时读环境变量 PHP_BASE / GO_BASE，兜底指向本机回环（不硬编码内网地址）。
PHP_BASE = sys.argv[1].rstrip("/") if len(sys.argv) > 1 else os.environ.get(
    "PHP_BASE", "http://127.0.0.1:15151"
)
GO_BASE = sys.argv[2].rstrip("/") if len(sys.argv) > 2 else os.environ.get(
    "GO_BASE", "http://127.0.0.1:15152"
)

# 允许正常运行时值差异的键（仍严格校验类型与存在性）
VOLATILE_KEYS = {
    "first_page_url", "last_page_url", "next_page_url", "prev_page_url",
    "path", "url", "time_now", "app_version", "php_version", "php_sapi",
    "php_cli_version", "laravel_version", "database_version",
    "db_size", "videos_size", "images_size",
}
# PHP APP_DEBUG=true 在 404/错误时多出的调试字段
PHP_DEBUG_KEYS = {"exception", "file", "line", "trace"}

def fetch(base, path):
    req = urllib.request.Request(base + path, headers={"Accept": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, r.read().decode("utf-8", errors="replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", errors="replace")
    except Exception as e:
        return -1, str(e)

def type_name(v):
    if v is None:
        return "null"
    if isinstance(v, bool):
        return "bool"
    if isinstance(v, int):
        return "int"
    if isinstance(v, float):
        return "float"
    if isinstance(v, str):
        return "str"
    if isinstance(v, list):
        return "array"
    if isinstance(v, dict):
        return "object"
    return type(v).__name__

def compare_json(a, b, path="$", schema_diffs=None, val_diffs=None, key_name="", status=200):
    if schema_diffs is None:
        schema_diffs, val_diffs = [], []

    if type(a) is not type(b):
        if not ({type(a), type(b)} == {int, float}):
            schema_diffs.append(f"{path}: 类型不一致 PHP={type_name(a)}({repr(a)[:40]}) vs Go={type_name(b)}({repr(b)[:40]})")
            return schema_diffs, val_diffs

    if isinstance(a, dict):
        keys_a, keys_b = set(a.keys()), set(b.keys())
        if status >= 400:
            keys_a -= PHP_DEBUG_KEYS
        for k in sorted(keys_a - keys_b):
            schema_diffs.append(f"{path}.{k}: Go 缺失字段 (PHP={type_name(a[k])})")
        for k in sorted(keys_b - keys_a):
            schema_diffs.append(f"{path}.{k}: Go 多出字段 (Go={type_name(b[k])})")
        for k in sorted(keys_a & keys_b):
            compare_json(a[k], b[k], f"{path}.{k}", schema_diffs, val_diffs, k, status)
    elif isinstance(a, list):
        if len(a) != len(b):
            val_diffs.append(f"{path}: 数组长度不一致 PHP={len(a)} vs Go={len(b)}")
        for i in range(min(len(a), len(b), 3)):
            compare_json(a[i], b[i], f"{path}[{i}]", schema_diffs, val_diffs, key_name, status)
    else:
        if key_name not in VOLATILE_KEYS and a != b:
            val_diffs.append(f"{path}: 值差异 PHP={repr(a)[:60]} vs Go={repr(b)[:60]}")

    return schema_diffs, val_diffs

def extract_sample_ids():
    ids = {}
    _, body = fetch(PHP_BASE, "/api/fav")
    try:
        favs = json.loads(body)
        if isinstance(favs, list) and favs:
            ids["fav_id"] = favs[0].get("id")
    except Exception:
        pass

    _, body = fetch(PHP_BASE, "/api/subscription")
    try:
        subs = json.loads(body)
        if isinstance(subs, list) and subs:
            ids["sub_id"] = subs[0].get("id")
    except Exception:
        pass

    _, body = fetch(PHP_BASE, "/api/videos?page=1")
    try:
        vids = json.loads(body)
        items = vids.get("list") if isinstance(vids, dict) else vids
        if not isinstance(items, list):
            items = vids.get("data", []) if isinstance(vids, dict) else []
        # 扫描前 15 条视频，确保采到同时有分片(cid)和带楼中楼评论(root_id)的视频
        for item in items[:15]:
            vid = item.get("id")
            if not vid:
                continue
            if "video_id" not in ids:
                ids["video_id"] = vid
            if "cid" not in ids:
                _, dbody = fetch(PHP_BASE, f"/api/videos/{vid}")
                try:
                    detail = json.loads(dbody)
                    parts = detail.get("parts") or detail.get("video_parts") or []
                    if parts:
                        ids["cid"] = parts[0].get("cid") or parts[0].get("id")
                        ids["video_id"] = vid
                except Exception:
                    pass
            if "root_id" not in ids:
                _, cbody = fetch(PHP_BASE, f"/api/videos/{vid}/comments?page=1")
                try:
                    cmts = json.loads(cbody)
                    for c in cmts.get("data", []):
                        rpid = c.get("rpid") or c.get("id")
                        if rpid:
                            ids["comment_video_id"] = vid
                            ids["root_id"] = rpid
                            break
                except Exception:
                    pass
            if "cid" in ids and "root_id" in ids:
                break
    except Exception:
        pass
    return ids

def main():
    ids = extract_sample_ids()
    print(f"自动采样 ID: {ids}\n")

    endpoints = [
        "/api/fav",
        "/api/fav/999999999",
        "/api/subscription",
        "/api/videos?page=1",
        "/api/videos/999999999",
        "/api/progress",
        "/api/cookie/exist",
        "/api/settings",
        "/api/system/info",
        "/api/system/scheduled-tasks",
        "/api/system/queue-stats",
        "/api/system/maintenance/metadata",
        "/api/download-queue",
        "/api/download-queue/stat",
    ]
    if "fav_id" in ids:
        endpoints.extend([f"/api/fav/{ids['fav_id']}", f"/api/fav/{ids['fav_id']}/videos"])
    if "sub_id" in ids:
        endpoints.append(f"/api/subscription/{ids['sub_id']}")
    if "video_id" in ids:
        endpoints.extend([
            f"/api/videos/{ids['video_id']}",
            f"/api/videos/{ids['video_id']}/tags",
        ])
    if "comment_video_id" in ids:
        endpoints.append(f"/api/videos/{ids['comment_video_id']}/comments?page=1")
    elif "video_id" in ids:
        endpoints.append(f"/api/videos/{ids['video_id']}/comments?page=1")
    if "root_id" in ids:
        endpoints.append(f"/api/comments/{ids['root_id']}/replies")
    if "cid" in ids:
        endpoints.append(f"/api/danmaku?id={ids['cid']}")

    total_p0 = 0
    for ep in endpoints:
        s_php, b_php = fetch(PHP_BASE, ep)
        s_go, b_go = fetch(GO_BASE, ep)
        if s_php != s_go:
            total_p0 += 1
            print(f"[FAIL-STATUS] {ep}: PHP={s_php} vs Go={s_go}")
            continue
        try:
            j_php, j_go = json.loads(b_php), json.loads(b_go)
        except Exception:
            print(f"[TEXT] {ep}: status={s_php}, len PHP={len(b_php)} vs Go={len(b_go)}")
            continue

        s_diffs, v_diffs = compare_json(j_php, j_go, status=s_php)
        if not s_diffs and not v_diffs:
            print(f"[PASS] {ep} (status={s_php})")
        else:
            tag = "FAIL-SCHEMA" if s_diffs else "WARN-VALUE"
            if s_diffs:
                total_p0 += len(s_diffs)
            print(f"[{tag}] {ep} (status={s_php}): 结构差异={len(s_diffs)}, 值差异={len(v_diffs)}")
            for d in s_diffs[:10]:
                print(f"    P0: {d}")
            for d in v_diffs[:4]:
                print(f"    P1: {d}")

    print(f"\n汇总：P0 结构/状态码差异总计 {total_p0} 处")
    sys.exit(1 if total_p0 > 0 else 0)

if __name__ == "__main__":
    main()
EOF
chmod +x /workspace/bili-bak/scripts/diff_api.py