# Codex 提示词：补齐控制台与原型的能力差距

> 复制以下全部内容作为给 codex 的任务输入。

---

## 背景与本次任务的性质

上一轮你完成了 A1（真实认证 + 删除 `?role=`）、A2（角色分层导航过滤）、
A3 后端（`models.go` 扩到 10 个别名 + `publicModelCapabilities`）、
A6 ADR（`docs/decisions/WEB_STACK_GO_LIVE.md`）。这些都已验证通过，不要回退。

**本次任务只有一个主题：把已经存在的数据接到渲染层上。**

核心诊断：`apps/web` 目前有三套互不相通的数据源。

```
① apps/web/src/main.ts:18-27  硬编码 providers 数组   ← sources() 实际渲染的
② apps/web/src/api/mock.ts + types.ts                ← 从未被 import，死代码
③ Control API 真实数据                                ← 只有 4 个 admin 视图在用
```

请先打开 `apps/web/src/api/mock.ts` 第 34-37 行。里面已经定义好了：

```js
fallbackChain: ["Groq: rate_limited", "Gemini API: exhausted"],
rateLimit: "retry-after: 18",
cache: "hit",
counterfactualPaidCost: null,
```

淘汰原因链、限流头快照、缓存命中、反事实费用——**产品最有说服力的字段全都
已经建模好了，但渲染层一行都没读。** 本次任务的绝大部分工作是接线，不是新建。

**因此：不要新写数据结构。先读 `types.ts` 和 `mock.ts`，复用已有定义；
缺什么再补，并同步更新 `types.ts`。**

---

## 不可协商的红线（继续生效）

`registry/providers.json` 实证：15 家供应商中 `pooling` 允许 0 家、
`resale` 允许 0 家。以下永久禁止实现：

1. 把用户个人免费额度汇入任何跨用户共享池。
2. 把个人订阅转为多人共用算力。
3. 按"贡献了多少免费额度"付钱、返现或分成。
4. 转售未取得书面上游授权的算力。
5. 批量代注册、验证码绕过、采集第三方密码 / Cookie / 登录态。

`pooling_allowed = false` 的渠道必须在**服务端**硬过滤，不能只做 UI 提示。

---

## 任务清单

### 任务 1（最高优先级）：能力矩阵接线 —— 原 A3 前端

**问题**：`main.ts:18-27` 的 `providers` 是 8 项硬编码数组，
形如 `["Groq", "always_free", "文本 / 工具", "可接入"]`。
`sources()` 只渲染 `item[0]`、`item[1]`、`item[2]`、`item[3]`。
后端 `publicModelCapabilities` 和 `registry/providers.json` 的 `capabilities`
完全没被使用。**这是用户反馈"看不到接入的模型是推理的还是多模态的"的直接原因。**

**要做**：

1. 新增 `GET /api/catalog`，返回**模型级**（不是供应商级）能力：

   ```
   provider_id, model_id, display_name
   input_modalities[]    text | image | audio | video | pdf
   output_modalities[]   text | image | audio | embedding
   dimension             tokens | images | characters | seconds | requests
   context_window, max_output
   tool_calling, json_schema_strict, streaming
   quota_type            one_time | daily_refill | rate_only | always_free | promo
   lifecycle             live | mock | candidate | ended
   compliance            training_use, commercial_use, pooling_allowed
   ```

   供应商级粒度不够：Qwen 与 Qwen-VL 能力不同，必须按模型建模。

2. **删除 `main.ts:18-27` 的 `providers` 数组**，`sources()` 改为读 `/api/catalog`。

3. 每个模型渲染能力芯片：`文本` `视觉` `图像` `语音` `嵌入` `重排` `工具调用` `流式`，
   加额度形态标签与计量单位。

4. 工具栏支持按能力筛选（参考 `src/prototype-v3.html` 的 `.filter-btn` 交互）。

5. `lifecycle` 必须显式区分 `live` 与 `mock`。当前 `free-vision` / `free-embed`
   只在 strict mock 中存在却出现在 `/v1/models`，属于薛定谔状态，必须消除。

**验收**：新用户打开「算力接入」，能在不点开任何详情的情况下，一眼看出
每个模型能做什么、额度是什么形态、现在是真通还是 mock。

---

### 任务 2：新增「场景选型」视图 —— 原 A4

`views` 数组仍是 14 项，没有这个视图。回答用户的真实问题：
**"我这个场景该用什么模型？"**

- 输入：任务类型（对话 / 代码 / 长文 / 图像理解 / 文生图 / 语音转写 / 向量化 / 重排）
- 输出：推荐别名 → 当前可用渠道 → 额度形态 → 预计延迟 → 合规标记 → 是否 live
- 数据来自任务 1 的 `/api/catalog`，不要新建数据源
- 放在导航「算力接入」之后

---

### 任务 3：路由可解释性回归 —— 原 D4

**问题**：`routing()` 的「候选解释」面板硬编码两条 `<article>`：
`mock-free / deepseek-r1`（selected）与 `paid-baseline`（rejected）。
无论运行多少次评估，永远是这两条。

**要做**：

1. `POST /api/policies/evaluate` 返回真实的候选评估结果。
2. 面板改为两栏：
   - **入选候选**：带分项得分（质量 / 容量 / 健康 / 延迟 / 稳定）
   - **被淘汰候选**：每条带**逐条淘汰原因**（合规过滤 / 限流窗口未到 /
     断路器 open / 能力不符 / 额度不足 / 分层未升级）
3. 复用 `mock.ts` 已有的 `fallbackChain` 结构。
4. 参考 `src/prototype-v3.html` 中 `.candidate` 与 `.rejected` 两个组件。

