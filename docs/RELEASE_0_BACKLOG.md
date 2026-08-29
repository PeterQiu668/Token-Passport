# Release 0 开发清单

## P0 合同与骨架

- [ ] R0-001 建立 monorepo/服务目录和统一启动命令。
- [ ] R0-002 定义 OpenAPI、Canonical Request IR、Canonical Event、路由决策、
  回执和错误码 schema，并生成 Go/TypeScript 类型。
- [ ] R0-003 建立 PostgreSQL 迁移：五类 quota、dimension、capabilities、
  rate state、reservation、provider lifecycle/compliance；定义 Redis key 规则。
- [ ] R0-004 提供 `.env.example`，密钥扫描验证仓库无真实 secret。
- [ ] R0-005 Docker Compose 启动 Web、Go Gateway/API、LiteLLM Transport Adapter、
  PostgreSQL、Redis 和 mock provider。
- [ ] R0-006 依赖锁定、容器 digest、许可证清单与 SBOM；LiteLLM 自动路由、预算
  和 fallback 明确关闭，New API 不进入核心运行路径。

## P0 Passport 连接

- [ ] R0-101 供应商注册表支持至少 15 家平台，全部带官方来源、`reviewed_at`、
  生命周期、训练/商用/实名/绑卡/可达性/驻留字段；未经复核不得进入生产候选。
- [ ] R0-102 创建、列出、验证、撤销用户连接。
- [ ] R0-103 每租户 DEK + AES-256-GCM 信封加密凭证，AAD 绑定租户/用户/连接；
  Relay Key 只存 HMAC 摘要、prefix、指纹和末四位。
- [ ] R0-104 至少两个真实供应商完成最小验证适配。
- [ ] R0-105 额度快照区分 one_time、daily_refill、rate_only、always_free、promo，
  并记录 dimension、来源、四级置信度、重置时区和有效期。

## P0 路由与中转

- [ ] R0-201 生成、撤销 Passport 中转 Key。
- [x] R0-202 `/v1/responses`、`/v1/chat/completions`、`/v1/models`、
  `/v1/embeddings` 暴露十个稳定别名；每项返回状态、输入/输出模态与模型级能力。
- [ ] R0-203 硬过滤归属、能力、训练/商用/地区、限流、断路器、额度预留和费用模式。
- [ ] R0-204 可插拔 Scorer 保存质量来源、版本和解释；级联路由仅预留接口。
- [ ] R0-205 维护 RPM/TPM/RPD/concurrent 状态并学习限流头；实现三态断路器。
- [ ] R0-206 401/400 不盲重试；429/5xx/超时按总时限/次数/每候选一次有界回退；
  流式首 Token 后禁止切线。
- [ ] R0-207 free-only 对 guaranteed/threshold/paid/unknown 执行费用合同和 0.9 安全边际。
- [ ] R0-208 Redis 原子 reserve/dispatch/settle，预留 TTL 与按实际用量回冲。
- [ ] R0-209 实现确定性精确缓存、上游原生缓存透传和回执命中字段。
- [ ] R0-210 定义 embeddings、images、audio 端点与 dimension 内比较；R0 至少完成
  `free-vision`、`free-asr`、`free-embed` 三类测试适配。
- [ ] R0-211 `/v1/messages` 支持 Anthropic Messages 文本、图片、工具与 SSE 合同。
- [ ] R0-212 实现 OpenAI Responses/Chat、Anthropic Messages 与 Canonical IR 的双向
  转换；strict 模式禁止静默丢字段。
- [ ] R0-213 实现能力协商 `supported/emulated/unsupported/unknown`，不支持的语义在
  路由前硬过滤并返回 `UNSUPPORTED_FEATURE`。
- [ ] R0-214 实现 canonical streaming 状态机；首个可见内容写出后锁线，客户端断开
  取消上游并释放预留。
- [ ] R0-215 Transport Adapter 使用一次性 credential grant 取密钥，grant 绑定请求、
  渠道、目标 host、30 秒 TTL，禁止 secret 经过普通日志和队列。
- [ ] R0-216 Provider base URL allowlist、TLS/Host 校验、内网/元数据地址阻断。

