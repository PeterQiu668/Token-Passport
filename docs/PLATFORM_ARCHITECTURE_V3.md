# Token Passport 平台技术说明 V3

- 版本：V3 草案
- 日期：2026-08-26
- 对应原型：`src/prototype-v3.html`
- 性质：**建议稿**。与 `PRODUCT_DEVELOPMENT_SPEC.md` 冲突时，以主 Agent 改写后的 spec 为准。
- 相对 V0.1 的变化：从「个人免费额度中转」升级为「三层算力 + 钱包 + 多租户 + AI 原生运营」的平台。

---

## 1. 核心抽象：一切上游都是渠道（channel）

平台内部**只认渠道**，不认「哪个供应商」「哪种接入方式」。三种接入源在
入库那一刻就被归一成同一个 channel 结构，路由层看到的是同一张表。

```text
channel
  id, tenant_id, owner_user_id
  source_type   enum(api_key | oauth_subscription | platform_pool)
  cost_tier     enum(0 | 1 | 2)     -- 0 自有免费 / 1 自有付费 / 2 平台池
  provider_id, model_group
  credential_ref                    -- 指向 vault，不存明文
  capabilities  -> model_capabilities
  quota         -> quota_snapshots  -- 五种形态，见 §5
  limits        -> rate_limit_state -- RPM/TPM/RPD/并发 四元组
  breaker       -> circuit_state    -- closed / open / half_open
  priority int, weight numeric      -- 分层与层内轮换
  pooling_allowed bool              -- 能否被同租户其他成员使用
  compliance    -> provider_terms   -- 训练/商用/转售/实名/驻留
  status enum(active | cooling | degraded | disabled | ended)
```

`cost_tier` 是本版最重要的新概念，取代了原来的 `free_only` 布尔开关：

| Tier | 含义 | 钱从哪出 | 默认 |
|---|---|---|---|
| 0 | 用户/团队自有免费额度 | 不花钱 | 永远可用 |
| 1 | 用户自有付费 Key | 用户自己的供应商账户，**不经过平台钱包** | 需显式开启 |
| 2 | 平台共享池 | 扣平台钱包余额 | 需预算授权 + 上游转售授权 |

**路由永远从 Tier 0 开始，逐层升级，且只在必要时升级。** 层级上限是策略给的
天花板，不是起点。

---

## 2. 开源底座选型：借鉴什么、不抄什么

不要从零写网关。建议的组合是「**LiteLLM 做传输层 + 自研 Policy/Ledger 层**」，
同时借鉴 new-api、ccswitch、tokenhub 的具体机制。

| 参考项目 | 借鉴的机制 | 不采纳的部分 |
|---|---|---|
| **new-api / one-api** | 渠道（channel）抽象、令牌（token）配额与模型白名单、分组倍率、模型映射 JSON、按优先级分层 + 层内加权随机、失败自动禁用、日志即账单 | 它的「统一额度」把不同供应商的钱抹平成一个数字，正是我们要避免的；它没有额度形态与合规字段 |
| **ccswitch 类** | 端点 profile 切换、健康探测、快速回退 | 只是客户端配置切换，没有服务端多租户与账本 |
| **tokenhub 类** | 订阅账号 → API 算力、OAuth token 刷新、5h 窗口感知、账号轮换、会话粘性 | **多账号池化对外供给**，这是转售红线，只保留「本人订阅本人用」 |
| **LiteLLM** | 100+ 供应商的协议适配与 OpenAI 兼容层、重试/回退原语、虚拟 Key | 它的路由策略太薄，预算与额度模型不满足需求，不作为决策层 |
| **Portkey / Requesty** | 缓存分层、护栏、按请求成本可观测的产品形态 | 闭源或托管，不作为底座 |

### 分层结论

