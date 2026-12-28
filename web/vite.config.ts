import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath, URL } from 'node:url';
import { defineConfig, type Plugin } from 'vite';
import vue from '@vitejs/plugin-vue';

/**
 * 运行时子路径占位符（与 web/embed.go 的 Go 静态托管层约定）：
 *  - %MYBILI_BASE_JSON%  → window.__MYBILI_BASE__ 的 JSON 字符串字面量
 *    （等价 welcome.blade.php 的 @json(SsoUrl::base(), JSON_HEX_TAG | ...)）；
 *  - %MYBILI_FAVICON%    → favicon <link>（等价 asset('assets/images/favicon.svg')）；
 *  - %MYBILI_UMAMI%      → 可选 umami 统计脚本（仅配置 app.website_id 且启用统计时）；
 *  - /__MYBILI_BASE__/   → Vite 构建产物（JS/CSS 入口）的 base 占位前缀。
 *
 * 构建产物保留占位符，由 Go 在返回 index.html 时按实际部署子路径替换
 * （根部署替换为空串 → "/" 或 ""）；本地 `vite dev` 根路径开发时占位统一清空。
 */
const TOKEN_BASE_JSON = '%MYBILI_BASE_JSON%';
const TOKEN_FAVICON = '%MYBILI_FAVICON%';
const TOKEN_UMAMI = '%MYBILI_UMAMI%';
const VITE_BASE_TOKEN = '/__MYBILI_BASE__/';

/** 开发态清空运行时占位符；构建态原样保留交给 Go 注入。 */
function mybiliRuntimePlaceholders(isServe: boolean): Plugin {
    return {
        name: 'mybili-runtime-placeholders',
        transformIndexHtml: {
            order: 'pre',
            handler(html) {
                if (!isServe) return html;
                return html
                    .replaceAll(TOKEN_BASE_JSON, '""')
                    .replaceAll(
                        TOKEN_FAVICON,
                        '<link rel="icon" href="/assets/images/favicon.svg" />',
                    )
                    .replaceAll(TOKEN_UMAMI, '');
            },
        },
    };
}

/** 解析环境版本：优先 APP_VERSION，其次仓库根 .env 的 VERSION（仅本地构建可见）。 */
function resolveAppVersion(): string {
    const fromEnv = String(process.env.APP_VERSION || process.env.VITE_APP_VERSION || '').trim();
    if (fromEnv) return fromEnv;
    try {
        const envPath = fileURLToPath(new URL('../.env', import.meta.url));
        if (existsSync(envPath)) {
            const line = readFileSync(envPath, 'utf8')
                .split(/\r?\n/)
                .find((item) => /^\s*VERSION\s*=/.test(item));
            if (line) return line.split('=').slice(1).join('=').trim().replace(/^['"]|['"]$/g, '');
        }
    } catch {
        // 忽略本机 .env 读取失败，保留源文件 @version
    }
    return '';
}

function normalizeUserscriptVersion(raw: string): string {
    const version = raw.trim().replace(/^v/i, '');
    return /^\d+(?:\.\d+){1,3}$/.test(version) ? version : '';
}

/** 构建后把 dist 中的油猴脚本 @version 同步为环境版本（Docker 内由 Go 运行期按 APP_VERSION 再兜底）。 */
function syncUserscriptVersion(): Plugin {
    return {
        name: 'mybili-sync-userscript-version',
        apply: 'build',
        closeBundle() {
            const version = normalizeUserscriptVersion(resolveAppVersion());
            if (!version) return;
            const scriptPath = fileURLToPath(
                new URL('./dist/userscript/bili-bak-cookie-sync.user.js', import.meta.url),
            );
            if (!existsSync(scriptPath)) return;
            const source = readFileSync(scriptPath, 'utf8');
            const next = source.replace(/^\/\/ @version\s+.*$/m, `// @version      ${version}`);
            if (next !== source) writeFileSync(scriptPath, next);
        },
    };
}

/** `emptyOutDir: true` 会删除被 Git 跟踪的 dist/.gitkeep，构建结束后补回以维持占位策略。 */
function keepDistGitkeep(): Plugin {
    return {
        name: 'mybili-keep-dist-gitkeep',
        apply: 'build',
        closeBundle() {
            const distDir = fileURLToPath(new URL('./dist', import.meta.url));
            mkdirSync(distDir, { recursive: true });
            writeFileSync(join(distDir, '.gitkeep'), '');
        },
    };
}

// 开发代理目标：后续 Go 后端（cmd/server）本地监听 127.0.0.1:8081
const DEV_BACKEND = 'http://127.0.0.1:8081';

export default defineConfig(({ command }) => {
    const isServe = command === 'serve';

    return {
        // 开发走根路径；构建输出占位 base，由 Go 托管层替换为真实子路径
        base: isServe ? '/' : VITE_BASE_TOKEN,
        plugins: [
            mybiliRuntimePlaceholders(isServe),
            syncUserscriptVersion(),
            keepDistGitkeep(),
            vue({
                template: {
                    transformAssetUrls: {
                        base: null,
                        includeAbsolute: false,
                    },
                },
            }),
        ],
        resolve: {
            alias: {
                '@': fileURLToPath(new URL('./src', import.meta.url)),
            },
        },
        build: {
            outDir: 'dist',
            emptyOutDir: true,
            assetsDir: 'assets',
        },
        server: {
            host: true,
            proxy: {
                '/api': { target: DEV_BACKEND, changeOrigin: true },
                '/storage': { target: DEV_BACKEND, changeOrigin: true },
                '/auth': { target: DEV_BACKEND, changeOrigin: true },
            },
        },
    };
});

