# Free Token Passport 产品开发需求说明书

- 版本：V1.0（开发前最终候选）
- 日期：2026-08-26
- 状态：用户已于 2026-08-26 批准；已冻结为 Release 0 开发基线并进入实施
- 产品形态：个人/受控小团队 BYOK 算力控制平面 + 多协议智能中转站

## 1. 产品结论

Free Token Passport 把分散、易变、计量单位互不相同的免费额度，变成可预算、
可解释、绝不误扣费的统一资源池。用户只管理一个 Passport 账号，把自己合法
持有的模型平台 API Key 连接起来，并通过一个统一中转地址调用。

产品的核心价值不是宣称“无限免费 Token”，而是把不稳定、分散、难管理的
免费额度变成可观察、可控制、可解释的个人模型资源池。

首版以 Go 自研数据/控制平面建立 OpenAI 与 Anthropic 兼容入口、用户中转 Key
和基础渠道能力；LiteLLM 作为可替换的隔离传输适配层，New API 仅作为渠道和
运营设计参考或未来持证适配器。Passport 自研以下差异化核心：

1. 供应商开户引导和连接状态。
2. 用户级加密凭证归属。
3. 免费额度、限流和活动状态账本。
4. 任务识别、候选过滤、评分与硬预算策略。
5. 成功、失败和阻断请求的可解释回执。
6. 未来白标伙伴的租户策略和运营证明。

## 2. 产品边界

### 2.1 首版必须做到

- 用户注册并登录一个 Passport 账号。
- 通过官方链接前往供应商注册或控制台。
- 用户自行创建 API Key 后，回到 Passport 连接并验证。
- 一个用户只能使用自己拥有的供应商凭证。
- 提供 `/v1` OpenAI 兼容入口和 Passport 中转 Key。
- P0 支持 OpenAI `Responses`、`Chat Completions`、`Models`、`Embeddings`，
  以及 Anthropic `Messages` 文本/工具合同；进入网关后统一转换为版本化
  Canonical Request IR。
- 提供文本别名 `free-quick`、`free-mid`、`free-brain`、`smart-auto`，以及
  `free-vision`、`free-image`、`free-video`、`free-tts`、`free-asr`、
  `free-embed`、`free-rerank` 多模态别名合同。
- 默认开启 free-only，初始与重试均不得进入任何已知或未知付费线路。
- 每次请求生成可查看的路由和费用回执。

### 2.2 首版明确不做

- 不批量注册第三方账号，不自动处理验证码、实名、手机、邮箱或银行卡。
- 不收集第三方平台密码。
- 不共享、池化或转卖用户免费额度。
- 不把个人 ChatGPT/Codex 或其他订阅凭证共享给小团队；订阅实验通道只允许
  本人使用并强制 `pooling_allowed=false`。
- 不承诺固定免费 Token 数量。
- 不把提示词或响应全文作为默认运营日志。
- 未取得授权和完成合规评估前，不公开销售第三方 API 访问能力。

## 3. 目标用户与权限

| 角色 | 目标 | 核心权限 |
|---|---|---|
| 个人用户 | 管理自己的免费额度并统一调用 | 连接/删除自己的凭证、生成中转 Key、设置预算、查看自己的回执 |
| 租户管理员 | 管理受控小团队 | 管理成员策略、组织 Key、允许的供应商和别名、查看聚合指标 |
| 平台运营 | 维护供应商与活动状态 | 更新供应商注册入口、条款标记、模型映射、活动有效期 |
| 安全审计员 | 检查风险和证据 | 只读查看审计事件、脱敏回执、安全告警和策略变更 |
| 系统服务账号 | 执行健康检查和路由 | 最小权限读取加密凭证引用、写入健康/额度快照和回执 |

租户管理员不能查看成员上游 Key 明文；平台运营不能调用用户模型；审计员
默认不能查看提示词正文。

## 4. 核心用户旅程

### 4.1 首次开通

1. 用户注册 Passport 并完成登录。
2. 进入“供应商连接”，选择 B.AI、阿里百炼等供应商。
3. 页面展示地区、实名、绑卡、活动不稳定性和转售限制标签。
4. 用户点击官方入口，在新标签完成第三方平台流程。
5. 用户把自己创建的 API Key 粘贴回 Passport；OAuth 只有 Registry 明确允许且
   本人使用时才能进入隔离实验通道。
