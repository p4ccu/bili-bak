#!/usr/bin/env node
/**
 * i18n 完整性 CI 门禁（零依赖，仅使用 Node 内置模块 fs / path / url）
 *
 * 硬检查项：
 *  1. web/src/language.ts 中 zh-CN 与 en-US 叶子 key 100% 对称（无单边缺失）
 *  2. en-US 所有词条值不含中文字符（[\u4e00-\u9fa5]）及全角标点（[，。；：！？（）【】《》“”‘’]）
 *  3. 中英文同一 key 的占位符集合（{name}、%s、%d 等）名称与数量完全一致
 *  4. web/src/**\/*.{vue,ts} 中静态调用的 t('...') / $t('...') / i18n.global.t('...')
 *     所引用的 key 均已在字典中定义
 *  5. web/src/**\/*.{vue,ts} 与 web/index.html 无残留硬编码中文
 *     （自动排除 language.ts、注释、console.*、以及显式标注 // i18n-ignore /
 *      <!-- i18n-ignore --> 的豁免行）
 *
 * 用法：cd web && node scripts/check-i18n.mjs（或 pnpm run check:i18n）
 * 任一项失败均输出 "文件:行号: 原因" 并以非 0 退出码退出。
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const WEB_ROOT = path.resolve(SCRIPT_DIR, '..');
const SRC_ROOT = path.join(WEB_ROOT, 'src');
const LANGUAGE_FILE = path.resolve(SRC_ROOT, 'language.ts');
const INDEX_HTML = path.resolve(WEB_ROOT, 'index.html');

const CJK_RE = /[\u4e00-\u9fa5]/;
const FULLWIDTH_PUNCT_RE = /[，。；：！？（）【】《》“”‘’]/;

const LANGUAGE_REL = path.relative(WEB_ROOT, LANGUAGE_FILE).split(path.sep).join('/');
const INDEX_REL = path.relative(WEB_ROOT, INDEX_HTML).split(path.sep).join('/');

const relPath = (p) => path.relative(WEB_ROOT, p).split(path.sep).join('/');

/** 汇总所有失败项：每条均为 "文件:行号: 原因" */
const failures = [];
const fail = (file, line, reason) => {
    failures.push(`${file}:${line || 1}: ${reason}`);
};

// ---------------------------------------------------------------------------
// 通用工具
// ---------------------------------------------------------------------------

function countNewlines(text, start, end) {
    let count = 0;
    for (let i = start; i < end; i++) {
        if (text.charCodeAt(i) === 10) count++;
    }
    return count;
}

/** 返回 1-based 行号：index 处字符所在行 */
function lineNumberAt(text, index) {
    return countNewlines(text, 0, index) + 1;
}

function collectFiles(rootDir, extensions) {
    const out = [];
    const walk = (dir) => {
        for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
            const full = path.join(dir, entry.name);
            if (entry.isDirectory()) {
                walk(full);
            } else if (extensions.includes(path.extname(entry.name))) {
                out.push(full);
            }
        }
    };
    walk(rootDir);
    return out.sort();
}

// ---------------------------------------------------------------------------
// language.ts 轻量对象字面量解析（带行号，零依赖）
// ---------------------------------------------------------------------------

/**
 * 将 language.ts 词法化为 token（跳过空白与注释，保留字符串字面量的解码值与起始行号）。
 * 仅需支持 messages 对象字面量的语法子集：字符串 / 标识符 / 标点。
 */
