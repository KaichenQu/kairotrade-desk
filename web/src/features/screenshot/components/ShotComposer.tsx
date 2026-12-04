import { useRef } from "react";
import { ArrowUp, Check, FileText, ImagePlus, Square, Trash2 } from "lucide-react";
import { ui } from "../../../i18n";
import { Button } from "../../../components/ui/button";
import Segmented from "../../../components/ui/Segmented";
import StateLine from "../../../components/ui/StateLine";
import type { ImageInput } from "../hooks/useImageInput";
import DropZone from "./DropZone";

interface Props {
  t: (k: string) => string;
  inputMode: "image" | "data";
  setInputMode: (mode: "image" | "data") => void;
  image: ImageInput;
  ohlcText: string;
  setOhlcText: (value: string) => void;
  contextMsg: string;
  setContextMsg: (value: string) => void;
  inputError: string;
  setInputError: (message: string) => void;
  streaming: boolean;
  hasMessages: boolean;
  signedOut: boolean;
  modelLabel: string;
  onSend: () => void;
  onStop: () => void;
  onClear: () => void;
}

export default function ShotComposer({
  t, inputMode, setInputMode, image, ohlcText, setOhlcText, contextMsg, setContextMsg, inputError, setInputError,
  streaming, hasMessages, signedOut, modelLabel, onSend, onStop, onClear,
}: Props) {
  const { pendingImage, readingImage, processImageFile } = image;
  const fileInputRef = useRef<HTMLInputElement>(null);
  function handleKeyDown(event: React.KeyboardEvent) {
    if ((event.metaKey || event.ctrlKey) && event.key === "Enter") {
      event.preventDefault();
      onSend();
    }
  }
  const dropZone = inputMode === "image" && (
    <DropZone image={image} hasMessages={hasMessages} streaming={streaming} onFile={processImageFile} onPick={() => fileInputRef.current?.click()} />
  );
  return (
    <>
    {/* Before the first question the drop zone is the page; after it, a compact row inside the docked input. */}
    {!hasMessages && dropZone}
    <form
      className="shot-composer"
      onSubmit={(event) => {
        event.preventDefault();
        onSend();
      }}
    >
      {/* A check replaces the icon once that input holds content. */}
      <div className="shot-input-tabs">
        <Segmented
          label={ui("输入内容", "Input content")}
          items={[
            { value: "image", label: ui("截图", "Image"), icon: pendingImage ? <Check size={15} /> : <ImagePlus size={15} /> },
            { value: "data", label: ui("价格数据", "Price data"), icon: ohlcText ? <Check size={15} /> : <FileText size={15} /> },
          ]}
          value={inputMode}
          onChange={value => setInputMode(value as "image" | "data")}
        />
      </div>
      {hasMessages && dropZone}
      <input
        ref={fileInputRef}
        type="file"
        accept="image/png,image/jpeg,image/webp,image/gif"
        hidden
        onChange={(event) => {
          if (event.target.files?.[0])
            processImageFile(event.target.files[0]);
          event.currentTarget.value = "";
        }}
      />
      {inputMode === "data" && (
        <label className="shot-data-field" htmlFor="shot-ohlc">
          <span className="ui-visually-hidden">{ui("OHLC / 价格数据", "OHLC / price data")}</span>
          <textarea
            id="shot-ohlc"
            className="ohlc-textarea"
            placeholder={t("ohlcPlaceholder")}
            value={ohlcText}
            onChange={(event) => {
              setOhlcText(event.target.value);
              setInputError("");
            }}
            onKeyDown={handleKeyDown}
            disabled={streaming}
            maxLength={30000}
          />
        </label>
      )}
      <label className="shot-question" htmlFor="shot-question">
        <span className="ui-visually-hidden">{ui("研究问题", "Question")}</span>
        <textarea
          id="shot-question"
          className="context-textarea"
          placeholder={ui(
            hasMessages ? "继续追问…" : "想分析哪些信号？",
            hasMessages ? "Follow up…" : "What would you like to analyze?",
          )}
          value={contextMsg}
          onChange={(event) => {
            setContextMsg(event.target.value);
            setInputError("");
          }}
          onKeyDown={handleKeyDown}
          disabled={streaming}
          maxLength={2000}
        />
      </label>
      {inputError && <StateLine kind="error">{inputError}</StateLine>}
      <div className="shot-composer-footer">
        <span className="shot-model">{modelLabel}</span>
        <div>
          {hasMessages && (
            <Button type="button" variant="ghost" size="sm" className="shot-clear" onClick={onClear} disabled={streaming}
              aria-label={t("clearBtn")} title={t("clearBtn")}>
              <Trash2 size={16} aria-hidden="true" />
            </Button>
          )}
          {streaming && (
            <Button
              type="button"
              variant="outline"
              onClick={(event) => {
                event.preventDefault();
                onStop();
              }}
            >
              <Square size={12} />
              {ui("停止", "Stop")}
            </Button>
          )}
          <Button
            className="send-btn"
            type="submit"
            aria-busy={streaming || undefined}
            disabled={
              readingImage ||
              (!pendingImage && !ohlcText.trim() && !contextMsg.trim())
            }
          >
            {!streaming && <ArrowUp size={17} />}
            {streaming
              ? t("analyzing")
              : signedOut
                ? ui("登录后分析", "Sign in to analyse")
                : ui(
                    hasMessages ? "发送" : "开始分析",
                    hasMessages ? "Send" : "Analyze",
                  )}
          </Button>
        </div>
      </div>
    </form>
    </>
  );
}