6. 后端加密凭证并做最小验证调用。
7. 验证成功后读取或估算可用模型、额度、限流和有效期。
8. 连接进入 `verified`，相应模型加入该用户候选池。

### 4.2 统一调用

1. 用户生成 `wb_live_*` 中转 Key。
2. 把客户端 `base_url` 改成 Passport `/v1`，模型改成稳定别名。
3. 请求进入身份认证和租户/用户定位。
4. Policy Engine 识别任务要求并生成候选。
5. 硬规则过滤不满足归属、能力、额度、健康和预算的候选。
6. 对剩余候选评分，选出最优线路并形成费用上限合同。
7. Relay Adapter 按精确渠道调用 LiteLLM/原生适配器；适配层无权路由或提高
   成本层级，随后回写真实 tokens、费用、延迟和错误。
8. 用户在回执中查看“选择了谁、为什么、是否回退、花了多少钱”。

### 4.3 免费容量耗尽

1. 主线路返回额度耗尽或 429。
2. 错误分类器确认属于可回退的瞬时/容量问题。
3. Policy Engine 重新计算剩余的免费候选。
4. 有免费候选则继续；没有则立即停止。
5. 免费模式返回结构化阻断错误，不调用任何付费或费用未知线路。
6. 回执标记阻断原因、已尝试线路和可采取的动作。

## 5. 信息架构与页面需求

### 5.1 总览

必须显示：

- 已验证供应商数。
- 免费额度账本按 `quota_type` 与 `dimension` 分区显示：确认余额、文档额度、
  速率窗口、永久免费和促销估算互不加总。
- 今日调用量、成功率和免费完成率。
- free-only 状态与付费预算。
- 各供应商容量、健康度、最后复核时间。
- 当前中转接入示例和模拟/测试调用入口。

容量必须显示来源、置信度、有效期、重置时刻和时区。促销估算不能展示成确定
余额；Token、请求、Neurons、字符、秒、图片和分钟不得换算或合计。

### 5.2 供应商连接

供应商卡片字段：名称、地区、官方注册链接、控制台链接、认证方式、实名/绑卡
要求、BYOK/转售/商用/训练使用标记、可达性、数据驻留、支持能力、免费形态、
活动有效期和最近复核时间。平台必须支持搜索以及按文本、视觉、图像、音频、
Embedding、Rerank 分组；Registry 目标不少于 15 家，但具体免费数字上线前逐家回
官方来源复核。

连接状态：

```text
not_started -> official_page_opened -> credential_submitted -> verifying
-> verified -> quota_known
                |-> verification_failed
verified/quota_known -> degraded | exhausted | expired | revoked
```

`provider_registry.status` 使用 `active | degraded | ended`。模型下线时保留墓碑、
`ended_at` 与 `successor_model_id`；`reviewed_at` 超过 7 天自动降低 documented /
estimated 置信度，超过 30 天进入 degraded 并加入运营待复核队列。

状态变化必须写入审计事件。删除连接后应立即阻止新请求，并异步清除密文和
相关缓存；历史回执只保留脱敏引用。

能力目录必须通过认证的 `GET /api/catalog` 返回模型级字段，至少包含 provider、
标准别名、输入/输出模态、计量维度、上下文、工具/JSON/流式能力、额度形态、
生命周期、训练使用、商业范围、池化标记和 `live | mock | unavailable` 证据标签。
浏览器不得维护第二份 Provider/模型候选常量。

“场景选型”位于“算力接入”之后，覆盖日常对话、代码开发、长文推理、视觉理解、
图像生成、ASR、Embedding 和 Rerank。目录推荐与实际路由必须分开展示；目录有
能力但尚未接入策略路由时明确阻断，不得让文本候选冒充多模态执行路线。

### 5.3 智能路由

用户可以配置：稳定别名、免费模式、允许/禁用供应商、质量偏好、最大延迟、
允许的上下文长度、每日/月度预算。普通用户不直接编辑底层渠道权重。

实验室页面应展示一次评估的候选、被过滤原因、分项得分和最终线路。生产请求
不返回内部密钥或敏感供应商错误正文。
 POST /api/policies/evaluate 调用 Policy 的同一筛选与评分逻辑。
