export interface CookiePushKeyStatus {
    configured: boolean;
    key: string;
    file: string;
}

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
    return parseJSON(res, '获取 Cookie 文件状态失败');
};

/** 检查 Cookie 格式内容与登录有效性（风控暂停时不发起 B 站请求，返回 suspended=true） */
export const getCookieStatus = async (): Promise<CookieValidationResult> => {
    const res = await fetch('/api/cookie/status', { headers: { Accept: 'application/json' } });
    return parseJSON(res, '检查 Cookie 状态失败');
};

/** 手动上传 Netscape 格式 Cookie 文件 */
export const uploadCookieFile = async (file: File): Promise<CookieUploadResult> => {
    const form = new FormData();
    form.append('file', file);
    const res = await fetch('/api/cookie/upload', { method: 'POST', body: form });
    return parseJSON(res, '上传 Cookie 失败');
};

/** 查询 Cookie 自动推送密钥（未配置时返回 configured=false） */
export const getCookiePushKeyStatus = async (): Promise<CookiePushKeyStatus> => {
    const res = await fetch('/api/settings/cookie-push-key', { headers: { Accept: 'application/json' } });
    return parseJSON(res, '获取推送密钥状态失败');
};
