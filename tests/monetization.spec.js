const { mockAccount } = require('./helpers/account');
const { chooseSelect } = require('./helpers/select');
const { test, expect } = require('@playwright/test');
const { expectDialogContract } = require('./helpers/layout-guard');

const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
const AFDIAN = 'https://afdian.example/a/kairotrade';
const EXPIRES = '2026-11-20T12:00:00Z';
const localDate = iso => { const d = new Date(iso); return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`; };

// Server shapes after the model rename (feat/paid-plan-model); `legacy*` fixtures are the shapes before it.
const base = {
  enabled: true, balance: 0, balanceUnits: 1234567890, reservedUnits: 0, currency: 'CNY', unitsPerYuan: 100000000,
  freeModelRemaining: 0, freeQuestionsRemaining: 10, dailyFreeQuestionsLimit: 10, model: 'kairo-low',
};
const pro = { ...base, plan: 'pro', planLabel: 'Pro', planExpiresAt: EXPIRES, planFlashRemaining: 100, planFlashLimit: 100, planStrongRemaining: 0, planStrongLimit: 0 };
const max = { ...base, plan: 'max', planLabel: 'Max', planExpiresAt: EXPIRES, planFlashRemaining: 12, planFlashLimit: 200, planStrongRemaining: 3, planStrongLimit: 20 };
const packs = { packs: [{ id: 'wallet_cny_1000', label: '1000 Kits', amount: 1000, currency: 'CNY', pips: 100 }, { id: 'wallet_cny_10000', label: '10000 Kits', amount: 10000, currency: 'CNY', pips: 1000 }], payments: { configured: false, methods: [], adaptivePricing: false } };
const plans = [{ id: 'pro', label: 'Pro', priceCny: 50, period: 'month', dailyFlash: 100 }, { id: 'max', label: 'Max', priceCny: 200, period: 'month', dailyFlash: 200, dailyStrong: 20 }];
const basic = { id: 'free', label: 'Basic', priceCny: 0, dailyFlash: 10 };
const withAfdian = { ...packs, afdianUrl: AFDIAN, basic, model: 'kairo-low', plans };
const noAfdian = { ...packs, basic, model: 'kairo-low', plans };
const capabilities = { configured: true, provider: 'kairo-low', model: 'kairo-low', agents: [], connections: [], checkedAt: '2026-10-17T12:00:00.000Z' };
const highAvailable = { ...capabilities, serverProviders: [{ id: 'kairo-high', name: 'kairo-high', available: true, requiresPlan: 'max' }] };
const legacyCredits = { ...base, freeModelRemaining: undefined, model: undefined, freeDeepseekRemaining: 0, freeQuestionsRemaining: 5, dailyFreeQuestionsLimit: 5 };
const legacyBilling = { ...packs, afdianUrl: AFDIAN, plans: [{ id: 'pro', priceCny: 30, period: 'month', dailyFlash: 30 }, { id: 'max', priceCny: 200, period: 'month', dailyFlash: 30, dailyStrong: 20 }] };
const legacyCapabilities = { ...capabilities, provider: 'deepseek', model: 'm', serverProviders: [{ id: 'grok', name: 'Grok', available: true, requiresPlan: 'max' }] };
const sse = events => events.map(event => `data: ${JSON.stringify(event)}\r\n\r\n`).join('') + 'data: [DONE]\r\n\r\n';
const VENDORS = /deepseek|grok|xai|claude|anthropic|openai|gpt|haiku|sonnet|opus|高级模型|标准模型|进阶/i;

async function setup(page, { credits = base, billing = noAfdian, caps = capabilities, theme = 'light' } = {}) {
  const state = { credits, billing, redeem: [], runs: [], chats: [] };
  await page.addInitScript(value => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme-v2', value); }, theme);
  await mockAccount(page);
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未配置此接口。' } }));
  await page.route('**/api/credits', route => route.fulfill({ json: state.credits }));
  await page.route('**/api/packs', route => route.fulfill({ json: state.billing }));
  await page.route('**/api/research/capabilities*', route => route.fulfill({ json: caps }));
  await page.route('**/api/chat', route => {
    state.chats.push(route.request().postDataJSON());
    return state.chatResponse ? route.fulfill(state.chatResponse) : route.fulfill({ contentType: 'text/event-stream', body: sse([{ text: '好' }]) });
  });
  await page.route('**/api/research/run', route => {
    state.runs.push(route.request().postDataJSON());
    return state.runResponse ? route.fulfill(state.runResponse) : route.fulfill({ contentType: 'text/event-stream', body: sse([{ text: '测试回答。' }]) });
  });
  await page.route('**/api/redeem', route => {
    state.redeem.push(route.request().postDataJSON());
    return route.fulfill(state.redeemResponse(state));
  });
  return state;
}

async function openWorkspace(page) {
  await page.goto(`${BASE}/research`);
  await expect(page.locator('.workspace-shell').or(page.locator('.login-bypass'))).toBeVisible();
  const bypass = page.locator('.login-bypass');
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.workspace-shell')).toBeVisible();
}

const plansDialog = page => page.getByRole('dialog', { name: '订阅', exact: true });
const openPlans = async page => {
  await page.locator('.credits-badge').click();
  const dialog = plansDialog(page);
  await expect(dialog.locator('.plan')).toHaveCount(3);
  return dialog;
};
// Resolve a token to the computed colour a real element would get, for theme comparisons.
const tokenColor = (page, token, property = 'color') => page.evaluate(([name, prop]) => {
  const probe = document.createElement('div');
  probe.style[prop] = `var(${name})`;
  document.body.append(probe);
  const value = getComputedStyle(probe)[prop];
  probe.remove();
  return value;
}, [token, property]);
// The current plan carries a badge (read as 当前订阅) and, on a paid plan, a 到期 row; its well has no action.
const expectCurrent = async (dialog, id, until) => {
  const well = dialog.locator(`#plan-${id}`);
  await expect(well.locator('.plan-name .ui-badge [aria-hidden="true"]')).toHaveText('当前');
  await expect(well.locator('.plan-name .ui-badge .ui-visually-hidden')).toHaveText('当前订阅');
  await expect(dialog.locator('.plan-name .ui-badge')).toHaveCount(1);
  await expect(well.getByRole('button')).toHaveCount(0);
  await expect(well.getByRole('link')).toHaveCount(0);
  if (until) {
    await expect(well.locator('dt').last()).toHaveText('到期');
    await expect(well.locator('dd').last()).toHaveText(until);
  } else await expect(well.locator('dt', { hasText: '到期' })).toHaveCount(0);
};
// Exactly one filled plan button, in the well named (or none).
const expectPrimary = async (dialog, id) => {
  await expect(dialog.locator('.plans .ui-button-default')).toHaveCount(id ? 1 : 0);
  if (id) await expect(dialog.locator(`#plan-${id} .ui-button-default`)).toHaveCount(1);
};

