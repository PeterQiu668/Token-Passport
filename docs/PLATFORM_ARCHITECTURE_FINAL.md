# Token Passport 最终平台技术架构

- 版本：V1.0
- 日期：2026-08-26
- 状态：开发前冻结候选；经用户确认后成为 Release 0 实施基线
- 对应原型：`src/prototype-v4.html`
- 适用范围：个人与受控小团队 BYOK 私有中转，不代表公共商业上线许可

## 1. 最终决策

Token Passport 不是“把很多 Key 塞进一个代理”的换皮 New API，而是一个把
**身份、凭证归属、供应商条款、能力、额度形态、预算合同、路由证据和调用回执**
组合成闭环的算力控制平面。

最终采用：

```text
Northbound SDK / Codex / App
  -> Edge Gateway
  -> Protocol Ingress (OpenAI / Anthropic)
  -> Canonical Request IR
  -> Auth + Tenant + Policy + Reserve
  -> Exact Channel Decision
  -> Transport Adapter (LiteLLM or native adapter, no routing authority)
  -> Provider API
  -> Canonical Event / Usage / Error
  -> Protocol Egress + Receipt + Settle
```

技术栈冻结为：

| 层 | 选型 | 结论 |
|---|---|---|
| Web 管理台 | Next.js + TypeScript | 控制台、开发者中心、管理后台统一一套前端 |
| 数据/控制平面 | Go | 鉴权、协议入口、策略、账本、回执、管理 API 均在同一语言内分模块 |
| 传输适配 | LiteLLM OSS 隔离服务 + 少量原生适配器 | 只做字段翻译和上游调用，不做路由、预算或自动回退 |
| 持久化 | PostgreSQL | 用户、租户、Registry、账本、回执、审计、Outbox |
| 热状态 | Redis | 原子预留、限流、断路器、会话粘性、短期精确缓存 |
| 密钥 | KMS/Vault 信封加密；本地使用主密钥模拟 | 每租户 DEK、AAD 绑定归属、无明文查看接口 |
| 可观测 | OpenTelemetry + Prometheus/Grafana + 结构化日志 | 正文和 secret 默认不进入日志、指标与 trace |
| 部署 | Docker Compose 起步；生产再上编排 | Release 0 不为 Kubernetes 过度设计 |

## 2. 开源采用边界

### 2.1 LiteLLM

采用 LiteLLM 的公开 OSS 传输能力：多供应商输入输出翻译、OpenAI 兼容错误、
流式和常见多模态端点。它必须运行在 `transport-adapter` 隔离边界之后，并配置：

- 禁用自身 fallback、weighted routing 和预算决策。
- 每次只接收 Passport 已选定的精确 `provider/model/channel_id`。
- 不在配置文件、数据库或日志中持久化用户明文 Key。
- 通过一次性 `credential_grant` 向 Secret Broker 取密钥；grant 绑定请求、渠道、
  目标主机和 30 秒 TTL，使用一次即失效。
- 固定经过许可证与依赖审计的版本，生成 SBOM；`enterprise/` 功能不默认纳入。

### 2.2 New API

New API 只借鉴渠道、模型映射、虚拟 Key、日志和运营界面，不作为 Passport
唯一数据源或核心路由器。原因：

1. 其统一额度不表达 Passport 的五种额度形态与多计量维度。
2. 其自动回退不能证明始终遵守本次 `max_cost` 合同。
3. 它与 Passport 的租户、钱包、回执和策略职责重复。
4. 当前官方仓库使用 AGPLv3；修改后通过网络提供服务需要履行相应源码义务。

允许两种后续方式：

- 作为未修改的独立内部组件做兼容性评估，并完成许可证审查。
- 获得适合商业/OEM 的书面授权后，实现 `new-api-adapter`。

不得直接 fork 后删除品牌、闭源部署或把它写成产品已获商业授权。

## 3. 产品运行模式

