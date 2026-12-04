import type { RefObject } from "react";
import ResearchAnswer from "../../../components/ResearchAnswer";
import { ui } from "../../../i18n";
import { Button } from "../../../components/ui/button";
import StateLine from "../../../components/ui/StateLine";
import type { RenderMessage } from "../hooks/useShotConversation";

interface Props {
  t: (k: string) => string;
  messages: RenderMessage[];
  streaming: boolean;
  messagesEndRef: RefObject<HTMLDivElement>;
  onToggleTranslate: (index: number) => void;
}

export default function ShotMessages({ t, messages, streaming, messagesEndRef, onToggleTranslate }: Props) {
  return (
    <div
      className="messages"
      aria-label={ui("分析对话", "Analysis conversation")}
    >
      {messages.map((message, index) => (
        <article key={message.id} className={`msg ${message.role}`}>
          <div className="msg-role">
            {message.role === "user"
              ? t("roleYou")
              : ui("分析", "Analysis")}
          </div>
          {message.role === "user" ? (
            <div className="msg-body">
              <span>{message.text}</span>
              {message.image && (
                <img
                  className="thumb"
                  src={`data:${message.image.mediaType};base64,${message.image.data}`}
                  alt={ui("已上传图表", "Uploaded chart")}
                />
              )}
            </div>
          ) : (
            <>
              <div className="msg-body">
                {message.md || message.chart ? (
                  <ResearchAnswer
                    text={
                      message.showing === "trans" && message.translatedMd
                        ? message.translatedMd
                        : message.md || ""
                    }
                    chart={message.chart}
                    complete={message.status !== "streaming"}
                  />
                ) : message.status === "streaming" ? (
                  <StateLine kind="loading">{t("analyzing")}</StateLine>
                ) : null}
                {message.error && (
                  <StateLine kind="error">{message.error}</StateLine>
                )}
                {message.status === "stopped" && (
                  <StateLine kind="empty">{ui("已停止", "Stopped")}</StateLine>
                )}
              </div>
              {message.md && (
                <div className="msg-toolbar">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => onToggleTranslate(index)}
                    disabled={streaming || message.translating}
                  >
                    {message.translating
                      ? t("translating")
                      : message.showing === "trans"
                        ? t("showOriginal")
                        : t("translateBtn")}
                  </Button>
                </div>
              )}
            </>
          )}
        </article>
      ))}
      <div ref={messagesEndRef} />
    </div>
  );
}