test.describe('兑换码', () => {
  test('逐字输入第 12 位时自动提交一次：小写无横线规范化，成功后整行替换，徽章与方案更新', async ({ page }) => {
    const state = await setup(page, { billing: withAfdian });
    state.redeemResponse = s => { s.credits = pro; return { json: { kind: 'pro_month', plan: 'pro', planExpiresAt: EXPIRES, credits: pro } }; };
    await openWorkspace(page);
    await expect(page.locator('.credits-badge')).toHaveText('Basic 10/10');
    const dialog = await openPlans(page);
    const input = dialog.getByLabel('兑换码');
    await expect(input).toHaveAttribute('placeholder', 'KT-XXXX-XXXX-XXXX');
    await input.pressSequentially('7gh2k9qm4tx');
    await expect(input).toHaveValue('7GH2K9QM4TX');
    expect(state.redeem).toHaveLength(0);
    await input.press('e');
    await expect(dialog.getByRole('status')).toHaveText('已开通 Pro');
    expect(state.redeem).toEqual([{ code: 'KT-7GH2-K9QM-4TXE', lang: 'zh' }]);
    await expect(dialog.getByLabel('兑换码')).toHaveCount(0);
    await expect(dialog.getByRole('status')).toBeFocused();
    await expectCurrent(dialog, 'pro', localDate(EXPIRES));
    await expectPrimary(dialog, 'max');
    await expect(page.locator('.credits-badge')).toHaveText('Pro');
    await expect(page.locator('.credits-badge')).toHaveAttribute('title', new RegExp(`Pro 到期 ${localDate(EXPIRES)}`));
    expect(state.redeem).toHaveLength(1);
  });

  test('先输入 KT- 前缀时不会在第 10 位提前提交；粘贴完整码只提交一次', async ({ page }) => {
    const state = await setup(page);
    state.redeemResponse = () => ({ json: { kind: 'kits_10', plan: 'free', kitsAdded: 1000, credits: base } });
    await openWorkspace(page);
    let dialog = await openPlans(page);
    let input = dialog.getByLabel('兑换码');
    await input.pressSequentially('kt-7gh2-k9qm-4tx');
    await expect(input).toHaveValue('KT-7GH2-K9QM-4TX');
    expect(state.redeem).toHaveLength(0);
    await input.press('e');
    await expect(dialog.getByRole('status')).toHaveText('已到账 1,000 Kits');
    expect(state.redeem).toEqual([{ code: 'KT-7GH2-K9QM-4TXE', lang: 'zh' }]);

    await page.keyboard.press('Escape');
    dialog = await openPlans(page);
    input = dialog.getByLabel('兑换码');
    await input.focus();
    await page.keyboard.insertText('KT-9ABC-DEFG-HJKM');
    await expect(dialog.getByRole('status')).toHaveText('已到账 1,000 Kits');
    await page.waitForTimeout(300);
    expect(state.redeem).toEqual([{ code: 'KT-7GH2-K9QM-4TXE', lang: 'zh' }, { code: 'KT-9ABC-DEFG-HJKM', lang: 'zh' }]);
  });

  test('出错后全选粘贴另一个完整码再提交一次；再次粘贴同一个码不重复提交', async ({ page }) => {
    const state = await setup(page);
    state.redeemResponse = () => ({ status: 409, json: { error: 'used', code: 'REDEEM_USED' } });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    const input = dialog.getByLabel('兑换码');
    await input.focus();
    await page.keyboard.insertText('KT-AAAA-BBBB-CCCC');
    await expect(dialog.getByRole('alert')).toHaveText('兑换码已使用');
    await input.selectText();
    await page.keyboard.insertText('KT-DDDD-EEEE-FFFF');
    await expect.poll(() => state.redeem.length).toBe(2);
    await expect(dialog.getByRole('alert')).toHaveText('兑换码已使用');
    await expect(input).toHaveValue('KT-DDDD-EEEE-FFFF');
    await input.selectText();
    await page.keyboard.insertText('KT-DDDD-EEEE-FFFF');
    await page.waitForTimeout(300);
    expect(state.redeem).toEqual([{ code: 'KT-AAAA-BBBB-CCCC', lang: 'zh' }, { code: 'KT-DDDD-EEEE-FFFF', lang: 'zh' }]);
  });

  test('Pro 账号兑换 Kits 码时按 kind 显示到账 Kits，而不是已开通 Pro', async ({ page }) => {
    const state = await setup(page, { credits: pro });
    state.redeemResponse = () => ({ json: { kind: 'kits_10', plan: 'pro', planExpiresAt: EXPIRES, kitsAdded: 1000, credits: pro } });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    await dialog.getByLabel('兑换码').fill('7GH2K9QM4TXE');
    await expect(dialog.getByRole('status')).toHaveText('已到账 1,000 Kits');
    expect(state.redeem).toEqual([{ code: 'KT-7GH2-K9QM-4TXE', lang: 'zh' }]);
  });

  test('O 当作 0 提交；错误是输入框下的一行并与之关联，输入保留，焦点留在对话框', async ({ page }) => {
    const state = await setup(page);
    state.redeemResponse = () => ({ status: 400, json: { error: 'x', code: 'REDEEM_INVALID' } });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    const input = dialog.getByLabel('兑换码');
    await input.fill('7GH2K9QM4TXO');
    await expect(dialog.getByRole('alert')).toHaveText('兑换码无效');
    expect(state.redeem).toEqual([{ code: 'KT-7GH2-K9QM-4TX0', lang: 'zh' }]);
    await expect(input).toHaveValue('7GH2K9QM4TXO');
    await expect(input).toHaveAttribute('aria-invalid', 'true');
    const describedBy = await input.getAttribute('aria-describedby');
    await expect(dialog.locator(`[id="${describedBy}"]`)).toHaveText('兑换码无效');
    expect(await dialog.evaluate(box => box.contains(document.activeElement))).toBe(true);
  });

  test('REDEEM_NOT_APPLICABLE 显示当前已是 Max', async ({ page }) => {
    const state = await setup(page, { credits: max });
    state.redeemResponse = () => ({ status: 409, json: { error: 'x', code: 'REDEEM_NOT_APPLICABLE' } });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    await dialog.getByLabel('兑换码').fill('7GH2K9QM4TXE');
    await expect(dialog.getByRole('alert')).toHaveText('当前已是 Max，无需兑换 Pro');
  });

  test('格式不对不发请求；已使用、过于频繁、未映射的错误码分别显示对应文案；按钮可重新提交', async ({ page }) => {
    const state = await setup(page);
    let reply;
    state.redeemResponse = () => reply;
    await openWorkspace(page);
    const dialog = await openPlans(page);
    const input = dialog.getByLabel('兑换码');
    const submit = dialog.getByRole('button', { name: '兑换', exact: true });
    await input.fill('KT-1234');
    await submit.click();
    await expect(dialog.getByRole('alert')).toContainText('格式');
    expect(state.redeem).toHaveLength(0);
    for (const [response, text] of [
      [{ status: 409, json: { error: 'used', code: 'REDEEM_USED' } }, '兑换码已使用'],
      [{ status: 429, json: { error: 'slow', code: 'REDEEM_RATE_LIMITED' } }, '尝试过于频繁，请稍后再试'],
      [{ status: 400, json: { error: '服务端原文：活动已结束', code: 'REDEEM_EVENT_OVER' } }, '服务端原文：活动已结束'],
    ]) {
      reply = response;
      await input.fill('');
      await input.fill('7GH2K9QM4TXE');
      await expect(dialog.getByRole('alert')).toHaveText(text);
    }
    expect(state.redeem).toHaveLength(3);
    reply = { status: 409, json: { error: 'used', code: 'REDEEM_USED' } };
    await submit.click();
    await expect(dialog.getByRole('alert')).toHaveText('兑换码已使用');
    expect(state.redeem).toHaveLength(4);
  });

  test('徽章：Basic 显示今日计数和赠送，Pro 与 Max 只显示档位，提示保留到期日', async ({ page }) => {
    const state = await setup(page, { credits: { ...base, freeQuestionsRemaining: 3, welcomeQuestionsRemaining: 2, welcomeQuestionsLimit: 100 } });
    await openWorkspace(page);
    const badge = page.locator('.credits-badge');
    await expect(badge).toHaveText('Basic 3/10 赠送 2');
    await expect(badge.locator('.ui-badge')).toHaveText('Basic');
    await expect(badge).not.toContainText('·');
    const refresh = () => page.evaluate(() => window.dispatchEvent(new CustomEvent('kairo-usage-change', { detail: {} })));
    for (const [credits, name] of [[pro, 'Pro'], [max, 'Max']]) {
      state.credits = credits;
      await refresh();
      await expect(badge).toHaveText(name);
      await expect(badge).toHaveAttribute('title', new RegExp(`${name} 到期 ${localDate(EXPIRES)}`));
      await expect(badge).not.toHaveAttribute('title', /\d+\/\d+/);
    }
  });
});

