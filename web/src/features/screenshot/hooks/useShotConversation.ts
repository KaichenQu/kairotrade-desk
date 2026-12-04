import { useEffect, useRef, useState, type MutableRefObject } from "react";
import { requireAccount } from "../../../lib/accountAccess";
import { ApiError } from "../../../lib/apiOrigin";
import { streamChatAPI, translate, NeedCreditsError } from "../../../lib/api";
import { buildUserContent } from "../../../lib/helpers";
import { parseAnalysisChart, type AnalysisChartData } from "../../../lib/analysisChart";
import { ui } from "../../../i18n";
import type { ImageInput, ImageData } from "./useImageInput";

interface ChatMessage {
  role: "user" | "assistant";
  content: object | string;
}
export interface RenderMessage {
  id: string;
  role: "user" | "assistant";
  text?: string;
  image?: ImageData;
  md?: string;
  chart?: AnalysisChartData;
  error?: string;
  status?: "streaming" | "complete" | "stopped" | "error";
  showing?: "orig" | "trans";
  translatedMd?: string;
  translatedLang?: string;
  translating?: boolean;
}
const MAX_TRANSLATE_CHARS = 4000; // the server rejects longer text with 400 TEXT_TOO_LONG
const tooLong = () => ui("内容过长，无法整段翻译", "Too long to translate in one piece");

interface Options {
  t: (k: string) => string;
  lang: string;
  mounted: MutableRefObject<boolean>;
  activeRequest: MutableRefObject<AbortController | null>;
  streaming: boolean;
  setStreaming: (streaming: boolean) => void;
  image: ImageInput;
  draft: { ohlcText: string; setOhlcText: (value: string) => void; contextMsg: string; setContextMsg: (value: string) => void };
  setInputError: (message: string) => void;
  triggerOutOfCredits: (balance: number, need: number, balanceUnits?: number, needUnits?: number) => void;
}