```text
┌─ Passport 自研（差异化，必须自己写）
│   Policy Engine   任务解析、硬过滤、分层、轮换、预算合同
│   Quota Ledger    五形态额度账本、预留/结算、限流窗口学习
│   Wallet          双阶段记账、四级预算、反事实费用
│   Registry        供应商条款矩阵、生命周期、墓碑
│   Agents          算力猎手、运营 Copilot
├─ 开源可替换（隔离在 adapter 之后）
│   Transport       LiteLLM（或 new-api）负责协议适配与上游连接
└─ 基础设施
    PostgreSQL / Redis / 对象存储 / KMS
```

**硬约束：传输层不得做路由决策。** Policy Engine 选定渠道后，传输层只能执行，
不能自行换成另一条（尤其不能换成付费线路）。这是零误扣费的实现前提。

---

## 3. 三种接入源的落地方式

### 3.1 `api_key`（BYOK，主路径）

状态机沿用 V0.1，验证阶段额外补齐能力矩阵与条款字段：

```text
not_started → console_opened → credential_submitted → verifying
  → verified → capability_probed → quota_known
  ↘ verification_failed
verified → degraded | exhausted | expired | revoked
```

验证调用要一次性拿到：可用模型列表、上下文与能力、限流响应头、余额端点是否存在。
拿不到的字段一律 `unknown`，`unknown` 在 free-only 与商业租户下等同不可用。

### 3.2 `oauth_subscription`（订阅转算力，高风险）

tokenhub 类做法。技术上可行，合规上危险，因此：

- **Release 0 只允许「本人订阅 + 本人使用」，`pooling_allowed` 强制为 false。**
- 存 refresh token（信封加密），后台 worker 按供应商刷新周期续期。
- 建模「窗口配额」：多数订阅是滚动窗口（如 5 小时）而非日配额，需要
  `window_started_at`、`window_length`、`window_used_pct`。
- **会话粘性**：同一 `session_id` 在 TTL 内固定同一账号，避免 prompt cache 失效
  与上下文错位。只有窗口耗尽才强制解绑，并在回执中标注。
- 接入前必须逐条勾选风险确认，记录同意时间与条款版本。

### 3.3 `platform_pool`（平台自有付费池）

- 只有取得上游**转售/分销授权**的供应商才能进池，授权编号写入 registry。
- 未授权的供应商在路由层被硬过滤，不是靠运营记得关掉。
- 计费 = 模型单价 × 分组倍率，价格表带版本号与生效时间，回执引用调用时刻的版本。

---

## 4. 路由与调度：八阶段流水线

```text
1 Authenticate    中转 Key → tenant_id / user_id / policy
2 Classify        端点、模态、上下文、工具、流式、别名 → 任务画像（不调用付费模型）
3 Candidates      alias → model_group → channel 集合
4 Hard Filter     归属 / 能力 / 额度 / 限流窗口 / 断路器 / 预算 / 合规  ← 评分之前
5 Tier Gate       从 Tier 0 起，本层有可用候选就不升级
6 Select          层内轮换（见 §4.1）
7 Reserve         Redis 原子预留额度 + 并发槽，失败则换下一候选
8 Dispatch/Settle 调度 → 真实 usage 回冲 → 账本/钱包/回执
```

失败后回到第 4 步重新过滤（排除已失败渠道），**预算合同不变**。

### 4.1 层内轮换算法

```text
weight(c) =
      quality_match(c, task)          # 质量匹配，来自评测分 + 本租户历史成功率
    × capacity_ratio(c)               # 剩余额度占比；rate_only 用窗口剩余比
    × health(c)                       # 近 5 分钟成功率 EWMA
    × expiry_boost(c)                 # 额度临期 ×1.5，促销/volatile ×0.6
    ÷ (1 + inflight(c))               # 当前并发，实现最少使用

selected = weighted_choice(candidates, weight)   # 同优先级层内
若存在 sticky_session(session_id) 且该渠道仍可用 → 直接返回该渠道
```

三条设计要点：

1. **临期优先（`expiry_boost`）是免费额度产品独有的优化**：一次性赠送额度到期即
   作废，应优先消耗；永久免费额度可以慢慢用。
