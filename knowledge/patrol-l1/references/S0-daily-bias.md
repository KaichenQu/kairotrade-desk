# S0 Daily 偏置 — 第一步：先看大方向

> 先定 Daily 方向和状态，它限定可做的方向与风格。

---

## 数据

Daily（`1d`）周期最近 20 根

## 分析 Daily K 线，回答 3 个问题

### Q1: Daily AI 方向是什么？
- HH + HL 序列 → **Daily AIL**（偏多）
- LH + LL 序列 → **Daily AIS**（偏空）
- 不确定 → **Daily TR**

### Q2: Daily 处于什么市场状态？
- 连续大阳/阴 + Gap → **Daily BO** → 5m/15m 只顺势
- HH+HL/LH+LL 有序 → **Daily Channel** → 顺势为主
- 来回反复 → **Daily TR** → BLSHS
- 大 K 线 + Exhaustion 迹象 → **Daily BC** → 等方向明确

### Q3: Daily 有什么关键结构？
- 微通道（每个低点≥前低）→ 极强偏多，PB = 买点
- Wedge 三推 → 可能反转
- 20+ 根后最大 K 线 → Exhaustion，不追

## Daily 偏置表

Daily 偏置调整的是概率，不是禁令；只有 Strong BO（约 10% 的情况）接近只许顺势。下表的顺势方向：AIL 做多，AIS 做空。

| Daily 状态 | 偏置 | 逆势与双向交易 |
|-----------|------|---------------|
| **Strong BO** | 只做顺势；AIL 的回调、AIS 的反弹就是入场点 | 不做逆势 Swing；逆势 Scalp 只在 Climax 处 |
| **Channel/TC** | 偏顺势：顺势一侧 P 更高、R:R 更好 | 可做逆势 Scalp，P 下调 5-10% |
| **BC** | 偏顺势但谨慎；AIL 时先查有无 MTR | Swing 只做顺势，Scalp 可双向 |
| **TR** | 无偏置，BLSHS | 双向 Scalp |
| **不确定** | 无偏置 | 只做高确信度 setup |

**Strong BO 判定**：2 根以上连续大趋势 K 线、重叠少、Gap 未回补，约占 10%；不满足的都归 Channel 或 TR。

## 日线偏置与盘初回撤

- **Daily AIL / AIS**：约 90% 的交易日开盘先有逆向回撤（AIL 回调、AIS 反弹）。等 5m 反转回 Daily 方向时入场：AIL 买回调，AIS 卖反弹。
- **Daily TR**：昨日大阳线收在 TR 顶部 → 今日 fade 做空；昨日大阴线收在 TR 底部 → 今日 fade 做多。目标都是 TR 中间。

## 日线 Context → 5m 映射

- **日线 Bull Trend**：当天的日线 K 线通常会留下影线，对应 5m 开盘先出现 **failed bear BO**、再 **reversal up**。入场：买阴线收盘，或买第二个信号（bull signal bar）。
- **日线 Bear Trend**：当天的日线 K 线通常会留上影线，对应 5m 开盘先出现 **failed bull BO**、再 **reversal down**。入场：在弱 buy signal bar 上方做空，或做空第二个信号。

## 昨日收盘状态 → 今日概率

| 今日走势 | 昨日以 Buy Climax 结束 | 昨日以 Sell Climax 结束 |
|---------|----------------------|-----------------------|
| 沿昨日方向再走 1-2h | 50% | 50% |
| 出现约 2h 的反向横盘（sideways-to-down / sideways-to-up） | 75% | 75% |
| 早盘直接反转（early reversal down / up） | 25% | 25% |

## 交易时段分析 — 时间也是 Context

### 核心原则

每个时段的开始都按一次开盘处理，是 BO 和方向建立的时点。流动性随亚盘 → 欧盘 → 美盘轮换；外汇和指数也按这三个时段划分。

### 一天的三段

- **Opening**（时段开始后 6-12 根 5m）：setup 在这里形成；50% 的时段开盘出现 failed BO + 反转，所以不追开盘方向，等确认。
- **Middle**（时段主体）：主要趋势腿在这里展开，按已确立的方向执行。
- **Close**（时段最后 1h）：止盈和调仓集中，流动性下降；少开新仓，持仓考虑减仓。
- 90% 的日子至少出现 2 种 PA 类型（如 BO→Channel、TR→BO），随时检查状态是否切换。
- 全天单边的强趋势日只占 10%。
- 第一小时和最后一小时成交量最大，BO 和 Swing 多出现在这两段。

### Opening Reversal（50% 概率）

- 开盘前几根 K 线的方向**经常反转**
- Failed BO of yesterday H/L → 最常见 Opening 模式
- Gap open → 可能 fill（EG）或成为 measuring gap（MG）
- **连续 2+ 大趋势 K 线收盘在极端 + 少重叠 → 70% 至少达到 MM**
- 如果初始 move < 平均 range 25-50% → 通常形成 TR Day
- 如果初始 move > 平均 range 50-100% → 反转后通常出现大趋势

### End of Session 管理

- 接近时段结束时：
  - 新建仓需要**立即有 FT**，否则耗尽时间 → 被迫亏损出局
  - 只在出现 Micro Channel（持续趋势）时持有新仓
  - 没有立即下跌/上涨 → 快速退出，不等
  - Swing 可以跨时段，但要考虑下一时段流动性

### 时段表

| 时段 | UTC | 特征 | 策略偏好 |
|------|-----|------|---------|
| **亚盘** | 01:00-09:00 | 低量，TR-like，常以 TTR 结束 | Scalp 为主，不追 trend |
| **欧盘开盘** | ~07:00 | 新时段 "Open"，流动性上升 | Opening Reversal + BO 机会 |
| **欧美交叉** | 13:00-17:00 | 波动最大 | 积极找 Swing，主要趋势腿 |
| **美盘后半** | 19:00+ | 尾盘，常以 TTR 结束 | 减仓时段，不追新 trend |

### 时段转换 = BO 机会

- **亚盘 TR → 欧盘 BO**：亚盘 TR 在欧盘被 BO → "Trend from Open"
- **欧美交叉 = 主要行情**：最大趋势腿通常在这个时段
- **美盘 TTR → 亚盘 BO**：美盘结尾的 TTR 可能在亚盘被打破（但亚盘 BO 较弱）
- **时段交接 = 潜在方向变化** — 留意 AI 方向是否改变

## 日型分类 (Day Types)

开盘 1h 后判定日型，再调整当天的 5m 策略：

- **Trend from Open**：开盘即定方向，全天单边 → 顺势 Swing，不逆势
- **SPB Day**：small PB 趋势，回调极浅 → 只顺势 Swing，不做反转
- **Trending TR**：有方向但波动大，range 逐段翻倍 → 顺势为主，边缘可 Scalp
- **TR Day**：全天横盘无方向 → BLSHS，只做 Scalp，目标调低
- **Reversal Day**：上午单边、下午反转 → 上午做 Swing，获利后下午留意 MTR

---

## 输出格式

```
Daily偏置: {SYM}
AI方向: AIL/AIS/TR | 状态: BO/Channel/TR/BC
结构: [微通道/Wedge三推/Exhaustion/无特殊]
昨日收盘: [Bull Climax/Sell Climax/TR day/其他]
→ 今日操作限制: {具体限制}
```

---

## 判完后去哪里

→ **[S1-reading.md](S1-reading.md)** — 带着 Daily 偏置去读盘（知道大方向后逐根读 K 线）
