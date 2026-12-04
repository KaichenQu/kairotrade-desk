const { test, expect } = require("@playwright/test");
const { mockPreviewAccount } = require("./helpers/preview-account");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const blocks = (text) =>
  `data: ${JSON.stringify({ text })}\n\ndata: [DONE]\n\n`;

async function setup(page) {
  await mockPreviewAccount(page);
  const external = [];
  await page.addInitScript(() => {
    localStorage.setItem("ab-lang", "zh");
    localStorage.setItem("ab-theme", "light");
  });
  await page.context().route("**/*", (route) => {
    if (new URL(route.request().url()).origin === new URL(BASE).origin)
      return route.continue();
    external.push(true);
    return route.abort("blockedbyclient");
  });
  await page.route("**/api/**", (route) =>
    route.fulfill({
      status: 503,
      json: { error: "No live service in screenshot tests" },
    }),
  );
  return external;
}

async function openScreenshot(page) {
  await page.goto(`${BASE}/desk?tab=shot`);
  const bypass = page.locator("button.login-bypass");
  await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator(".shot-canvas")).toBeVisible();
}

async function fillData(page, text) {
  await page.getByRole("button", { name: "价格数据", exact: true }).click();
  await page.locator(".ohlc-textarea").fill(text);
}
const PNG =
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+tmSsAAAAASUVORK5CYII=";
const imageFile = () => ({
  name: "chart.png",
  mimeType: "image/png",
  buffer: Buffer.from(PNG, "base64"),
});

