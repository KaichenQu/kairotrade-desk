# S3 市场状态 — 市场处于周期的哪个阶段？

> 状态顺序：TR → BO → Channel → TR。当前状态决定可用的 Playbook、订单类型和持仓风格。

---

## 判断目标

确定当前是 **BO / Channel / TR / BC** 中的哪一个。不同状态有完全不同的交易方式。

## 四种状态

### BO（突破中）

- 连续大趋势 K 线，方向一致，Gap 不断产生
- 发生在 TR 或 Channel 被 BO 之后
- **特征**：快、猛、K 线实体大、方向一致

**判断要点**：
- 80% 的 BO 会失败 → 默认怀疑
- 有没有 FT？10 根内没有 FT → 可能假 BO
- 强度：连续 3+ 大趋势 K 线 + gap = 强；1-2 根就停了 = 弱
- 强 BO → 等 PB 入场（不追）；弱 BO → 期望深 PB 或失败

**BO 后续判断 — EG vs MG**：
- 趋势开始（前 10 bar）的大 K 线 → MG 概率高 → MM 目标 = 起点到 gap × 2
- 趋势末期（20+ bar）的大 K 线 → EG 概率高（60%）→ 等 gap 关了才确认
- **Gap 关闭 = EG 确认** → 可以 fade；**Gap 保持 = MG** → 继续顺势
- gap 未关闭前 EG/MG 未定 → 不 fade

**BO 强弱评估**：

| 强 BO | 弱 BO |
|-------|-------|
| 连续大趋势 K 线，收盘在极端 | 明显影线，重叠，小实体 |
| 收盘在 20 bar 最低/高 | 2-4 普通反向 K 线 |
| → BO 方占优，等 PB 入场 | → 预期深 PB 或 TR leg |

- 双方势均力敌 → 等待！10 bar 内无 FT → BOM（50/50）

---

### Channel（趋势通道）

**基础识别**（三项同时成立）：
- 高点连线与低点连线大致平行
- bull：HH + HL；bear：LH + LL
- EMA20 斜率与通道同向

#### 紧密 vs 宽幅通道 — 唯一区别是交易方式

| 项目 | Tight Channel | Broad Channel |
|---|---|---|
| PB | 1-3 bar，幅度 < 2x avg bar | 常 > 50%，最深 100% |
| 允许方向 | 只做顺势，逆势一律不做 | 顺势为主，逆势仅 scalp |
| 顺势概率 | 60%+ 延续 | 60% 顺势，双向都有机会 |
| 对应 HTF | HTF 上的 **BO** | HTF 上的趋势 |
| 结束后 | 75% → Broad → TR；25% → 更强 BO | 逐渐变宽变平 → TR |

#### Tight Channel 深度

**识别**（满足多数即可）：
- PB 长度：多数 1-3 bar
- PB 幅度：< 2x avg bar，或 < 最小 scalp 的 2-3 倍；相对前一段顺势 leg 只有 1/3 到 1/2
- PB 不回到 BO point，两者之间保留 gap
- 逆势 stop entry 多数亏损

**HTF 对应**：5m tight channel 在 15m/30m 上是强 BO → 只顺势入场。

**入场方式**（7 种按订单类型分组，任选其一；以 bull 为例，bear 镜像）：

| 订单类型 | 入场点 |
|---|---|
| 收盘/市价 | 强 bull 趋势 K 线或 FT K 线收盘；强 bear K 线收盘（预期该反转失败）；方向难定时直接市价 |
| 限价单 | 回调到前一段 bull leg 的 33-50%；PB 第 1/第 2 根 K 线低点下方；回调到支撑（EMA、前高、50% PB、BO point） |
| 止损单 | Bull Flag 向上 BO |

**止损管理**：
- 每出现一次创新高的强 BO → trail stop 到该 BO K 线低点下方
- 窄止损与宽止损在 100 次交易后的总利润大致相同
- 做 scalp 目标时也用 swing stop，盈利概率更高

**逆势**：tight bull channel 中不做空（bear 镜像）。逆势 scale in 需要 90% 概率才成立 → 不用。

**通道结束信号**（通道持续约 20 bar 后开始检查）：
- 连续 Wedge Top，或 Leg1 = Leg2 MM 已到达
- 通道内最大的 K 线 → 按 Exhaustion Gap 处理
- 晚出现的 H2 → 可能是 Final Flag
- 结束后 75% 先变 Broad Channel 再变 TR，25% 变成更强的 BO
- 趋势反转前几乎总先经过 TR