test.describe('订阅面板', () => {
  test('三个方案并排：价格取自 /api/packs，聊天只写 Basic 的倍数，kairo-high 用强调色，没有厂商名', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await setup(page, { billing: withAfdian });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    await expect(dialog.getByRole('heading', { level: 3 })).toHaveText(['Basic', 'Pro', 'Max']);
    await expect(dialog.locator('.plan-amount')).toHaveText(['¥0', '¥50', '¥200']);
    await expect(dialog.locator('#plan-free .plan-unit')).toHaveCount(0);
    await expect(dialog.locator('#plan-pro .plan-unit')).toHaveText('/月');
    await expect(dialog.locator('#plan-free dt')).toHaveText(['聊天', '分析']);
    await expect(dialog.locator('#plan-free dd')).toHaveText(['Basic', 'kairo-low']);
    await expect(dialog.locator('#plan-pro dd')).toHaveText(['10x Basic', 'kairo-high']);
    await expect(dialog.locator('#plan-max dt')).toHaveText(['聊天', '分析', '聊天模型']);
    await expect(dialog.locator('#plan-max dd')).toHaveText(['20x Basic', 'kairo-high', 'kairo-high']);
    await expect(dialog).not.toContainText(/次\/天|\/天|额度/);
    await expect(dialog).not.toContainText(VENDORS);
    const tops = await dialog.locator('.plan').evaluateAll(wells => wells.map(well => Math.round(well.getBoundingClientRect().top)));
    expect(new Set(tops).size).toBe(1);
    const accent = await tokenColor(page, '--accent');
    for (const value of await dialog.locator('.plan-hi').all()) await expect(value).toHaveCSS('color', accent);
    await expect(dialog.locator('#plan-free dd').last()).not.toHaveCSS('color', accent);
    for (const amount of await dialog.locator('.plan-amount').all()) await expect(amount).toBeInViewport({ ratio: 1 });
    const panels = await dialog.locator('.plan').evaluateAll(elements => elements.map(element => {
      const { paddingTop, paddingLeft, paddingRight } = getComputedStyle(element);
      return [paddingTop, paddingLeft, paddingRight].map(parseFloat);
    }));
    expect(panels.every(panel => panel.every(inset => inset > 0))).toBe(true);

    await page.setViewportSize({ width: 390, height: 1000 });
    const summary = dialog.locator('.plans-price-summary');
    await expect(summary.locator('dt')).toHaveText(['Basic', 'Pro', 'Max']);
    await expect(summary.locator('dd')).toHaveText(['¥0', '¥50/月', '¥200/月']);
    for (const price of await summary.locator('dd').all()) await expect(price).toBeInViewport({ ratio: 1 });
    await expect(dialog.locator('#plan-free dd').last()).toBeInViewport({ ratio: 1 });
    await expect(dialog.locator('.plans-product, .product-layers')).toHaveCount(0);
    await expect(dialog.getByRole('button', { name: /^(合拢|展开)$/ })).toHaveCount(0);
  });

  test('配置爱发电地址时四个付费入口是安全外链，名称说明新窗口；Basic 带当前标记，Pro 是唯一主按钮', async ({ page }) => {
    await setup(page, { billing: withAfdian });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    const links = dialog.getByRole('link');
    await expect(links).toHaveCount(4);
    for (const name of ['在爱发电开通 Pro，新窗口', '在爱发电开通 Max，新窗口', '在爱发电充 ¥10，1,000 Kits，新窗口', '在爱发电充 ¥100，10,000 Kits，新窗口'])
      await expect(dialog.getByRole('link', { name, exact: true })).toBeVisible();
    for (const link of await links.all()) {
      await expect(link).toHaveAttribute('href', AFDIAN);
      await expect(link).toHaveAttribute('target', '_blank');
      await expect(link).toHaveAttribute('rel', /noopener/);
    }
    await expect(dialog.locator('#plan-pro a')).toHaveText('开通');
    await expect(dialog.locator('#plan-pro a')).toHaveClass(/ui-button-default/);
    await expect(dialog.locator('#plan-max a')).toHaveClass(/ui-button-outline/);
    await expect(dialog.locator('.plans-wallet a')).toHaveText(['充 ¥10', '充 ¥100']);
    await expectCurrent(dialog, 'free', null);
    await expectPrimary(dialog, 'pro');
    await expect(dialog.getByText('暂未开放')).toHaveCount(0);
  });

  test('没有爱发电地址时开通按钮禁用并显示暂未开放，没有任何外链', async ({ page }) => {
    await setup(page);
    await openWorkspace(page);
    const dialog = await openPlans(page);
    await expect(dialog.getByRole('link')).toHaveCount(0);
    const closed = dialog.getByRole('button', { name: '暂未开放', exact: true });
    await expect(closed).toHaveCount(2);
    for (const button of await closed.all()) await expect(button).toBeDisabled();
    await expect(dialog.locator('.plans-wallet strong')).toHaveText('1,234.56');
    await expect(dialog.getByRole('button', { name: '自带 API 免费', exact: true })).toBeVisible();
  });

  test('当前为 Pro：Pro 带当前标记和到期行、没有按钮，Basic 无操作，Max 是唯一主按钮', async ({ page }) => {
    await setup(page, { credits: pro, billing: withAfdian });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    await expectCurrent(dialog, 'pro', localDate(EXPIRES));
    await expect(dialog.locator('#plan-pro dt')).toHaveText(['聊天', '分析', '到期']);
    await expect(dialog.locator('#plan-free').getByRole('button')).toHaveCount(0);
    await expect(dialog.locator('#plan-free').getByRole('link')).toHaveCount(0);
    await expect(dialog.locator('#plan-max').getByRole('link', { name: '在爱发电开通 Max，新窗口', exact: true })).toBeVisible();
    await expectPrimary(dialog, 'max');
    await expect(dialog.getByRole('link')).toHaveCount(3);
  });

  test('当前为 Max：三个方案都没有按钮，Max 带当前标记和到期行', async ({ page }) => {
    await setup(page, { credits: max, billing: withAfdian });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    await expectCurrent(dialog, 'max', localDate(EXPIRES));
    await expectPrimary(dialog, null);
    const bottoms = await dialog.locator('.plan').evaluateAll(wells => wells.map(well => Math.round(well.getBoundingClientRect().bottom)));
    expect(new Set(bottoms).size).toBe(1);
    for (const id of ['#plan-free', '#plan-pro']) {
      await expect(dialog.locator(id).getByRole('button')).toHaveCount(0);
      await expect(dialog.locator(id).getByRole('link')).toHaveCount(0);
    }
    await expect(dialog.getByRole('link')).toHaveCount(2);
  });

  test('银行卡支付开通时钱包行只有一个充值按钮，展开后是金额与支付表单', async ({ page }) => {
    await setup(page, { billing: { ...noAfdian, payments: { configured: true, methods: ['card'], adaptivePricing: false } } });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    await expect(dialog.locator('.plans-wallet a')).toHaveCount(0);
    const topUp = dialog.getByRole('button', { name: '充值', exact: true });
    await expect(topUp).toHaveAttribute('aria-expanded', 'false');
    await expect(dialog.getByRole('button', { name: '前往支付' })).toHaveCount(0);
    await topUp.click();
    await expect(topUp).toHaveAttribute('aria-expanded', 'true');
    await expect(dialog.getByRole('button', { name: '前往支付' })).toBeVisible();
    await expect(dialog).toContainText('到账 1,000 Kits');
    // Opening the form and its converter scrolls the pay button into view.
    await dialog.getByRole('button', { name: '汇率换算' }).click();
    await expect(dialog.getByRole('region', { name: '固定汇率换算' })).toBeVisible();
    await expect(dialog.getByRole('button', { name: '前往支付' })).toBeInViewport();
  });

  test('自带 API 免费 关闭订阅并打开设置的模型页', async ({ page }) => {
    await setup(page, { billing: withAfdian });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    await dialog.getByRole('button', { name: '自带 API 免费', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    const settings = page.getByRole('dialog', { name: '设置', exact: true });
    await expect(settings.getByRole('heading', { name: '模型', level: 2 })).toBeVisible();
  });

  test('英文界面显示英文标题、行名和链接名称', async ({ page }) => {
    await setup(page, { billing: withAfdian });
    await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
    await openWorkspace(page);
    await page.locator('.credits-badge').click();
    const dialog = page.getByRole('dialog', { name: 'Plans', exact: true });
    await expect(dialog.locator('.plan')).toHaveCount(3);
    await expect(dialog.locator('#plan-max dt')).toHaveText(['Chat', 'Analysis', 'Chat model']);
    await expect(dialog.locator('#plan-pro .plan-unit')).toHaveText('/mo');
    await expect(dialog.getByLabel('Redeem code')).toBeVisible();
    for (const name of ['Get Pro on afdian, opens in a new tab', 'Get Max on afdian, opens in a new tab', 'Add ¥10 on afdian, 1,000 Kits, opens in a new tab', 'Add ¥100 on afdian, 10,000 Kits, opens in a new tab'])
      await expect(dialog.getByRole('link', { name, exact: true })).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Your own API is free', exact: true })).toBeVisible();
    await expect(dialog).not.toContainText(VENDORS);
  });

  test('390 宽是底部弹层：方案排成横向吸附滚动的一行，下一个露出一截，页面没有横向滚动', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await setup(page, { credits: pro, billing: withAfdian });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    // The sheet enters with a 220 ms translateY + scale transition (ui.css @starting-style); wait for the box to settle, not a fixed sleep.
    await expect.poll(async () => {
      const box = await dialog.boundingBox();
      return { x: Math.round(box.x), width: Math.round(box.width), bottom: Math.round(box.y + box.height) };
    }).toEqual({ x: 0, width: 390, bottom: 844 });
    const row = dialog.locator('.plans');
    await expect(row).toHaveCSS('scroll-snap-type', 'x mandatory');
    const wells = await dialog.locator('.plan').evaluateAll(items => items.map(item => { const r = item.getBoundingClientRect(); return { left: r.left, right: r.right, top: Math.round(r.top), width: r.width }; }));
    expect(new Set(wells.map(well => well.top)).size).toBe(1);
    for (let i = 1; i < wells.length; i++) expect(wells[i].left).toBeGreaterThanOrEqual(wells[i - 1].right - 1);
    const rowWidth = await row.evaluate(el => el.clientWidth - parseFloat(getComputedStyle(el).paddingLeft) - parseFloat(getComputedStyle(el).paddingRight));
    for (const well of wells) expect(Math.abs(well.width / rowWidth - 0.82)).toBeLessThan(0.02);
    expect(await row.evaluate(el => el.scrollWidth > el.clientWidth)).toBe(true);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
    const body = dialog.locator('.ui-dialog-body');
    expect(await body.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
    await expectCurrent(dialog, 'pro', localDate(EXPIRES));
  });

  for (const theme of ['light', 'dark'])
    test(`${theme === 'light' ? '浅色' : '深色'}主题：对话框、方案和 kairo-high 都取自主题色`, async ({ page }) => {
      await setup(page, { billing: withAfdian, theme });
      await openWorkspace(page);
      await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
      const dialog = await openPlans(page);
      await expect(dialog).toHaveCSS('background-color', await tokenColor(page, '--panel', 'backgroundColor'));
      // Plans sit open on the dialog surface: no fill of their own.
      for (const well of await dialog.locator('.plan').all())
        await expect(well).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
      await expect(dialog.locator('.plan-hi').first()).toHaveCSS('color', await tokenColor(page, '--accent'));
      await expect(dialog.locator('#plan-pro a')).toHaveCSS('background-color', await tokenColor(page, '--primary', 'backgroundColor'));
      await expect(dialog.locator('#plan-max a')).toHaveCSS('border-top-color', await tokenColor(page, '--border-strong', 'borderTopColor'));
    });
});

test.describe('订阅面板（触摸）', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  test('390 触摸底部弹层：每个可操作元素至少 44px 高，英文兑换码占位符完整显示', async ({ page }) => {
    await setup(page, { billing: withAfdian });
    await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
    await openWorkspace(page);
    expect(await page.evaluate(() => matchMedia('(pointer: coarse)').matches)).toBe(true);
    await page.locator('.credits-badge').click();
    const dialog = page.getByRole('dialog', { name: 'Plans', exact: true });
    await expect(dialog.locator('.plan')).toHaveCount(3);
    // Layout height (offsetHeight), not boundingBox: the sheet enters with a transform.
    const controls = await dialog.locator('a[href], button, input').evaluateAll(items => items.map(el => [el.getAttribute('aria-label') || el.textContent || el.getAttribute('placeholder'), el.offsetHeight]));
    expect(controls.length).toBe(8); // close, two plan links, input, redeem, two pack links, own API
    for (const [name, height] of controls) expect(height, name).toBeGreaterThanOrEqual(44);
    const input = dialog.getByLabel('Redeem code');
    const fit = await input.evaluate(el => {
      const style = getComputedStyle(el);
      const context = document.createElement('canvas').getContext('2d');
      context.font = style.font;
      return { overflow: el.scrollWidth - el.clientWidth, text: context.measureText(el.placeholder).width, room: el.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight) };
    });
    expect(fit.overflow).toBeLessThanOrEqual(0);
    expect(fit.text).toBeLessThanOrEqual(fit.room);
  });
});