function tokenizeLanguageSource(src) {
    const tokens = [];
    let i = 0;
    let line = 1;
    const n = src.length;
    const push = (type, value, tokenLine) => tokens.push({ type, value, line: tokenLine });

    while (i < n) {
        const c = src[i];
        if (c === '\n') { line++; i++; continue; }
        if (c === ' ' || c === '\t' || c === '\r') { i++; continue; }
        if (c === '/' && src[i + 1] === '/') {
            while (i < n && src[i] !== '\n') i++;
            continue;
        }
        if (c === '/' && src[i + 1] === '*') {
            i += 2;
            while (i < n && !(src[i] === '*' && src[i + 1] === '/')) {
                if (src[i] === '\n') line++;
                i++;
            }
            i += 2;
            continue;
        }
        if (c === "'" || c === '"' || c === '`') {
            const quote = c;
            const startLine = line;
            i++;
            let value = '';
            while (i < n) {
                const ch = src[i];
                if (ch === '\\') {
                    const next = src[i + 1];
                    if (next === 'n') value += '\n';
                    else if (next === 't') value += '\t';
                    else if (next === 'r') value += '\r';
                    else if (next === 'b') value += '\b';
                    else if (next === 'f') value += '\f';
                    else if (next === 'v') value += '\v';
                    else if (next === '0') value += '\0';
                    else if (next === 'u' && /^[0-9a-fA-F]{4}$/.test(src.slice(i + 2, i + 6))) {
                        value += String.fromCharCode(parseInt(src.slice(i + 2, i + 6), 16));
                        i += 4;
                    } else if (next === 'x' && /^[0-9a-fA-F]{2}$/.test(src.slice(i + 2, i + 4))) {
                        value += String.fromCharCode(parseInt(src.slice(i + 2, i + 4), 16));
                        i += 2;
                    } else if (next === '\n') {
                        line++;
                    } else if (next !== undefined) {
                        value += next;
                    }
                    i += 2;
                    continue;
                }
                if (ch === quote) { i++; break; }
                if (ch === '\n') line++;
                value += ch;
                i++;
            }
            push('string', value, startLine);
            continue;
        }
        if ('{}:,[].='.includes(c)) {
            push(c, c, line);
            i++;
            continue;
        }
        if (/[A-Za-z0-9_$.-]/.test(c)) {
            let j = i;
            while (j < n && /[A-Za-z0-9_$.-]/.test(src[j])) j++;
            push('ident', src.slice(i, j), line);
            i = j;
            continue;
        }
        push('other', c, line);
        i++;
    }
    return tokens;
}

/** 解析一个对象字面量（tokens[idx] === '{'），产出叶子 key -> { value, line } */
function parseObjectLiteral(tokens, idx, pathParts, out) {
    idx++; // skip '{'
    while (idx < tokens.length) {
        const token = tokens[idx];
        if (!token) break;
        if (token.type === '}') { idx++; break; }
        if (token.type === ',') { idx++; continue; }
        if (token.type !== 'string' && token.type !== 'ident') { idx++; continue; }
        const key = token.value;
        const keyLine = token.line;
        idx++;
        if (tokens[idx]?.type === ':') idx++;
        const valueToken = tokens[idx];
        if (!valueToken) break;
        const nextPath = [...pathParts, key];
        if (valueToken.type === '{') {
            out.containers.set(nextPath.join('.'), keyLine);
            idx = parseObjectLiteral(tokens, idx, nextPath, out);
            continue;
        }
        let scalar = '';
        while (tokens[idx] && tokens[idx].type !== ',' && tokens[idx].type !== '}') {
            const vt = tokens[idx];
            if (vt.type !== ':') scalar += vt.value;
            idx++;
        }
        out.leaves.set(nextPath.join('.'), { value: scalar, line: keyLine });
    }
    return idx;
}

/** 解析顶层 locale 对象（如 'zh-CN': { ... }） */
function parseLocaleMessages(tokens, locale) {
    for (let i = 0; i < tokens.length - 2; i++) {
        const token = tokens[i];
        if (
            token.type === 'string' && token.value === locale &&
            tokens[i + 1]?.type === ':' && tokens[i + 2]?.type === '{'
        ) {
            const out = { leaves: new Map(), containers: new Map() };
            parseObjectLiteral(tokens, i + 2, [], out);
            return out;
        }
    }
    return null;
}

// ---------------------------------------------------------------------------
// JS / CSS / HTML(Vue 模板) 扫描器（供第 4、5 项检查复用）
// ---------------------------------------------------------------------------