test.describe("截图分析的共享回答与图表", () => {
  test("用户输入按纯文本保留，助手 HTML 不执行且普通回答不生成图表", async ({
    page,
  }) => {
    const external = await setup(page);
    await page.route("**/api/chat", (route) =>
      route.fulfill({
        contentType: "text/event-stream",
        body: blocks(
          '简短分析，无明确数值价位。\n\n<img src="https://blocked.invalid/image" onerror="window.__shotExecuted=true"><script>window.__shotExecuted=true</script>',
        ),
      }),
    );
    await openScreenshot(page);
    const input =
      '<img src="https://blocked.invalid/user" onerror="window.__shotExecuted=true">\nO=100 C=101';
    await fillData(page, input);
    await page.locator(".send-btn").click();
    await expect(page.locator(".msg.user .msg-body")).toHaveText(input);
    await expect(page.locator(".msg.assistant .rw-markdown")).toContainText(
      "简短分析",
    );
    await expect(
      page.locator(".messages script, .messages img, .messages iframe"),
    ).toHaveCount(0);
    await expect(page.locator(".messages .analysis-chart")).toHaveCount(0);
    expect(await page.evaluate(() => window.__shotExecuted)).toBeUndefined();
    expect(external.length).toBe(0);
  });

  test("流式价位表在顶部生成比例图，翻译和原文切换保持正确内容", async ({
    page,
  }) => {
    const external = await setup(page);
    const partial =
      "## 结论\n观察等待。\n\n## 关键价位\n| 类型 | 价格 |\n| --- | --- |\n| 下沿 | 100 |\n| 上沿 | 120 |\n";
    await page.addInitScript(
      ({ partial }) => {
        const originalFetch = window.fetch;
        window.fetch = (input, options) => {
          const url = new URL(
            typeof input === "string" ? input : input.url,
            location.origin,
          );
          if (url.pathname !== "/api/chat")
            return originalFetch(input, options);
          const encoder = new TextEncoder();
          return Promise.resolve(
            new Response(
              new ReadableStream({
                start(controller) {
                  controller.enqueue(
                    encoder.encode(
                      `data: ${JSON.stringify({ text: partial })}\n\n`,
                    ),
                  );
                  window.__finishScreenshot = () => {
                    controller.enqueue(
                      encoder.encode(
                        `data: ${JSON.stringify({ text: "\n## 详细依据\n原始依据。" })}\n\ndata: [DONE]\n\n`,
                      ),
                    );
                    controller.close();
                  };
                },
              }),
              { headers: { "Content-Type": "text/event-stream" } },
            ),
          );
        };
      },
      { partial },
    );
    let translations = 0;
    await page.route("**/api/translate", (route) => {
      translations++;
      return route.fulfill({
        json: {
          text: "## Conclusion\nWait for confirmation.\n\n## Key levels\n| Type | Price |\n| --- | --- |\n| Lower | 100 |\n| Upper | 120 |\n\n## Evidence\nTranslated evidence.",
        },
      });
    });
    await openScreenshot(page);
    await fillData(page, "图表观察数据");
    await page.locator(".send-btn").click();
    const assistant = page.locator(".msg.assistant");
    await expect(assistant.locator(".rw-markdown")).toContainText("观察等待");
    await expect(
      assistant.locator(".analysis-chart .ac-text-level"),
    ).toHaveCount(2);
    await expect(assistant.locator(".analysis-chart .ac-candle")).toHaveCount(
      0,
    );
    await expect(page.locator(".send-btn")).toBeDisabled();
    expect(
      await assistant
        .locator(".rw-markdown > :first-child")
        .evaluate((element) => element.matches("figure.analysis-chart")),
    ).toBe(true);
    await page.evaluate(() => window.__finishScreenshot());
    const translate = assistant.getByRole("button", {
      name: "翻译",
      exact: true,
    });
    await expect(translate).toBeEnabled();
    await translate.click();
    await expect(assistant.locator(".rw-markdown")).toContainText(
      "Wait for confirmation",
    );
    await expect(assistant.locator(".ac-zone-price")).toHaveText([
      "120",
      "100",
    ]);
    await assistant.getByRole("button", { name: "显示原文" }).click();
    await expect(assistant.locator(".rw-markdown")).toContainText("观察等待");
    await assistant.getByRole("button", { name: "翻译", exact: true }).click();
    await expect(assistant.locator(".rw-markdown")).toContainText(
      "Wait for confirmation",
    );
    expect(translations).toBe(1);
    expect(external.length).toBe(0);
  });

  test("翻译：没有对应文案的错误码显示服务端 error 原文，请求体带 lang", async ({ page }) => {
    await setup(page);
    await page.route("**/api/chat", (route) =>
      route.fulfill({ contentType: "text/event-stream", body: blocks("短回答。") }),
    );
    const bodies = [];
    let reply = { error: "翻译服务暂时不可用，请稍后重试。", code: "MODEL_UNCONFIGURED" };
    await page.route("**/api/translate", (route) => {
      bodies.push(route.request().postDataJSON());
      return route.fulfill({ status: 400, json: reply });
    });
    await openScreenshot(page);
    await fillData(page, "数据一");
    await page.locator(".send-btn").click();
    const assistant = page.locator(".msg.assistant").last();
    await expect(assistant.locator(".rw-markdown")).toContainText("短回答");
    const translate = assistant.getByRole("button", { name: "翻译", exact: true });
    await translate.click();
    await expect(assistant.getByRole("alert")).toHaveText("翻译服务暂时不可用，请稍后重试。");
    reply = { error: "Translation is temporarily unavailable. Please try again later." };
    await translate.click();
    await expect(assistant.getByRole("alert")).toHaveText("Translation is temporarily unavailable. Please try again later.");
    reply = {};
    await translate.click();
    await expect(assistant.getByRole("alert")).toHaveText("翻译失败");
    expect(bodies.map((body) => body.lang)).toEqual(["zh", "zh", "zh"]);
  });

  test("翻译：超长回答先本地拦截，后端 TEXT_TOO_LONG 同样映射，额度不足走额度弹窗", async ({
    page,
  }) => {
    await setup(page);
    let reply = "长".repeat(4001);
    await page.route("**/api/chat", (route) =>
      route.fulfill({ contentType: "text/event-stream", body: blocks(reply) }),
    );
    let translations = 0;
    let mode = "tooLong";
    await page.route("**/api/translate", (route) => {
      translations++;
      return mode === "tooLong"
        ? route.fulfill({ status: 400, json: { error: "内容过长，无法整段翻译。", code: "TEXT_TOO_LONG" } })
        : route.fulfill({ status: 402, json: { needCredits: true, code: "INSUFFICIENT_CREDITS", balance: 0, need: 1 } });
    });
    await openScreenshot(page);
    await fillData(page, "数据一");
    await page.locator(".send-btn").click();
    const assistant = page.locator(".msg.assistant").last();
    const translate = assistant.getByRole("button", { name: "翻译", exact: true });
    await expect(translate).toBeEnabled();
    await translate.click();
    await expect(assistant.getByRole("alert")).toHaveText("内容过长，无法整段翻译");
    expect(translations).toBe(0);
    reply = "短回答。";
    await fillData(page, "数据二");
    await page.locator(".send-btn").click();
    const second = page.locator(".msg.assistant").last();
    await expect(second.locator(".rw-markdown")).toContainText("短回答");
    await second.getByRole("button", { name: "翻译", exact: true }).click();
    await expect(second.getByRole("alert")).toHaveText("内容过长，无法整段翻译");
    expect(translations).toBe(1);
    mode = "credits";
    await second.getByRole("button", { name: "翻译", exact: true }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await expect(second.getByRole("alert")).toHaveCount(0);
  });

  test("本地图片仍可上传，并把完整助手原文保留在后续对话中", async ({
    page,
  }) => {
    const external = await setup(page);
    const requests = [];
    await page.route("**/api/chat", (route) => {
      requests.push(route.request().postDataJSON());
      return route.fulfill({
        contentType: "text/event-stream",
        body: blocks(requests.length === 1 ? "第一轮原文。" : "第二轮原文。"),
      });
    });
    await openScreenshot(page);
    await page.locator('.shot-canvas input[type="file"]').setInputFiles({
      name: "chart.png",
      mimeType: "image/png",
      buffer: Buffer.from(
        "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+tmSsAAAAASUVORK5CYII=",
        "base64",
      ),
    });
    await expect(page.locator(".preview-img")).toBeVisible();
    await page.locator(".send-btn").click();
    await expect(page.locator(".msg.assistant").first()).toContainText(
      "第一轮原文",
    );
    await expect(page.locator(".msg.user img.thumb")).toHaveAttribute(
      "src",
      /^data:image\/png;base64,/,
    );
    expect(requests[0].model).toBe("kairo-low");
    expect(
      requests[0].messages[0].content.some(
        (item) =>
          item.type === "image" && item.source.media_type === "image/png",
      ),
    ).toBe(true);
    await fillData(page, "下一轮问题");
    await expect(page.locator(".send-btn")).toBeEnabled();
    await page.locator(".send-btn").click();
    await expect(page.locator(".msg.assistant").last()).toContainText(
      "第二轮原文",
    );
    expect(requests[1].messages.map((item) => item.role)).toEqual([
      "user",
      "assistant",
      "user",
    ]);
    expect(requests[1].messages[1].content).toBe("第一轮原文。");
    expect(external.length).toBe(0);
  });
});

test.describe("截图工作区", () => {
  test("初始页为居中上传卡，不渲染空对话列或Claude入口，也不自动发起分析", async ({
    page,
  }) => {
    await setup(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    let calls = 0;
    await page.route("**/api/chat", (route) => {
      calls++;
      return route.fulfill({
        contentType: "text/event-stream",
        body: blocks("测试"),
      });
    });
    await openScreenshot(page);
    await expect(
      page.getByRole("heading", { name: "截图分析", exact: true }),
    ).toBeVisible();
    await expect(
      page.locator(".shot-canvas .messages,.chat-panel,.input-panel"),
    ).toHaveCount(0);
    await expect(page.locator(".shot-canvas .shot-model")).toHaveText(
      "kairo-low",
    );
    await expect(
      page.locator(".shot-canvas").getByRole("combobox"),
    ).toHaveCount(0);
    await expect(page.locator("body")).not.toContainText(/Claude|Anthropic/i);
    await expect(page.locator(".send-btn")).toBeDisabled();
    const bounds = await page.locator(".shot-composer").boundingBox();
    expect(bounds.width).toBeLessThanOrEqual(760);
    expect(bounds.height).toBeLessThan(500);
    const heading = page.locator(".shot-heading");
    expect(
      await heading.evaluate((el) => getComputedStyle(el).backgroundColor),
    ).toBe("rgba(0, 0, 0, 0)");
    expect((await heading.boundingBox()).height).toBeLessThanOrEqual(48);
    expect(
      Math.abs((await heading.boundingBox()).x - bounds.x),
    ).toBeLessThanOrEqual(1);
    await page
      .locator(".shot-canvas input[type=file]")
      .setInputFiles(imageFile());
    await expect(page.locator(".preview-img")).toBeVisible();
    expect(calls).toBe(0);
    await page.getByRole("button", { name: "移除图片", exact: true }).click();
    await page.screenshot({
      path: "/tmp/kairo-shot-empty-desktop.png",
      animations: "disabled",
    });
  });
  test("粘贴和拖放使用同一预览，移除与重复上传保持键盘可用", async ({
    page,
  }) => {
    const external = await setup(page);
    const requests = [];
    await page.route("**/api/chat", (route) => {
      requests.push(route.request().postDataJSON());
      return route.fulfill({
        contentType: "text/event-stream",
        body: blocks("图片测试分析完成。"),
      });
    });
    await openScreenshot(page);
    await page.getByRole("textbox", { name: "研究问题", exact: true }).focus();
    await page.locator(".shot-canvas").evaluate((element, png) => {
      const bytes = Uint8Array.from(atob(png), (char) => char.charCodeAt(0));
      const data = new DataTransfer();
      data.items.add(new File([bytes], "pasted.png", { type: "image/png" }));
      element.dispatchEvent(
        new ClipboardEvent("paste", { bubbles: true, clipboardData: data }),
      );
    }, PNG);
    await expect(page.locator(".shot-file-info")).toContainText("pasted.png");
    await page.getByRole("button", { name: "移除图片", exact: true }).focus();
    await page.keyboard.press("Enter");
    await expect(page.locator(".preview-img")).toHaveCount(0);
    await page.locator(".drop-zone").evaluate((element, png) => {
      const bytes = Uint8Array.from(atob(png), (char) => char.charCodeAt(0));
      const data = new DataTransfer();
      data.items.add(new File([bytes], "dropped.png", { type: "image/png" }));
      element.dispatchEvent(
        new DragEvent("drop", { bubbles: true, dataTransfer: data }),
      );
    }, PNG);
    await expect(page.locator(".shot-file-info")).toContainText("dropped.png");
    await page.getByRole("button", { name: "移除图片", exact: true }).click();
    await page
      .locator(".shot-canvas input[type=file]")
      .setInputFiles(imageFile());
    await expect(page.locator(".preview-img")).toBeVisible();
    const question = page.getByRole("textbox", {
      name: "研究问题",
      exact: true,
    });
    await question.fill("确认图中信号");
    await question.press("Control+Enter");
    await expect(page.locator(".msg.assistant")).toContainText(
      "图片测试分析完成",
    );
    expect(requests).toHaveLength(1);
    expect(requests[0].model).toBe("kairo-low");
    expect(requests[0].messages[0].content[0].source).toEqual({
      type: "base64",
      media_type: "image/png",
      data: PNG,
    });
    expect(external).toEqual([]);
  });
  test("不支持的格式和超限图片在本地拦截，不提交模型", async ({ page }) => {
    await setup(page);
    let calls = 0;
    await page.route("**/api/chat", (route) => {
      calls++;
      return route.abort();
    });
    await openScreenshot(page);
    const upload = page.locator(".shot-canvas input[type=file]");
    await upload.setInputFiles({
      name: "vector.svg",
      mimeType: "image/svg+xml",
      buffer: Buffer.from("<svg/>"),
    });
    await expect(page.getByRole("alert")).toContainText(
      "PNG、JPEG、WebP 或 GIF",
    );
    await upload.setInputFiles({
      name: "large.png",
      mimeType: "image/png",
      buffer: Buffer.alloc(5 * 1024 * 1024 + 1),
    });
    await expect(page.getByRole("alert")).toContainText("5 MB");
    await expect(page.locator(".preview-img")).toHaveCount(0);
    expect(calls).toBe(0);
  });
  test("图像模型拒绝时保留原图与问题，重试仍只使用网站模型且不追加失败上下文", async ({
    page,
  }) => {
    const external = await setup(page);
    const requests = [];
    await page.route("**/api/chat", (route) => {
      requests.push(route.request().postDataJSON());
      return requests.length === 1
        ? route.fulfill({
            status: 400,
            json: {
              error: "当前模型不支持图像，请使用 DeepSeek Flash。",
              code: "VISION_UNSUPPORTED_MODEL",
            },
          })
        : route.fulfill({
            contentType: "text/event-stream",
            body: blocks("重试成功。"),
          });
    });
    await openScreenshot(page);
    await page.evaluate(async () => {
      const api = await import("/src/lib/api.ts");
      api.saveLlmSettings({
        baseUrl: "https://model.test.invalid",
        model: "text-only-model",
        apiKey: "fake-browser-test-key",
      });
    });
    await page
      .locator(".shot-canvas input[type=file]")
      .setInputFiles(imageFile());
    await page
      .getByRole("textbox", { name: "研究问题", exact: true })
      .fill("分析图中信号");
    await page.locator(".send-btn").click();
    await expect(page.getByRole("alert")).toContainText("当前模型不支持图像");
    await expect(page.locator(".shot-model")).toHaveText("自定义模型");
    expect(requests[0].llm.model).toBe("text-only-model");
    await expect(page.locator(".preview-img")).toBeVisible();
    await expect(
      page.getByRole("textbox", { name: "研究问题", exact: true }),
    ).toHaveValue("分析图中信号");
    await page.locator(".send-btn").click();
    await expect(page.locator(".msg.assistant").last()).toContainText(
      "重试成功",
    );
    expect(requests.map((item) => item.model)).toEqual([
      "kairo-low",
      "kairo-low",
    ]);
    expect(requests[1].messages).toHaveLength(1);
    expect(external).toEqual([]);
  });
  test("回答流缺少 [DONE] 时显示中断错误，半截回答不进入后续对话", async ({ page }) => {
    await setup(page);
    const requests = [];
    await page.route("**/api/chat", (route) => {
      requests.push(route.request().postDataJSON());
      return route.fulfill({
        contentType: "text/event-stream",
        body: requests.length === 1 ? 'data: {"text":"半截回答"}\n\n' : blocks("完整回答。"),
      });
    });
    await openScreenshot(page);
    await page.getByRole("textbox", { name: "研究问题", exact: true }).fill("分析走势");
    await page.locator(".send-btn").click();
    await expect(page.getByRole("alert")).toContainText("连接提前结束");
    await expect(page.locator(".msg")).toHaveCount(0);
    await expect(page.getByRole("textbox", { name: "研究问题", exact: true })).toHaveValue("分析走势");
    await page.locator(".send-btn").click();
    await expect(page.locator(".msg.assistant").last()).toContainText("完整回答");
    expect(requests[1].messages).toHaveLength(1);
    await expect(page.locator(".msg")).toHaveCount(2);
  });
  test("图片读取期间发送按钮禁用，读完后可发送", async ({ page }) => {
    await setup(page);
    await page.addInitScript(() => {
      const read = FileReader.prototype.readAsDataURL;
      FileReader.prototype.readAsDataURL = function (file) {
        window.__finishRead = () => read.call(this, file);
      };
    });
    await openScreenshot(page);
    await page.getByRole("textbox", { name: "研究问题", exact: true }).fill("分析图中信号");
    await expect(page.locator(".send-btn")).toBeEnabled();
    await page.locator(".shot-canvas input[type=file]").setInputFiles(imageFile());
    await expect(page.locator(".shot-upload")).toContainText("读取中");
    await expect(page.locator(".send-btn")).toBeDisabled();
    await page.evaluate(() => window.__finishRead());
    await expect(page.locator(".preview-img")).toBeVisible();
    await expect(page.locator(".send-btn")).toBeEnabled();
  });
  test("模型标签显示当前的研究提供方", async ({ page }) => {
    await setup(page);
    await openScreenshot(page);
    await expect(page.locator(".shot-model")).toHaveText("kairo-low");
    await page.evaluate(async () => (await import("/src/lib/localModel.ts")).setResearchProvider("local-browser"));
    await expect(page.locator(".shot-model")).toHaveText("本机订阅（网页授权）");
    await page.evaluate(async () => (await import("/src/lib/localModel.ts")).setResearchProvider("byok"));
    await expect(page.locator(".shot-model")).toHaveText("自带 API");
  });
  test("纯问题可以提交，停止流式回答不会启动第二次请求", async ({ page }) => {
    await setup(page);
    await page.addInitScript(() => {
      const original = window.fetch;
      window.__shotCalls = 0;
      window.fetch = (input, options) => {
        const url = new URL(
          typeof input === "string" ? input : input.url,
          location.origin,
        );
        if (url.pathname !== "/api/chat") return original(input, options);
        window.__shotCalls++;
        return Promise.resolve(
          new Response(
            new ReadableStream({
              start(controller) {
                controller.enqueue(
                  new TextEncoder().encode(
                    'data: {"text":"正在分析测试问题。"}\n\n',
                  ),
                );
                options.signal.addEventListener("abort", () =>
                  controller.error(new DOMException("Aborted", "AbortError")),
                );
              },
            }),
            { headers: { "Content-Type": "text/event-stream" } },
          ),
        );
      };
    });
    await openScreenshot(page);
    await page
      .getByRole("textbox", { name: "研究问题", exact: true })
      .fill("这个信号有什么失效条件？");
    await page.locator(".send-btn").click();
    await expect(page.locator(".msg.assistant")).toContainText(
      "正在分析测试问题",
    );
    await page.getByRole("button", { name: "停止", exact: true }).click();
    await expect(page.getByRole("status").filter({ hasText: "已停止" })).toHaveText("已停止");
    expect(await page.evaluate(() => window.__shotCalls)).toBe(1);
    await expect(page.locator(".send-btn")).toBeDisabled();
  });
  test.describe("触屏", () => {
    test.use({ hasTouch: true, isMobile: true });
    test("320px深色长回答与底部输入使用工作区滚动，清空后回到上传状态", async ({
      page,
    }) => {
      await setup(page);
      await page.setViewportSize({ width: 320, height: 812 });
      await page.emulateMedia({ reducedMotion: "reduce" });
      await page.route("**/api/chat", (route) =>
        route.fulfill({
          contentType: "text/event-stream",
          body: blocks(
            "## 结论\n观察等待。\n\n" +
              Array.from(
                { length: 30 },
                (_, i) => `段落 ${i + 1}：测试研究依据。`,
              ).join("\n\n"),
          ),
        }),
      );
      await openScreenshot(page);
      await page
        .getByRole("button", { name: "切换深色模式", exact: true })
        .click();
      expect(
        await page
          .getByRole("textbox", { name: "研究问题", exact: true })
          .evaluate((el) => parseFloat(getComputedStyle(el).fontSize)),
      ).toBeGreaterThanOrEqual(16);
      await page.screenshot({
        path: "/tmp/kairo-shot-empty-mobile320.png",
        animations: "disabled",
      });
      await fillData(page, "O=100 H=105 L=98 C=102");
      await page.locator(".send-btn").click();
      await expect(page.locator(".msg.assistant")).toContainText("段落 30");
      await page.locator(".shot-composer-footer").scrollIntoViewIfNeeded();
      await expect(page.locator(".send-btn")).toBeInViewport();
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBe(320);
      expect(
        await page
          .locator(".messages")
          .evaluate((el) => getComputedStyle(el).overflowY),
      ).toBe("visible");
      const controls = await page
        .locator(".shot-composer-footer")
        .evaluate((el) =>
          [...el.querySelectorAll("button")].map((button) => {
            const rect = button.getBoundingClientRect();
            return { right: rect.right, height: rect.height };
          }),
        );
      expect(
        controls.every((rect) => rect.right <= 320 && rect.height >= 44),
      ).toBe(true);
      await page.screenshot({
        path: "/tmp/kairo-shot-conversation-mobile320.png",
        animations: "disabled",
      });
      page.once("dialog", (dialog) => dialog.accept());
      await page.getByRole("button", { name: "清空对话", exact: true }).click();
      await expect(page.locator(".messages")).toHaveCount(0);
      await expect(page.locator(".send-btn")).toBeDisabled();
    });
  });
});

for (const provider of ['server', 'kairo-high']) {
  test(`${provider} 的截图会话请求仅使用公开模型标识`, async ({ page }) => {
    const { expectPublicModelRequest } = require('./helpers/model-identity');
    await setup(page);
    const requests = [];
    await page.route('**/api/chat', route => {
      requests.push(route.request().postDataJSON());
      return route.fulfill({ contentType: 'text/event-stream', body: blocks('测试回答。') });
    });
    await openScreenshot(page);
    await page.evaluate(async selected => (await import('/src/lib/localModel.ts')).setResearchProvider(selected), provider);
    await page.locator('.shot-canvas input[type="file"]').setInputFiles(imageFile());
    await expect(page.locator('.preview-img')).toBeVisible();
    await page.locator('.send-btn').click();
    await expect.poll(() => requests.length).toBe(1);
    expectPublicModelRequest(requests[0], provider);
    expect(requests[0].messages[0].content.some(item => item.type === 'image')).toBe(true);
  });
}