该入口只读，不创建额度预留、不签发 credential grant；返回 selected、候选评分、
阻断原因和 fallback chain。真实执行仍必须走 select -> reserve -> grant。

### 5.4 接口网关与开发者中心

必须提供可复制但不泄密的接入配置、协议选择、模型别名清单和交互式测试台：

- OpenAI Responses、Chat Completions、Anthropic Messages 三种请求示例。
- 展示“入口协议 -> Canonical IR -> 目标协议”的字段映射与能力检查结果。
- 标明 `supported | emulated | unsupported | unknown`；strict 模式不允许静默
  丢弃字段。
- 流式测试显示事件顺序、首 token 锁线、usage 与最终回执 ID。
- Relay Key 只在创建时显示一次；后续只显示 prefix、指纹、末四位、权限和预算。
- 开发者中心不得展示真实上游 Key、内部 Secret Broker grant 或上游完整错误正文。

### 5.5 调用回执

回执至少包含：

- Passport request ID 与上游 request ID 的脱敏引用。
- 请求别名、任务类型、选中供应商和实际模型。
- 候选过滤和最终选择原因。
- 估算/实际输入输出 Token、延迟、重试次数。
- 免费额度前后快照（若可读）、费用、预算合同。
- 脱敏后的上游限流头快照、缓存命中与层级。
- `counterfactual_paid_cost` 及其定价版本；没有该字段不得汇总“避免付费”。
  定价版本、输入价和输出价必须完整配置后才计算；缺少任一项写明 unavailable，
  首页不得汇总为节省金额。
- 成功、上游失败、策略阻断等状态。

提示词和模型响应正文默认不进入回执。需要排障时使用用户主动授权的短期
诊断模式，并设置严格的保留期。

### 5.6 团队与权限

团队页必须能管理 owner/admin/member/platform_ops 四个角色、Relay Key、组织 Key、
成员自己的连接和授权范围。platform_ops 合并原审计与安全只读职责，不得签发
租户 Relay Key 或调用任何租户模型。任何 `personal_only` 或 `pooling_allowed=false` 的渠道，即使
成员主动点击贡献，也只能服务该成员本人的请求。删除成员或吊销 Key 后，热缓存
和新请求必须立即失效。

### 5.7 运营管理

首版后台不是一张供应商表，必须覆盖：租户/成员/Key、Provider Registry、模型
能力与映射、渠道健康/限流/断路器、策略与别名、回执与路由回放、SLO 与并发、
安全告警、审计、Capacity Scout 提案以及发布闸门。钱包、充值、平台共享池在
Release 0 中显示为“未启用”，不得有前端假充值或可调用的写接口。

完整后台模块和权限矩阵见 `PLATFORM_ARCHITECTURE_FINAL.md` 第 9 节。

### 5.8 Copilot 平台助手

助手必须提供自然语言文本输入，并通过本站 `/v1` 的 `smart-auto` 调用模型。
工具分为三类：`read_*` 直接返回脱敏只读结果；`guide_*` 只导航到对应页面；
`propose_*` 只生成待确认提案。Release 0 的确认动作记录审计但不执行策略写入。
六步向导仅在零连接时作为入门 skill 保留，不再是助手主体。

工具审计只允许记录工具名、actor、结果状态和脱敏资源 ID；不得记录 prompt、
模型正文、API Key、Cookie、Authorization 或 credential。当前 vanilla 控制台提供
非流式 Alpha 对话闭环；可取消 SSE、重试与多实例会话仍以 Web 栈 ADR 的 Next.js
迁移为上线前门槛。

## 6. 智能路由规则

### 6.1 稳定别名

