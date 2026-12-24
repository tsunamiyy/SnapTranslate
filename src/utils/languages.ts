import type { Locale } from "../i18n";

export interface LangOption {
  code: string;
  zh: string;
  en: string;
}

export const SOURCE_LANGS: LangOption[] = [
  { code: "auto", zh: "自动检测", en: "Auto Detect" },
  { code: "en", zh: "英语 (EN)", en: "English" },
  { code: "zh-CN", zh: "简体中文", en: "Chinese (Simplified)" },
  { code: "zh-TW", zh: "繁体中文", en: "Chinese (Traditional)" },
  { code: "ja", zh: "日语 (JA)", en: "Japanese" },
  { code: "ko", zh: "韩语 (KO)", en: "Korean" },
  { code: "fr", zh: "法语 (FR)", en: "French" },
  { code: "de", zh: "德语 (DE)", en: "German" },
  { code: "es", zh: "西班牙语 (ES)", en: "Spanish" },
  { code: "ru", zh: "俄语 (RU)", en: "Russian" },
];

export const TARGET_LANGS: LangOption[] = [
  { code: "smart", zh: "智能互译 (中 ↔ 英)", en: "Smart (ZH ↔ EN)" },
  { code: "zh-CN", zh: "简体中文", en: "Chinese (Simplified)" },
  { code: "en", zh: "英语 (EN)", en: "English" },
  { code: "zh-TW", zh: "繁体中文", en: "Chinese (Traditional)" },
  { code: "ja", zh: "日语 (JA)", en: "Japanese" },
  { code: "ko", zh: "韩语 (KO)", en: "Korean" },
  { code: "fr", zh: "法语 (FR)", en: "French" },
  { code: "de", zh: "德语 (DE)", en: "German" },
  { code: "es", zh: "西班牙语 (ES)", en: "Spanish" },
  { code: "ru", zh: "俄语 (RU)", en: "Russian" },
];

export function optionLabel(opt: LangOption, locale: Locale): string {
  return locale === "en-US" ? opt.en : opt.zh;
}

export function langLabel(code: string, locale: Locale = "zh-CN"): string {
  const normalized = code === "zh-Hans" ? "zh-CN" : code === "zh-Hant" ? "zh-TW" : code;
  const found =
    TARGET_LANGS.find((l) => l.code === normalized) ??
    SOURCE_LANGS.find((l) => l.code === normalized);
  if (found) return optionLabel(found, locale);
  return code || (locale === "en-US" ? "Auto" : "自动");
}
