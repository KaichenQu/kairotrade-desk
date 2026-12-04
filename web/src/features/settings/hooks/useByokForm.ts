import { useEffect, useRef, useState } from "react";
import { requireAccount } from "../../../lib/accountAccess";
import {
  loadLlmSettings,
  saveLlmSettings,
  testLlmConnection,
  type LlmSettings,
} from "../../../lib/api";
import { PRESET_URLS, presetForUrl, type Preset } from "../modelPresets";

export type TestState = "idle" | "testing" | "ok" | "err";
type Text = (zh: string, en: string) => string;

// The bring-your-own API form: the saved settings read once on open, the draft, and the connection test.
// A test answer that arrives after any edit (or after the modal closes) is dropped.
export function useByokForm(text: Text, onClose: () => void) {
  const [existing] = useState(loadLlmSettings);
  const [preset, setPreset] = useState<Preset>(presetForUrl(existing.baseUrl));
  const [baseUrl, setBaseUrl] = useState(existing.baseUrl);
  const [apiKey, setApiKey] = useState(existing.apiKey);
  const [model, setModel] = useState(existing.model);
  const [showKey, setShowKey] = useState(false);
  const [testState, setTestState] = useState<TestState>("idle");
  const [testModel, setTestModel] = useState("");
  const [testMsg, setTestMsg] = useState("");
  const testRequest = useRef(0);

  const dirty =
    baseUrl !== existing.baseUrl ||
    apiKey !== existing.apiKey ||
    model !== existing.model;
  useEffect(() => {
    return () => {
      testRequest.current++;
    };
  }, []);

  function changed() {
    testRequest.current++;
    setTestState("idle");
  }
  function handlePresetChange(value: string) {
    const next = value as Preset;
    setPreset(next);
    if (next !== "custom" && PRESET_URLS[next] !== baseUrl) {
      setBaseUrl(PRESET_URLS[next]);
      setApiKey("");
      setShowKey(false);
    }
    changed();
  }
  async function handleTest() {
    // The button stays enabled while busy (keeps focus), so a second press must not send the key again.
    if (testState === "testing" || !requireAccount(true)) return;
    const settings: LlmSettings = {
      baseUrl: baseUrl.trim(),
      apiKey: apiKey.trim(),
      model: model.trim(),
    };
    if (!settings.baseUrl || !settings.apiKey || !settings.model) {
      setTestState("err");
      setTestMsg(
        text(
          "请填写服务地址、API 密钥和模型名称。",
          "Enter a base URL, API key and model name.",
        ),
      );
      return;
    }
    const request = ++testRequest.current;
    setTestState("testing");
    try {
      const result = await testLlmConnection(settings);
      if (request !== testRequest.current) return;
      if (result.ok) {
        setTestModel(result.model || settings.model);
        setTestState("ok");
      } else {
        setTestMsg(
          result.error || text("连接测试失败。", "Connection test failed."),
        );
        setTestState("err");
      }
    } catch (error) {
      if (request === testRequest.current) {
        setTestMsg(
          error instanceof Error
            ? error.message
            : text("连接测试失败。", "Connection test failed."),
        );
        setTestState("err");
      }
    }
  }
  function handleSave() {
    if (!requireAccount(true)) return;
    const settings = {
      baseUrl: baseUrl.trim(),
      apiKey: apiKey.trim(),
      model: model.trim(),
    };
    if (
      [settings.baseUrl, settings.apiKey, settings.model].some(Boolean) &&
      ![settings.baseUrl, settings.apiKey, settings.model].every(Boolean)
    ) {
      setTestState("err");
      setTestMsg(
        text(
          "请填写完整配置，或点「恢复默认」。",
          "Complete all fields, or restore defaults.",
        ),
      );
      return;
    }
    saveLlmSettings(settings);
    onClose();
  }
  function handleReset() {
    changed();
    setBaseUrl("");
    setApiKey("");
    setModel("");
    setPreset("default");
    setShowKey(false);
  }

  return {
    existing, preset, baseUrl, setBaseUrl, apiKey, setApiKey, model, setModel, showKey, setShowKey,
    testState, testModel, testMsg, dirty, changed, handlePresetChange, handleTest, handleSave, handleReset,
  };
}

export type ByokForm = ReturnType<typeof useByokForm>;