test.describe('kairo-high 模型', () => {
  test('Basic 用户看到禁用的 kairo-high 和 Max 标记；Max 用户选中后请求带 provider 且没有 llm', async ({ page }) => {
    const state = await setup(page, { caps: highAvailable });
    await openWorkspace(page);
    const picker = page.getByRole('combobox', { name: /研究连接/ });
    await picker.click();
    const option = page.getByRole('option').and(page.locator('[data-value="kairo-high"]'));
    await expect(option).toContainText('kairo-high');
    await expect(option.locator('.ui-badge')).toHaveText('Max');
    await expect(option).toHaveAttribute('aria-disabled', 'true');
    await expect(page.getByRole('option').and(page.locator('[data-value="server"]'))).toHaveText('kairo-low');
    await expect(page.getByRole('listbox')).not.toContainText(VENDORS);
    await option.click({ force: true });
    await page.keyboard.press('Escape');
    await expect(picker).toContainText('kairo-low');

    state.credits = max;
    await page.reload();
    await expect(page.locator('.workspace-shell')).toBeVisible();
    await page.locator('.credits-badge').waitFor();
    const maxPicker = page.getByRole('combobox', { name: /研究连接/ });
    await chooseSelect(maxPicker, 'kairo-high');
    await expect(maxPicker).toContainText('kairo-high');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect.poll(() => state.runs.length).toBe(1);
    expect(state.runs[0].provider).toBe('kairo-high');
    expect('llm' in state.runs[0]).toBe(false);
  });

  test('旧服务端没有 serverProviders 时选择器里没有 kairo-high', async ({ page }) => {
    await setup(page);
    await openWorkspace(page);
    await page.getByRole('combobox', { name: /研究连接/ }).click();
    await expect(page.getByRole('option')).toHaveCount(2);
    await expect(page.locator('[data-value="kairo-high"]')).toHaveCount(0);
  });

  async function runWithHigh(page, response) {
    const state = await setup(page, { credits: max, caps: highAvailable, billing: withAfdian });
    state.runResponse = response;
    await page.addInitScript(() => window.addEventListener('kairo:sign-in-required', () => { window.__signIn = (window.__signIn || 0) + 1; }));
    await openWorkspace(page);
    await chooseSelect(page.getByRole('combobox', { name: /研究连接/ }), 'kairo-high');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    return state;
  }

  test('Max 用户在聊天里选了 kairo-high 时请求带 provider，且 503 显示 kairo-high 提示；改回 kairo-low 后不带 provider 且显示中性提示', async ({ page }) => {
    const state = await setup(page, { credits: max, caps: highAvailable });
    await openWorkspace(page);
    await chooseSelect(page.getByRole('combobox', { name: /研究连接/ }), 'kairo-high');
    const chat = () => page.evaluate(async () => {
      const api = await import('/src/lib/api.ts');
      let text = '';
      return api.streamChatAPI({ messages: [{ role: 'user', content: 'hi' }] }, t => { text += t; }).then(() => text, error => error.message);
    });
    expect(await chat()).toBe('好');
    expect(state.chats[0].provider).toBe('kairo-high');
    state.chatResponse = { status: 503, json: { error: 'down', code: 'UPSTREAM_UNAVAILABLE' } };
    expect(await chat()).toBe('kairo-high 暂时不可用，请稍后重试。');
    await page.evaluate(async () => (await import('/src/lib/localModel.ts')).setResearchProvider('server'));
    expect(await chat()).toBe('服务暂不可用，请稍后再试');
    expect('provider' in state.chats[2]).toBe(false);
  });

  test('403 PLAN_REQUIRED 打开订阅并滚动到 Max', async ({ page }) => {
    await runWithHigh(page, { status: 403, json: { error: 'plan', code: 'PLAN_REQUIRED' } });
    const dialog = plansDialog(page);
    await expect(dialog).toBeVisible();
    const section = dialog.locator('#plan-max');
    await expect(section).toBeInViewport();
    await expect(section).toBeFocused();
    await expect(page.getByText('需要 Max 档位').first()).toBeAttached();
    expect(await page.evaluate(() => window.__signIn || 0)).toBe(0);
  });

  test('429 PLAN_QUOTA_EXHAUSTED 显示重置时间', async ({ page }) => {
    await runWithHigh(page, { status: 429, json: { error: 'quota', code: 'PLAN_QUOTA_EXHAUSTED', resetAt: '2026-10-23T00:00:00Z' } });
    await expect(page.getByText(/今日 kairo-high 额度已用完，.+ 重置/)).toBeVisible();
    await expect(plansDialog(page)).toHaveCount(0);
  });

  test('503 UPSTREAM_UNAVAILABLE 选 kairo-high 时显示 kairo-high 提示', async ({ page }) => {
    await runWithHigh(page, { status: 503, json: { error: 'down', code: 'UPSTREAM_UNAVAILABLE' } });
    await expect(page.getByText('kairo-high 暂时不可用，请稍后重试。')).toBeVisible();
  });

  test('503 UPSTREAM_UNAVAILABLE 选 kairo-low 时显示中性提示', async ({ page }) => {
    const state = await setup(page);
    state.runResponse = { status: 503, json: { error: 'down', code: 'UPSTREAM_UNAVAILABLE' } };
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.getByText('服务暂不可用，请稍后再试')).toBeVisible();
    await expect(page.getByText('kairo-high 暂时不可用')).toHaveCount(0);
  });
});