## P0 回执与控制台

- [ ] R0-301 总览按额度形态和 dimension 分区，不加总异构额度，显示重置时区。
- [ ] R0-302 供应商连接向导不采集第三方密码。
- [x] R0-303 路由实验室展示服务端通过/淘汰候选、硬过滤原因、评分与 fallback chain；评估入口只读。
- [ ] R0-304 所有成功/失败/阻断请求生成脱敏回执，包含回退链、限流头、缓存和
  `counterfactual_paid_cost`。
- [ ] R0-305 用户只能查询自己的回执。
- [ ] R0-306 开发者中心提供三种协议示例、能力检查、流事件和 SDK smoke test，不回显
  上游密钥。
- [ ] R0-307 管理后台完成租户/成员/Key、Registry、渠道、策略与别名模块。
- [ ] R0-308 管理后台完成回执回放、实时运维、SLO、断路器与热点租户模块。
- [ ] R0-309 管理后台完成安全事件、撤销/轮换、审计、Scout 提案和发布闸门模块。
- [ ] R0-310 钱包、充值、平台池在 R0 显示为未启用，前后端均无可调用入账路径。
- [x] R0-311 认证目录 `/api/catalog` 驱动模型能力矩阵，浏览器无静态 Provider 候选。
- [x] R0-312 场景选型覆盖八类任务，并区分目录可发现与策略可执行状态。
- [ ] R0-313 Copilot Alpha 已具备对话输入、read/guide/propose 与脱敏审计；Next.js
  流式取消/重试和多实例会话迁移仍未完成。
- [ ] R0-314 回执已持久化单次 attempt、rate-limit 未上报状态、cache 层级和版本化
  counterfactual；多候选 429 回退链与真实上游限流头仍需真实 Provider 集成证据。

## P0 验证

- [ ] R0-401 单元测试覆盖策略边界。
- [ ] R0-402 集成测试覆盖凭证加密、验证和撤销。
- [ ] R0-403 故障注入覆盖 401、429、5xx、超时、额度耗尽、活动过期和流式中断。
- [ ] R0-404 跨用户凭证和回执访问测试始终拒绝。
- [ ] R0-405 浏览器走通连接、生成 Key、调用、查看回执。
- [ ] R0-406 Docker 服务重启后数据和策略一致。
- [ ] R0-407 执行日志、数据库导出和仓库密钥扫描。
- [ ] R0-408 并发争抢最后额度不超发；禁止训练策略硬过滤；跨 dimension 不换算。
- [ ] R0-409 OpenAI 官方 SDK 对 Responses/Chat、Anthropic SDK 对 Messages 的契约
  smoke test 通过，入口与出口对象符合各自协议。
- [ ] R0-410 文本、图片、工具调用/结果、JSON schema 和 SSE 事件的金丝雀 fixture
  往返测试通过；有损字段必须报错而非丢弃。
- [ ] R0-411 4 vCPU/8GB mock 基准达到 500 RPS/10min，Gateway P95 开销 <=30ms，
  错误率 <0.1%。
- [ ] R0-412 1,000 并发 SSE/10min 无持续内存、goroutine、连接或 FD 泄漏。
- [ ] R0-413 200 并发争抢最后额度、Redis 重连和 Gateway 重启均零超卖并最终一致。
- [ ] R0-414 SSRF、DNS rebinding、越权、重放、任意 provider URL、日志注入和
  credential grant 复用测试全部拒绝。
- [x] R0-415 RBAC + ABAC 服务端测试覆盖 owner/admin/member/platform_ops 四角色；
  同角色用户隔离、前端导航过滤与 platform_ops 禁止模型调用均有服务端测试。

## 发布闸门

- 所有 P0 项必须完成或记录经产品负责人批准的明确例外。
- 意外付费必须为 0。
- 串用其他用户凭证必须为 0。
- 明文密钥进入日志、页面、导出和代码库必须为 0。
- strict 协议转换静默丢字段必须为 0。
- 个人订阅凭证服务其他团队成员的调用必须为 0。
- 公共注册、支付、转售和伙伴外部试点不属于 Release 0。