/** 判断 text[i] 处的 '/' 是否为正则字面量起始（启发式） */
function isRegexStart(text, i, floor = 0) {
    let j = i - 1;
    while (j >= floor && /\s/.test(text[j])) j--;
    if (j < floor) return true;
    const prev = text[j];
    if ('=(,:[!&|?{};+-*%~^<>'.includes(prev)) return true;
    if (/[\w$]/.test(prev)) {
        let k = j;
        while (k >= floor && /[\w$]/.test(text[k])) k--;
        const word = text.slice(k + 1, j + 1);
        return ['return', 'typeof', 'instanceof', 'in', 'of', 'new', 'delete', 'void', 'throw', 'case', 'do', 'else', 'yield', 'await'].includes(word);
    }
    return false;
}

/** 跳过以 text[openIdx] === '(' 开始的平衡括号表达式，返回 ')' 之后的索引 */
function skipBalancedParens(text, openIdx, endLimit) {
    let depth = 0;
    let i = openIdx;
    while (i < endLimit) {
        const c = text[i];
        if (c === "'" || c === '"' || c === '`') {
            const q = c;
            i++;
            while (i < endLimit) {
                if (text[i] === '\\') { i += 2; continue; }
                const ch = text[i];
                i++;
                if (ch === q) break;
            }
            continue;
        }
        if (c === '/' && text[i + 1] === '/') {
            while (i < endLimit && text[i] !== '\n') i++;
            continue;
        }
        if (c === '/' && text[i + 1] === '*') {
            i += 2;
            while (i < endLimit && !(text[i] === '*' && text[i + 1] === '/')) i++;
            i += 2;
            continue;
        }
        if (c === '(') depth++;
        else if (c === ')') {
            depth--;
            if (depth === 0) return i + 1;
        }
        i++;
    }
    return endLimit;
}

/** 从 text[openIdx] === '{' 找到匹配的 '}'，返回其索引（找不到返回 endLimit - 1） */
function findMatchingBrace(text, openIdx, endLimit) {
    let depth = 0;
    let i = openIdx;
    while (i < endLimit) {
        const c = text[i];
        if (c === "'" || c === '"' || c === '`') {
            const q = c;
            i++;
            while (i < endLimit) {
                if (text[i] === '\\') { i += 2; continue; }
                const ch = text[i];
                i++;
                if (ch === q) break;
            }
            continue;
        }
        if (c === '{') depth++;
        else if (c === '}') {
            depth--;
            if (depth === 0) return i;
        }
        i++;
    }
    return Math.max(openIdx, endLimit - 1);
}

// ---------------------------------------------------------------------------
// 第 5 项：硬编码中文扫描
// ---------------------------------------------------------------------------

const cjkFindings = [];

/** 创建单文件扫描状态（含 i18n-ignore 豁免行集合与去重） */
function createFindingState(file, raw) {
    const ignoreLines = new Set();
    raw.split('\n').forEach((lineText, idx) => {
        if (lineText.includes('i18n-ignore')) ignoreLines.add(idx + 1);
    });
    const seen = new Set();
    return {
        add(line, kind, text) {
            if (!CJK_RE.test(text)) return;
            const snippet = text.replace(/\s+/g, ' ').trim().slice(0, 80);
            if (!snippet) return;
            if (ignoreLines.has(line)) return;
            const dedupeKey = `${line}|${kind}|${snippet}`;
            if (seen.has(dedupeKey)) return;
            seen.add(dedupeKey);
            cjkFindings.push({ file, line, kind, text: snippet });
        },
    };
}