**这是整个产品可解释性的核心画面，也是与 ccswitch / new-api 最大的差异点。**

---

### 任务 4：回执补齐 —— 原 B2

`receipts()` 当前表格只有 5 列：Request ID / 协议 / 渠道 / 状态 / 费用。
`mock.ts` 里已建模但未渲染的字段全部补上：

- `fallbackChain` —— 回退链路时间线（最有说服力的回执是「429 → 换线 → 成功」）
- `rateLimit` —— 上游限流头快照（脱敏）
- `cache` —— 缓存命中层级
- `counterfactualPaidCost` —— 若走付费要花多少钱

服务端需真实计算 `counterfactual_paid_cost` 并写入回执，
它是任务 5 首页数字的唯一可信来源。

---

### 任务 5：首页价值主张与空状态 —— 原 A5 + A7

**问题**：`overview()` 4 个指标中 3 个是硬编码死数字，且都标着"样本/演示"：
「已复核候选（样本）15 家」「measured 样本 1.42M tokens」「rate_only 样本 96 次 / 18s」。
**显示被标注为假的假数据，比显示空状态更糟。**

**要做**：

1. 首屏主数字换成 **「本月你省了 ¥X」**，用任务 4 的 `counterfactual_paid_cost`
   汇总计算。诚实应体现在**数字可复核**，而不是每屏都道歉。
2. 无真实数据时显示**空状态 + 引导动作**，不显示假数字。
   覆盖：0 连接 / 0 回执 / 0 额度 / 0 团队成员。
3. 页面顶部的 `banner`（"所有额度数字均为演示/样本"）在真实数据接通后按视图收敛，
   不要全站常驻。边界声明收进「发布与合规」视图与折叠区。

---

### 任务 6：Copilot 重做为真对话 —— 原 D1

**问题**：全文件 0 处文本输入框。`copilot()` 的唯一输入是三个 `<select>`
（用途 / 协议 / Provider），核心逻辑是 `copilotStatus()` 算完成步数、
再用 if/else 决定按钮文案。它叫 Copilot，实际是 Onboarding Wizard。

**关键设计：让 Copilot 吃自己的狗粮 —— 通过本产品自己的 `/v1` 走
`smart-auto` 别名运行。** 收益是复利的：走 Tier 0 零成本；每次调用自产回执，
成为系统最真实的持续自测；免费层挂了 Copilot 就降级，这本身就是最诚实的
可用性信号。

工具分三类，权限递增，与 Scout Agent 的安全模型保持一致：

```
read_*     只读，直接执行
           查回执 / 查额度 / 查 catalog / 查用量 / 解释某次路由为何这样选
guide_*    引导，返回 UI 动作而非数据
           打开连接向导 / 跳转视图并高亮 / 填充表单草稿
propose_*  写操作，必须产出提案卡片 → 人工确认 → 才调 Control API
           改预算 / 启停渠道 / 调整策略
```

硬约束：

- **Copilot 不直接写库，只产出 proposal。**
- 不得读取任何明文密钥，不得读取提示词正文。
- 每次工具调用与确认写审计事件（actor、前后哈希、时间）。
- **现有 6 步向导不要删**，降级为 Copilot 的 onboarding skill，
  在新用户 0 连接时自动触发。

**前置依赖**：先读 `docs/decisions/WEB_STACK_GO_LIVE.md`。当前
`innerHTML` 全量重渲染 + 每次 `bind()` 重绑事件的架构，
做流式对话会很痛苦。若 ADR 已决定迁移，**先完成迁移再做本任务**；
若决定不迁移，必须先实现局部更新与 SSE 增量渲染能力。

---

### 任务 7：死代码清理 —— 原 A6

`apps/web/src/api/client.ts`(3.8KB) 与 `src/api/mock.ts`(5.4KB) 定义了完整的
`ApiClient` 抽象和类型化数据，但 `main.ts` **从不 import**（已确认 0 处引用）。

任务 1-5 完成后，`main.ts` 里的裸 `fetch` 应全部改走 `client.ts`。
`mock.ts` 保留为测试夹具，但必须标注用途，或移入 `tests/fixtures/`。

---

## 执行顺序

```
任务 1（能力矩阵接线）
   ├─> 任务 2（场景选型，依赖 /api/catalog）
   └─> 任务 3（路由可解释性）
任务 4（回执补齐）──> 任务 5（首页数字，依赖 counterfactual）
任务 6（Copilot，依赖 ADR 决策）
任务 7（死代码清理，最后做）
```

**任务 1 是所有 UI 工作的地基，必须最先完成。**
任务 6 可与 1-5 并行，但需先确认 Web 栈决策。

---

## 验收要求

每个任务完成后必须提交：改动文件、运行的命令与**真实输出**、
满足的验收编号、安全/数据影响、未完成项。只声称"已完成"无效。

### 本次特别要求：视觉验收

本轮任务的价值主要由人眼判断，自动化测试无法证明"信息密度够不够"。因此：

1. 每个视图在 1440×900 与 390×844 两个视口截图，存入 `previews/`。
2. 与 `src/prototype-v3.html` 对应视图并排比对，产出差异说明。
3. 说明每一处**有意的**差异及其理由（不是所有原型元素都该实现，
   但省略必须是决定，不是遗漏）。

### 不变的上线闸门

- 意外付费 = 0
- 跨租户/跨用户凭证串用 = 0
- 明文密钥进入日志/页面/导出/代码库 = 0
- 未取得书面上游授权的转售路径 = 0

### 文档同步

完成后同步更新：`PRODUCT_DEVELOPMENT_SPEC.md`、`RELEASE_0_BACKLOG.md`、
`TEST_MATRIX.md`、`output/release0-verification.md`。
