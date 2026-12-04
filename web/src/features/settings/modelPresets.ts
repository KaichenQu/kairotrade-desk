export type Preset = "default" | "standard" | "openrouter" | "moonshot" | "qwen-cn" | "qwen-intl" | "custom";

export const PRESET_URLS: Record<Exclude<Preset, "custom">, string> = {
  default: "https://api.deepseek.com",
  standard: "https://api.openai.com/v1",
  openrouter: "https://openrouter.ai/api/v1",
  moonshot: "https://api.moonshot.cn/v1",
  'qwen-cn': 'https://dashscope.aliyuncs.com/compatible-mode/v1',
  'qwen-intl': 'https://dashscope-intl.aliyuncs.com/compatible-mode/v1',
};

export function presetForUrl(url: string): Preset {
  return (
    (Object.keys(PRESET_URLS) as Exclude<Preset, "custom">[]).find(
      (key) => PRESET_URLS[key] === url,
    ) || (url ? "custom" : "default")
  );
}