| 模式 | 允许的上游 | 使用者 | 钱包 | 状态 |
|---|---|---|---|---|
| Personal BYOK | 本人 API Key、官方允许的本人 OAuth | 本人 | 无 | Release 0 |
| Private Team BYOK | 每个成员自己的 Key；组织 Key 按组织授权 | 本人或明确授权成员 | 无 | Release 1 |
| Platform Pool | 平台签约且允许转售的渠道 | 租户成员 | 有 | Release 2 闸门后 |

ChatGPT/Codex 等个人订阅凭证默认 `personal_only=true`、
`pooling_allowed=false`、`resale_allowed=false`。个人账号可在本人的多台设备使用，
不等于可把登录凭证、OAuth token 或订阅额度交给团队共享。小团队必须使用每人
独立账号、正式组织席位，或供应商明确允许的 API 组织 Key。

## 4. 北向接口合同

### 4.1 Release 0 P0

```text
GET  /v1/models
POST /v1/responses
POST /v1/chat/completions
POST /v1/embeddings
POST /v1/messages                 Anthropic Messages 兼容入口
```

`/v1/responses` 是新应用和 Agent/Codex 类客户端的首选接口；
`/v1/chat/completions` 保留给现有 OpenAI SDK 生态；`/v1/messages` 让 Claude SDK
客户端不用改消息结构。图片、语音和批处理在 Canonical IR 中预留，真实适配按
Release 1 开启：

```text
POST /v1/images/generations
POST /v1/audio/speech
POST /v1/audio/transcriptions
POST /v1/batches
```

### 4.2 保持行业兼容

- OpenAI 入口使用 `Authorization: Bearer <passport_key>`。
- Anthropic 入口接受 `x-api-key`、`anthropic-version`，服务端内部仍映射到
  Passport Relay Key，不要求用户暴露上游 Anthropic Key。
- 标准响应体不塞入 Passport 私有字段；路由证据通过响应头和回执地址提供。
- 入口协议与出口协议一致：OpenAI 请求返回 OpenAI 对象/事件，Anthropic 请求
  返回 Anthropic 对象/事件。
- 新增字段按客户端可忽略原则；破坏性变更只能发布新的协议版本。

推荐响应头：

```text
x-request-id: req_xxx
x-passport-receipt-id: rcp_xxx
x-passport-route-tier: 0
x-passport-cache: miss | exact | provider
x-passport-warning: lossy_mapping_blocked
traceparent: 00-...
```

对团队成员可按策略隐藏真实供应商，只返回稳定别名和 tier；管理员在受控回执中
查看脱敏线路。

## 5. Canonical Request IR

所有北向协议先变成版本化内部对象。IR 不是 OpenAI JSON 的复制品：

```json
{
  "ir_version": "1.0",
  "request_id": "req_xxx",
  "tenant_id": "tnt_xxx",
  "actor_id": "usr_xxx",
  "ingress_protocol": "openai_responses",
  "alias": "smart-auto",
  "input": [
    {
      "role": "user",
      "blocks": [
        {"type": "text", "text": "..."},
        {"type": "image", "ref": "obj_xxx", "media_type": "image/png"}
      ]
    }
  ],
  "tools": [{"name": "search", "description": "...", "input_schema": {}}],
  "tool_choice": {"mode": "auto"},
  "generation": {
    "max_output_tokens": 2048,
    "temperature": 0.2,
    "stop": []
  },
  "response_format": {"type": "text"},
  "stream": true,
  "budget_contract": {
    "max_cost_tier": 0,
    "max_cost": 0,
    "deadline_ms": 30000,
    "max_attempts": 3
  }
}
```

内容块支持 `text | image | audio | file | tool_call | tool_result | refusal |
reasoning_summary`。原始思维链不进入 IR、日志或回执；只接受供应商明确提供的
可展示 reasoning summary。

### 5.1 转换矩阵

