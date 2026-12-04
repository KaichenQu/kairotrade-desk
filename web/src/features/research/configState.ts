import { loadLlmSettings } from '../../lib/api';
import type { ResearchCapabilities } from '../../lib/research';
import type { ResearchProvider } from '../../lib/localModel';
import { ui } from '../../i18n';

interface Input {
  canResearch: boolean;
  researchProvider: ResearchProvider;
  checking: boolean;
  capabilityError: string;
  capabilities: ResearchCapabilities | null;
}

// What the send button can do with the chosen connection, and the line explaining it.
export function researchConfigState({ canResearch, researchProvider, checking, capabilityError, capabilities }: Input) {
  const byokMissing = researchProvider === 'byok' && !(({ baseUrl, apiKey, model }) => baseUrl && apiKey && model)(loadLlmSettings());
  const configurationLabel = !canResearch
    ? ui('登录后开始研究', 'Sign in to research')
    : researchProvider === 'byok'
    ? byokMissing ? ui('自带 API 配置不完整，暂时无法发送', 'Your API settings are incomplete. Sending is unavailable.') : ui('自带 API · 自有额度', 'Your API · Your quota')
    : researchProvider === 'local-browser'
    ? ui('本机订阅', 'Local plan')
    : researchProvider === 'local-client'
    ? ui('本机订阅', 'Local plan')
    : researchProvider === 'kairo-high'
    ? 'kairo-high'
    : checking
    ? ui('模型配置检查中', 'Checking model configuration')
    : capabilityError
      ? ui('配置状态未知', 'Configuration unknown')
      : capabilities?.configured
        ? `kairo-low ${ui('已配置', 'configured')}`
        : ui('模型待配置，暂时无法发送', 'Model not configured. Sending is unavailable.');
  const sendBlocked = byokMissing || (researchProvider === 'server' && !!capabilities && !capabilities.configured);
  return { byokMissing, configurationLabel, sendBlocked };
}