**BO 阶段 vs Channel 阶段行为差异**：
- 新高/新低处：BO 阶段顺势方**加仓**；Channel 阶段顺势方**获利了结**
- PB：BO 阶段很浅；Channel 阶段变深，形成 stairs
- 逆势方：BO 阶段不入场；Channel 阶段偶尔可以 scalp
- 进入 Channel 阶段的判据：PB 回到 BO point 另一侧（bear：反弹超过前一个 low；bull：回调跌破前一个 high）
- 第一次反转 70% 只是 minor reversal → 顺势持仓有时间小亏离场

#### Broad Channel 深度

**识别标准**：
- 波段持续 5+ 根 K 线，大小 ≥ 3x 最小 scalp
- PB 经常 > 50%，有时 100%
- 5m 宽幅通道 = 60m 紧密通道

**Buy Zone / Sell Zone**：
- Buy Zone：前一波走势段的**底部 1/3**
- Sell Zone：前一波走势段的**顶部 1/3**

**50% PB 核心策略**：
- 50% PB → 风险 = 回报；多头趋势 → 60% 获利概率 → **正期望值**
- 用限价单/止损单在 50-70% PB 处入场

**Vacuum Dynamics（真空效应）**（bull 为例，bear 镜像）：
- 价格在通道上半部时买方等回调，买盘稀薄 → 下跌段走得快
- 下跌段进入 Buy Zone 后买方集中入场 → 常快速反转
- 规则：Buy Zone 内的强 bear 趋势 K 线不按 bear BO 处理，不追空

**Major vs Minor HL/LH**：
- 跌破 Major HL → 不再是多头趋势 → 市场周期重大变化
- 跌破 Minor HL → 常见，只要在 Major HL 之上就仍是宽幅通道

**2nd Leg Trap**：宽幅通道 ≈ 倾斜 TR → 经常出现 2nd Leg Trap → 强 2nd leg + 无 FT → 立即减仓

**反转需 3 推**：通常需要 3 次推动才能结束通道（Wedge Top/Bottom）

---

### TR（交易区间）

**基础识别**：
- 上下边界可画出，K 线重叠多，影线长
- 大阳线后跟大阴线，EMA20 变平或来回穿越

**TR 的本质**：多空力量接近，双方都在边界附近反向入场并快速止盈。

#### Broad TR vs Tight TR

**TTR（≤3 K 线高度）**：
- 最好不做，等 BO
- TTR 里用 stop order 风险大
- 条件检查：大多数 bar > scalp size + TR height > 3× avg bar → 不满足则不做
- TTR 可以是 Final Flag

**Broad TR**：
- BLSHS（Buy Low Sell High Scalp）
- 每个 leg 内可做小 trend trade，但在对面边界止盈

#### 识别 TR 的三个早期信号

1. **概率失灵**（最可靠）：高概率 setup 接连失败、低概率 setup 接连成功 → 已在 TR → 立即切 BLSHS
2. **Leg 结构**：至少 2 leg up + 2 leg down 在同一区域 → TR 确认
3. **Fractal 信号**：小实体 K 线、长影线 K 线增多，出现多个局部 TTR

#### 80% 规则（自我强化机制）

- TR 中 80% 的 BO 失败
- 原因：每次 BO 后，边界附近的反向限价单入场并快速止盈，价格回到区间内；失败越多，下一次在边界反向入场的人越多

**Gap 区分 TR leg 与 Trend leg**：leg 内有 gap → Trend leg（有 conviction）；没有 gap → TR leg。

#### BLSHS

| TR 位置 | 动作 |
|---|---|
| 下 1/3（最宽到下半部） | 买 |
| 中间 | 不做（50/50） |
| 上 1/3（最宽到上半部） | 卖 |

- 只在价格到达边缘后下单，不在中间追

#### 2nd Leg Trap（初学者最大的坑）

- 形态：TR 内价格走出 2 个 leg 到达边界并触发 BO
- 处理：按 EG 看待，fade 该 BO，不追
- 同方向第 3 次推到边界时不再 fade：可能是 channel 而不是 TR

#### Fade BO

