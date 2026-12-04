const { test, expect } = require("@playwright/test");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const AUTH = "https://auth.test.invalid";
// App scopes private storage to the signed-in user, so the owner key is the observable sign-in state.
const signedIn = (page) => page.evaluate(() => /^user-/.test(sessionStorage.getItem("kairo-private-owner") || ""));
const USER = {
  id: "00000000-0000-4000-8000-000000000001",
  aud: "authenticated",
  role: "authenticated",
  email: "test@example.com",
  app_metadata: { provider: "email", providers: ["email"] },
  user_metadata: {},
  created_at: "2026-10-01T00:00:00Z",
};

function session() {
  const encode = (value) =>
    Buffer.from(JSON.stringify(value)).toString("base64url");
  const token = `${encode({ alg: "HS256", typ: "JWT" })}.${encode({ sub: USER.id, aud: "authenticated", exp: Math.floor(Date.now() / 1000) + 3600 })}.test-signature`;
  return {
    access_token: token,
    token_type: "bearer",
    expires_in: 3600,
    expires_at: Math.floor(Date.now() / 1000) + 3600,
    refresh_token: "test-refresh-token",
    user: USER,
  };
}

async function mockAuth(page, options = {}) {
  const requests = [],
    blocked = [],
    configReads = [],
    restCalls = [];
  const cors = {
    "access-control-allow-origin": new URL(BASE).origin,
    "access-control-allow-headers": "*",
    "access-control-allow-methods": "GET,POST,PUT,OPTIONS",
  };
  await page.addInitScript(
    ({ lang, verifier }) => {
      localStorage.setItem("ab-lang", lang || "zh");
      localStorage.setItem("ab-theme", "light");
      if (verifier)
        localStorage.setItem(
          "sb-auth-auth-token-code-verifier",
          JSON.stringify(verifier),
        );
    },
    { lang: options.lang, verifier: options.verifier },
  );
  await page.context().route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.origin === new URL(BASE).origin) return route.continue();
    if (url.origin === AUTH && url.pathname.startsWith("/rest/v1/")) {
      const headers = route.request().headers();
      restCalls.push({ path: url.pathname, apikey: headers.apikey, authorization: headers.authorization });
    }
    if (url.origin === AUTH && url.pathname.startsWith("/rest/v1/"))
      return route.fulfill({ status: 200, json: null, headers: cors });
    blocked.push(`${url.origin}${url.pathname}`);
    return route.abort("blockedbyclient");
  });
  // Use the installed official SDK with an isolated test project. This never
  // changes the application's Supabase configuration or contacts a real project.
  await page.route("**/src/lib/supabase.ts*", async (route) => {
    if (route.request().url().includes("?real")) return route.continue();
    if (options.runtime) {
      if (!options.build) return route.continue();
      const original = await route.fetch();
      let source = await original.text();
      if (
        !/const buildUrl = [^;]+;/.test(source) ||
        !/const buildKey = [^;]+;/.test(source)
      )
        throw new Error("Build configuration injection points were not found");
      source = source
        .replace(
          /const buildUrl = [^;]+;/,
          `const buildUrl = ${JSON.stringify(options.build.url)};`,
        )
        .replace(
          /const buildKey = [^;]+;/,
          `const buildKey = ${JSON.stringify(options.build.key)};`,
        );
      return route.fulfill({
        contentType: "application/javascript",
        body: source,
      });
    }
    if (options.configured === false)
      return route.fulfill({
        contentType: "application/javascript",
        body: "export const supabase=null; export const supabaseEnabled=false;",
      });
    // The real module (same client factory as production) is loaded under ?real; this page replaces only its wiring.
    return route.fulfill({
      contentType: "application/javascript",
      body: `import {createClient} from "/src/lib/supabase.ts?real"; export const supabase=createClient(${JSON.stringify(AUTH)},'test-public-key');export const supabaseEnabled=true;`,
    });
  });
  await page.route("**/auth/v1/**", async (route) => {
    const request = route.request(),
      url = new URL(request.url());
    if (url.origin !== AUTH) {
      blocked.push("unexpected-auth-project");
      return route.abort();
    }
    if (request.method() === "OPTIONS")
      return route.fulfill({ status: 204, headers: cors });
    const body = request.postData() ? request.postDataJSON() : null;
    requests.push({
      path: url.pathname,
      grant: url.searchParams.get("grant_type"),
      method: request.method(),
      body,
      url: url.href,
    });
    const reply = (value, status = 200) =>
      route.fulfill({ status, json: value, headers: cors });
    if (url.pathname.endsWith("/authorize"))
      return route.fulfill({
        status: 200,
        contentType: "text/html",
        body: "<p>Mock OAuth consent</p>",
        headers: cors,
      });
    if (url.pathname.endsWith("/token")) {
      if (options.tokenError) return reply(options.tokenError, 400);
      return reply(session());
    }
    if (url.pathname.endsWith("/signup"))
      return reply({ user: USER, session: null });
    if (url.pathname.endsWith("/recover")) return reply({});
    if (url.pathname.endsWith("/logout"))
      return route.fulfill({ status: 204, headers: cors });
    if (url.pathname.endsWith("/user")) {
      if (options.updateError && request.method() === "PUT")
        return reply(options.updateError, 400);
      return reply(USER);
    }
    return reply({ error: "Unexpected test auth endpoint" }, 400);
  });
  await page.route("**/api/**", (route) => {
    if (
      new URL(route.request().url()).pathname === "/api/config" &&
      options.runtime
    ) {
      configReads.push(route.request().method());
      if (options.configRoute) return options.configRoute(route);
      return route.fulfill({
        status: options.configStatus || 200,
        json: { auth: options.runtimeAuth },
      });
    }
    return route.fulfill({
      status: 503,
      json: { error: "No live API calls in authentication tests" },
    });
  });
  return { requests, blocked, configReads, restCalls };
}