2. **`rate_only` 渠道不参与「容量」比较**，只判断「下一可用时刻是否在本次时限内」。
3. **`volatile`（促销）渠道自动降权**，避免把主力流量压在随时消失的活动上。

### 4.2 错误分类与重试

| 错误 | 重试 | 行为 |
|---|---|---|
| 401/403 | 否 | 标记连接需修复，禁用该渠道 |
| 400 | 否 | 安全化后原样返回 |
| 402 / 额度耗尽 | 换线 | 回写额度账本，本轮排除该渠道 |
| 429 | 换线 | 从 `retry-after` / `x-ratelimit-reset-*` 学习真实窗口 |
| 5xx / 网络 / 超时 | 有界 | 同线路最多 1 次，或换健康候选；受总时限约束 |
| 内容政策拒绝 | 否 | 直接返回，**不通过换模型绕过** |

**流式硬约束：首 token 返回前才允许切换线路；之后禁止切换。**

### 4.3 断路器

标准三态 `closed → open → half_open`，按渠道维度维护，指数退避，半开配额固定。
`open` 是硬过滤条件，不是扣分项。

---

## 5. 额度账本：五种形态

沿用 `REVIEW_2026-08.md` REV-002 的结论，本版是它的落地形式。

| `quota_type` | 关键字段 | 路由语义 | UI |
|---|---|---|---|
| `one_time` | balance, valid_until | 递减，到期归零，**临期加权** | 剩余 + 到期日 |
| `daily_refill` | limit, used, reset_at, reset_tz | 日内递减，按时刻回满 | 今日剩余 + 倒计时（含时区） |
| `rate_only` | rpm/tpm/rpd/concurrent | 只判断下一可用时刻 | 窗口剩余次数 + Ns 后重置，**不用进度条** |
| `always_free` | — | 恒可用，只受速率约束 | 「永久免费」标签 |
| `promo` | promo_ends_at, volatility | 每次请求前校验新鲜度，自动降权 | 促销期免费 + 结束时间 |

`dimension` 五种：`tokens / requests / neurons / characters / seconds / images`。
**不做跨单位换算**；评分只在同单位内比较，跨单位的唯一统一约束是预算合同。

`confidence` 四态：`measured > header_reported > documented > estimated`。
复核策略：**被动学习优先**（每次响应的 usage 与限流头都回写），零成本端点次之，
主动最小调用最后且有 per-provider 探测预算。

---

## 6. 钱包与计费

### 6.1 双阶段记账

```text
reserve(request_id, max_cost)      → 冻结，TTL 120s
   ├─ 成功 → dispatch
   └─ 失败 → 换候选或阻断（绝不透支）
settle(request_id, actual_usage)   → 实扣 + 回冲差额
timeout/crash                      → TTL 到期自动释放
```

所有流水双录（预留 / 结算 / 回冲 / 充值 / 阻断），每条关联 `request_id`，
可与回执逐笔对账。**充值只能由支付回调幂等入账，前端不得加余额。**

### 6.2 四级预算

自上而下取最严格值，任一层触顶即降级到 Tier 0 或返回结构化阻断：

```text
① 租户月预算 → ② 租户日预算 → ③ 成员日预算 → ④ 单请求上限
```

透支默认关闭且不提供开关白名单。

### 6.3 反事实费用

每条回执都计算 `counterfactual_paid_cost`：**若这次走平台池要花多少钱**。
它是「本月节省 ¥X」这个数字的唯一可信来源，也是产品最有力的价值证明。

---

## 7. 多租户模型

```text
tenant (个人 | 小团队 ≤20 | 白标)
  └─ user (owner | admin | member | auditor)
       └─ channel（个人持有）
       └─ relay_key（虚拟 Key，带 tier 上限、别名白名单、日预算）
  └─ wallet / budget_policy / route_policy
  └─ team_pool（成员显式贡献的渠道集合）
```

隔离要求：所有业务表带 `tenant_id`；**缓存键必须含租户与用户前缀**；
读取凭证前二次校验归属；删除连接立即失效缓存。

