import { useAccountAccess } from "../lib/accountAccess";
import { providerLabel, useResearchProvider } from "../lib/localModel";
import { useRef, useState, useEffect } from "react";
import { isCustomLlmActive } from "../lib/api";
import { useCredits } from "../contexts/CreditsContext";
import { ui } from "../i18n";
import PageHeader from "./ui/PageHeader";
import ShotMessages from "../features/screenshot/components/ShotMessages";
import ShotComposer from "../features/screenshot/components/ShotComposer";
import { useShotDraft } from "../features/screenshot/hooks/useShotDraft";
import { useImageInput } from "../features/screenshot/hooks/useImageInput";
import { useShotConversation } from "../features/screenshot/hooks/useShotConversation";

interface ScreenshotPaneProps {
  t: (k: string) => string;
  lang: string;
}

function ScreenshotPane({ t, lang }: ScreenshotPaneProps) {
  const { triggerOutOfCredits } = useCredits();
  const access = useAccountAccess();
  const signedOut = !access.authenticated && !access.preview;
  const provider = useResearchProvider();
  const modelLabel = provider === "byok" && isCustomLlmActive() ? ui("自定义模型", "Custom model")
    : providerLabel(provider);
  const [inputMode, setInputMode] = useState<"image" | "data">("image");
  const [inputError, setInputError] = useState("");
  const [streaming, setStreaming] = useState(false);
  const activeRequest = useRef<AbortController | null>(null);
  const imageReader = useRef<FileReader | null>(null);
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      activeRequest.current?.abort();
      imageReader.current?.abort();
    };
  }, []);
  const { ohlcText, setOhlcText, contextMsg, setContextMsg } = useShotDraft(access.authenticated);
  const image = useImageInput({ streaming, mounted, imageReader, setInputError, setInputMode });
  const { messages, hasMessages, messagesEndRef, sendMessage, toggleTranslate, clearConversation } = useShotConversation({
    t, lang, mounted, activeRequest, streaming, setStreaming, image,
    draft: { ohlcText, setOhlcText, contextMsg, setContextMsg }, setInputError, triggerOutOfCredits,
  });

  return (
    <section
      className={`shot-canvas${hasMessages ? " has-conversation" : " is-empty"}`}
      aria-labelledby="shot-title"
      onPaste={image.handlePaste}
    >
      <PageHeader hidden />
      <header className="shot-heading">
        <h2 id="shot-title">{ui("截图分析", "Screenshot analysis")}</h2>
      </header>
      {hasMessages && (
        <ShotMessages t={t} messages={messages} streaming={streaming} messagesEndRef={messagesEndRef} onToggleTranslate={(index) => void toggleTranslate(index)} />
      )}
      <ShotComposer
        t={t} inputMode={inputMode} setInputMode={setInputMode} image={image}
        ohlcText={ohlcText} setOhlcText={setOhlcText} contextMsg={contextMsg} setContextMsg={setContextMsg}
        inputError={inputError} setInputError={setInputError} streaming={streaming} hasMessages={hasMessages}
        signedOut={signedOut} modelLabel={modelLabel} onSend={() => void sendMessage()} onStop={() => activeRequest.current?.abort()}
        onClear={clearConversation}
      />
    </section>
  );
}
export default ScreenshotPane;
