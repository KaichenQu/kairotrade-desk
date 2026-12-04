const { expect } = require('@playwright/test');
const privateModelIdentity = /deepseek|grok|claude|anthropic|openai|chatgpt|gpt-|codex|gemini/i;

function expectPublicModelRequest(body, provider = 'server') {
  expect(JSON.stringify(body)).not.toMatch(privateModelIdentity);
  expect(body.provider).toBe(provider === 'server' ? undefined : provider);
  if (body.model !== undefined) expect(['kairo-low', 'kairo-high']).toContain(body.model);
}

module.exports = { expectPublicModelRequest };
