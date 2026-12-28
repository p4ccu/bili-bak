// ==UserScript==
// @name         Bili-bak Cookie 自动同步
// @namespace    https://github.com/p4ccu/bili-bak
// @version      1.0.10
// @description  自动读取 B 站 Cookie，使用 AES-256-GCM 加密后推送到 bili-bak 会话接口
// @author       p4ccu
// @match        *://*.bilibili.com/*
// @match        *://bilibili.com/*
// @match        https://www.bilibili.com/*
// @match        https://api.bilibili.com/*
// @match        https://passport.bilibili.com/*
// @grant        GM_getValue
// @grant        GM_setValue
// @grant        GM_registerMenuCommand
// @grant        GM_notification
// @grant        GM_xmlhttpRequest
// @grant        GM_cookie
// @connect      *
// @run-at       document-idle
// ==/UserScript==

(function () {
    'use strict';

    const CFG_SERVER = 'bili-bak_server';
    const CFG_KEY = 'bili-bak_push_key';
    const CFG_LAST_HASH = 'bili-bak_last_cookie_hash';
    const CFG_LAST_PUSH = 'bili-bak_last_push_at';
    const AAD = 'bili-bak-cookie-push:v1';
    const AUTO_INTERVAL_MS = 5 * 60 * 1000;
    const MIN_PUSH_INTERVAL_MS = 30 * 60 * 1000;
    const COOKIE_URLS = [
        'https://www.bilibili.com/',
        'https://api.bilibili.com/',
        'https://passport.bilibili.com/',
    ];

    let pushing = false;
    let lastCookieError = '';
    let statusButton = null;
    let statusResetTimer = null;

    function getConfig() {
        return {
            // 以用户提交的完整推送地址为准，脚本不做任何路径拼接/删改（仅去除首尾空白）。
            server: String(GM_getValue(CFG_SERVER, '') || '').trim(),
            key: String(GM_getValue(CFG_KEY, '') || '').trim(),
        };
    }

    function notify(title, text) {
        if (typeof GM_notification === 'function') {
            try {
                GM_notification({ title, text, timeout: 5000, silent: true });
                return;
            } catch (e) {
                // fall through to console
            }
        }
        console.log(`[bili-bak] ${title}: ${text}`);
    }

    function maskKey(key) {
        if (!key) return '未配置';
        if (key.length <= 10) return '•'.repeat(key.length);
        return key.slice(0, 6) + '••••••••' + key.slice(-4);
    }

    function resetPushState() {
        GM_setValue(CFG_LAST_HASH, '');
        GM_setValue(CFG_LAST_PUSH, 0);
    }

    function maybePushAfterConfig() {
        const cfg = getConfig();
        if (!cfg.server || !cfg.key) return false;
        setButtonStatus('配置完成，准备同步');
        setTimeout(() => pushCookies(true), 300);
        return true;
    }

    function configurePushUrl() {
        const cur = getConfig();
        const serverInput = window.prompt(
            '配置 bili-bak 加密推送地址（请填写完整 URL，例如 https://nas.example.com/api/cookie/push 或 https://nas.example.com/mybili/api/cookie/push）',
            cur.server || ''
        );
        if (serverInput === null) return;
        const url = String(serverInput).trim();
        try {
            const parsed = new URL(url);
            if (!/^https?:$/i.test(parsed.protocol)) throw new Error('invalid protocol');
        } catch (e) {
            notify('推送地址无效', '请填写完整的 http(s) 推送地址（例如 https://host/api/cookie/push）');
            return;
        }
        GM_setValue(CFG_SERVER, url);
        resetPushState();
        notify('推送地址已保存', url);
        if (!maybePushAfterConfig()) {
            setButtonStatus('地址已保存，待配置密钥', 4000);
            notify('还需配置推送密钥', '请在油猴菜单点击“配置推送密钥”');
        }
    }

    function configureKey() {
        const cur = getConfig();
        const hint = cur.key
            ? `当前密钥：${maskKey(cur.key)}；输入新密钥（至少 16 位，留空保持不变）`
            : '配置 Cookie 推送密钥（在 bili-bak 设置 → Cookie 同步 中获取，至少 16 位）';
        const keyInput = window.prompt(hint, '');
        if (keyInput === null) return;
        const key = String(keyInput).trim();
        if (!key) {
            if (cur.key) {
                notify('未修改密钥', `当前密钥：${maskKey(cur.key)}`);
            } else {
                notify('推送密钥无效', '推送密钥至少需要 16 位');
            }
            return;
        }
        if (key.length < 16 || key.length > 128) {
            notify('推送密钥无效', '推送密钥长度需为 16–128 位');
            return;
        }
        GM_setValue(CFG_KEY, key);
        resetPushState();
        notify('推送密钥已保存', maskKey(key));
        if (!maybePushAfterConfig()) {
            setButtonStatus('密钥已保存，待配置地址', 4000);
            notify('还需配置推送地址', '请在油猴菜单点击“配置推送地址”');
        }
    }

    function showStatus() {
        const cfg = getConfig();
        const lastPush = Number(GM_getValue(CFG_LAST_PUSH, 0)) || 0;
        const lastText = lastPush ? new Date(lastPush).toLocaleString() : '尚未同步';
        window.alert(
            `Bili-bak Cookie 同步\n` +
            `推送地址：${cfg.server || '未配置'}\n` +
            `推送密钥：${cfg.key ? '已配置' : '未配置'}\n` +
            `上次成功推送：${lastText}`
        );
    }

    function gmCookieList(details) {
        return new Promise((resolve) => {
            if (typeof GM_cookie === 'undefined' || !GM_cookie || typeof GM_cookie.list !== 'function') {
                lastCookieError = 'GM_cookie 不可用';
                resolve([]);
                return;
            }
            let settled = false;
            const finish = (cookies) => {
                if (settled) return;
                settled = true;
                resolve(Array.isArray(cookies) ? cookies : []);
            };
            try {
                const ret = GM_cookie.list(details, (cookies, err) => {
                    if (err) {
                        lastCookieError = String((err && err.message) || err);
                        console.warn('[bili-bak] GM_cookie.list error', err);
                        finish([]);
                        return;
                    }
                    finish(cookies);
                });
                if (ret && typeof ret.then === 'function') {
                    ret.then((cookies) => finish(cookies)).catch((err) => {
                        lastCookieError = String((err && err.message) || err);
                        console.warn('[bili-bak] GM_cookie.list rejected', err);
                        finish([]);
                    });
                }
            } catch (e) {
                lastCookieError = String((e && e.message) || e);
                console.warn('[bili-bak] GM_cookie.list exception', e);
                finish([]);
            }
        });
    }
    function addCookie(map, cookie) {
        if (!cookie || !cookie.name) return;
        const rawDomain = String(cookie.domain || '.bilibili.com');
        if (!/(^|\.)bilibili\.com$/i.test(rawDomain)) return;
        const domain = rawDomain.startsWith('.') ? rawDomain : '.' + rawDomain;
        const path = cookie.path || '/';
        const key = `${domain}|${path}|${cookie.name}`;
        map.set(key, {
            domain,
            path,
            name: String(cookie.name),
            value: String(cookie.value == null ? '' : cookie.value),
            secure: cookie.secure !== false,
            session: !!cookie.session,
            expirationDate: Number(cookie.expirationDate || 0),
        });
    }

    async function collectCookies() {
        const map = new Map();
        lastCookieError = '';
        // 当前页面 URL 一定被脚本 @match 覆盖；同时查询已显式匹配的 B 站主域根路径，
        // 确保 GM_cookie.list 的 URL 校验通过且能拿到 .bilibili.com 共享 Cookie。
        const urls = Array.from(new Set([window.location.href, ...COOKIE_URLS]))
            .filter((u) => /^https?:\/\/([^/]+\.)?bilibili\.com(\/|$)/i.test(u));
        for (const url of urls) {
            const list = await gmCookieList({ url });
            for (const cookie of list) addCookie(map, cookie);
        }
        // 兜底：部分管理器仅返回部分域，补充非 HttpOnly Cookie（按名称去重）。
        const existingNames = new Set(Array.from(map.values()).map((c) => c.name));
        for (const part of String(document.cookie || '').split(';')) {
            const idx = part.indexOf('=');
            if (idx <= 0) continue;
            const name = part.slice(0, idx).trim();
            if (!name || existingNames.has(name)) continue;
            existingNames.add(name);
            addCookie(map, {
                domain: '.bilibili.com',
                path: '/',
                name,
                value: part.slice(idx + 1).trim(),
                secure: true,
                session: true,
            });
        }
        return Array.from(map.values());
    }

    function toNetscapeText(cookies) {
        const lines = ['# Netscape HTTP Cookie File', '# Generated by Bili-bak Cookie Sync'];
        const sorted = cookies.slice().sort((a, b) =>
            `${a.domain}|${a.path}|${a.name}`.localeCompare(`${b.domain}|${b.path}|${b.name}`)
        );
        for (const c of sorted) {
            const domain = c.domain.startsWith('.') ? c.domain : '.' + c.domain;
            const includeSub = 'TRUE';
            const path = c.path || '/';
            const secure = c.secure ? 'TRUE' : 'FALSE';
            const expires = c.session || !c.expirationDate ? 0 : Math.floor(c.expirationDate);
            const name = String(c.name).replace(/[\t\r\n]/g, '');
            const value = String(c.value).replace(/[\t\r\n]/g, '');
            if (!name) continue;
            lines.push([domain, includeSub, path, secure, expires, name, value].join('\t'));
        }
        return lines.join('\n');
    }

    function b64url(bytes) {
        let binary = '';
        for (const b of bytes) binary += String.fromCharCode(b);
        return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '');
    }

    async function sha256Hex(text) {
        const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text));
        return Array.from(new Uint8Array(digest)).map((b) => b.toString(16).padStart(2, '0')).join('');
    }

    async function encryptPayload(secret, plainObj, nonce) {
        const keyBytes = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(secret));
        const key = await crypto.subtle.importKey('raw', keyBytes, { name: 'AES-GCM' }, false, ['encrypt']);
        const cipher = await crypto.subtle.encrypt(
            {
                name: 'AES-GCM',
                iv: nonce,
                additionalData: new TextEncoder().encode(AAD),
                tagLength: 128,
            },
            key,
            new TextEncoder().encode(JSON.stringify(plainObj))
        );
        return b64url(new Uint8Array(cipher));
    }

    function gmRequest(options) {
        return new Promise((resolve, reject) => {
            GM_xmlhttpRequest({
                ...options,
                onload: resolve,
                onerror: (err) => reject(new Error(`网络请求失败: ${err && err.error ? err.error : 'unknown'}`)),
                ontimeout: () => reject(new Error('请求超时')),
            });
        });
    }
    function setButtonStatus(text, resetMs) {
        if (!statusButton) return;
        statusButton.textContent = `🍪 ${text}`;
        if (statusResetTimer) clearTimeout(statusResetTimer);
        if (resetMs) {
            statusResetTimer = setTimeout(() => {
                if (statusButton) statusButton.textContent = '🍪 同步 Bili-bak';
            }, resetMs);
        }
    }

    async function pushCookies(manual) {
        if (pushing) return;
        const cfg = getConfig();
        if (!cfg.server || !cfg.key) {
            if (manual) {
                if (!cfg.server) {
                    setButtonStatus('请先配置推送地址', 3000);
                    configurePushUrl();
                } else {
                    setButtonStatus('请先配置推送密钥', 3000);
                    configureKey();
                }
            }
            return;
        }
        if (!window.crypto || !window.crypto.subtle) {
            if (manual) notify('无法加密', '当前页面环境不支持 WebCrypto AES-GCM，请使用 HTTPS 打开 B 站页面');
            return;
        }
        pushing = true;
        setButtonStatus(manual ? '同步中…' : '检查中…');
        try {
            const cookies = await collectCookies();
            const hasSess = cookies.some((c) => c.name === 'SESSDATA' && String(c.value || '').trim() !== '');
            if (!hasSess) {
                const gmHint = lastCookieError ? `（GM_cookie: ${lastCookieError}）` : '';
                throw new Error(
                    '未找到 SESSDATA。请确认已登录 B 站，并将 Tampermonkey 设置 → 安全 → “允许脚本访问 Cookie”' +
                    '选择“所有 Cookie（包含 HttpOnly）”（不要选择“除了 HttpOnly”）；仅允许非 HttpOnly Cookie 时无法读取 SESSDATA。' +
                    gmHint
                );
            }
            const cookieText = toNetscapeText(cookies);
            const hash = await sha256Hex(cookieText);
            const lastHash = String(GM_getValue(CFG_LAST_HASH, '') || '');
            const lastPush = Number(GM_getValue(CFG_LAST_PUSH, 0)) || 0;
            const now = Date.now();
            if (!manual && hash === lastHash && now - lastPush < MIN_PUSH_INTERVAL_MS) {
                setButtonStatus('已是最新', 2500);
                return;
            }
            const nonce = crypto.getRandomValues(new Uint8Array(12));
            const nonceText = b64url(nonce);
            const timestamp = Math.floor(now / 1000);
            const plain = { version: 1, cookies: cookieText, timestamp, nonce: nonceText };
            const ciphertext = await encryptPayload(cfg.key, plain, nonce);
            const body = JSON.stringify({ version: 1, nonce: nonceText, timestamp, ciphertext });
            // 以用户提交的地址为准，直接作为完整推送 URL 使用（不追加 /api/cookie/push）。
            const pushUrl = cfg.server;
            const resp = await gmRequest({
                method: 'POST',
                url: pushUrl,
                headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
                data: body,
                timeout: 15000,
            });
            let data = {};
            try {
                data = JSON.parse(resp.responseText || '{}');
            } catch (e) {
                data = {};
            }
            if (resp.status < 200 || resp.status >= 300 || !data.success) {
                if (resp.status === 404) {
                    throw new Error(
                        `HTTP 404：未找到推送接口 ${pushUrl}。请确认该地址为完整推送地址（通常以 /api/cookie/push 结尾），` +
                        '并确认 bili-bak 已升级到包含 /api/cookie/push 的版本（脚本不会自动追加路径）。'
                    );
                }
                const detail = data.message ? String(data.message) : '';
                throw new Error(detail ? `${detail}（HTTP ${resp.status}，${pushUrl}）` : `HTTP ${resp.status}（${pushUrl}）`);
            }
            GM_setValue(CFG_LAST_HASH, hash);
            GM_setValue(CFG_LAST_PUSH, now);
            const timeText = new Date(now).toLocaleTimeString();
            if (data.suspended) {
                setButtonStatus('已保存，风控暂停', 4000);
            } else {
                setButtonStatus(`已同步 ${timeText}`, 4000);
            }
            if (manual) {
                const countText = data.cookie_count ? `（${data.cookie_count} 项）` : '';
                let detail;
                if (data.unchanged) {
                    detail = data.suspended
                        ? `服务端 Cookie 未变化；B 站风控暂停中，暂未进行登录校验${data.suspend_until ? `（预计 ${data.suspend_until} 恢复）` : ''}`
                        : '服务端 Cookie 未变化';
                } else if (data.suspended) {
                    detail = `Cookie 格式有效${countText}，已保存；B 站风控暂停中，暂未进行登录校验` +
                        (data.suspend_until ? `（预计 ${data.suspend_until} 恢复）` : '');
                } else if (data.valid) {
                    detail = `Cookie 已更新，格式有效${countText}，登录校验通过`;
                } else {
                    detail = `Cookie 已更新，格式有效${countText}，但 B 站登录校验未通过` +
                        (data.reason ? `：${data.reason}` : '');
                }
                notify('Cookie 同步成功', detail);
            }
        } catch (e) {
            const message = String((e && e.message) || e);
            setButtonStatus('同步失败', 4000);
            console.warn('[bili-bak] push failed:', message);
            if (manual) notify('Cookie 同步失败', message);
        } finally {
            pushing = false;
        }
    }

    function mountButton() {
        if (statusButton || !document.body) return;
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.textContent = '🍪 同步 Bili-bak';
        btn.title = 'Bili-bak Cookie 自动同步（点击同步/继续配置；油猴菜单可分别配置推送地址与推送密钥）';
        btn.style.cssText = [
            'position:fixed', 'right:16px', 'bottom:16px', 'z-index:2147483000',
            'padding:8px 12px', 'border-radius:9999px', 'border:1px solid rgba(255,255,255,.35)',
            'background:linear-gradient(135deg,#a855f7,#ec4899)', 'color:#fff',
            'font-size:12px', 'font-weight:600', 'line-height:1.2',
            'box-shadow:0 4px 14px rgba(168,85,247,.35)', 'cursor:pointer',
            'opacity:.82', 'transition:opacity .2s',
        ].join(';');
        btn.addEventListener('mouseenter', () => { btn.style.opacity = '1'; });
        btn.addEventListener('mouseleave', () => { btn.style.opacity = '.82'; });
        btn.addEventListener('click', (event) => {
            event.preventDefault();
            event.stopPropagation();
            const cfg = getConfig();
            if (!cfg.server) configurePushUrl();
            else if (!cfg.key) configureKey();
            else pushCookies(true);
        });
        document.body.appendChild(btn);
        statusButton = btn;
    }

    if (window.top !== window.self) return;

    const registerMenu = (label, fn) => {
        try {
            if (typeof GM_registerMenuCommand === 'function') GM_registerMenuCommand(label, fn);
        } catch (e) {
            // ignore
        }
    };
    registerMenu('配置 bili-bak 推送地址', configurePushUrl);
    registerMenu('配置 Cookie 推送密钥', configureKey);
    registerMenu('立即推送 Cookie 到 Bili-bak', () => pushCookies(true));
    registerMenu('查看 Bili-bak 同步状态', showStatus);

    const boot = () => {
        mountButton();
        setTimeout(() => pushCookies(false), 3000);
        setInterval(() => pushCookies(false), AUTO_INTERVAL_MS);
    };
    if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', boot, { once: true });
    } else {
        boot();
    }


})();