- 看 BO bar 的下一根：反向 bar → fade；FT bar → 不 fade
- 意外 BO（surprise BO）后可分批 scale in，80% 至少保本；每批间隔 ≥ 1 个 scalp 距离

#### TR 入场分阶段成长

三种入场方式，由简到繁：
1. reversal bar 后用 stop order 入场
2. 等 2nd entry 再用 stop order 入场 → 胜率更高
3. limit order + scale in → 用于 scalp

#### TR = 限价单市场 (LOM)

- 趋势：用 stop order 顺势入场，按 swing 持有，靠止损管理，不急于 scalp 平仓
- TR：用 limit order，按 scalp 止盈
- K 线重叠多 + 影线长 + 频繁反转 → 不用 stop order 追方向

**TR 中获利**：
- Scalp: 1-2x actual risk
- Broad TR 可 swing：Legs 持续 10-20 bar → 到对面边界止盈
- TTR 只能 scalp

**TR → Trend 转换**：
- 强 BO + FT + gap 打开 → 可能真正的 BO → 立即停止 TR 思维
- 即便如此先 50% 仓位做，因为 80% 会失败

**Open 磁力**：TR day 经常在尾盘测试当日 open 价格

---

### BC（Buy/Sell Climax — 高潮）

- 趋势末期最大、最快的移动
- 连续大趋势 K 线 + 可能有 Exhaustion Gap
- 和 BO 的区别：BO 在趋势早期，BC 在趋势末期

**判断要点**：
- 这是 MG 还是 Exhaustion？（见 BO 节的 EG vs MG 判断）
- BC 后**不立即反做**：60% 变 TR，40% MTR
- 等 1-3 根 K 线看 FT

### BC/SC 后操作指南

**保护步骤**（发现 BC/SC 后依次执行）：

| 步骤 | 操作 | 条件 |
|------|------|------|
| 1. **停止顺势新仓** | 不追方向，不下新单 | 立即 |
| 2. **有持仓 → 移紧 SL** | SL 移到 climax K 线的中点或保本位 | 持仓浮盈 > 0 |
| 3. **等 TBTL** | 10 根 + 2 legs 反向 → 确认趋势结束 | 2-3 根内观察 |
| 4. **判断 MG vs EG** | Gap 保持+3根恢复=MG(假Climax) / Gap 关闭=EG(真Climax) | Gap 关闭前不做 |

**MG 确认后**（假 Climax）：
- 恢复顺势操作
- 可在恢复后的 PB 入场（H1/H2）

**EG 确认后**（真 Climax）：
- 预期变 TR（60%）或 MTR（40%）
- 可做：fade Climax（如在 channel line → 70% swing reversal）、等 TR 形成后 BLSHS
- 不可做：继续追顺势新仓

### Climax 快速检测

**纯数值检测**：

| 检测项 | 条件 | 权重 |
|--------|------|------|
| 最新 bar 是 20+ 根中最大 | range > 2x avg_bar_size | +2 |
| 连续 3+ 同向大 bar | 3+ bars body>50% range 同向 | +2 |
| 趋势已持续 20+ 根 | bars_since_last_BO ≥ 20 | +1 |
| Gap 产生（新出现的 gap） | 相邻 bar 无 overlap | +1 |
| 加速（最近 3 根斜率 > 前 10 根） | 计算斜率比 | +1 |

**总分 ≥ 4 → 疑似 Climax → 按 BC 判断要点和「BC/SC 后操作指南」处理**

---

## Look for Change — 状态转换识别

**强趋势的 5 个衰减信号**：
1. 连续出现 Buy/Sell Climax
2. 第 3 个 leg 变弱：实体变小、doji、overlap、影线增多
3. Parabolic Wedge → 之后多为横盘或反向（TBTL）
4. 顺势信号后跟进不足、多空 K 线交替的情况增多
5. 出现 TTR → 转为限价单市场

**弱趋势识别**（三项都成立 → 按 TR 中的一个 leg 处理，不按趋势）：
- 没有连续以极端价收盘的大 trend bar
- 回调持续 5-10 bar 并回补 gap
- 对手方在新高/新低处获利了结而不追入

**K 线压力读数**（最近 20 根）：顺势 K 线占比 > 60% 且多数收在 K 线上半部（bear 镜像）→ 单边压力，偏紧密通道；占比回到 50% 左右且收盘居中 → 多空平衡，偏宽幅通道或 TR