| 语义 | OpenAI Responses | Chat Completions | Anthropic Messages | Canonical IR |
|---|---|---|---|---|
| 系统指令 | `instructions` / input role | system/developer message | 顶层 `system` | instruction blocks |
| 文本 | `input_text` | message content | text block | text block |
| 图片 | `input_image` | image content part | image block | image block |
| 工具定义 | tools | tools | tools + input_schema | canonical tool |
| 工具调用 | function call item | tool_calls | tool_use | tool_call |
| 工具结果 | function output item | tool message | tool_result | tool_result |
| JSON 输出 | text format/schema | response_format | structured output 能力 | response_format |
| 流式 | named SSE events | data chunks | named SSE events | canonical events |
| 用量 | response usage | usage | message usage | usage by dimension |

### 5.2 能力协商与有损转换

每个模型能力必须声明 `supported | emulated | unsupported | unknown`。默认
`compat_mode=strict`：只要请求使用了目标渠道无法无损表达的工具、模态、JSON
schema、缓存、推理或 stop 语义，该渠道在评分前被硬过滤。

严禁静默删除字段。没有候选时返回：

```json
{
  "error": {
    "type": "invalid_request_error",
    "code": "UNSUPPORTED_FEATURE",
    "message": "没有渠道能完整支持本次请求",
    "param": "tools[0]",
    "request_id": "req_xxx"
  }
}
```

开发环境可显式使用 `x-passport-compat-mode: best_effort`，但必须返回 warning、
写入回执，并禁止在企业策略中默认开启。

## 6. 流式转换

内部流事件固定为：

```text
response_start
content_block_start
text_delta | tool_input_delta | reasoning_summary_delta
content_block_stop
usage_delta
response_stop | response_error
```

规则：

1. 上游首个可见内容事件写给客户端后，`route_locked=true`，之后禁止换模型。
2. 工具参数分片先按字符串累计，在 block stop 时做 JSON schema 校验。
3. 客户端断开立即取消上游 context，并在 5 秒内释放并发槽和未结算预留。
4. 心跳事件不得计为首 token；未知供应商事件记录指标后忽略，不能破坏流。
5. 流尾 usage 缺失时标记 `usage_confidence=estimated`，不得伪装成实测。
6. 首事件前发生 429/5xx/超时，才允许在原预算合同内重新选线。

## 7. 错误与幂等

内部错误统一为 `CanonicalError`，包含：

```text
code, category, http_status, retryable, safe_message,
provider_status, retry_after_ms, request_id, attempt_id, actions
```

出口再映射成 OpenAI 或 Anthropic 标准错误外壳。上游原始正文先脱敏，不直接
透传堆栈、Key、账户余额、内部 host 或供应商 request URL。

支持 `Idempotency-Key`：创建 Relay Key、连接、充值/钱包入账和非流式可重放
请求使用幂等表；同一个 key 与不同请求体冲突返回 409。模型生成本身默认不自动
重放，除非客户端显式声明可重试且尚未产生可见输出。

## 8. 路由、账本与成本合同

热路径固定顺序：

```text
Authenticate -> Normalize -> Classify -> Candidate Set -> Hard Filter
-> Tier Gate -> Score -> Atomic Reserve -> Credential Grant -> Dispatch
-> Settle -> Receipt
```

- 路由从 Tier 0 开始，本层有合格候选就不升级。
- `max_cost_tier` 是上限，不是首选层级；重试不能提高它。
- 免费请求同时要求 `max_cost_tier=0` 与 `max_cost=0`。
- 额度只在相同 dimension 内比较，不把 token、请求、字符、秒、图片互换。
- Redis Lua/Function 原子执行额度、并发槽和预算预留；PostgreSQL 账本最终对账。
- Outbox worker 负责回执聚合、审计和异步清理，不在请求内引入消息队列。
- 传输层返回 `usage`、限流头和错误事实，不得自行选择备用渠道。

## 9. 多租户与管理后台

### 9.1 权限模型

| 角色 | 允许 | 禁止 |
|---|---|---|
| owner | 租户设置、成员、策略、组织 Key | 查看成员上游明文 Key |
| admin | 成员、Relay Key、预算、回执聚合 | 计费设置、改平台 Registry、看正文 |
| member | 自己的连接、Key、请求与回执 | 使用他人 personal_only 渠道 |
| platform_ops | Registry、渠道健康、版本发布、审计与安全只读 | 签发租户 Key、调用租户模型、看用户正文 |