// The analysis thread: the model history, rendered messages, streaming send, translation and clearing.
export function useShotConversation({ t, lang, mounted, activeRequest, streaming, setStreaming, image, draft: composer, setInputError, triggerOutOfCredits }: Options) {
  const { pendingImage, setPendingImage, imageName, setImageName, readingImage, removeImage } = image;
  const { ohlcText, setOhlcText, contextMsg, setContextMsg } = composer;
  const [history, setHistory] = useState<ChatMessage[]>([]);
  const [messages, setMessages] = useState<RenderMessage[]>([]);
  const messagesEndRef = useRef<HTMLDivElement>(null);
  const hasMessages = messages.length > 0;

  useEffect(() => {
    if (hasMessages)
      messagesEndRef.current?.scrollIntoView({
        block: "nearest",
        behavior: "instant",
      });
  }, [messages.length]);
  const updateMessage = (id: string, patch: Partial<RenderMessage>) => {
    if (mounted.current)
      setMessages((previous) =>
        previous.map((message) =>
          message.id === id ? { ...message, ...patch } : message,
        ),
      );
  };
  async function sendMessage() {
    if (!requireAccount(true)) return;
    if (streaming || readingImage) return;
    const text = [ohlcText.trim(), contextMsg.trim()]
      .filter(Boolean)
      .join("\n\n");
    if (!text && !pendingImage) {
      setInputError(
        ui(
          "请添加图片、价格数据或研究问题。",
          "Add an image, price data or a question.",
        ),
      );
      return;
    }
    const userContent = buildUserContent(text, pendingImage);
    const newHistory: ChatMessage[] = [
      ...history,
      { role: "user", content: userContent },
    ];
    const images = newHistory.flatMap((message) =>
      Array.isArray(message.content)
        ? message.content.filter((item) => item.type === "image")
        : [],
    );
    if (
      images.length > 8 ||
      images.reduce(
        (sum, item) =>
          sum +
          Math.floor((item.source.data.length * 3) / 4) -
          (item.source.data.endsWith("==")
            ? 2
            : item.source.data.endsWith("=")
              ? 1
              : 0),
        0,
      ) >
        20 * 1024 * 1024
    ) {
      setInputError(
        ui(
          "此对话已达图片上限，请开始新对话。",
          "Image limit reached. Start a new conversation.",
        ),
      );
      return;
    }
    const draft = {
      image: pendingImage,
      name: imageName,
      data: ohlcText,
      question: contextMsg,
    };
    const assistantId = crypto.randomUUID();
    const userId = crypto.randomUUID();
    setMessages((previous) => [
      ...previous,
      {
        id: userId,
        role: "user",
        text,
        ...(pendingImage ? { image: pendingImage } : {}),
      },
      { id: assistantId, role: "assistant", md: "", status: "streaming" },
    ]);
    setInputError("");
    setStreaming(true);
    setPendingImage(null);
    setImageName("");
    setOhlcText("");
    setContextMsg("");
    const controller = new AbortController();
    activeRequest.current = controller;
    let fullMd = "";
    try {
      await streamChatAPI(
        { messages: newHistory, model: "kairo-low" },
        (chunk) => {
          fullMd += chunk;
          updateMessage(assistantId, { md: fullMd });
        },
        controller.signal,
        undefined,
        (chart) => {
          const parsed = parseAnalysisChart(chart);
          if (parsed) updateMessage(assistantId, { chart: parsed });
        },
      );
      if (!mounted.current) return;
      setHistory([...newHistory, { role: "assistant", content: fullMd }]);
      updateMessage(assistantId, { status: "complete" });
    } catch (error) {
      if (!mounted.current) return;
      if (controller.signal.aborted) {
        setHistory(
          fullMd
            ? [...newHistory, { role: "assistant", content: fullMd }]
            : history,
        );
        updateMessage(assistantId, { status: "stopped" });
      } else {
        setPendingImage(draft.image);
        setImageName(draft.name);
        setOhlcText(draft.data);
        setContextMsg(draft.question);
        // The draft goes back to the composer, so the failed pair leaves the thread; a retry would otherwise duplicate it.
        setMessages((previous) => previous.filter((message) => message.id !== userId && message.id !== assistantId));
        setInputError(
          error instanceof NeedCreditsError
            ? ui("研究额度不足", "Insufficient credits")
            : error instanceof Error
              ? error.message
              : t("chatErr"),
        );
        if (error instanceof NeedCreditsError)
          triggerOutOfCredits(error.balance, error.need, error.balanceUnits, error.needUnits);
      }
    } finally {
      if (activeRequest.current === controller) activeRequest.current = null;
      if (mounted.current) setStreaming(false);
    }
  }
  async function toggleTranslate(index: number) {
    const message = messages[index];
    if (!message?.md || message.translating) return;
    if (message.showing === "trans") {
      updateMessage(message.id, { showing: "orig" });
      return;
    }
    const target = lang === "zh" ? "en" : "zh";
    if (message.translatedMd && message.translatedLang === target) {
      updateMessage(message.id, { showing: "trans" });
      return;
    }
    if ([...message.md].length > MAX_TRANSLATE_CHARS) {
      updateMessage(message.id, { error: tooLong() });
      return;
    }
    updateMessage(message.id, { translating: true, error: undefined });
    try {
      const result = await translate(message.md, target);
      updateMessage(message.id, {
        translatedMd: result.text,
        translatedLang: target,
        showing: "trans",
      });
    } catch (error) {
      if (error instanceof NeedCreditsError)
        triggerOutOfCredits(error.balance, error.need, error.balanceUnits, error.needUnits);
      else
        updateMessage(message.id, {
          error: error instanceof ApiError && error.data.code === "TEXT_TOO_LONG" ? tooLong() : (error instanceof ApiError && typeof error.data.error === "string" && error.data.error) || t("translateErr"),
        });
    } finally {
      updateMessage(message.id, { translating: false });
    }
  }
  function clearConversation() {
    if (!confirm(t("confirmClear"))) return;
    setHistory([]);
    setMessages([]);
    removeImage();
    setOhlcText("");
    setContextMsg("");
  }

  return { messages, hasMessages, messagesEndRef, sendMessage, toggleTranslate, clearConversation };
}