### 团队共建池的合规红线

成员把个人免费额度贡献给同事使用 = 「代表他人使用该账号」，多数免费条款禁止。
因此 `pooling_allowed` 由 registry 逐供应商维护：

> **标记为禁止的渠道，即使成员点了贡献，也只会在本人请求中使用，不会被路由到
> 其他成员的请求上。** 这是产品层面必须硬编码的限制，不能交给用户自己判断。

---

## 8. 两个 Agent

### 8.1 算力猎手（Capacity Scout）

每日巡检 → 结构化 diff → 提案 → **人工确认** → 写入 Registry + 审计事件。

```text
采集   38 个官方来源快照（文档/定价/状态页），与上版做 diff；不采信博客与二手清单
抽取   用模型把条款抽成 registry 字段（形态、单位、限流、训练、商用、地区、实名）
验证   与生产流量的真实响应头、错误码、usage 交叉核对；冲突时以实测为准并降置信度
提案   带来源链接、diff、影响面；无法确定一律 unknown，不猜
确认   人工采纳后才生效，生成回滚点
```

护栏（**不可配置为开**）：

- Agent 不得自动启用新渠道（可自动禁用异常渠道，因为方向是安全的）。
- Agent 不得注册第三方账号、处理验证码、实名或绑卡。
- Agent 不得自动外联获客。增长侧只做只读洞察：激活漏斗、流失预警、渠道 ROI。

> 关于「自找客户」：自动外联会退化成垃圾营销并带来法律风险。建议把它实现为
> **增长洞察 + 人工执行**，而不是自动化触达。

### 8.2 运营 Copilot

- **只读查询**走白名单工具（回执、账本、registry、用量聚合），不是裸 text-to-SQL。
- **写操作一律先生成提案卡片**，说明变更内容与影响面，人工确认后执行。
- 无法查看提示词正文，无法读取任何明文密钥。
- 每次工具调用与确认都写审计事件（actor、前后哈希、时间）。

---

## 9. 数据模型增量（相对 V0.1）

```text
新增：channels, model_capabilities, rate_limit_state, circuit_state,
      provider_terms, wallets, wallet_entries, budget_policies,
      model_prices, teams, team_pool_grants, scout_proposals,
      copilot_actions, price_versions
改写：quota_snapshots（五形态）、provider_registry（生命周期+条款）、
      route_policies（free_only → max_cost_tier）、
      request_receipts（+限流头快照、缓存命中、反事实费用、价格版本、tier）
```

---

## 10. 技术栈与部署

- Web：Next.js（与最终管理台同栈，避免双栈）
- API：TypeScript/NestJS 或 Go，**选一种**
- 传输层：LiteLLM 或 new-api 私有部署，隔离在 `relay-adapter` 之后
- 存储：PostgreSQL（账本、registry、回执）+ Redis（预留、限流、断路器、缓存）
- 密钥：生产用 KMS/Vault 信封加密；每租户数据密钥
- 部署：Docker Compose 起步；白标阶段再评估编排
- 可观测：结构化日志 + 指标 + 追踪；秘密与正文默认禁止记录

---

## 11. 分期建议

| 阶段 | 范围 | 完成判据 |
|---|---|---|
| **R0** | 渠道抽象、五形态账本、八阶段路由、Tier 0/1、预留、回执、单租户 | 零误扣费、零跨租户越权、两个真实供应商闭环 |
| **R1** | 钱包与 Tier 2、四级预算、团队与席位、精确缓存、算力猎手（人工确认） | 对账可复现、平台池上游授权齐备 |
| **R2** | 多模态七别名、Copilot、合规中心、白标租户 | 跨单位不换算验证通过、合规闸门全绿 |
| **R3** | 语义缓存、级联路由、SSO/Webhook、增长洞察 | — |

**上线闸门不变**：意外付费 = 0，跨租户串用 = 0，明文密钥泄漏 = 0；
公共注册与对外售卖在合规评估通过前保持关闭。