| 别名 | 使用场景 | 质量目标 | 默认回退 |
|---|---|---|---|
| `free-quick` | 分类、提取、短对话、批任务 | 最低延迟且免费 | 其他免费快速模型 |
| `free-mid` | 写作、代码、结构化生成 | 中高质量且免费 | 其他免费中档模型 |
| `free-brain` | 推理、复杂代码、长分析 | 当前最强免费模型 | 免费中档模型后停止 |
| `smart-auto` | 用户默认入口 | 满足任务的最低成本路径 | 严格服从用户预算策略 |
| `free-vision` | 图片、PDF、视频理解 | 匹配输入模态且免费 | 其他免费视觉模型 |
| `free-image` | 文生图 | 图片维度内免费 | 其他免费图片模型 |
| `free-video` | 文生视频 | 合同预留，R0 不承诺真实适配 | 无候选则停止 |
| `free-tts` | 语音合成 | 字符/秒维度内免费 | 其他免费 TTS |
| `free-asr` | 语音识别 | 分钟/秒维度内免费 | 其他免费 ASR |
| `free-embed` | 向量化 | 请求/Token 维度内免费 | 其他免费 Embedding |
| `free-rerank` | 重排序 | 请求/Token 维度内免费 | 其他免费 Rerank |

### 6.2 硬过滤条件

候选必须同时满足：

```text
tenant_id/user_id 与请求者一致
AND credential_state = verified
AND provider/model 允许当前部署模式使用
AND model_capabilities 满足端点、输入/输出模态、上下文、工具和 JSON 要求
AND 数据训练/商用/地区/驻留规则满足用户策略
AND circuit_state != open
AND rate_limit_state.next_available_at <= now
AND quota reservation 原子成功
AND cost_mode 与本次预算合同兼容
```

`cost_mode` 为 `free_guaranteed | free_until_threshold | paid | unknown`。
free-only 允许 guaranteed；threshold 仅在剩余额度乘 0.9 安全边际大于本次估算
上限时允许；paid 与 unknown 均硬阻断。硬过滤在评分前执行，任何分数不能绕过。

### 6.3 评分

Release 0 使用可插拔 `Scorer` 接口和一套默认固定权重：任务质量匹配 40、同一
dimension 内的免费容量 20、健康度 15、延迟 10、上下文匹配 10、活动稳定性 5。
质量分必须记录公开评测/运营配置/用户历史成功率来源；权重版本必须可回放。
级联路由接口预留到 Release 1，不在 R0 自动二次调用模型评判质量。

### 6.4 错误和重试

| 错误类型 | 是否重试 | 行为 |
|---|---|---|
| 401/403 凭证无效 | 否 | 标记连接需修复，停止该连接 |
| 400 请求无效 | 否 | 原样返回安全化错误 |
| 402/额度不足 | 可换线路 | 重新选择该用户其他免费候选 |
| 429 限流 | 可换线路 | 学习响应头/Retry-After，更新下一可用时刻，选择其他免费候选 |
| 5xx/网络/超时 | 有界重试 | 未输出首 Token 时可换线路；输出后不得换线 |
| 内容政策拒绝 | 否 | 返回拒绝，不通过换模型绕过 |

重试由 `{总时限, 总尝试数, 每候选最多一次}` 三元约束；首 Token 已返回后上游
中断，返回可解释的截断错误，不拼接其他模型输出。断路器使用
`closed -> open -> half-open` 与指数退避。免费请求的最大费用永远为 0。

限流状态按 connection 维护 `{RPM, TPM, RPD, concurrent}` 本地令牌桶，优先从
响应头被动学习。并发请求必须执行 Redis 原子 `reserve -> dispatch -> settle`，
预留带 TTL，结算按实际用量回冲。

## 7. 数据模型

| 实体 | 关键字段 |
|---|---|
| `users` | id, tenant_id, status, role, created_at |
| `provider_registry` | provider, URLs, auth_mode, status, ended_at, successor_model_id, training/commercial/resale, realname/card, reachability, residency, reviewed_at |
| `provider_connections` | user_id, provider_id, state, credential_ref, verified_at |
| `credential_secrets` | vault_ref, encrypted_blob, key_version, fingerprint, deleted_at |
| `quota_snapshots` | connection_id, quota_type, dimension, limit/used/balance, reset_at/timezone, rate_limits, promo_ends_at, volatility, confidence, source_ref, observed_at, valid_until |
| `rate_limit_state` | connection_id, rpm/tpm/rpd/concurrent buckets, next_available_at, learned_from, updated_at |
| `model_capabilities` | provider/model, endpoints, input/output_modalities, streaming, tools, json, context/output limits, caching, reasoning, vision detail |
| `route_policies` | owner_id, alias, allowlist, free_only, no_training, region/residency, daily/monthly_limit |
| `quota_reservations` | request_id, connection_id, dimension, reserved, expires_at, settled_at |
| `request_receipts` | request_id, owner_id, route, usage_by_dimension, cost, counterfactual_paid_cost, rate_headers, cache, retries, reason, status |
| `audit_events` | actor_id, action, target_ref, before_hash, after_hash, occurred_at |