async function openSettingsDialog(page) {
  const trigger = page.locator(".workspace-settings-entry");
  if (!(await trigger.isVisible()))
    await page.locator(".workspace-tabbar").getByRole("button", { name: /^(更多|More)$/ }).click();
  await trigger.click();
  const dialog = page.getByRole("dialog", { name: /^(设置|Settings)$/ });
  await expect(dialog).toBeVisible();
  return dialog;
}

async function credentials(page) {
  await page.getByLabel("邮箱地址", { exact: true }).fill("test@example.com");
  await page.getByLabel("密码", { exact: true }).fill("test-password-123");
}

test.describe("账户登录与 PKCE 回调", () => {
  for (const { width, touch, inset } of [
    { width: 1440, touch: false, inset: 24 },
    { width: 390, touch: true, inset: 16 },
  ]) {
    test.describe(`${width}px 登录页`, () => {
      test.use({ viewport: { width, height: 900 }, isMobile: touch, hasTouch: touch });

      test("密码显隐与语言按钮贴齐并保留点击范围", async ({ page }) => {
        await mockAuth(page);
        await page.goto(`${BASE}/login`);
        const password = page.getByLabel("密码", { exact: true });
        const reveal = page.getByRole("button", { name: "显示密码", exact: true });
        const language = page.getByRole("button", { name: "English", exact: true });
        await expect(reveal).toBeEnabled();
        await expect(language).toBeVisible();

        const input = await password.boundingBox();
        const toggle = await reveal.boundingBox();
        const locale = await language.boundingBox();
        const panel = await page.locator(".auth-modal").boundingBox();
        const target = touch ? 44 : 32;
        expect(toggle.width).toBe(target);
        expect(toggle.height).toBe(target);
        expect(input.x + input.width - toggle.x - toggle.width).toBeCloseTo(4);
        expect(toggle.y + toggle.height / 2).toBeCloseTo(input.y + input.height / 2);
        expect(locale.y - panel.y).toBeCloseTo(inset);
        expect(panel.x + panel.width - locale.x - locale.width).toBeCloseTo(inset);
        expect(Math.min(locale.width, locale.height)).toBeGreaterThanOrEqual(target);
      });
    });
  }

  test("未配置认证服务时展示真实状态并禁用登录", async ({ page }) => {
    const mock = await mockAuth(page, { configured: false });
    await page.goto(`${BASE}/login`);
    await expect(page.getByRole("alert")).toContainText("登录服务未配置");
    await expect(
      page.getByRole("button", { name: "本地预览", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "使用 Google 继续" }),
    ).toBeDisabled();
    await expect(
      page.getByRole("button", { name: "登录工作台", exact: true }),
    ).toBeDisabled();
    expect(mock.requests).toEqual([]);
    expect(mock.blocked).toEqual([]);
  });

  test("邮箱密码错误可重试，成功后仅进入同源路径", async ({ page }) => {
    const options = {
      tokenError: {
        code: "invalid_credentials",
        msg: "Invalid login credentials",
      },
    };
    const mock = await mockAuth(page, options);
    await page.goto(`${BASE}/login?next=%2Fconnections`);
    await credentials(page);
    await page.getByRole("button", { name: "显示密码", exact: true }).click();
    await expect(page.getByLabel("密码", { exact: true })).toHaveAttribute(
      "type",
      "text",
    );
    await page.getByRole("button", { name: "登录工作台", exact: true }).click();
    await expect(page.getByRole("alert")).toContainText("邮箱或密码不正确");
    await expect(
      page.getByRole("button", { name: "登录工作台", exact: true }),
    ).toBeEnabled();
    options.tokenError = null;
    await page.getByRole("button", { name: "登录工作台", exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/connections`);
    expect(
      mock.requests.filter((item) => item.grant === "password"),
    ).toHaveLength(2);
    expect(mock.blocked).toEqual([]);
  });

  test("密码显隐时焦点留在密码框；提交中按钮忙碌；失败时错误显示在字段下方并获得焦点", async ({ page }) => {
    await mockAuth(page, { tokenError: { code: "invalid_credentials", msg: "Invalid login credentials" } });
    let release;
    const gate = new Promise((resolve) => { release = resolve; });
    await page.route("**/auth/v1/token**", async (route) => { await gate; await route.fallback(); });
    await page.goto(`${BASE}/login`);
    await credentials(page);
    const password = page.getByLabel("密码", { exact: true });
    await password.focus();
    await page.getByRole("button", { name: "显示密码", exact: true }).click();
    await expect(password).toBeFocused();
    await expect(password).toHaveAttribute("type", "text");
    const submit = page.locator(".auth-submit");
    await page.getByRole("button", { name: "登录工作台", exact: true }).click();
    await expect(submit).toHaveAttribute("aria-busy", "true");
    await expect(submit).toBeDisabled();
    release();
    const error = page.locator("#auth-error");
    await expect(error).toContainText("邮箱或密码不正确");
    await expect(error).toBeFocused();
    await expect(password).toHaveAttribute("aria-invalid", "true");
    const [errorBox, fieldBox, submitBox] = await Promise.all([error.boundingBox(), password.boundingBox(), submit.boundingBox()]);
    expect(errorBox.y).toBeGreaterThanOrEqual(fieldBox.y + fieldBox.height);
    expect(errorBox.y + errorBox.height).toBeLessThanOrEqual(submitBox.y);
    await expect(submit).toBeEnabled();
  });

  test("登录页可切换中文和 English，邮箱格式由应用自己校验而不是浏览器气泡", async ({ page }) => {
    const mock = await mockAuth(page);
    await page.goto(`${BASE}/login`);
    await page.getByRole("button", { name: "English", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Sign in to your desk" })).toBeVisible();
    await expect(page.locator("html")).toHaveAttribute("lang", "en");
    await expect(page).toHaveTitle("Sign in · KairoTrade");
    await expect(page.getByRole("button", { name: "English", exact: true })).toHaveCount(0);
    await page.getByLabel("Email address").fill("not-an-email");
    await page.getByLabel("Password", { exact: true }).fill("test-password-123");
    await page.getByRole("button", { name: "Sign in to your desk", exact: true }).click();
    await expect(page.getByRole("alert")).toHaveText("Enter a valid email address.");
    await expect(page.locator("form")).toHaveAttribute("novalidate", "");
    await page.getByRole("button", { name: "Chinese", exact: true }).click();
    await expect(page.getByRole("heading", { name: "登录工作台" })).toBeVisible();
    expect(mock.requests.filter((item) => item.grant === "password")).toHaveLength(0);
  });

  test("已登录用户打开登录页会被送回安全的 next 地址", async ({ page }) => {
    const mock = await mockAuth(page);
    const stored = JSON.stringify(session());
    await page.addInitScript((value) => localStorage.setItem("sb-auth-auth-token", value), stored);
    await page.goto(`${BASE}/login?next=%2Fconnections`);
    await expect(page).toHaveURL(`${BASE}/connections`);
    await page.goto(`${BASE}/login?next=%2F%2Fevil.invalid`);
    await expect(page).toHaveURL(`${BASE}/`);
    expect(mock.blocked).toEqual([]);
  });

  test("注册使用邮箱确认回调且未确认前不伪造已登录", async ({ page }) => {
    const mock = await mockAuth(page);
    await page.goto(`${BASE}/login`);
    await page.getByRole("button", { name: "创建账户", exact: true }).click();
    await credentials(page);
    await page.getByRole("button", { name: "创建账户", exact: true }).click();
    await expect(page.getByRole("status")).toContainText("请查收确认邮件");
    await expect(page).toHaveURL(`${BASE}/login`);
    const signup = mock.requests.find((item) => item.path.endsWith("/signup"));
    expect(signup.body.code_challenge_method).toBe("s256");
    expect(new URL(signup.url).searchParams.get("redirect_to")).toBe(
      `${BASE}/auth/callback`,
    );
    expect(mock.blocked).toEqual([]);
  });

  test("Google 登录使用 S256 PKCE 和固定同源回调而不访问真实提供商", async ({
    page,
  }) => {
    const mock = await mockAuth(page);
    await page.goto(`${BASE}/login?next=https%3A%2F%2Fevil.invalid`);
    await page.getByRole("button", { name: "使用 Google 继续" }).click();
    await expect
      .poll(() =>
        mock.requests.some((item) => item.path.endsWith("/authorize")),
      )
      .toBe(true);
    const request = mock.requests.find((item) =>
      item.path.endsWith("/authorize"),
    );
    const url = new URL(request.url);
    expect(url.searchParams.get("provider")).toBe("google");
    expect(url.searchParams.get("redirect_to")).toBe(`${BASE}/auth/callback`);
    expect(url.searchParams.get("code_challenge_method")).toBe("s256");
    expect(url.searchParams.get("code_challenge")).toMatch(
      /^[A-Za-z0-9_-]{43}$/,
    );
    expect(mock.blocked).toEqual([]);
  });

  test("密码重置邮件请求使用恢复回调且没有真实发送", async ({ page }) => {
    const mock = await mockAuth(page);
    await page.goto(`${BASE}/login`);
    await page.getByRole("button", { name: "忘记密码？" }).click();
    await page.getByLabel("邮箱地址").fill("test@example.com");
    await page.getByRole("button", { name: "发送重置邮件" }).click();
    await expect(page.getByRole("status")).toContainText("若邮箱已注册");
    const request = mock.requests.find((item) =>
      item.path.endsWith("/recover"),
    );
    expect(new URL(request.url).searchParams.get("redirect_to")).toBe(
      `${BASE}/auth/callback?recovery=1`,
    );
    expect(request.body.code_challenge_method).toBe("s256");
    expect(mock.blocked).toEqual([]);
  });

  test("恢复回调仅交换一次授权码，校验确认密码后更新账户", async ({ page }) => {
    const mock = await mockAuth(page, {
      verifier: "test-code-verifier/recovery",
    });
    await page.goto(`${BASE}/auth/callback?code=test-recovery-code`);
    await expect(page.getByLabel("新密码", { exact: true })).toBeVisible();
    await expect(page).toHaveURL(`${BASE}/auth/callback?recovery=1`);
    await page.getByLabel("新密码", { exact: true }).fill("new-test-password");
    await page
      .getByLabel("确认新密码", { exact: true })
      .fill("different-password");
    await page.getByRole("button", { name: "保存新密码" }).click();
    await expect(page.getByRole("alert")).toContainText("两次输入的密码不一致");
    expect(mock.requests.filter((item) => item.method === "PUT")).toHaveLength(
      0,
    );
    await page
      .getByLabel("确认新密码", { exact: true })
      .fill("new-test-password");
    await page.getByRole("button", { name: "保存新密码" }).click();
    await expect(page.getByRole("status")).toContainText("密码已更新");
    expect(mock.requests.filter((item) => item.grant === "pkce")).toHaveLength(
      1,
    );
    expect(
      mock.requests.filter(
        (item) => item.method === "PUT" && item.path.endsWith("/user"),
      ),
    ).toHaveLength(1);
    await page.getByRole("button", { name: "进入工作台" }).click();
    await expect(page).toHaveURL(`${BASE}/`);
    expect(mock.blocked).toEqual([]);
  });

  test("过期回调不会显示成功或进入密码表单，并移除敏感查询参数", async ({
    page,
  }) => {
    const mock = await mockAuth(page, {
      verifier: "test-code-verifier",
      tokenError: { code: "flow_state_expired", msg: "Flow state expired" },
    });
    await page.goto(`${BASE}/auth/callback?code=expired-code&recovery=1`);
    await expect(page.getByRole("alert")).toContainText("登录链接已失效");
    await expect(page.getByLabel("新密码", { exact: true })).toHaveCount(0);
    await expect(page).toHaveURL(`${BASE}/auth/callback`);
    expect(mock.requests.filter((item) => item.grant === "pkce")).toHaveLength(
      1,
    );
    expect(mock.blocked).toEqual([]);
  });

  test("在另一个浏览器打开确认链接时给出同一浏览器提示和重新获取入口，品牌块与登录页一致", async ({ page }) => {
    const mock = await mockAuth(page);
    await page.goto(`${BASE}/auth/callback?code=other-browser-code`);
    const alert = page.getByRole("alert");
    await expect(alert).toContainText("登录链接已失效");
    await expect(alert).toContainText("请在发起登录的同一浏览器中打开");
    const resend = page.getByRole("link", { name: "重新获取链接", exact: true });
    await expect(resend).toHaveAttribute("href", "/login");
    await expect(page.locator(".auth-brand b")).toHaveText("KairoTrade");
    await expect(page.locator(".auth-brand svg.brand-mark")).toBeVisible();
    await expect(page.locator(".auth-brand span")).toHaveCount(0);
    expect(mock.requests.filter((item) => item.grant === "pkce")).toHaveLength(0);
  });

  test("普通 OAuth 回调成功后清理授权码并拒绝站外返回地址", async ({
    page,
  }) => {
    const mock = await mockAuth(page, { verifier: "test-code-verifier" });
    await page.addInitScript(() =>
      sessionStorage.setItem("kairo-auth-return", "//evil.invalid/path"),
    );
    await page.goto(`${BASE}/auth/callback?code=test-oauth-code`);
    await expect(page).toHaveURL(`${BASE}/`);
    expect(mock.requests.filter((item) => item.grant === "pkce")).toHaveLength(
      1,
    );
    expect(mock.blocked).toEqual([]);
  });

  test("英语账户文案与手机布局保持可用", async ({ page }) => {
    const mock = await mockAuth(page, { lang: "en" });
    await page.setViewportSize({ width: 375, height: 812 });
    await page.goto(`${BASE}/login`);
    await expect(
      page.getByRole("heading", { name: "Sign in to your desk" }),
    ).toBeVisible();
    await expect(page.getByLabel("Email address")).toHaveAttribute(
      "autocomplete",
      "email",
    );
    await expect(page.getByLabel("Password", { exact: true })).toHaveAttribute(
      "autocomplete",
      "current-password",
    );
    await page.getByRole("button", { name: "Forgot password?" }).click();
    await expect(
      page.getByRole("heading", { name: "Reset password" }),
    ).toBeVisible();
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
    expect(mock.blocked).toEqual([]);
  });
});

const PUBLIC_KEY = "sb_publishable_browser_fixture_only";
function runtimeAuth(providers = { google: true, apple: false, email: true }) {
  return { configured: true, url: AUTH, publishableKey: PUBLIC_KEY, providers };
}

test.describe("运行时 OAuth 配置", () => {
  test("启动先读取公开配置，得到配置后才启用真实SDK的S256 OAuth流程", async ({
    page,
  }) => {
    let pending;
    let ready = false;
    const mock = await mockAuth(page, {
      runtime: true,
      configRoute: (route) => {
        if (ready) return route.fulfill({ json: { auth: runtimeAuth() } });
        pending = route;
      },
    });
    await page.goto(`${BASE}/login?next=%2Fconnections`);
    await expect(page.getByRole("status")).toHaveText("正在加载登录配置…");
    await expect(
      page.getByRole("button", { name: "使用 Google 继续", exact: true }),
    ).toHaveCount(0);
    await expect.poll(() => Boolean(pending)).toBe(true);
    ready = true;
    await pending.fulfill({ json: { auth: runtimeAuth() } });
    await expect(
      page.getByRole("button", { name: "使用 Google 继续", exact: true }),
    ).toBeEnabled();
    expect(mock.configReads).toEqual(["GET"]);
    expect(mock.requests).toEqual([]);
    await page
      .getByRole("button", { name: "使用 Google 继续", exact: true })
      .click();
    await expect
      .poll(
        () =>
          mock.requests.filter((request) => request.path.endsWith("/authorize"))
            .length,
      )
      .toBe(1);
    const url = new URL(
      mock.requests.find((request) => request.path.endsWith("/authorize")).url,
    );
    expect(url.searchParams.get("provider")).toBe("google");
    expect(url.searchParams.get("code_challenge_method")).toBe("s256");
    expect(url.searchParams.get("code_challenge")).toMatch(
      /^[A-Za-z0-9_-]{43}$/,
    );
    expect(url.searchParams.get("redirect_to")).toBe(`${BASE}/auth/callback`);
    await page.goto(`${BASE}/auth/callback?code=runtime-oauth-code`);
    await expect(page).toHaveURL(`${BASE}/connections`);
    await expect(
      page.getByRole("heading", { name: "连接中心", exact: true }),
    ).toBeVisible();
    const exchanges = mock.requests.filter(
      (request) => request.grant === "pkce",
    );
    expect(exchanges).toHaveLength(1);
    expect(exchanges[0].body.auth_code).toBe("runtime-oauth-code");
    expect(exchanges[0].body.code_verifier).toBeTruthy();
    expect(mock.blocked).toEqual([]);
  });
  test("登录方式遵循服务端开关，邮箱会话保持既有安全回跳", async ({ page }) => {
    const mock = await mockAuth(page, {
      runtime: true,
      runtimeAuth: runtimeAuth({ google: false, apple: false, email: true }),
    });
    await page.goto(`${BASE}/login?next=%2Fconnections`);
    await expect(page.getByLabel("邮箱地址", { exact: true })).toBeEnabled();
    await expect(
      page.getByRole("button", { name: "使用 Google 继续", exact: true }),
    ).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "使用 Apple 继续", exact: true }),
    ).toHaveCount(0);
    await credentials(page);
    await page.getByRole("button", { name: "登录工作台", exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/connections`);
    expect(
      mock.requests.filter((request) => request.grant === "password"),
    ).toHaveLength(1);
    expect(mock.blocked).toEqual([]);
  });
  test("Apple只有明确启用时才展示，未启用邮箱不会保留可提交表单", async ({
    page,
  }) => {
    const mock = await mockAuth(page, {
      runtime: true,
      runtimeAuth: runtimeAuth({ google: false, apple: true, email: false }),
    });
    await page.goto(`${BASE}/login`);
    await expect(
      page.getByRole("button", { name: "使用 Apple 继续", exact: true }),
    ).toBeEnabled();
    await expect(
      page.getByRole("button", { name: "使用 Google 继续", exact: true }),
    ).toHaveCount(0);
    await expect(page.getByLabel("邮箱地址", { exact: true })).toHaveCount(0);
    expect(mock.requests).toEqual([]);
  });
  const encode = (value) =>
    Buffer.from(JSON.stringify(value)).toString("base64url");
  const serviceKey = `${encode({ alg: "HS256", typ: "JWT" })}.${encode({ role: "service_role" })}.fake_signature`;
  for (const [name, key] of [
    ["secret密钥", "sb_secret_never_for_browser"],
    ["service_role密钥", serviceKey],
  ])
    test(`${name}被拒绝且不创建认证请求`, async ({ page }) => {
      const mock = await mockAuth(page, {
        runtime: true,
        runtimeAuth: { ...runtimeAuth(), publishableKey: key },
      });
      await page.goto(`${BASE}/login`);
      await expect(page.getByRole("alert")).toContainText("登录配置无效");
      await expect(
        page.getByRole("button", { name: "登录工作台", exact: true }),
      ).toBeDisabled();
      await expect(page.locator("body")).not.toContainText(key);
      expect(mock.requests).toEqual([]);
      expect(mock.blocked).toEqual([]);
    });
  test("带凭据或非HTTPS的公开项目地址被拒绝，旧anon公钥可正常初始化", async ({
    page,
  }) => {
    const options = {
      runtime: true,
      runtimeAuth: {
        ...runtimeAuth(),
        url: "https://username:password@auth.test.invalid",
      },
    };
    const mock = await mockAuth(page, options);
    await page.goto(`${BASE}/login`);
    await expect(page.getByRole("alert")).toContainText("登录配置无效");
    expect(mock.requests).toEqual([]);
    options.runtimeAuth = { ...runtimeAuth(), url: "http://auth.test.invalid" };
    await page.reload();
    await expect(page.getByRole("alert")).toContainText("登录配置无效");
    expect(mock.requests).toEqual([]);
    options.runtimeAuth = {
      ...runtimeAuth(),
      publishableKey: `${encode({ alg: "HS256", typ: "JWT" })}.${encode({ role: "anon" })}.fake_signature`,
    };
    await page.reload();
    await expect(
      page.getByRole("button", { name: "登录工作台", exact: true }),
    ).toBeEnabled();
    expect(mock.blocked).toEqual([]);
  });
  test("受保护的运行时无效配置不会回退到旧构建配置", async ({ page }) => {
    const mock = await mockAuth(page, {
      runtime: true,
      build: { url: AUTH, key: PUBLIC_KEY },
      runtimeAuth: {
        configured: false,
        url: null,
        publishableKey: null,
        providers: { google: false, apple: false, email: false },
        reason: "invalid_public_configuration",
      },
    });
    await page.goto(`${BASE}/login`);
    await expect(page.getByRole("alert")).toContainText("登录配置无效");
    await expect(
      page.getByRole("button", { name: "登录工作台", exact: true }),
    ).toBeDisabled();
    expect(mock.requests).toEqual([]);
  });
  test("旧服务没有运行时项目配置时仍接受验证过的公开构建配置", async ({
    page,
  }) => {
    const mock = await mockAuth(page, {
      runtime: true,
      build: { url: AUTH, key: PUBLIC_KEY },
      runtimeAuth: {
        configured: false,
        url: null,
        publishableKey: null,
        providers: { google: false, apple: false, email: false },
        reason: "missing_configuration",
      },
    });
    await page.goto(`${BASE}/login`);
    await expect(page.getByLabel("邮箱地址", { exact: true })).toBeEnabled();
    await expect(page.getByRole("alert")).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "使用 Google 继续", exact: true }),
    ).toBeEnabled();
    expect(mock.requests).toEqual([]);
  });
  test("配置接口失败显示真实原因，重新检查后使用新增配置", async ({ page }) => {
    const options = {
      runtime: true,
      build: { url: "", key: "" },
      configStatus: 503,
    };
    const mock = await mockAuth(page, options);
    await page.goto(`${BASE}/login`);
    await expect(page.getByRole("alert")).toContainText("登录配置读取失败");
    await expect(
      page.getByRole("button", { name: "登录工作台", exact: true }),
    ).toBeDisabled();
    options.configStatus = 200;
    options.runtimeAuth = runtimeAuth();
    await page.getByRole("button", { name: "重新检查", exact: true }).click();
    await expect(
      page.getByRole("button", { name: "使用 Google 继续", exact: true }),
    ).toBeEnabled();
    expect(mock.configReads).toEqual(["GET", "GET"]);
    expect(mock.requests).toEqual([]);
  });
  const storeSession = (page) =>
    page.addInitScript(
      (value) => localStorage.setItem("sb-auth-auth-token", value),
      JSON.stringify(session()),
    );
  test("有构建配置时 /api/config 中断也不会把已登录用户降为访客", async ({ page }) => {
    const mock = await mockAuth(page, {
      runtime: true,
      build: { url: AUTH, key: PUBLIC_KEY },
      configRoute: (route) => route.abort(),
    });
    await storeSession(page);
    await page.goto(`${BASE}/login?next=%2Fconnections`);
    await expect(page).toHaveURL(`${BASE}/connections`);
    expect(await signedIn(page)).toBe(true);
    await expect(page.getByText("登录服务暂时不可用")).toHaveCount(0);
    expect(mock.blocked).toEqual([]);
  });
  test("PostgREST 请求带 apikey 和已存会话的 access token，会话键沿用 sb-<项目>-auth-token", async ({ page }) => {
    const stored = session();
    const mock = await mockAuth(page, {
      runtime: true,
      build: { url: AUTH, key: PUBLIC_KEY },
      configRoute: (route) => route.abort(),
    });
    await page.addInitScript((value) => localStorage.setItem("sb-auth-auth-token", value), JSON.stringify(stored));
    await page.goto(`${BASE}/connections`);
    await expect.poll(() => mock.restCalls.length).toBeGreaterThan(0);
    expect(mock.restCalls[0]).toEqual({
      path: "/rest/v1/user_settings",
      apikey: PUBLIC_KEY,
      authorization: `Bearer ${stored.access_token}`,
    });
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem("sb-auth-auth-token")).access_token)).toBe(stored.access_token);
    expect(mock.requests).toEqual([]);
    expect(mock.blocked).toEqual([]);
  });
  test("有构建配置时慢响应不阻塞登录态，运行时配置到达后覆盖构建配置", async ({ page }) => {
    let pending;
    const mock = await mockAuth(page, {
      runtime: true,
      build: { url: AUTH, key: PUBLIC_KEY },
      configRoute: (route) => { pending = route; },
    });
    await storeSession(page);
    await page.goto(`${BASE}/login?next=%2Fconnections`);
    await expect(page).toHaveURL(`${BASE}/connections`);
    expect(Boolean(pending)).toBe(true);
    const source = () => page.evaluate(async () => {
      const { authConfiguration } = await import("/src/lib/supabase.ts");
      return { source: authConfiguration.source, google: authConfiguration.providers.google };
    });
    expect(await source()).toEqual({ source: "build", google: true });
    await pending.fulfill({ json: { auth: runtimeAuth({ google: false, apple: false, email: true }) } });
    await expect.poll(source).toEqual({ source: "runtime", google: false });
    await expect(page).toHaveURL(`${BASE}/connections`);
    expect(mock.blocked).toEqual([]);
  });
  const invalidRuntime = {
    configured: false,
    url: null,
    publishableKey: null,
    providers: { google: false, apple: false, email: false },
    reason: "invalid_public_configuration",
  };
  test("构建配置已启用后，晚到的无效运行时配置不会清空客户端，用户仍可退出登录", async ({ page }) => {
    let pending;
    const mock = await mockAuth(page, {
      runtime: true,
      build: { url: AUTH, key: PUBLIC_KEY },
      configRoute: (route) => { pending = route; },
    });
    await storeSession(page);
    await page.goto(`${BASE}/connections`);
    await expect.poll(() => signedIn(page)).toBe(true);
    await page.waitForTimeout(1800);
    expect(Boolean(pending)).toBe(true);
    await pending.fulfill({ json: { auth: invalidRuntime } });
    await expect.poll(() => page.evaluate(async () => (await import("/src/lib/supabase.ts")).authConfiguration.reason)).toBe("invalid_public_configuration");
    expect(await page.evaluate(async () => {
      const { supabase, authConfiguration } = await import("/src/lib/supabase.ts");
      return { client: Boolean(supabase), configured: authConfiguration.configured, source: authConfiguration.source };
    })).toEqual({ client: true, configured: true, source: "build" });
    expect(await signedIn(page)).toBe(true);
    const dialog = await openSettingsDialog(page);
    await dialog.getByRole("button", { name: "账户", exact: true }).click();
    await dialog.getByRole("button", { name: "退出登录", exact: true }).click();
    await expect(page).toHaveURL(/\/login/);
    expect(await signedIn(page)).toBe(false);
    expect(mock.requests.some((request) => request.path.endsWith("/logout"))).toBe(true);
    expect(mock.blocked).toEqual([]);
  });
  test("晚到的运行时配置指向另一个项目时，旧项目的客户端停止自动刷新，界面一致退回未登录", async ({ page }) => {
    await page.clock.install();
    let pending;
    const mock = await mockAuth(page, {
      runtime: true,
      build: { url: AUTH, key: PUBLIC_KEY },
      configRoute: (route) => { pending = route; },
    });
    // Expires in 200 s, so the old client's auto-refresh becomes due about 110 s after the switch.
    const nearExpiry = { ...session(), expires_at: Math.floor(Date.now() / 1000) + 200, expires_in: 200 };
    await page.addInitScript((value) => localStorage.setItem("sb-auth-auth-token", value), JSON.stringify(nearExpiry));
    await page.goto(`${BASE}/connections`);
    await expect.poll(() => signedIn(page)).toBe(true);
    await page.clock.fastForward(2000);
    expect(Boolean(pending)).toBe(true);
    const tokenCalls = () => mock.requests.filter((request) => request.path.endsWith("/token")).length;
    expect(tokenCalls()).toBe(0);
    await pending.fulfill({ json: { auth: { ...runtimeAuth(), url: "https://auth-b.test.invalid" } } });
    await expect.poll(() => page.evaluate(async () => (await import("/src/lib/supabase.ts")).authConfiguration.source)).toBe("runtime");
    await expect.poll(() => signedIn(page)).toBe(false);
    await page.clock.runFor(150000);
    expect(tokenCalls()).toBe(0);
    const dialog = await openSettingsDialog(page);
    await dialog.getByRole("button", { name: "账户", exact: true }).click();
    await expect(dialog.getByRole("heading", { name: "未登录", exact: true })).toBeVisible();
    await expect(dialog.getByRole("button", { name: "退出登录", exact: true })).toHaveCount(0);
  });
  test("晚到的运行时配置指向首段域名相同的另一个项目时，旧项目的会话不会被新项目读到", async ({ page }) => {
    let pending;
    const mock = await mockAuth(page, {
      runtime: true,
      build: { url: AUTH, key: PUBLIC_KEY },
      configRoute: (route) => { pending = route; },
    });
    await page.addInitScript((value) => localStorage.setItem("sb-auth-auth-token", value), JSON.stringify(session()));
    await page.goto(`${BASE}/connections`);
    await expect.poll(() => signedIn(page)).toBe(true);
    await page.waitForTimeout(1800);
    expect(Boolean(pending)).toBe(true);
    await pending.fulfill({ json: { auth: { ...runtimeAuth(), url: "https://auth.other.test.invalid" } } });
    await expect.poll(() => page.evaluate(async () => (await import("/src/lib/supabase.ts")).authConfiguration.source)).toBe("runtime");
    await expect.poll(() => signedIn(page)).toBe(false);
    // The new client works under its own key, so the old project's stored session is neither read nor overwritten.
    expect(await page.evaluate(() => Boolean(localStorage.getItem("sb-auth-auth-token")))).toBe(true);
    expect(await page.evaluate(() => localStorage.getItem("sb-auth.other.test.invalid-auth-token"))).toBeNull();
    expect(mock.blocked).toEqual([]);
  });
  test("没有构建配置时无效运行时配置仍使登录不可用", async ({ page }) => {
    const mock = await mockAuth(page, {
      runtime: true,
      build: { url: "", key: "" },
      runtimeAuth: invalidRuntime,
    });
    await page.goto(`${BASE}/login`);
    await expect(page.getByRole("alert")).toContainText("登录配置无效");
    await expect(page.getByRole("button", { name: "登录工作台", exact: true })).toBeDisabled();
    expect(mock.requests).toEqual([]);
  });
  test("没有构建配置时 /api/config 失败先显示降级提示，后台重试成功后登录态恢复", async ({ page }) => {
    await page.clock.install();
    let reads = 0;
    const mock = await mockAuth(page, {
      runtime: true,
      build: { url: "", key: "" },
      configRoute: (route) => ++reads === 1
        ? route.fulfill({ status: 503, json: { error: "down" } })
        : route.fulfill({ json: { auth: runtimeAuth() } }),
    });
    await storeSession(page);
    await page.goto(`${BASE}/connections`);
    await expect(page.getByRole("status").filter({ hasText: "登录服务暂时不可用" })).toBeVisible();
    expect(await signedIn(page)).toBe(false);
    await page.clock.fastForward(2000);
    await expect(page.getByText("登录服务暂时不可用")).toHaveCount(0);
    await expect.poll(() => signedIn(page)).toBe(true);
    expect(reads).toBe(2);
    expect(mock.blocked).toEqual([]);
  });
});