权限由服务端 RBAC + 资源归属 ABAC 同时校验；前端隐藏不是权限控制。

### 9.2 管理后台模块

最终后台必须有：

1. 租户、成员、席位、角色与 Relay Key。
2. Provider Registry、模型能力、条款、来源、复核日期、墓碑。
3. 渠道连接、健康、限流、断路器、价格版本和授权证据。
4. 路由策略、稳定别名、预算、缓存和 feature flags。
5. 实时流量、SLO、队列/连接池、热点租户和容量预测。
6. 成功/失败/阻断回执、路由回放和脱敏导出。
7. 安全告警、撤销、密钥轮换、审计链和诊断授权。
8. Capacity Scout 提案、人工审批、回滚点和来源快照。
9. 发布闸门、迁移状态、许可证/SBOM 与验收证据。
10. 钱包与平台池仅在 Release 2 feature gate 后显示并生效。

## 10. 高并发设计

### 10.1 数据平面

- Go Gateway 无状态横向扩容；身份、粘性、限流和断路器均在 Redis/数据库。
- HTTP/2 上游连接池，按 provider/region 隔离；设置连接、首 token、总时限。
- SSE 使用流式转发，不缓冲完整响应；每租户、Key、IP、别名和渠道均有限制。
- 有界队列和背压；达到并发上限返回 429 + `retry-after`，不堆积到内存爆炸。
- 大文件不经过主 Gateway 内存；对象存储使用短期签名 URL 和媒体扫描。
- Redis 故障时免费模式 fail closed，不在无法预留时“先调用后记账”。
- PostgreSQL 使用连接池、分区回执表、批量写入；同步路径只写必要事实。

### 10.2 参考性能门槛

在 4 vCPU / 8 GB、mock 上游与同机 Redis/PostgreSQL 的基准环境：

| 场景 | Release 0 门槛 |
|---|---|
| 非流式 passthrough | 500 RPS，持续 10 分钟，错误率 <0.1% |
| Gateway 自身开销 | P95 <= 30ms、P99 <= 80ms，不含上游模型时间 |
| SSE | 1,000 并发连接持续 10 分钟，无持续内存/FD 增长 |
| 最后额度争抢 | 200 并发，零超卖、最终账本一致 |
| 单渠道 429 | 5 秒内熔断，禁止形成重试风暴 |
| 进程重启 | 预留 TTL 释放，幂等回执不重复扣减 |

这些是参考环境验收目标，不是未经实测的生产承诺；结果必须保存在
`output/benchmarks/`。

## 11. 信息安全

### 11.1 密钥与身份

- Relay Key 是高熵随机值；数据库保存带 server pepper 的 HMAC-SHA-256 摘要、
  prefix 和末四位，不保存可逆明文。
- 上游凭证使用 AES-256-GCM 信封加密；AAD 至少含
  `tenant_id/user_id/connection_id/key_version`，防止密文跨资源替换。
- DEK 由 KMS/Vault 包裹；轮换保留版本，解密只在 Transport Adapter 进程内。
- 管理员登录启用 MFA；服务间使用 mTLS/短期身份，不共享万能 master key。
- 删除连接先同步吊销缓存和 grant，再异步删除密文；历史只留不可逆指纹。

### 11.2 网络与数据

- Provider base URL 来自 allowlist Registry；禁止普通用户提交任意内网 URL，
  防 SSRF、DNS rebinding 和云元数据访问。
- 强制 TLS 校验、SNI/Host 一致性、请求体大小和媒体类型限制。
- 默认不记录提示词、响应正文、Authorization、cookie、工具参数和文件内容。
- 诊断模式需用户主动授权，最长 24 小时，字段级加密并有访问审计。
- 缓存键含 tenant、actor、policy、model capability、tool schema hash 和数据策略；
  默认不跨用户共享缓存。
- 生产备份加密、演练恢复；导出再次脱敏，审计事件 append-only。