所有业务表都必须带租户/用户归属。缓存 Key 也必须含租户和用户，禁止仅以 provider
或模型命名造成串用。`quota_type` 使用 `one_time | daily_refill | rate_only |
always_free | promo`；`dimension` 使用 `tokens | requests | neurons | characters |
seconds | images | minutes`；`confidence` 使用 `measured | header_reported |
documented | estimated`。estimated 不能单独作为 free-only 放行依据。

## 8. API 合同

```text
POST   /api/auth/session
POST   /api/passport/connections
POST   /api/passport/connections/{id}/verify
GET    /api/passport/connections
DELETE /api/passport/connections/{id}
GET    /api/passport/capacity

POST   /api/relay-keys
GET    /api/relay-keys
DELETE /api/relay-keys/{id}
POST   /api/policies/evaluate
PUT    /api/policies/free-only
PUT    /api/policies/budget

POST   /v1/responses
POST   /v1/chat/completions
POST   /v1/embeddings
POST   /v1/messages                  Anthropic Messages 兼容
GET    /v1/models

GET    /api/receipts
GET    /api/receipts/{request_id}
GET    /api/admin/providers
PUT    /api/admin/providers/{id}
GET    /api/admin/channels
PUT    /api/admin/channels/{id}/state
GET    /api/admin/tenants
GET    /api/admin/operations
GET    /api/admin/security/events
POST   /api/admin/scout/proposals/{id}/approve
POST   /api/admin/releases/{id}/gate
```

图片、语音、批处理端点在 Canonical IR 和能力合同中预留，Release 1 再开放：

```text
POST   /v1/images/generations
POST   /v1/audio/speech
POST   /v1/audio/transcriptions
POST   /v1/batches
```

入口协议必须先转换为 `Canonical Request IR v1.0`。出口响应保持与入口协议一致，
不得在 OpenAI/Anthropic 标准对象中随意注入 Passport 私有字段；私有证据使用
`x-passport-*` 响应头和回执 API。默认 `compat_mode=strict`，有损转换必须硬阻断。
详细字段、流事件、能力协商与错误映射见 `PLATFORM_ARCHITECTURE_FINAL.md`。

统一错误对象：

```json
{
  "error": {
    "code": "FREE_CAPACITY_UNAVAILABLE",
    "message": "当前没有满足策略的免费线路",
    "request_id": "req_xxx",
    "retryable": false,
    "actions": ["连接新的供应商", "等待限流恢复"]
  }
}
```

## 9. 技术架构

- Web：Next.js + TypeScript，一套应用覆盖用户控制台、开发者中心和管理后台。
- Passport 数据/控制平面：Go，按 `gateway/auth/policy/ledger/registry/admin` 模块
  划分，避免同一领域双栈。
- 传输层：隔离的 LiteLLM OSS 服务 + 必要原生适配器；禁用其自动路由、预算、
  fallback，由 Passport 传入精确渠道决策。
- New API：仅作为设计参考或未来经许可证审查的可替换 adapter，不作为核心。
- 数据库：PostgreSQL；缓存和任务：Redis + Worker。
- 密钥：生产使用 KMS/Vault 信封加密；本地版使用独立主密钥和每用户数据密钥。
- 可观测：结构化日志、指标、追踪和安全告警；秘密/正文默认禁止记录。
- 部署：Docker Compose 起步，后续伙伴版再评估容器编排。

任何传输组件都不能成为 Passport 用户与凭证归属的唯一数据源。中转层后续更换
时，公开 `/v1` 地址、Passport 中转 Key、Canonical IR、策略和历史回执保持不变。

并发热路径使用 Redis 原子预留、无状态 Go Gateway、HTTP/2 连接池、有界队列和
SSE 背压。基准环境的性能门槛见最终架构第 10 节与 `TEST_MATRIX.md`。

## 10. 安全与合规要求