async function mockNativePlatform(page, launchUrl = null) {
  await page.addInitScript((url) => {
    window.nativeAuthTest = { launchUrl: url, opened: [], closed: 0, listener: null };
  }, launchUrl);
  await page.route('**/@capacitor_core.js*', (route) => route.fulfill({
    contentType: 'application/javascript',
    body: "export const Capacitor={isNativePlatform:()=>true,getPlatform:()=> 'ios'};",
  }));
  await page.route('**/@capacitor_app.js*', (route) => route.fulfill({
    contentType: 'application/javascript',
    body: `export const App={
      addListener:async(name,fn)=>{window.nativeAuthTest.listener=fn;return {remove:async()=>{if(window.nativeAuthTest.listener===fn)window.nativeAuthTest.listener=null}}},
      getLaunchUrl:async()=>({url:window.nativeAuthTest.launchUrl})
    };`,
  }));
  await page.route('**/@capacitor_browser.js*', (route) => route.fulfill({
    contentType: 'application/javascript',
    body: `export const Browser={open:async({url})=>{window.nativeAuthTest.opened.push(url)},close:async()=>{window.nativeAuthTest.closed++}};`,
  }));
}

test('native OAuth stays in the app and opens the system browser with PKCE', async ({ page }) => {
  await mockAuth(page);
  await mockNativePlatform(page);
  await page.goto(`${BASE}/login`);
  await page.getByRole('button', { name: '使用 Google 继续' }).click();
  await expect.poll(() => page.evaluate(() => window.nativeAuthTest.opened.length)).toBe(1);
  const opened = new URL(await page.evaluate(() => window.nativeAuthTest.opened[0]));
  expect(opened.origin).toBe(AUTH);
  expect(opened.searchParams.get('redirect_to')).toBe('priceaction://auth-callback');
  expect(opened.searchParams.get('code_challenge_method')).toBe('s256');
  expect(opened.searchParams.get('code_challenge')).toBeTruthy();
  await expect(page).toHaveURL(`${BASE}/login`);
  await expect(page.locator('html')).toHaveAttribute('data-platform', 'ios');
});

