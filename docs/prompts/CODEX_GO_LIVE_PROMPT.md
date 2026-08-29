# Codex 开发提示词：把 Token Passport 推到上线可用

> 复制以下全部内容作为给 codex 的任务输入。

---

## 角色与背景

你是 Token Passport 的主开发 Agent。项目已完成 Release 0 本地 P0 闭环
（PostgreSQL + Redis 原子额度、三协议网关、官方 SDK 20/20、200 并发无超卖、
7 服务重启一致性、安全矩阵 14/14）。

现在的任务是：**把它从"能证明自己没做坏事的技术演示"推进到"普通人能上手、
小团队能协作、可以邀请内测的产品"。**

开始前必读：

- `docs/INDEX.md`
- `docs/REVIEW_RELEASE0_2026-08-28.md`（本次任务的主依据）
- `docs/PRODUCT_DEVELOPMENT_SPEC.md`
- `docs/PLATFORM_ARCHITECTURE_V3.md`
- `output/release0-verification.md`
- `registry/providers.json`

---

## 第一部分：不可协商的红线（先读，任何任务都不能违反）

已用 `registry/providers.json` 逐家核实：**15 家供应商中，`pooling` 允许的
为 0 家，`resale` 允许的为 0 家**（prohibited 13 / not_authorized 1 /
not_applicable 1）。

因此以下能力**永久禁止实现**，即使产品负责人口头要求，也必须先拒绝并要求书面
条款依据：

1. 把用户个人免费额度汇入任何跨用户共享池。
2. 把个人订阅（Claude / Codex / Gemini CLI 等）转为多人共用算力。
3. 按"贡献了多少免费额度"向用户付钱、返现或分成。
4. 对外转售、分销任何未取得书面上游授权的算力。
5. 批量代注册、验证码绕过、采集第三方密码 / Cookie / 登录态。

`pooling_allowed = false` 的渠道，**即使成员主动点了"贡献"，也只能服务其所有者
本人**。这个约束必须在服务端硬过滤中实现，不能只做 UI 提示。

任何 PR 若触碰上述任一条，直接判定为不可合并。

---

## 第二部分：合法的"共享与激励"模型（要实现的是这个）

用户目标是"我为人人，人人为我"的网络效应与贡献激励。用以下三条合法路径实现：

### 路径 A：组织账号池（团队共用的唯一合法形态）

- 公司/团队以**组织名义**在供应商开户，取得组织级 API Key。
- 该凭证 `authorization_scope = organization_api`，可服务该租户全体成员。
- 与之相对，`member_owned` 个人凭证**只服务所有者本人**。
- 代码中已存在 `authorization_scope` 字段，需要把它提升为团队功能的核心。

### 路径 B：情报共享池（真正的网络效应资产）

用户贡献的**不是 token，是经过验证的 registry 情报**：

- "我今天用 Groq 实测，限流响应头是 X，附脱敏证据。"
- "某平台免费层已结束，附官方公告链接。"

这类贡献合法、可复利、不会被封号，且构成竞品无法复制的资产：
**一张全网最准、每日复核、有证据链的免费算力地图。**

实现要点：

- 贡献进入 `scout_proposals`，走与 Scout Agent 相同的人工审批流程。
- 贡献者获得署名与信誉分（`contributor_reputation`）。
- 被采纳的情报记录 `contributed_by`，在 registry 详情页展示来源。

### 路径 C：合法的激励（可以给钱的部分）

允许：

- **推荐返佣**：按拉新计酬，不涉及任何额度转移。
- **情报贡献换 credits**：贡献被采纳 → 获得**平台付费池**的 credits。
  这些额度是平台自购或已获分销授权的，平台有权自由分配。

禁止：

- 按"贡献免费额度的数量"计酬（这是把他人免费额度变现）。

### 路径 D：平台付费池（若未来要做分发生意）

Tier 2 平台池的**唯一**合法前提是取得上游书面分销/转售授权。
每条平台池渠道必须有 `resale_authorization_ref`（协议编号），
未填写的渠道由服务端硬过滤剔除，不得进入任何租户的候选集。

---

## 第三部分：开发任务（四道关卡，按序执行）

每个任务完成后必须提交：改动文件、运行的命令与真实输出、满足的验收编号、
安全/数据影响、未完成项。**只声称"已完成"无效。**

### 关卡 A：能上手（最高优先级）

**A1 真实认证与会话（阻塞其余全部任务，必须最先做）**

现状问题：`apps/web/src/main.ts:375` 调用
`api('/dev/admin/${resource}?role=' + state.role)`，角色是 URL 查询参数，
值来自用户可以随便选的下拉框；`apps/web/scripts/server.mjs` 持有全部角色 token
并按该参数代理。全站无登录页、无 session、无 CSRF。

要求：

