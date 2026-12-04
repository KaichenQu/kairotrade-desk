# C4 Management and Exit Operations

## 管理优先级

1. `Premise` 还成立吗
2. 当前 trade 应该继续当 `scalp` 还是转成 `swing`
3. 是否需要减仓、移损、移 TP、trail
4. 是否需要撤掉旧挂单
5. 是否允许加仓

## 管理动作

管理动作与各自的触发条件：

- 部分平仓：到达 TP1/TP2；需要强制降低风险；context 转弱
- 移动止损：移到保本；多单跟在 HL 下方、空单跟在 LH 上方；climax、衰竭或到达主要目标后收紧
- 移动止盈：measured move 更新；目标区前移；从 scalp 目标切换到 swing 目标
- 撤销全部挂单：thesis 失效；计划中的交易过期；setup 退化回观察

## 加仓与减仓

允许但必须明确：

- 为什么加仓
- 加仓后总风险是否仍在计划内
- 是 `trend add-on`、`scale in` 还是 `re-entry`

不允许：

- 因为浮亏而盲目摊平
- 用“加仓”掩盖 thesis 失效

## 提前计划退出

agent 输出管理计划时，必须能够回答：

- 什么条件触发 `partial close`
- 什么条件触发 `move stop`
- 什么条件触发 `move TP`
- 什么条件触发 `cancel pending`
- 什么条件触发 `full exit`