test.describe('余额不足与回退', () => {
  test('银行卡支付关闭时余额不足弹窗的充值按钮打开订阅', async ({ page }) => {
    const state = await setup(page, { credits: { ...base, freeQuestionsRemaining: 0 }, billing: withAfdian });
    state.runResponse = { contentType: 'text/event-stream', body: sse([{ needCredits: true, code: 'INSUFFICIENT_CREDITS', balanceUnits: 200000000, needUnits: 350000000 }]) };
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    const alert = page.getByRole('dialog', { name: '余额不足' });
    await expect(alert).not.toContainText('充值暂未开放');
    await expect(alert).toContainText('今日 Basic 0/10');
    await alert.getByRole('button', { name: '钱包充值', exact: true }).click();
    await expect(alert).toHaveCount(0);
    await expect(plansDialog(page).getByRole('link')).toHaveCount(4);
  });

  async function staleHigh(page, state) {
    await openWorkspace(page);
    await page.evaluate(async () => (await import('/src/lib/localModel.ts')).setResearchProvider('kairo-high'));
    await page.reload();
    await expect(page.locator('.workspace-shell')).toBeVisible();
    const picker = page.getByRole('combobox', { name: /研究连接/ });
    await expect(picker).toContainText('kairo-low');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect.poll(() => state.runs.length).toBe(1);
    expect('provider' in state.runs[0]).toBe(false);
    expect(await page.evaluate(async () => (await import('/src/lib/localModel.ts')).getResearchProvider())).toBe('server');
  }

  test('本地存的 kairo-high 而服务端没有列出时，选择器回到 kairo-low 且研究请求不带 provider', async ({ page }) => {
    await staleHigh(page, await setup(page, { credits: max }));
  });

  test('本地存的 kairo-high 而账号已不是 Max 时（服务端仍列出），回到 kairo-low 且研究请求不带 provider', async ({ page }) => {
    await staleHigh(page, await setup(page, { credits: pro, caps: highAvailable }));
  });
});

