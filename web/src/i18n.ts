import { createI18n } from 'vue-i18n';
import language from './language';

/**
 * 全局唯一 vue-i18n 实例：
 *  - 组件内通过 useI18n() 使用；
 *  - 组件外（API 模块 / 工具函数）通过 i18n.global.t() 使用同一份语言状态。
 */
export const i18n = createI18n(language);

export default i18n;