### 11.3 供应链与运营

- 锁定容器 digest、依赖版本，生成 SBOM，阻断严重漏洞与许可证不兼容。
- CI 执行 secret scan、SAST、依赖审计、IaC 扫描和最小权限测试。
- 所有管理写操作要求 `actor/reason/change_ticket`，高风险变更双人审批。
- 一键全局 kill switch 可关闭平台池、OAuth 订阅适配或某供应商，不影响只读回执。

## 12. 可观测与审计

- `request_id` 贯穿入口、每次 attempt、上游脱敏 request id、预留、结算与回执。
- 指标至少包含请求率、成功率、阻断率、首 token、总延迟、429/5xx、断路器、
  Redis/PostgreSQL、SSE 数、预算拒绝和凭证解密失败。
- Trace 使用 W3C `traceparent`；span attributes 不含正文或 secret。
- 告警按用户影响触发：付费越权尝试、跨租户访问、预留不一致、密钥扫描命中、
  供应商大面积 401、授权过期和 Registry 超期。
- 回执是用户证据，审计事件是管理员证据，两者分表且权限不同。

## 13. 发布分期

### Release 0：个人/开发小组私有闭环

- BYOK API Key；不做订阅共享、支付和平台池。
- OpenAI Responses、Chat Completions、Models、Embeddings；Anthropic Messages 文本/
  工具合同。
- 两个真实 API 上游 + 一个故障注入适配器。
- 完整硬过滤、原子预留、限流、熔断、回执、管理后台基础模块。

### Release 1：受控小团队

- 每成员独立凭证、组织 Key、RBAC、SSO/MFA、团队预算。
- 只对 Registry 明确允许的渠道开启 team grant。
- 多模态真实适配、生产可观测、备份恢复与性能扩容。

### Release 2：商业平台池

- 仅纳入有书面转售/分销授权的上游。
- 钱包、支付回调、发票/税务、内容安全、实名/日志和当地监管评估全部过闸。
- New API/OEM 或其他商业组件先完成许可证审查。

## 14. 开发启动闸门

用户确认后，只有以下项目冻结才允许蜂群并行写代码：

1. Canonical IR、错误码、流事件和数据库迁移编号由主 Agent 唯一维护。
2. Release 0 明确不实现平台池支付和订阅团队共享。
3. LiteLLM 仅为传输层，自动路由与 fallback 关闭。
4. 所有 Agent 使用 mock secret；真实 Key 只由主 Agent 在本机环境变量做最终联调。
5. P0 验收全部通过前不宣称“可上线”或“零误扣费已证明”。

官方协议和开源事实属于易变信息；开发时必须记录依赖版本、官方来源和
`reviewed_at`，不能把本文件中的能力描述替代适配器契约测试。

## 15. 开发时复核的官方来源

- OpenAI API 认证、REST/streaming 总则：
  <https://platform.openai.com/docs/api-reference/introduction>
- OpenAI Responses 与 SSE 事件：
  <https://platform.openai.com/docs/api-reference/responses>
- Anthropic Messages：
  <https://platform.claude.com/docs/en/api/messages/create>
- Anthropic Streaming Messages：
  <https://platform.claude.com/docs/en/build-with-claude/streaming>
- Gemini OpenAI compatibility：
  <https://ai.google.dev/gemini-api/docs/openai>
- Gemini 对兼容层与原生 API 的取舍：
  <https://ai.google.dev/gemini-api/docs/partner-integration>
- LiteLLM 官方文档与仓库：
  <https://docs.litellm.ai/>、<https://github.com/BerriAI/litellm>
- New API 官方仓库与 LICENSE：
  <https://github.com/QuantumNous/new-api>、
  <https://github.com/QuantumNous/new-api/blob/main/LICENSE>
- OpenAI 账号共享政策：
  <https://help.openai.com/en/articles/10471989-openai-account-sharing-policy>
- 当前算力平台官方来源与复核日期：`CAPACITY_ECOSYSTEM_2026-08.md`
