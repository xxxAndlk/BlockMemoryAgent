# SuperAgent 重构基线（真实生产数据）

> **数据来源**：本机 PostgreSQL `blockmemory` 库中**真实跑过的会话数据**，不是构造的 fixture。
> **导出时间**：2026-12-01
> **覆盖**：`session_history` 19 条会话 / `session_logs` 139 个 session_id（含已被清理的历史残留）/ `session_events` 4041 条 / `agent_tree_nodes` 133 个节点 / `agent_messages` 2973 条。
>
> 与之配套的任务集见 [superagent-baseline.md](./superagent-baseline.md)。本文是**已经发生的真实成本与行为基线**，那份是**待跑的任务清单**。两者合用：真实数据定预算与门禁，任务集验行为是否退化。

## 1. 全局盘面

| 指标 | 实测值 |
|---|---|
| 累计输入 token | **146.7 M** |
| 累计输出 token | **7.76 M** |
| 累计 LLM 墙钟（按 latency 求和） | **52.5 小时** |
| 覆盖会话数（有日志） | 139 |
| LLM 调用总次数 | 3,361 次 `llm_input` + 1,459 次 `llm_call` |
| 工具调用事件 | 1,439 次 |
| 子 Agent 派发事件 | 71 次 |
| 提问事件（clarify） | 3 次 |
| Agent 间问答（peer_ask） | **4 次** |

三条一眼能看出来的事实：

1. **输入/输出比 19:1**。绝大部分成本花在"重复把上下文喂进去"，不是模型在思考。
2. **52.5 小时换来 19 个会话**，平均每个会话 2.8 小时。
3. **peer_ask 只有 4 次**——跨 Agent 协作问答这件事，提示词写了，实际几乎没发生。

## 2. 逐会话基线（按输入 token 降序）

| 会话 | 任务 | 节点 | LLM 轮 | 工具调用 | 派发 | peer | 输入 token | 墙钟(分) |
|---|---|---|---:|---:|---:|---:|---:|---:|
| `…178945102747` | 根据设计/美术文件做保卫萝卜小游戏 | 4 | 77 | 160 | 12 | 0 | **34.3 M** | 323 |
| `…178883911272` | 植物大战僵尸致敬版制作 | 5 | — | 572 | 15 | 0 | **19.0 M** | 486 |
| `…179058323485` | 看 deepseek-harness 开源项目 | 0 | 119 | 143 | 0 | 0 | 8.6 M | 44 |
| `…178875396847` | 保卫萝卜本地版（怪物/炮塔动作） | 5 | — | 347 | 12 | 0 | 8.0 M | 214 |
| `…178962507216` | 国际象棋小游戏 + UI 美术 | 2 | 37 | 55 | 5 | 0 | 6.2 M | 124 |
| `…178972652206` | 代码审查（派 3 个子 agent） | 6 | 20 | 33 | 4 | 0 | 2.3 M | 41 |
| `…178972334398` | 代码审查（派 3 个子 agent） | 6 | 22 | 27 | 7 | 0 | 2.3 M | 34 |
| `…178997534545` | Python 待办事项 CLI（两模块并行） | 2 | 13 | 12 | 2 | 0 | 0.71 M | 11 |
| `…178998468394` | Python 记账小工具（两助手并行） | 2 | 13 | 21 | 2 | **2** | 0.56 M | 15 |
| `…178997346336` | Python 命令行计算器（双人并行） | 2 | 7 | 9 | 2 | 0 | 0.63 M | 11 |
| `…178972334398`(c) | 建 fib.py 输出前 20 个斐波那契数 | 0 | 3 | 2 | 0 | 0 | 0.06 M | 2 |
| `…178834298235` | 建一个 smoke 文本文件 | 0 | 2 | 1 | 0 | 0 | 0.03 M | 1 |
| `…178989419314` | **1+1 等于几** | 0 | 1 | 0 | 0 | 0 | **0.026 M** | 0.08 |
| `…178972334398`(b) | **中国的首都是哪里？只回答一句话** | 0 | 1 | 0 | 0 | 0 | **0.007 M** | 0.03 |

## 3. 单次调用上下文规模（问题的核心）

| 会话 | 每次调用平均输入 | 单次最大输入 | 调用次数 |
|---|---:|---:|---:|
| `…178840651359` | 87,891 | **204,996** | 350 |
| `…179058323485` | 61,930 | 121,142 | 139 |
| `…178816478501` | 58,780 | 101,383 | 112 |
| `…178945102747` | 55,904 | 95,360 | 613 |
| `…178883911272` | 47,058 | 93,345 | 404 |
| `…178875396847` | 45,166 | 86,851 | 177 |

**单次调用吃到 20 万 token 的输入**——这已经超出多数模型的上下文上限，实际意味着要么被截断、要么反复压缩重读。这是重构要解决的头号问题。