test.describe('旧服务端', () => {
  test('没有 plans 字段时徽章照常，订阅只有充值暂未开放、钱包和自带 API', async ({ page }) => {
    await setup(page, { credits: legacyCredits, billing: packs });
    await openWorkspace(page);
    const badge = page.locator('.credits-badge');
    await expect(badge).toHaveText('Basic 5/5');
    await expect(badge).toHaveAttribute('title', /^今日 5\/5；1,234.56 Kits$/);
    await badge.click();
    const dialog = plansDialog(page);
    await expect(dialog.getByText('充值暂未开放')).toBeVisible();
    await expect(dialog.getByRole('button', { name: '自带 API 免费', exact: true })).toBeVisible();
    await expect(dialog.locator('.plan')).toHaveCount(0);
    await expect(dialog.getByRole('link')).toHaveCount(0);
    await expect(dialog.getByRole('textbox')).toHaveCount(0);
    await expect(dialog).not.toContainText('Pro');
  });

  test('改名前的字段值照常工作：Pro 30 元按 Basic 5 次算倍数，以 grok 列出的高级连接可选', async ({ page }) => {
    const state = await setup(page, { credits: { ...legacyCredits, plan: 'max', planExpiresAt: EXPIRES, planFlashRemaining: 12, planFlashLimit: 30, planStrongRemaining: 3, planStrongLimit: 20 }, billing: legacyBilling, caps: legacyCapabilities });
    await openWorkspace(page);
    await expect(page.locator('.credits-badge')).toHaveText('Max');
    const dialog = await openPlans(page);
    await expect(dialog.locator('.plan-amount')).toHaveText(['¥0', '¥30', '¥200']);
    await expect(dialog.locator('#plan-pro dd').first()).toHaveText('6x Basic');
    await expectCurrent(dialog, 'max', localDate(EXPIRES));
    await page.keyboard.press('Escape');
    await chooseSelect(page.getByRole('combobox', { name: /研究连接/ }), 'kairo-high');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect.poll(() => state.runs.length).toBe(1);
    expect(state.runs[0].provider).toBe('kairo-high');
  });
});