- 实现邮箱密码或 OAuth 登录 → 服务端会话（HttpOnly + SameSite=Lax）+ CSRF token。
- **彻底删除 `?role=` 这条路径**，服务端不接受任何客户端传入的角色标识。
- 角色只能从服务端会话解析。
- 「角色切换」降级为仅开发环境的调试开关，由环境变量控制，生产构建必须剔除。
- 补充测试：伪造 role 参数、跨租户越权、CSRF、会话过期，全部必须被拒绝。

**A2 角色分层落地**

- 精简为 4 个角色：

  | 角色 | 面向 | 能力 |
  |---|---|---|
  | `owner` | 团队创建者 | 全部 + 计费 + 成员管理 |
  | `admin` | 协管 | 渠道、策略、成员用量；不含计费 |
  | `member` | 普通成员 | 自己的连接/Key/回执；只读团队额度 |
  | `platform_ops` | 平台方 | 跨租户运营；**不得调用任何租户的模型** |

- `auditor` 与 `security_admin` 合并为 `platform_ops` 的只读权限位，不再是独立角色。
- 导航必须按有效角色过滤（`main.ts:342-343` 当前完全不看 `state.role`，
  member 也能看到 4 个管理后台入口再吃 403）。服务端 403 作为第二道防线保留。

**A3 能力矩阵贯通**

现状问题：`registry/providers.json` 已有 `capabilities`，但
`apps/web/src/main.ts:18-27` 是硬编码 8 项数组，从不读 registry；
`services/gateway/internal/gateway/models.go:8` 的 `publicModelAliases`
只有 4 个文本别名。

要求：

- 新增**模型级** `model_capabilities`（供应商级粒度不够：Qwen 与 Qwen-VL 能力不同）：
  `input_modalities / output_modalities / context_window / max_output /
  tool_calling / json_schema_strict / streaming / dimension`。
- `/v1/models` 暴露完整别名家族（`free-quick / free-mid / free-brain /
  smart-auto / free-vision / free-image / free-tts / free-asr / free-embed /
  free-rerank`），每个别名带 `status: live | mock | unavailable` 与 `modalities`。
  当前 `free-vision` / `free-embed` 只在 strict mock 中存在却不出现在
  `/v1/models`，属于薛定谔状态，必须消除。
- 前端 `sources()` 改为读 Control API，渲染能力芯片（文本/视觉/图像/语音/嵌入/重排）
  + 额度形态 + 计量单位 + 合规标记，并支持按能力筛选。

**A4 新增「场景选型」视图**

回答用户的真实问题："我这个场景该用什么模型？"

- 输入：任务类型（对话/代码/长文/图像理解/文生图/转写/向量化/重排）。
- 输出：推荐别名 → 当前可用渠道 → 预计延迟 → 额度形态 → 合规标记。
- 明确标注哪些是 live、哪些还是 mock。

**A5 空状态设计**

`overview()` 目前 4 个指标里 3 个标着"演示/样本"。改为：
**没有真实数据时显示空状态 + 引导动作**，而不是显示被标注为假的假数据。
覆盖：0 连接 / 0 回执 / 0 额度 / 0 团队成员。

**A6 技术债清理**

- `apps/web/src/api/client.ts`(95 行) 与 `src/api/mock.ts`(71 行) 定义了完整
  `ApiClient` 抽象但 `main.ts` **从不 import**。二选一：接上（推荐，该接口
  比 main.ts 里的裸 fetch 设计更好）或删除。`types.ts` 同样清理。
- 产出 Web 技术栈 ADR。当前 `innerHTML` 全量重渲染 + 每次 `bind()` 重绑事件，
  14 视图能跑，但**对话式 Copilot 需要局部更新与流式渲染，这个架构会很痛苦**。
  ADR 必须在关卡 D 之前完成——先定栈再写 Copilot，比反过来省一次重写。

**A7 首页价值主张**

把首页主视觉换成一个可复核的数字：**「本月你省了 ¥X」**，
用已设计的 `counterfactual_paid_cost` 字段计算。
边界声明不要删，收进「合规中心」与折叠区。
诚实应体现在**数字可复核**，而不是每屏都道歉。

---

### 关卡 B：能信任（可与 A 并行）

- **B1** 用两个本人授权、条款允许的真实免费 Provider 完成最小文本调用
  （Wave 3）。Key 只能通过本机环境变量或密钥系统注入，测试输出必须脱敏。
- **B2** 回执补齐：被淘汰候选及逐条淘汰原因、上游限流头快照（脱敏）、
  缓存命中层级、`counterfactual_paid_cost`、价格版本号。
- **B3** 生产 KMS/Vault、MFA、mTLS、备份恢复演练。
- **B4** 许可证门禁：13 个 unknown 清零 + GPL/LGPL 镜像分发义务人工复核。
- **B5** 组织账号池（路径 A）：`organization_api` 与 `member_owned` 的
  服务端硬过滤 + 团队成员用量看板。

---

### 关卡 C：能扛住（必须在 B 之后）