test('native callbacks reject lookalike destinations and exchange a warm callback once', async ({ page }) => {
  const { requests } = await mockAuth(page, { verifier: 'test-verifier' });
  await mockNativePlatform(page);
  await page.goto(`${BASE}/login`);
  await expect.poll(() => page.evaluate(() => Boolean(window.nativeAuthTest.listener))).toBe(true);
  for (const url of ['priceaction://auth-callback.attacker/?code=bad', 'priceaction://auth-callback/extra?code=bad', 'priceaction://user@auth-callback?code=bad', 'https://auth-callback/?code=bad']) {
    await page.evaluate((url) => window.nativeAuthTest.listener({ url }), url);
  }
  expect(requests.filter((r) => r.grant === 'pkce')).toHaveLength(0);
  await page.evaluate(() => {
    window.nativeAuthTest.listener({ url: 'priceaction://auth-callback?code=native-warm-code' });
    window.nativeAuthTest.listener({ url: 'priceaction://auth-callback?code=native-warm-code' });
  });
  await expect(page).toHaveURL(`${BASE}/`);
  expect(requests.filter((r) => r.grant === 'pkce')).toHaveLength(1);
  await expect.poll(() => page.evaluate(() => window.nativeAuthTest.closed)).toBeGreaterThan(0);
});

