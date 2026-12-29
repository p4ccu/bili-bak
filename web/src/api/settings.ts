import { i18n } from '@/i18n';

export const getSettings = () => {
    return fetch('/api/settings').then((res) => res.json());
};

/** 定时任务注册表元数据（任务名/中文说明/默认频率/当前配置） */
export const getScheduledTasks = () => {
    return fetch('/api/system/scheduled-tasks').then((res) => res.json());
};

export const saveSettings = async (settings: any) => {
    const res = await fetch('/api/settings', {
        method: 'POST',
        headers: {
            // 必须声明 JSON 类型，否则 Laravel 端无法解析请求体（会导致校验字段全部缺失）
            'Content-Type': 'application/json',
        },
        body: JSON.stringify(settings),
    })
    if (!res.ok) {
        const data = await res.json();
        console.error(data);
        // 422 校验错误：把字段级错误明细挂到 Error 上，便于界面展示可读信息
        const err: any = new Error(data.message ?? i18n.global.t('settings.settingsSaveFailed'));
        err.errors = data.errors;
        throw err;
    }
    return await res.json();
};

export const testTelegramConnection = (botToken: string, chatId: string, botUrl?: string) => {
    return fetch('/api/settings/test-telegram', {
        method: 'POST',
        headers: {
            'Content-Type': 'application/json',
        },
        body: JSON.stringify({
            telegram_bot_token: botToken,
            telegram_chat_id: chatId,
            telegram_bot_api_url: botUrl,
        }),
    }).then((res) => res.json());
};

/** 邮件推送测试发送（第22项）：使用已保存的 SMTP 配置发送测试邮件 */
export const testMailConnection = () => {
    return fetch('/api/settings/test-mail', {
        method: 'POST',
        headers: {
            'Content-Type': 'application/json',
        },
        body: JSON.stringify({}),
    }).then((res) => res.json());
};

/** 安全设置状态：设置页据此显示"安全"分组（密码登录/SSO 未开启则整组隐藏） */
export const getSecurityStatus = () => {
    return fetch('/api/settings/security/status').then((res) => res.json());
};

/** 修改密码登录密码（需当前密码；功能未开启时后端 404） */
export const changePasswordLogin = async (currentPassword: string, newPassword: string) => {
    const res = await fetch('/api/settings/password-login', {
        method: 'POST',
        headers: {
            'Content-Type': 'application/json',
        },
        body: JSON.stringify({
            current_password: currentPassword,
            new_password: newPassword,
            new_password_confirmation: newPassword,
        }),
    });
    const data = await res.json();
    if (!res.ok) {
        const err: any = new Error(data.message ?? i18n.global.t('settings.security.changeFailed'));
        err.errors = data.errors;
        throw err;
    }
    return data;
};

/** 查看接口 API Key（Cookie 等自动化接口凭证，首次查看自动生成） */
export const getApiKey = () => {
    return fetch('/api/settings/api-key').then((res) => res.json());
};

/** 轮换接口 API Key（旧密钥立即失效） */
export const rotateApiKey = async () => {
    const res = await fetch('/api/settings/api-key/rotate', {
        method: 'POST',
        headers: {
            'Content-Type': 'application/json',
        },
        body: JSON.stringify({}),
    });
    const data = await res.json();
    if (!res.ok) {
        throw new Error(data.message ?? i18n.global.t('settings.security.apiKeyRotateFailed'));
    }
    return data;
};

/** Cookie 自动推送密钥状态（未配置时 configured=false） */
export const getCookiePushKey = () => {
    return fetch('/api/settings/cookie-push-key', { headers: { Accept: 'application/json' } }).then((res) => res.json());
};

/** 保存自定义 Cookie 推送密钥（至少 16 位，立即生效） */
export const saveCookiePushKey = async (key: string) => {
    const res = await fetch('/api/settings/cookie-push-key', {
        method: 'POST',
        headers: {
            'Content-Type': 'application/json',
            Accept: 'application/json',
        },
        body: JSON.stringify({ key }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
        const err: any = new Error(data.message ?? i18n.global.t('settings.cookieSync.keySaveFailed'));
        err.errors = data.errors;
        throw err;
    }
    return data;
};

/** 轮换生成随机 Cookie 推送密钥（旧密钥立即失效） */
export const rotateCookiePushKey = async () => {
    const res = await fetch('/api/settings/cookie-push-key', {
        method: 'POST',
        headers: {
            'Content-Type': 'application/json',
            Accept: 'application/json',
        },
        body: JSON.stringify({ rotate: true }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
        throw new Error(data.message ?? i18n.global.t('settings.cookieSync.keyRotateFailed'));
    }
    return data;
};
