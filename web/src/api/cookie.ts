import { i18n } from '@/i18n';

/** Cookie 内容/格式与登录态校验结果（suspended=因 B 站风控暂停未能发起登录校验） */
export interface CookieValidationResult {
    logged: boolean;
    format_valid: boolean;
    cookie_count: number;
    has_sessdata: boolean;
    suspended: boolean;
    suspend_until?: string;
    reason?: string;
}

export interface CookieUploadResult {
    success: boolean;
    valid: boolean;
    format_valid: boolean;
    cookie_count: number;
    has_sessdata: boolean;
    suspended: boolean;
    suspend_until?: string;
    reason?: string;
}

async function parseJSON(res: Response, fallback: string): Promise<any> {
    let data: any = null;
    try {
        data = await res.json();
    } catch {
        data = null;
    }
    if (!res.ok) {
        const err: any = new Error(data?.message ?? `${fallback} (HTTP ${res.status})`);
        err.status = res.status;
        err.errors = data?.errors;
        throw err;
    }
    return data;
}

/** 查询 Cookie 文件是否存在 */
export const getCookieExist = async (): Promise<{ exist: boolean }> => {
    const res = await fetch('/api/cookie/exist', { headers: { Accept: 'application/json' } });
    return parseJSON(res, i18n.global.t('cookie.existFail'));
};

/** 检查 Cookie 格式内容与登录有效性（风控暂停时不发起 B 站请求，返回 suspended=true） */
export const getCookieStatus = async (): Promise<CookieValidationResult> => {
    const res = await fetch('/api/cookie/status', { headers: { Accept: 'application/json' } });
    return parseJSON(res, i18n.global.t('cookie.checkFailed'));
};

/** 手动上传 Netscape 格式 Cookie 文件 */
export const uploadCookieFile = async (file: File): Promise<CookieUploadResult> => {
    const form = new FormData();
    form.append('file', file);
    const res = await fetch('/api/cookie/upload', { method: 'POST', body: form });
    return parseJSON(res, i18n.global.t('cookie.uploadFailed'));
};