- API Key 入库前在服务端加密，页面仅显示指纹和末四位。
- Relay Key 数据库只存 HMAC-SHA-256 摘要、prefix 与末四位；上游凭证使用
  AES-256-GCM 信封加密并把 tenant/user/connection 作为 AAD。
- 密钥不得出现在 URL、日志、埋点、异常栈、消息队列和备份导出中。
- 管理员无“显示明文 Key”功能。
- 每个请求在读取凭证前再次校验 tenant_id/user_id。
- Provider base URL 必须来自 Registry allowlist；阻断任意内网 URL、云元数据地址、
  DNS rebinding 和 TLS 校验绕过。
- 删除/撤销连接立即使缓存和后续请求失效。
- 公开服务前完成上游授权、许可证、内容安全、实名/日志、税务和当地监管评估。
- 仓库只允许 `.env.example` 占位符，不提交真实 secret。
- 用户/租户策略可硬过滤 `data_use_for_training = yes`、禁止商用、不可达或不满足
  数据驻留要求的线路；未知状态默认不进入企业/白标候选。
- 管理写操作记录 actor、reason、前后哈希；平台池、OAuth 订阅和高风险供应商均
  有独立 kill switch。
- 管理员启用 MFA；生产服务间使用短期身份或 mTLS，不共享万能 master key。

## 11. Release 0 实施范围

Release 0 只做个人/开发小组私有闭环：

1. Docker Compose 启动 Web、Go Gateway/API、Transport Adapter、PostgreSQL、
   Redis 和 mock provider。
2. 供应商注册表至少 15 家，均带官方来源、最近复核时间和合规/可达性字段；
   真实验证适配至少两家，其他使用待复核或可控测试适配器。
3. 加密存储用户 Key，生成一个 Passport 中转 Key。
4. `/v1/responses`、`/v1/chat/completions`、`/v1/models`、`/v1/embeddings` 和
   `/v1/messages` 支持 `free-quick` 与 `smart-auto` 的合同和 SDK smoke test。
5. 路由前硬过滤、可插拔评分、限流窗口、并发额度预留、断路器、有限重试、
   流式边界和免费硬阻断。
6. 文本别名全量可评估；多模态别名/能力/端点合同可测试，真实适配按 backlog。
7. 确定性精确缓存和供应商原生缓存透传；语义缓存推迟到 Release 1。
8. 请求回执、开发者中心和管理后台基础模块，包含 rate headers、cache、协议
   转换证据、SLO、安全事件与反事实付费成本。
9. 通过 401、429、5xx、超时、额度耗尽、活动过期、训练策略、并发预留和
   跨用户访问测试。

Release 0 不接支付、不开放公共注册、不进行商业转售、不共享个人订阅凭证。
钱包和平台池只作为锁定的后续设计，不提供可调用写接口。

## 12. 完成定义

只有同时具备以下证据，Release 0 才能称为闭环完成：

- 两个真实用户自有供应商 Key 完成加密连接和真实最小调用验证。
- 同一个 Passport 中转 Key 能通过稳定别名调用至少两个上游。
- OpenAI 官方 SDK 的 Responses/Chat 调用和 Anthropic SDK 的 Messages 调用通过
  同一 Relay Key 完成；文本、图片、工具和流事件转换的契约测试无静默丢字段。
- 路由和回执中的用户、供应商、模型、Token、费用和错误相互一致。
- 免费模式下对所有已知/未知付费候选、重试和回退均执行硬阻断。
- 构造用户 B 请求用户 A 凭证的测试始终被拒绝。
- 真实浏览器完成连接、生成中转 Key、模拟调用和查看回执的关键流程。
- 密钥扫描、自动测试、故障注入和 Docker 重启恢复测试通过。
- 在 4 vCPU/8GB mock 基准环境完成 500 RPS 非流式和 1,000 并发 SSE 验收，
  Gateway P95 自身开销不超过 30ms，且无额度超卖或持续资源泄漏。
- 管理后台能完成租户/Key、Registry、渠道、回执、运维、安全、Scout 与发布闸门
  的角色化浏览；前端隐藏与服务端权限测试一致。

详细任务与测试用例分别见 `RELEASE_0_BACKLOG.md` 与 `TEST_MATRIX.md`。
