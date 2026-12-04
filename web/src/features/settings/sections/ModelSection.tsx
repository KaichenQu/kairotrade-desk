import { Activity, Eye, EyeOff } from "lucide-react";
import { Select, SelectOption } from "../../../components/ui/Select";
import { Button } from "../../../components/ui/button";
import { Segmented } from "../../../components/ui/Segmented";
import LocalSubscriptionSettings from "../../../components/LocalSubscriptionSettings";
import RedeemCode from "../../../components/RedeemCode";
import { providerLabel, setResearchProvider, type ResearchProvider } from "../../../lib/localModel";
import type { ByokForm } from "../hooks/useByokForm";
import { PRESET_URLS } from "../modelPresets";

export default function ModelSection({ form, text, researchProvider, authenticated, modelLocked, onRedeemPending }: {
  form: ByokForm;
  text: (zh: string, en: string) => string;
  researchProvider: ResearchProvider;
  authenticated: boolean;
  modelLocked: boolean;
  onRedeemPending?: (pending: boolean) => void;
}) {
  const {
    existing, preset, baseUrl, setBaseUrl, apiKey, setApiKey, model, setModel, showKey, setShowKey,
    testState, testModel, testMsg, changed, handlePresetChange, handleTest, handleSave, handleReset,
  } = form;
  const standardKey = preset === 'qwen-cn' || preset === 'qwen-intl';
  return (
    <section
      className="settings-section settings-model-section"
      aria-label={text("交易台模型设置", "Desk model settings")}
    >
      <div className="settings-row">
        <span className="settings-row-label" aria-hidden="true">{text('模型额度', 'Model quota')}</span>
        <Segmented
          label={text('模型额度', 'Model quota')}
          items={[{ value: 'server', label: text('网站额度', 'Site quota') }, { value: 'byok', label: providerLabel('byok') }]}
          value={researchProvider}
          onChange={(value) => setResearchProvider(value as ResearchProvider)}
        />
      </div>
      {researchProvider === "byok" &&
        !(existing.baseUrl && existing.apiKey && existing.model) && (
          <p className="settings-model-notice" data-tone="warn" role="status">
            {text(
              "已选择自带 API，但还没有保存完整配置，请求会失败。请填写并保存，或切回网站额度。",
              "Your API is selected but no complete configuration is saved, so requests will fail. Fill in and save the form, or switch back to site quota.",
            )}
          </p>
        )}
      {authenticated && <div className="settings-row settings-redeem"><RedeemCode onPendingChange={onRedeemPending} /></div>}
      <LocalSubscriptionSettings text={text} />
      {modelLocked && (
        <p className="settings-model-notice" role="status">
          {text(
            "登录后可保存自带 API。",
            "Sign in to save your own API.",
          )}
        </p>
      )}
      <fieldset className="settings-model-form" disabled={modelLocked}>
      <div className="settings-model-summary">
        <h3>{text("自带 API", "Your API")}</h3>
      </div>
      <div className="settings-row settings-field">
        <label htmlFor="settings-provider">
          {text("服务商预设", "Provider preset")}
        </label>
        <Select
          id="settings-provider"
          className="settings-select settings-model-provider"
          value={preset}
          onValueChange={handlePresetChange}
        >
          <SelectOption value="default">{text("默认 API", "Default API")}</SelectOption>
          <SelectOption value="standard">{text("标准 API", "Standard API")}</SelectOption>
          <SelectOption value="openrouter">{text("模型路由 API", "Model routing API")}</SelectOption>
          <SelectOption value="moonshot">{text("长上下文 API", "Long-context API")}</SelectOption>
          <SelectOption value="qwen-cn">{text('中国区 API', 'China API')}</SelectOption>
          <SelectOption value="qwen-intl">{text('国际区 API', 'International API')}</SelectOption>
          <SelectOption value="custom">{text("自定义", "Custom")}</SelectOption>
        </Select>
      </div>
      <div className="settings-row settings-field">
        <label htmlFor="settings-base-url">
          {text("服务地址", "Base URL")}
        </label>
        <input
          id="settings-base-url"
          className="settings-input"
          value={baseUrl}
          onChange={(event) => {
            setBaseUrl(event.target.value);
            changed();
          }}
          placeholder={PRESET_URLS.default}
          spellCheck={false}
          autoComplete="off"
          maxLength={2048}
        />
      </div>
      <div className="settings-row settings-field">
        <label htmlFor="settings-model-name">
          {text("模型名称", "Model name")}
        </label>
        <input
          id="settings-model-name"
          className="settings-input settings-mono"
          value={model}
          onChange={(event) => {
            setModel(event.target.value);
            changed();
          }}
          placeholder="model-name"
          spellCheck={false}
          autoComplete="off"
          maxLength={200}
        />
      </div>
      <div className="settings-row settings-field">
        <label htmlFor="settings-api-key">
          {standardKey ? text("通用 API 密钥", "Standard API key") : text("API 密钥", "API key")}
        </label>
        <div className="settings-key-row">
          <input
            id="settings-api-key"
            className="settings-input settings-mono"
            type={showKey ? "text" : "password"}
            value={apiKey}
            onChange={(event) => {
              setApiKey(event.target.value);
              changed();
            }}
            placeholder="sk-…"
            spellCheck={false}
            autoComplete="off"
            maxLength={4096}
          />
          <Button
            type="button"
            variant="outline"
            size="icon"
            onClick={() => setShowKey((value) => !value)}
            aria-label={
              showKey
                ? text("隐藏密钥", "Hide key")
                : text("显示密钥", "Show key")
            }
          >
            {showKey ? <EyeOff size={17} aria-hidden="true" /> : <Eye size={17} aria-hidden="true" />}
          </Button>
        </div>
      </div>
      {testState !== "idle" && (
        <p
          className={`settings-test-result ${testState}`}
          role={testState === "err" ? "alert" : "status"}
        >
          {testState === "testing"
            ? text("正在测试连接…", "Testing connection…")
            : testState === "ok"
              ? <>{text("连接成功", "Connected")} <span className="settings-mono">{testModel}</span></>
              : testMsg}
        </p>
      )}
      <div className="settings-footer">
        <Button type="button" variant="ghost" onClick={handleReset}>
          {text("恢复默认", "Restore defaults")}
        </Button>
        <div className="settings-footer-actions">
          <Button
            type="button"
            variant="outline"
            onClick={() => void handleTest()}
            aria-busy={testState === "testing" || undefined}
          >
            <Activity size={14} aria-hidden="true" />
            {text("测试连接", "Test connection")}
          </Button>
          <Button type="button" onClick={handleSave}>
            {text("保存", "Save")}
          </Button>
        </div>
      </div>
      </fieldset>
    </section>
  );
}