test('native cold-start callback exchanges its code before returning to the workspace', async ({ page }) => {
  const { requests } = await mockAuth(page, { verifier: 'test-verifier' });
  await mockNativePlatform(page, 'priceaction://auth-callback?code=native-cold-code');
  await page.goto(`${BASE}/login`);
  await expect(page).toHaveURL(`${BASE}/`);
  expect(requests.filter((r) => r.grant === 'pkce')).toHaveLength(1);
});

test('iPhone home-screen login retains HTTPS web callbacks and S256 PKCE', async ({ page }) => {
  const mock = await mockAuth(page);
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'standalone', { value: true });
    Object.defineProperty(navigator, 'userAgent', { value: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)' });
  });
  await page.goto(`${BASE}/login`);
  await expect(page.locator('html')).toHaveAttribute('data-ios-standalone', 'true');
  await page.getByRole('button', { name: '使用 Google 继续' }).click();
  await expect.poll(() => mock.requests.some(request => request.path.endsWith('/authorize'))).toBe(true);
  const url = new URL(mock.requests.find(request => request.path.endsWith('/authorize')).url);
  expect(url.searchParams.get('redirect_to')).toBe(`${BASE}/auth/callback`);
  expect(url.searchParams.get('code_challenge_method')).toBe('s256');
});

