import { ui } from "../i18n";

export class StreamInterruptedError extends Error {
  constructor() {
    super(ui("连接提前结束，内容不完整，请重试。", "The connection ended early and the result is incomplete. Try again."));
    this.name = "StreamInterruptedError";
  }
}

// Reads a text/event-stream response frame by frame and hands each frame's data payload, plus its `event:` name
// (undefined when absent), to `onEvent`. The end marker is required, either a `[DONE]` data frame or an `event: done` frame: a stream that ends, stalls past `idleMs` without any chunk (":" keep-alive frames count),
// throws StreamInterruptedError. A caller abort rejects with an AbortError.
export async function readSSE(
  response: Response,
  onEvent: (payload: string, event?: string) => void,
  { idleMs = 45000, signal }: { idleMs?: number; signal?: AbortSignal } = {},
): Promise<void> {
  if (!response.body) throw new StreamInterruptedError();
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let ended = false;
  let idle = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const watch = () => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      idle = true;
      void reader.cancel().catch(() => undefined);
    }, idleMs);
  };
  const cancel = () => void reader.cancel().catch(() => undefined);
  signal?.addEventListener("abort", cancel, { once: true });
  const consume = (frame: string) => {
    const lines = frame.split("\n");
    const name = lines.find((line) => line.startsWith("event:"))?.slice(6).trim();
    const payload = lines
      .filter((line) => line.startsWith("data:"))
      .map((line) => line.slice(5).trimStart())
      .join("\n")
      .trim();
    if (name === "done" || payload === "[DONE]") ended = true;
    else if (payload) onEvent(payload, name || undefined);
  };
  try {
    watch();
    while (!ended) {
      const { done, value } = await reader.read();
      watch();
      buffer += done ? decoder.decode() : decoder.decode(value, { stream: true });
      buffer = buffer.replace(/\r\n/g, "\n");
      let boundary: number;
      while ((boundary = buffer.indexOf("\n\n")) !== -1) {
        consume(buffer.slice(0, boundary));
        buffer = buffer.slice(boundary + 2);
        if (ended) break;
      }
      if (done) {
        if (!ended && buffer.trim()) consume(buffer);
        break;
      }
    }
    if (signal?.aborted) throw signal.reason ?? new DOMException("Aborted", "AbortError");
    if (!ended) throw new StreamInterruptedError();
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener("abort", cancel);
    await reader.cancel().catch(() => undefined);
    reader.releaseLock();
  }
}