/** 扫描 JS/TS 源码中的字符串字面量、模板字符串静态片段（跳过注释与 console.* 参数） */
function scanJsText(text, file, startLine, state) {
    let i = 0;
    let line = startLine;
    const n = text.length;

    while (i < n) {
        const c = text[i];
        if (c === '\n') { line++; i++; continue; }
        // 行注释
        if (c === '/' && text[i + 1] === '/') {
            while (i < n && text[i] !== '\n') i++;
            continue;
        }
        // 块注释
        if (c === '/' && text[i + 1] === '*') {
            i += 2;
            while (i < n && !(text[i] === '*' && text[i + 1] === '/')) {
                if (text[i] === '\n') line++;
                i++;
            }
            i += 2;
            continue;
        }
        // console.*(...)：跳过整个调用参数（不视为 UI 文案）
        if (c === 'c' && /^console\b/.test(text.slice(i, i + 8)) && (i === 0 || !/[\w$.]/.test(text[i - 1] || ''))) {
            const m = /^console\s*(?:\.[\w$]+\s*)+\(/.exec(text.slice(i));
            if (m) {
                const openIdx = i + m[0].length - 1;
                const closeIdx = skipBalancedParens(text, openIdx, n);
                line += countNewlines(text, i, closeIdx);
                i = closeIdx;
                continue;
            }
        }
        // 单/双引号字符串
        if (c === "'" || c === '"') {
            const quote = c;
            const stringLine = line;
            let j = i + 1;
            let content = '';
            while (j < n) {
                const ch = text[j];
                if (ch === '\\') {
                    content += ch + (text[j + 1] ?? '');
                    if (text[j + 1] === '\n') line++;
                    j += 2;
                    continue;
                }
                if (ch === quote) break;
                if (ch === '\n') line++;
                content += ch;
                j++;
            }
            state.add(stringLine, '字符串', content);
            i = j + 1;
            continue;
        }
        // 模板字符串（静态片段直接检查，${...} 内递归按 JS 扫描）
        if (c === '`') {
            let j = i + 1;
            let segment = '';
            let segLine = line;
            while (j < n) {
                const ch = text[j];
                if (ch === '\\') {
                    segment += ch + (text[j + 1] ?? '');
                    if (text[j + 1] === '\n') line++;
                    j += 2;
                    continue;
                }
                if (ch === '`') {
                    state.add(segLine, '模板字符串', segment);
                    j++;
                    break;
                }
                if (ch === '$' && text[j + 1] === '{') {
                    state.add(segLine, '模板字符串', segment);
                    const innerStart = j + 2;
                    const closeBrace = findMatchingBrace(text, j + 1, n);
                    const inner = text.slice(innerStart, closeBrace);
                    scanJsText(inner, file, line, state);
                    line += countNewlines(text, j, closeBrace + 1);
                    segment = '';
                    segLine = line;
                    j = closeBrace + 1;
                    continue;
                }
                if (ch === '\n') line++;
                segment += ch;
                j++;
            }
            i = j;
            continue;
        }
        // 正则字面量：跳过，避免把正则内容当成字符串
        if (c === '/' && isRegexStart(text, i)) {
            let j = i + 1;
            let inClass = false;
            while (j < n) {
                const ch = text[j];
                if (ch === '\\') { j += 2; continue; }
                if (ch === '\n') { line++; break; }
                if (ch === '[') inClass = true;
                else if (ch === ']') inClass = false;
                else if (ch === '/' && !inClass) { j++; break; }
                j++;
            }
            i = j;
            continue;
        }
        i++;
    }
}

/** 扫描 CSS 字符串（跳过注释） */
function scanCssText(text, file, startLine, state) {
    let i = 0;
    let line = startLine;
    const n = text.length;
    while (i < n) {
        const c = text[i];
        if (c === '\n') { line++; i++; continue; }
        if (c === '/' && text[i + 1] === '*') {
            i += 2;
            while (i < n && !(text[i] === '*' && text[i + 1] === '/')) {
                if (text[i] === '\n') line++;
                i++;
            }
            i += 2;
            continue;
        }
        if (c === "'" || c === '"') {
            const quote = c;
            const stringLine = line;
            let j = i + 1;
            let content = '';
            while (j < n) {
                const ch = text[j];
                if (ch === '\\') { content += ch + (text[j + 1] ?? ''); j += 2; continue; }
                if (ch === quote) break;
                if (ch === '\n') line++;
                content += ch;
                j++;
            }
            state.add(stringLine, 'CSS 字符串', content);
            i = j + 1;
            continue;
        }
        i++;
    }
}

const DYNAMIC_ATTR_PREFIXES = [':', 'v-', '@', '#', '['];

/** 处理 HTML/Vue 属性值：静态属性直接检查，动态绑定表达式按 JS 扫描 */
function handleAttributeValue(name, value, valueLine, file, state) {
    const dynamic = DYNAMIC_ATTR_PREFIXES.some((p) => name.startsWith(p)) || value.includes('{{');
    if (dynamic) {
        scanJsText(value, file, valueLine, state);
        return;
    }
    state.add(valueLine, `属性 ${name}`, value);
}

/** 扫描 Vue 模板 / HTML 片段：文本节点、静态属性、动态绑定与 {{ }} 插值 */
function scanHtmlText(text, file, startLine, state) {
    let i = 0;
    let line = startLine;
    const n = text.length;

    while (i < n) {
        const c = text[i];
        if (c === '\n') { line++; i++; continue; }
        // HTML 注释
        if (text.startsWith('<!--', i)) {
            const end = text.indexOf('-->', i + 4);
            const stop = end === -1 ? n : end + 3;
            line += countNewlines(text, i, stop);
            i = stop;
            continue;
        }
        // 标签
        if (c === '<' && /[A-Za-z/!]/.test(text[i + 1] || '')) {
            i++;
            if (text[i] === '/') {
                while (i < n && text[i] !== '>') {
                    if (text[i] === '\n') line++;
                    i++;
                }
                i++;
                continue;
            }
            while (i < n && /[\w:-]/.test(text[i])) i++;
            while (i < n) {
                const ch = text[i];
                if (ch === '\n') { line++; i++; continue; }
                if (ch === '>') { i++; break; }
                if (/\s/.test(ch) || ch === '/') { i++; continue; }
                const nameStart = i;
                while (i < n && !/[\s=/>]/.test(text[i])) {
                    if (text[i] === '\n') line++;
                    i++;
                }
                const name = text.slice(nameStart, i);
                while (i < n && /\s/.test(text[i])) {
                    if (text[i] === '\n') line++;
                    i++;
                }
                if (text[i] !== '=') continue;
                i++;
                while (i < n && /\s/.test(text[i])) {
                    if (text[i] === '\n') line++;
                    i++;
                }
                const quote = text[i];
                if (quote === '"' || quote === "'") {
                    i++;
                    const valueLine = line;
                    let value = '';
                    while (i < n) {
                        const vc = text[i];
                        if (vc === '\\') { value += vc + (text[i + 1] ?? ''); i += 2; continue; }
                        if (vc === quote) { i++; break; }
                        if (vc === '\n') line++;
                        value += vc;
                        i++;
                    }
                    handleAttributeValue(name, value, valueLine, file, state);
                } else {
                    const valueLine = line;
                    let value = '';
                    while (i < n && !/[\s>]/.test(text[i])) {
                        if (text[i] === '\n') line++;
                        value += text[i];
                        i++;
                    }
                    handleAttributeValue(name, value, valueLine, file, state);
                }
            }
            continue;
        }
        // {{ ... }} 插值表达式
        if (c === '{' && text[i + 1] === '{') {
            const end = text.indexOf('}}', i + 2);
            const stop = end === -1 ? n : end;
            const inner = text.slice(i + 2, stop);
            scanJsText(inner, file, line, state);
            const skipTo = end === -1 ? n : end + 2;
            line += countNewlines(text, i, skipTo);
            i = skipTo;
            continue;
        }
        // 文本节点：逐行检查
        let j = i;
        while (j < n && text[j] !== '<' && !(text[j] === '{' && text[j + 1] === '{')) j++;
        let segStart = i;
        let segLine = line;
        for (let k = i; k < j; k++) {
            if (text[k] === '\n') {
                state.add(segLine, '模板文本', text.slice(segStart, k));
                segLine++;
                segStart = k + 1;
            }
        }
        state.add(segLine, '模板文本', text.slice(segStart, j));
        line += countNewlines(text, i, j);
        i = j;
    }
}

/** 扫描 .vue 文件：script / style / 根 template 分别扫描（块外非渲染内容忽略） */
function scanVueFile(file, raw) {
    const state = createFindingState(file, raw);
    const scriptRe = /<script[^>]*>([\s\S]*?)<\/script>/g;
    let m;
    while ((m = scriptRe.exec(raw))) {
        const contentStart = m.index + m[0].indexOf('>') + 1;
        scanJsText(m[1], file, lineNumberAt(raw, contentStart), state);
    }
    const styleRe = /<style[^>]*>([\s\S]*?)<\/style>/g;
    while ((m = styleRe.exec(raw))) {
        const contentStart = m.index + m[0].indexOf('>') + 1;
        scanCssText(m[1], file, lineNumberAt(raw, contentStart), state);
    }
    // 根 <template> 块（支持内部嵌套 <template #slot>：闭合标签取行首最后一个 </template>）
    const tplOpen = /^<template[^>]*>/m.exec(raw);
    const closeRe = /^<\/template>\s*$/gm;
    let lastClose = null;
    while ((m = closeRe.exec(raw))) lastClose = m;
    if (tplOpen && lastClose && lastClose.index > tplOpen.index) {
        const innerStart = tplOpen.index + tplOpen[0].length;
        scanHtmlText(raw.slice(innerStart, lastClose.index), file, lineNumberAt(raw, innerStart), state);
    }
}

/** 扫描 .html 文件（如 index.html）：script/style 单独处理，其余按模板扫描 */
function scanHtmlFile(file, raw) {
    const state = createFindingState(file, raw);
    let html = raw;
    const blankRange = (start, end) => {
        html = html.slice(0, start) + raw.slice(start, end).replace(/[^\n]/g, ' ') + html.slice(end);
    };
    const scriptRe = /<script[^>]*>([\s\S]*?)<\/script>/g;
    let m;
    while ((m = scriptRe.exec(raw))) {
        const contentStart = m.index + m[0].indexOf('>') + 1;
        scanJsText(m[1], file, lineNumberAt(raw, contentStart), state);
        blankRange(contentStart, contentStart + m[1].length);
    }
    const styleRe = /<style[^>]*>([\s\S]*?)<\/style>/g;
    while ((m = styleRe.exec(raw))) {
        const contentStart = m.index + m[0].indexOf('>') + 1;
        scanCssText(m[1], file, lineNumberAt(raw, contentStart), state);
        blankRange(contentStart, contentStart + m[1].length);
    }
    scanHtmlText(html, file, 1, state);
}

// ---------------------------------------------------------------------------
// 第 4 项：静态 t() 调用 key 校验
// ---------------------------------------------------------------------------

/**
 * 将 JS 文本区间中的注释与 console.* 参数替换为空白（保留字符串内容与换行），
 * 供静态调用扫描使用。
 */
function stripJsNoise(text, start = 0, end = text.length) {
    const out = text.slice(start, end).split('');
    const blank = (from, to) => {
        for (let k = from; k < to; k++) {
            if (text[k] !== '\n') out[k - start] = ' ';
        }
    };
    let i = start;
    while (i < end) {
        const c = text[i];
        if (c === '\n' || c === ' ' || c === '\t' || c === '\r') { i++; continue; }
        if (c === '/' && text[i + 1] === '/') {
            let j = i;
            while (j < end && text[j] !== '\n') j++;
            blank(i, j);
            i = j;
            continue;
        }
        if (c === '/' && text[i + 1] === '*') {
            let j = i + 2;
            while (j < end && !(text[j] === '*' && text[j + 1] === '/')) j++;
            j = Math.min(end, j + 2);
            blank(i, j);
            i = j;
            continue;
        }
        if (c === "'" || c === '"' || c === '`') {
            const q = c;
            let j = i + 1;
            while (j < end) {
                if (text[j] === '\\') { j += 2; continue; }
                if (text[j] === q) { j++; break; }
                j++;
            }
            i = Math.min(j, end);
            continue;
        }
        if (c === '/' && isRegexStart(text, i)) {
            let j = i + 1;
            let inClass = false;
            while (j < end) {
                const ch = text[j];
                if (ch === '\\') { j += 2; continue; }
                if (ch === '[') inClass = true;
                else if (ch === ']') inClass = false;
                else if (ch === '/' && !inClass) { j++; break; }
                else if (ch === '\n') break;
                j++;
            }
            i = j;
            continue;
        }
        if (c === 'c' && /^console\b/.test(text.slice(i, i + 8)) && (i === start || !/[\w$.]/.test(text[i - 1] || ''))) {
            const m = /^console\s*(?:\.[\w$]+\s*)+\(/.exec(text.slice(i, end));
            if (m) {
                const closeIdx = skipBalancedParens(text, i + m[0].length - 1, end);
                blank(i, closeIdx);
                i = closeIdx;
                continue;
            }
        }
        i++;
    }
    return out.join('');
}

/** 生成用于静态 t() 调用扫描的 .vue 文本（仅保留模板与 script，脚本内注释/console 置空） */
function buildVueCallScanText(raw) {
    const chars = raw.split('');
    const blankRange = (start, end, replacement) => {
        const src = replacement ?? raw.slice(start, end).replace(/[^\n]/g, ' ');
        for (let k = 0; k < src.length; k++) chars[start + k] = src[k];
    };
    const commentRe = /<!--[\s\S]*?-->/g;
    let m;
    while ((m = commentRe.exec(raw))) {
        blankRange(m.index, m.index + m[0].length);
    }
    const scriptRe = /<script[^>]*>([\s\S]*?)<\/script>/g;
    while ((m = scriptRe.exec(raw))) {
        const start = m.index + m[0].indexOf('>') + 1;
        const end = start + m[1].length;
        blankRange(start, end, stripJsNoise(raw, start, end));
    }
    return chars.join('');
}

/** 扫描静态调用 t('...') / $t('...') / i18n.global.t('...')，校验 key 已定义 */
function checkStaticCalls(file, cleanText, definedKeys, stats) {
    const callHeadRe = /i18n\.global\.t\s*\(|\$t\s*\(|(?<![\w$.])t\s*\(/g;
    let m;
    while ((m = callHeadRe.exec(cleanText))) {
        const openParen = m.index + m[0].length - 1;
        let j = openParen + 1;
        while (j < cleanText.length && /\s/.test(cleanText[j])) j++;
        const quote = cleanText[j];
        if (quote !== "'" && quote !== '"' && quote !== '`') continue; // 动态 key（变量等）

        const argLine = lineNumberAt(cleanText, j);
        let k = j + 1;
        let literal = '';
        while (k < cleanText.length) {
            const ch = cleanText[k];
            if (ch === '\\') {
                literal += ch + (cleanText[k + 1] ?? '');
                k += 2;
                continue;
            }
            if (ch === quote) break;
            literal += ch;
            k++;
        }
        if (k >= cleanText.length) continue;
        let n = k + 1;
        while (n < cleanText.length && /\s/.test(cleanText[n])) n++;
        // 仅校验完整静态字面量参数：后面必须紧跟 ')'（排除 'a.' + x、函数调用等动态拼接）
        if (cleanText[n] !== ')') continue;
        if (quote === '`' && literal.includes('${')) continue;

        stats.calls++;
        const key = literal.replace(/\\(['"`\\])/g, '$1');
        if (!definedKeys.has(key)) {
            fail(file, argLine, `静态 t() 调用了未定义的 i18n key：${JSON.stringify(key)}`);
        }
    }
}

// ---------------------------------------------------------------------------
// 第 1~3 项：字典一致性检查
// ---------------------------------------------------------------------------

/** 提取词条值中的占位符（{name} 与 %s / %d / %1$s 等）并排序 */
function placeholdersOf(value) {
    if (typeof value !== 'string') return [];
    const list = [];
    for (const match of value.matchAll(/\{[A-Za-z0-9_]+\}/g)) list.push(match[0]);
    for (const match of value.matchAll(/%(\d+\$)?[sd]/g)) list.push(match[0]);
    return list.sort();
}

function checkDictionary(zh, en) {
    // 1. 叶子 key 对称
    for (const [key, info] of zh.leaves) {
        if (!en.leaves.has(key)) {
            fail(LANGUAGE_REL, info.line, `key "${key}" 在 zh-CN 存在（第 ${info.line} 行），但 en-US 缺失`);
        }
    }
    for (const [key, info] of en.leaves) {
        if (!zh.leaves.has(key)) {
            fail(LANGUAGE_REL, info.line, `key "${key}" 在 en-US 存在（第 ${info.line} 行），但 zh-CN 缺失`);
        }
    }

    // 2. en-US 不得含中文字符或全角标点
    for (const [key, info] of en.leaves) {
        const value = String(info.value ?? '');
        if (CJK_RE.test(value)) {
            fail(LANGUAGE_REL, info.line, `en-US.${key} 含中文字符：${JSON.stringify(value)}`);
        }
        if (FULLWIDTH_PUNCT_RE.test(value)) {
            fail(LANGUAGE_REL, info.line, `en-US.${key} 含全角标点：${JSON.stringify(value)}`);
        }
    }

    // 3. 同一 key 的占位符集合（名称与数量）完全一致
    for (const [key, zhInfo] of zh.leaves) {
        const enInfo = en.leaves.get(key);
        if (!enInfo) continue;
        const zhPh = placeholdersOf(zhInfo.value);
        const enPh = placeholdersOf(enInfo.value);
        if (JSON.stringify(zhPh) !== JSON.stringify(enPh)) {
            fail(
                LANGUAGE_REL,
                enInfo.line,
                `占位符不一致：${key} zh-CN=${JSON.stringify(zhPh)}（第 ${zhInfo.line} 行） vs en-US=${JSON.stringify(enPh)}`,
            );
        }
    }
}

// ---------------------------------------------------------------------------
// 入口
// ---------------------------------------------------------------------------

function main() {
    if (!fs.existsSync(LANGUAGE_FILE)) {
        fail(LANGUAGE_REL, 1, '找不到 i18n 语言字典文件');
    } else {
        const langRaw = fs.readFileSync(LANGUAGE_FILE, 'utf8');
        const tokens = tokenizeLanguageSource(langRaw);
        const zh = parseLocaleMessages(tokens, 'zh-CN');
        const en = parseLocaleMessages(tokens, 'en-US');
        if (!zh || !en) {
            fail(LANGUAGE_REL, 1, '无法解析 language.ts 中的 zh-CN / en-US 词条对象');
        } else {
            checkDictionary(zh, en);

            // 4. 静态 t() / $t() / i18n.global.t() 引用校验
            const definedKeys = new Set([...zh.leaves.keys(), ...en.leaves.keys()]);
            const stats = { calls: 0 };
            const sourceFiles = collectFiles(SRC_ROOT, ['.vue', '.ts']);
            let scannedFiles = 0;
            for (const file of sourceFiles) {
                if (path.resolve(file) === LANGUAGE_FILE) continue;
                const rel = relPath(file);
                const raw = fs.readFileSync(file, 'utf8');
                scannedFiles++;
                if (file.endsWith('.vue')) {
                    scanVueFile(rel, raw);
                    checkStaticCalls(rel, buildVueCallScanText(raw), definedKeys, stats);
                } else {
                    scanJsText(raw, rel, 1, createFindingState(rel, raw));
                    checkStaticCalls(rel, stripJsNoise(raw), definedKeys, stats);
                }
            }

            // 5. index.html 硬编码中文
            if (fs.existsSync(INDEX_HTML)) {
                scanHtmlFile(INDEX_REL, fs.readFileSync(INDEX_HTML, 'utf8'));
            } else {
                fail(INDEX_REL, 1, '找不到 web/index.html');
            }

            for (const finding of cjkFindings) {
                fail(
                    finding.file,
                    finding.line,
                    `发现硬编码中文（${finding.kind}）：${JSON.stringify(finding.text)}（请改用 t('...')，或在豁免行标注 // i18n-ignore / <!-- i18n-ignore -->）`,
                );
            }

            if (failures.length === 0) {
                console.log(`[i18n] OK — 字典：zh-CN ${zh.leaves.size} keys / en-US ${en.leaves.size} keys（key 对称、en-US 无中文/全角标点、占位符一致）`);
                console.log(`[i18n] OK — 扫描 ${scannedFiles} 个 .vue/.ts 文件与 ${INDEX_REL}：${stats.calls} 处静态 t() 引用均已定义，无残留硬编码中文`);
            }
        }
    }

    if (failures.length > 0) {
        console.error(`\n[i18n] 检查失败，共 ${failures.length} 个问题：`);
        for (const item of failures) console.error(item);
        console.error('\n[i18n] 门禁项：1) zh/en key 对称 2) en-US 无中文/全角标点 3) 占位符一致 4) 静态 t() key 已定义 5) 无硬编码中文');
        process.exit(1);
    }
}

main();