test('native callback failure returns to /login with a visible notice', async ({ page }) => {
  await mockAuth(page, { verifier: 'test-verifier', tokenError: { code: 'flow_state_expired', msg: 'Flow state expired' } });
  await mockNativePlatform(page);
  await page.goto(`${BASE}/login`);
  await expect.poll(() => page.evaluate(() => Boolean(window.nativeAuthTest.listener))).toBe(true);
  await page.evaluate(() => window.nativeAuthTest.listener({ url: 'priceaction://auth-callback?code=native-expired-code' }));
  await expect(page.getByRole('alert')).toContainText('登录链接已失效');
  await expect(page).toHaveURL(`${BASE}/login`);
});

test.describe('API rejects a stored session', () => {
  const { mockAccount } = require('./helpers/account');
  async function setup(page, account, ticket) {
    await page.addInitScript(() => localStorage.setItem('ab-lang', 'zh'));
    await mockAccount(page, account);
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'fixture' } }));
    const tickets = [];
    await page.route('**/api/live/ticket', route => { tickets.push(route.request().headers().authorization); return ticket(route); });
    const logins = [];
    page.on('framenavigated', frame => { if (frame === page.mainFrame() && new URL(frame.url()).pathname === '/login') logins.push(frame.url()); });
    await page.goto(`${BASE}/plan`);
    await expect(page.getByRole('heading', { level: 1, name: '交易计划' })).toBeVisible();
    await expect(page.getByRole('button', { name: '账户设置' })).toBeVisible();
    return { tickets, logins };
  }

  test('a 401 that survives one refresh signs out locally and opens /login once, without a loop or a trapped back button', async ({ page }) => {
    const { tickets, logins } = await setup(page, {}, route => route.fulfill({ status: 401, json: { error: 'unauthorized' } }));
    await page.getByRole('link', { name: '市场', exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/login?next=%2F`);
    await page.waitForTimeout(1500);
    expect(logins).toHaveLength(1);
    expect(tickets.length).toBeGreaterThan(0);
    expect(await page.evaluate(() => window.__refreshCalls)).toBeGreaterThan(0);
    expect(await page.evaluate(() => window.__signOutScopes)).toEqual(['local']);
    await expect(page).toHaveURL(`${BASE}/login?next=%2F`);
    await page.goBack();
    await expect(page).toHaveURL(`${BASE}/plan`);
    await page.waitForTimeout(800);
    await expect(page).toHaveURL(`${BASE}/plan`);
    expect(logins).toHaveLength(1);
  });

  test('a burst of 401 events navigates once and /login itself never redirects', async ({ page }) => {
    const { logins } = await setup(page, {}, route => route.fulfill({ status: 503, json: {} }));
    await page.evaluate(() => { for (let i = 0; i < 5; i++) window.dispatchEvent(new CustomEvent('kairo:sign-in-required', { detail: {} })); });
    await expect(page).toHaveURL(`${BASE}/login?next=%2Fplan`);
    await page.evaluate(() => window.dispatchEvent(new CustomEvent('kairo:sign-in-required', { detail: {} })));
    await page.waitForTimeout(800);
    expect(logins).toHaveLength(1);
    expect(await page.evaluate(() => window.__signOutScopes)).toEqual(['local']);
  });

  test('a 401 that a refreshed token clears retries once and keeps the session', async ({ page }) => {
    const { tickets, logins } = await setup(page, { refreshedToken: 'fresh-token' }, route =>
      route.request().headers().authorization === 'Bearer fresh-token'
        ? route.fulfill({ json: { ticket: 'fixture-ticket' } })
        : route.fulfill({ status: 401, json: { error: 'unauthorized' } }));
    await page.getByRole('link', { name: '市场', exact: true }).click();
    await expect.poll(() => tickets).toContain('Bearer fresh-token');
    await page.waitForTimeout(800);
    expect(tickets[0]).toBe('Bearer fixture-account-token');
    expect(logins).toHaveLength(0);
    await expect(page).toHaveURL(`${BASE}/`);
    expect(await page.evaluate(() => window.__signOutScopes)).toBeUndefined();
  });
});