## 4. 与计划 §9.2 门禁的对应

| 门禁项 | 基线值（真实数据） | 新模式要通过 |
|---|---|---|
| 首次正确交付率 | 19 个会话中 18 completed / 1 running（**94.7%**） | ≥ 94.7% |
| S 档墙钟 | 最小任务 0.03–2 分钟（"首都在哪"0.03 分 / smoke 文件 1 分 / fib.py 2 分） | ≤ 基线 × 1.15 |
| M 档墙钟 | 11–15 分钟（Python CLI 小工具） | 不劣于基线 |
| L 档墙钟 | 34–486 分钟（游戏开发类） | 不劣于基线 |
| 提问次数 | 平均每会话 **0.16 次**（3 次 / 19 会话） | 不高于基线 |
| Agent 间问答 | 4 次 / 19 会话 | 新模式应**显著高于**（问答面本就没被用起来） |
| 单次调用上下文 | 平均 4.5–8.8 万 token，峰值 20 万 | 应显著下降 |
| Token 总量 | 146.7 M 输入 | 在预算内 |

## 5. 三个已经能下的结论

### 5.1 "小活也走总管"的真实代价可以量化

最简单的任务（"1+1 等于几"）在当前模式下消耗 **2.6 万输入 token**——这个数字几乎全部是系统提示词与工具定义的固定开销，不是推理。

新模式下 Router 若只多一跳，S 档任务会从这里涨；反过来说，**只要 Router 的工具面足够薄（12 个工具 vs 现在 40+），S 档完全可能比基线更便宜**。这正好是 D1（Router 无手）设计的验证点。

### 5.2 上下文规模是主要病灶

单次调用平均 4.5–8.8 万、峰值 20 万 token。这不是"模型聪明不聪明"的问题，是**每一轮都在重喂整个历史**。计划的工单隔离（每个 Worker 从干净上下文起步）与记忆按作用域装配，直接针对这一点。

### 5.3 问答面形同虚设

`peer_ask` 全库 4 次，且集中在一个会话。跨 Agent 协作问答在提示词里写了（2026-09-16 启用），但实际几乎没触发。这说明：

- 靠提示词"鼓励协作"没有用；
- 计划 D15 把问答面做成**第一等交互面**（用户在群里直接 @ Bot）是对的方向，但必须**代码可见**（线程 UI + 状态可见），不能只靠提示词。

## 6. 采集方法（可重跑）

数据库起在 `blockmemory-postgres`（5432，口令 `blockmemory_dev`）。全部指标可复现：

```bash
# 全局盘面
docker exec blockmemory-postgres psql -U blockmemory -d blockmemory -c "
SELECT round(sum(input_tokens)/1e6,1) AS total_in_m,
       round(sum(output_tokens)/1e6,2) AS total_out_m,
       round(sum(latency_ms)/3600000.0,1) AS total_hours,
       count(DISTINCT session_id) AS sessions FROM session_logs;"

# 逐会话
docker exec blockmemory-postgres psql -U blockmemory -d blockmemory -c "
SELECT left(s.session_id,20) AS sess, left(s.goal,42) AS goal,
  (SELECT count(*) FROM agent_tree_nodes t WHERE t.session_id=s.session_id) AS nodes,
  (SELECT count(*) FROM session_events e WHERE e.session_id=s.session_id AND e.kind='token_usage') AS rounds,
  (SELECT count(*) FROM session_events e WHERE e.session_id=s.session_id AND e.kind='tool_call') AS tools,
  (SELECT count(*) FROM session_events e WHERE e.session_id=s.session_id AND e.kind='sub_agent_dispatch') AS disp,
  (SELECT count(*) FROM session_events e WHERE e.session_id=s.session_id AND e.kind='peer_ask') AS peer,
  (SELECT COALESCE(sum(l.input_tokens),0) FROM session_logs l WHERE l.session_id=s.session_id) AS in_tok,
  (SELECT COALESCE(sum(l.latency_ms)/60000,0) FROM session_logs l WHERE l.session_id=s.session_id) AS mins
FROM session_history s ORDER BY in_tok DESC;"
```

**已知口径问题**：

1. `session_logs.created_at` 是 `timestamp without time zone`，用它算墙钟会因时区回推得出"31 天"的荒谬值。**墙钟一律用 `latency_ms` 求和**。
2. 有日志的 139 个 session_id 远多于 `session_history` 的 19 条——历史清理删了会话行但日志留存。做逐会话分析时以 `session_history` 为准，做全局成本分析时才用全量 `session_logs`。
3. 两个大游戏会话（`…178883911272`、`…178875396847`）的 `token_usage` 事件为 0——它们的 token 存在 `session_logs` 里但没落 `session_events`。**同一指标要从两处取并集**，只看 `session_events` 会漏掉最贵的两个会话。