**BOM（突破模式）阈值**：
- TR 达到 **20 bar** → BOM
- **30-40 bar** 后 → reversal ≈ resumption（各约 50%）

**Open MTR 特殊**：开盘阶段不确定性高 → transition 更快 → 三部曲压缩 → 需更少 bar 数

### 状态转换精确触发器

| 从 | 到 | 触发条件 | 确认 |
|----|-----|---------|------|
| **BO** → TC | 有 FT + PB 浅 | 3-5 根回调 + 回调 < 50% | PB 后继续原方向 |
| **BO** → TR | FT 弱或无 | 10 根无新极值 | 双向 K 线交替 |
| **TC** → BC | 加速 + 大 K 线 | TC 末期最大 K 线 | Climax 恢复速度（<3 根 = 可能继续；5+ 根 = EG） |
| **TC** → BC(宽) | PB 逐渐变深 | 第一次 PB > 50% | Stairs pattern 出现 |
| **BC** → TR | PB 反复 + 无方向 | 20+ 根横盘 | 来回穿 EMA |
| **TR** → BO | 强 BO + FT | 连续 3+ 大趋势 K 线 | Gap 产生 + 未回补 |
| **Channel** → TR | 3 推完成 + 弱化 | Wedge top/bottom | 反向 BO 后横盘 |

### 状态一致性验证

比对上一次判定的市场状态与当前 K 线：
- 上次=TC，但 PB 深度 > 50% → **可能变 BC**
- 上次=BC，但 20+ 根横盘 + EMA 来回穿越 → **可能变 TR**
- 上次=TR，但连续 3+ 大趋势 K 线 + Gap → **可能 BO**
- 上次=BO，但 10+ 根无新极值 → **可能变 TR**

出现状态变化 → 回到 S3 + S4 重判状态，再进入对应的 S6 文件

---

## 关键概率

| 状态 | 规则 | 概率 |
|------|------|------|
| 全局 | K 线处于 TR 中 | 90% |
| BO | BO 后出现 PB | 90% |
| BO | BO 直接反转 | 仅 10% |
| BO/BC | 趋势后期大 K 线 = Exhaustion | 60% |
| BC | BC 后变 TR（非直接反转） | 60% |
| Channel | Channel BO 在 5 根内失败 | 75% |
| Channel | Tight Channel 结束 → Broad/TR | 75% |
| Channel | Channel line BO → swing reversal | 70% |
| Channel | Micro Channel → TBTL | 70% |
| TR | TR 中 BO 失败 | 80% |
| TR | PB 持续 20 bar → 按 TR 处理 | 必须 |
| TR | TR 持续 30-40 bar → 两个方向 | 50/50 |

**Gap 判据**：Trend leg 有 gap，TR leg 无 gap

## 判完后你应该能回答

1. **当前是什么状态？** BO / Channel(Tight/Broad) / TR(Broad/Tight) / BC
2. **在状态中的位置？** 早期/中期/末期？上沿/下沿/中间？
3. **最可能的下一步？** TR→BO→Channel→TR
4. **有状态转换信号吗？** 5 个衰减信号 / BOM / gap 变化

## 判完后去哪里

**所有状态**都经过完整路径：**S3b**（关键位置）→ **S4**（策略匹配）→ **S6-bo/S6-channel/S6-reversal**（入场）

| 状态 | → S3b | → S4 | → 入场 |
|------|-------|-------|--------|
| BO + AI 方向一致 | 标注 S/R + MM 目标 | 匹配 T1/T5 | → **S6-bo**（等 FT 或 PB） |
| Tight Channel | 标注通道线 + EMA | 匹配 T2/T3/T5/T6 | → **S6-channel**（只顺势） |
| Broad Channel | 标注 Buy/Sell Zone | 匹配 T2/T3/T4/T6 | → **S6-channel**（顺势 + 逆势 Scalp） |
| TR | 标注 TR 边界 + 1/3 线 | 匹配 TR1-TR4 | → **S6-tr**（限价单） |
| BC | 标注 Climax 起止点 | 匹配 R1/R2/R3 | → **S6-reversal**（等反转）或等待 |
| Channel 末期 + 3 推 | 标注 Wedge + MM | 匹配 R3 | → **S6-reversal**（可能反转） |
| 有持仓 | — | — | → 先去 **S7** |