test.describe('对话框约定', () => {
  test('订阅遵守模态约定：焦点困在框内，Esc 和遮罩关闭后回到徽章', async ({ page }) => {
    await setup(page, { billing: withAfdian });
    await openWorkspace(page);
    await expectDialogContract(page, { trigger: page.locator('.credits-badge'), dialog: plansDialog(page) });
  });

  test('自动提交进行中按钮忙碌、输入框只读、只发一次请求，期间 Esc 和遮罩不关闭', async ({ page }) => {
    const state = await setup(page, { billing: withAfdian });
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    state.redeemResponse = () => ({ status: 400, json: { error: 'x', code: 'REDEEM_INVALID' } });
    await page.route('**/api/redeem', async route => {
      state.redeem.push(route.request().postDataJSON());
      await gate;
      await route.fulfill(state.redeemResponse(state));
    });
    await openWorkspace(page);
    const dialog = await openPlans(page);
    await dialog.getByLabel('兑换码').fill('7GH2K9QM4TXE');
    const submit = dialog.getByRole('button', { name: /兑换/ });
    await expect(submit).toHaveAttribute('aria-busy', 'true');
    await expect(submit).toBeDisabled();
    // Read-only, not disabled: a second code cannot be typed under the first one's result, and focus stays.
    await expect(dialog.getByLabel('兑换码')).not.toBeEditable();
    await expect(dialog.getByRole('button', { name: '关闭', exact: true })).toBeDisabled();
    await dialog.getByLabel('兑换码').press('Enter');
    await page.keyboard.press('Escape');
    await page.mouse.click(8, 8);
    await expect(dialog).toBeVisible();
    release();
    await expect(dialog.getByRole('alert')).toHaveText('兑换码无效');
    expect(state.redeem).toHaveLength(1);
    await expect(dialog.getByLabel('兑换码')).toBeFocused();
    await expect(dialog.getByLabel('兑换码')).toBeEditable();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  });

  test('余额不足对话框遵守模态约定，首个焦点在使用自带 API', async ({ page }) => {
    const state = await setup(page, { credits: { ...base, freeQuestionsRemaining: 0 }, billing: withAfdian });
    state.runResponse = { contentType: 'text/event-stream', body: sse([{ needCredits: true, code: 'INSUFFICIENT_CREDITS', balanceUnits: 200000000, needUnits: 350000000 }]) };
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: '余额不足' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('button', { name: '使用自带 API', exact: true })).toBeFocused();
    for (let i = 0; i < 5; i++) {
      await page.keyboard.press('Tab');
      expect(await dialog.evaluate(box => box.contains(document.activeElement))).toBe(true);
    }
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  });
});


