# C2 Triggers and Reversal Taxonomy

## 触发类型

系统必须区分：

- `H1 / H2 / H3 / H4`
- `L1 / L2 / L3 / L4`
- `DB / DT`
- `wedge`
- `MTR`
- `trap / failed breakout / second-leg trap`
- `first entry / second entry`
- `first pullback`

## 解释原则

- `H1/H2/L1/L2` 只是**触发**，不是 context
- `DB/DT` 需要结合位置、市场状态、压力、follow-through
- `DT/DB` 既可能是旗形也可能是反转，形状标不标准不重要；要看它是否真正测试了前一个高点/低点，以及测试后价格被接受还是失败。
- `wedge` 分三种：
  - 可作反转的楔形
  - 强趋势中不可作反转的楔形
  - channel 内普通的三推，不构成 reversal
- 把楔形当反转 setup 之前，逐项核对：
  - 是否走成 stair pattern
  - 是否有 anti-trend bar
  - 两条 trendline 是否收敛
  - 是否在 TTR 之外
  - 三段 leg 的 bar 数是否接近
- `MTR`：胜率约 40%，多数以 `DT/DB + test` 的形式出现。先按 `countertrend scalp` 或 `reversal probe` 处理，只有被接受后才升级为 swing reversal，不能自动当成高质量 swing。
- MTR 的 anti-trend pressure 可以来自时间，也可以来自位移：`10+` 根小 bar，或几根强 anti-trend bar，都算。
- `DT/DB` 失败后常走出 measured move；neckline 被有效突破时，旧 thesis 要允许降级或反转，不能继续沿用。

## thesis 切换原则

当同时出现以下证据时，允许旧 thesis 失效并切换：

- `wedge_or_mtr`
- `tr_edge:top/bottom`
- `DB/DT` 或 `H4/L4`
- 旧方向出现失败 follow-through
- 新方向出现接受迹象

不能因为旧 thesis 的预备信号还在，就一直压住新 thesis。

## reversal 升级原则

- `reversal probe / scalp watch`
  - `wedge_or_mtr + tr_edge + H4/L4/DB/DT`
  - 但还没有 clear acceptance、neckline breakout 或 follow-through
- `candidate`
  - 已经出现 test，并且 price action 开始接受新方向
  - 至少要能解释：为什么这不是单纯的 TR 抖动
- `executable`
  - 除了触发，还要能回答：
    - 这是 `scalp` 还是 `swing`
    - 如果失败，`invalid_if` 是什么
    - 如果只是 reversal probe，为什么仍值得做