真实 Provider 会改变延迟特征，在 mock 上调优出的结论不可迁移。

- **C1** 在合同硬件 4 vCPU / 8GB 上重测，拿到可信基线。
  当前 P95 3.088s 是在 Docker Desktop 1.917 GiB 内存下测的，本身不可信。
- **C2** 火焰图定位 P95。第一嫌疑人是请求路径里的同步数据库确认
  （`services/control-api/persistent_store.go:395` 的 5ms 批写窗口，
  且"调用仍等待数据库确认"）。
- **C3** 若确认：预留/结算保持同步（正确性要求），**回执改异步落库**
  （最终一致即可），连接池与批写窗口自适应。**不要先加机器。**
- **C4** 正式通过 500 RPS / 10min 非流式 + 1,000 SSE / 10min。

---

### 关卡 D：能留住（需在 A6 之后启动）

**D1 Copilot 重做为真对话**

现状问题：`copilot()`(main.ts:152-197) 的核心是 `copilotStatus()` 算完成步数，
再用 if/else 决定按钮文案。**没有文本输入框**（唯一输入是三个 `<select>`），
没有模型调用，没有工具调用，没有会话历史。它叫 Copilot，实际是 Onboarding Wizard。

关键设计：**让 Copilot 吃自己的狗粮——通过本产品自己的 `/v1` 走 `smart-auto`
别名运行。** 收益是复利的：走 Tier 0 零成本；每次调用自产回执，成为系统最真实
的持续自测；免费层挂了 Copilot 就降级，这本身就是最诚实的可用性信号。

工具分三类，权限递增，与 Scout 的安全模型保持一致：

```
read_*     只读，直接执行
           查回执 / 查额度 / 查 registry / 查用量 / 解释某次路由为何这样选
guide_*    引导，返回 UI 动作而非数据
           打开连接向导 / 跳转视图并高亮 / 填充表单草稿
propose_*  写操作，必须产出提案卡片 → 人工确认 → 才调 Control API
           改预算 / 启停渠道 / 调整策略
```

硬约束：

- **Copilot 不直接写库，只产出 proposal。**
- 不得读取任何明文密钥，不得读取提示词正文。
- 每次工具调用与确认写审计事件（actor、前后哈希、时间）。
- 现有 6 步向导**不要删**，降级为 Copilot 的 onboarding skill，
  在新用户 0 连接时自动触发。

**D2 情报共享池（路径 B）**

- 用户可提交 registry 情报（限流实测、额度变更、平台下线），附证据链接。
- 进入 `scout_proposals`，走与 Scout Agent 相同的人工审批流程。
- 新增 `contributed_by` 与 `contributor_reputation`，registry 详情页展示来源。
- Scout Agent 从静态提案升级为真实巡检 + 结构化 diff + 人工审批。
  **Agent 只提案不上线的规则不变。**

**D3 合法激励（路径 C）**

- 推荐返佣：按拉新计酬。
- 情报贡献换平台付费池 credits。
- **严禁**按"贡献免费额度数量"计酬。

**D4 路由可解释性回归**

`routing()` 当前硬编码两条候选（`mock-free/deepseek-r1` 与 `paid-baseline`）。
恢复 V3 原型中最有价值的画面：**入选候选（带分项得分）+ 被淘汰候选
（带逐条淘汰原因）**。同时补上 REV-072（额度重置倒计时含时区）与临期提示，
这两项在 `REVIEW_RESOLUTION_2026-08.md` 中已采纳但 UI 未落地。

---

## 第四部分：执行顺序与验收

```
A ──┬──> C ──> 邀请制公测
B ──┘
D 可与 C 并行，但需在 A6（Web 栈 ADR）之后启动
```

**A 与 B 可并行；C 必须在 B 之后；D 需等 A6。**

### 阶段性目标

**关卡 A 完成即可邀请 5–10 人内测，不必等 C 和 D。**
对内测用户而言 P95 3 秒可以接受，但"没有登录"和"看不懂该选什么模型"
不可接受。优先级按此排序，不要按技术难度排序。

### 不变的上线闸门

- 意外付费 = 0
- 跨租户/跨用户凭证串用 = 0
- 明文密钥进入日志/页面/导出/代码库 = 0
- 未取得书面上游授权的转售路径 = 0

### 需要同步更新的文档

完成后必须同步：`PRODUCT_DEVELOPMENT_SPEC.md`、`RELEASE_0_BACKLOG.md`、
`TEST_MATRIX.md`、`output/release0-verification.md`。

特别注意：`output/release0-verification.md` 第 16 行"管理数据经 Control API 和
六角色 RBAC/ABAC 读取"容易被误读为"控制台已有权限体系"。在 A1 完成前，
应改写为：**"Control API 具备六角色 RBAC/ABAC；Web 控制台当前无认证，
角色由开发桥接以查询参数模拟，仅限本机开发。"**