test.describe('额度与公开模型契约', () => {
  for (const [name, credits, limit] of [
    ['Basic', { ...base, plan: 'free', planLabel: 'Basic', planFlashRemaining: 0, planFlashLimit: 0 }, 0],
    ['Pro', pro, 100],
    ['Max', max, 200],
  ]) {
    test(`${name} 保留服务端额度字段与公开模型名称`, async ({ page }) => {
      await setup(page, { credits, caps: highAvailable, billing: withAfdian });
      await openWorkspace(page);
      const actual = await page.evaluate(async () => (await import('/src/lib/api.ts')).fetchCredits());
      expect(actual.dailyFreeQuestionsLimit).toBe(10);
      expect(actual.planFlashLimit).toBe(limit);
      expect(actual.freeModelRemaining).toBe(0);
      expect(actual.model).toBe('kairo-low');
      expect('freeDeepseekRemaining' in actual).toBe(false);
      expect(highAvailable.serverProviders.map(item => item.id)).toEqual(['kairo-high']);
      expect(plans.map(item => [item.id, item.priceCny, item.dailyFlash])).toEqual([
        ['pro', 50, 100], ['max', 200, 200],
      ]);
    });
  }
});

test.describe('公开连接请求', () => {
  for (const provider of ['server', 'kairo-high']) {
    test(`${provider} 的聊天与研究请求不包含内部模型标识`, async ({ page }) => {
      const { expectPublicModelRequest } = require('./helpers/model-identity');
      const state = await setup(page, { credits: max, caps: highAvailable });
      await openWorkspace(page);
      await chooseSelect(page.getByRole('combobox', { name: /研究连接/ }), provider);
      await page.evaluate(async () => {
        const api = await import('/src/lib/api.ts');
        await api.streamChatAPI({ messages: [{ role: 'user', content: '研究市场' }], mode: 'chat' }, () => {});
      });
      expect(state.chats).toHaveLength(1);
      expectPublicModelRequest(state.chats[0], provider);
      await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
      await page.getByRole('button', { name: '开始研究', exact: true }).click();
      await expect.poll(() => state.runs.length).toBe(1);
      expectPublicModelRequest(state.runs[0], provider);
    });
  }

  test('保存的旧高级连接在重载后仍被选中，下一次保存写入公开 ID', async ({ page }) => {
    const state = await setup(page, { credits: max, caps: highAvailable });
    await openWorkspace(page);
    await page.evaluate(async () => {
      const { KEYS, physicalKey, storageArea } = await import('/src/lib/storage.ts');
      storageArea(KEYS.researchProvider.area).setItem(physicalKey(KEYS.researchProvider), 'grok');
    });
    await page.reload();
    await expect(page.getByRole('combobox', { name: /研究连接/ })).toContainText('kairo-high');
    const saved = await page.evaluate(async () => {
      const model = await import('/src/lib/localModel.ts');
      const storage = await import('/src/lib/storage.ts');
      const current = model.getResearchProvider();
      model.setResearchProvider(current);
      return { current, stored: storage.readRaw(storage.KEYS.researchProvider) };
    });
    expect(saved).toEqual({ current: 'kairo-high', stored: 'kairo-high' });
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect.poll(() => state.runs.length).toBe(1);
    expect(state.runs[0].provider).toBe('kairo-high');
  });
});
