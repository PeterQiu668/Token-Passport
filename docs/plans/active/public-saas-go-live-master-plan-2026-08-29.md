# Token Passport 公网 SaaS 上线主计划

- 状态：Active
- Owner：Lead Agent
- 启动日期：2026-08-29
- 目标：从 Release 0 私有 Mock 闭环推进到可审计、可回滚、可承载多租户的公网 SaaS
- 适用范围：Private Team BYOK；不包含个人订阅共享、跨用户免费额度池、未授权转售和自动代注册
- 验收依据：`docs/TEST_MATRIX.md` 的 AC-001 至 AC-060，以及 `docs/GO_LIVE_TEST_MATRIX.md` 的 AC-061 至 AC-097

## 1. 当前基线

当前已具备三协议入口、Canonical IR、Relay Key、用户归属连接、PostgreSQL 回执、
Redis 原子额度预留、严格 Mock 路由、基础 RBAC/ABAC、Copilot 和本地 Quick Gate。
当前仍是单 Bootstrap 租户为主的受邀试运行态；真实 Provider、正式容量、生产密钥、
MFA、mTLS、备份恢复和许可证门禁尚未关闭。

本计划不把数据库表、Mock 成功、静态页面、短压或设计文档当作生产证据。

## 2. 永久不变量

以下条件在所有阶段中均为硬阻断：

1. `member_owned` 和 `personal_only` 凭证只能服务其所有者本人。
2. 组织成员共享仅允许 `organization_api`，并要求组织授权证据。
3. `free_only=true` 时，额度未知、Redis 不可用或所有免费候选耗尽必须 fail closed。
4. 未明确授权付费回退时，意外付费必须为零。
5. 明文 Provider Key、Relay Key、密码、Cookie、验证码不得进入代码、日志、Trace、截图、报告或备份导出。
6. 禁止个人订阅池化、跨用户额度汇集、批量注册、验证码绕过和未授权转售。
7. Scout、Copilot 和自动化只能读取、引导或生成待人工确认提案，不得自动放开渠道或商业权限。

任一不变量被破坏，当前阶段立即 `NO-GO`，回滚到上一已验收版本。

## 3. 发布级别

| 级别 | 允许范围 | 必须通过 | 明确禁止 |
|---|---|---|---|
| L0 内部试运行 | 单私有租户、受邀开发者、本机或隔离环境 | Release 0 Quick Gate | 公网注册、SLA、收费宣传 |
| L1 邀请制 Beta | 3-5 个租户、20-50 人、硬限额 | 阶段 0-4 | 无限制注册、平台池、未授权共享 |
| L2 公网受控发布 | 多租户注册或人工审核开通、公开 API | 阶段 0-8 全部通过 | 未审 Provider、未授权转售、跳过 MFA |

任何上线结论必须写明级别，禁止只写“已上线”。

## 4. 总体阶段与依赖

| 阶段 | 结果 | 预计工程量 | 依赖 | 验收编号 |
|---|---|---:|---|---|
| 0 | 合同冻结与基线可复现 | 0.5-1 天 | 无 | AC-061-062 |
| 1 | 多租户身份与成员生命周期 | 2-3 天 | 阶段 0 | AC-063-068 |
| 2 | 共享会话、分层限流与背压 | 2-3 天 | 阶段 1 | AC-067, AC-069-071 |
| 3 | 两个真实 Provider 与可靠路由 | 3-5 天 | 阶段 0-2、合法 Key | AC-072-077 |
| 4 | KMS/Vault、MFA、mTLS 与安全复核 | 3-5 天 | 阶段 1、生产环境 | AC-068, AC-078-081 |
| 5 | PostgreSQL/Redis 高可用与恢复 | 2-4 天 | 阶段 2、部署环境 | AC-082-085 |
| 6 | WAF、可观测、SLO 与事故响应 | 2-4 天 | 阶段 3-5 | AC-086-089 |
| 7 | 正式长压、SSE 与稳定性 | 2-3 天 | 阶段 3-6 | AC-043-046, AC-090-092 |
| 8 | 条款、许可证、隐私与发布演练 | 2-3 天 | 阶段 0-7 | AC-093-097 |

工期是排程估算，不是降低门槛的截止时间。外部 Provider、云 KMS、域名、WAF 或
法务资料未就绪时，相关阶段状态必须是 `BLOCKED`，不能以 Mock 或口头说明替代。

## 5. 阶段 0：合同冻结与基线

### 开发内容

- 冻结租户、成员、邀请、会话、MFA、限流、Provider 健康和审计合同。
- Lead 分配迁移编号：`0004` 身份/租户、`0005` 会话/MFA、`0006` 限流、
  `0007` Provider 健康、`0008` Outbox/审计；实际落库前再次检查编号占用。
- 固化 OpenAPI、错误码、Redis Key 命名、审计事件和脱敏规则。
- 保存当前 Quick Gate、数据库 schema、镜像摘要、SBOM 和配置清单作为回归基线。
- 为每个迁移提供前滚、回滚或不可逆说明；生产数据迁移前必须先备份。

### 验收与证据

- AC-061：全量 Release 0 回归通过，现有 Mock 闭环无回退。
- AC-062：空库迁移、带样本数据迁移和回滚演练通过。
- 证据：`output/go-live/stage-0/` 下的 gate JSON、schema diff、SBOM、迁移报告。

### Go/No-Go

只有合同、迁移编号和错误码冻结后，执行 Agent 才能并行修改服务。任何未评审的
共享字段变化都退回 proposal，不直接合并。

## 6. 阶段 1：多租户身份与成员生命周期

### 开发内容

- 实装 Tenant、User、Membership、Invitation、Identity Provider 和状态模型。
- 提供租户创建、查询、更新、停用接口；默认创建者为唯一 owner。
- 提供邀请创建、单次兑换、过期、撤销、重新发送和域名限制。
- 提供成员列表、角色变更、禁用、移除；禁止删除最后一个 owner。
- 成员禁用后立即撤销 Web 会话、Relay Key、credential grant 和相关缓存。
- 管理后台补齐租户设置、成员邀请、角色和状态操作，不再只读 Bootstrap 数据。
- Owner、admin、platform_ops 强制 MFA；member 可由租户策略要求 MFA。
- 所有身份和权限变更写 append-only 审计事件，包含 actor、reason、before/after hash。

### 验收与证据

- AC-063：创建两个租户，数据、Key、连接、回执和管理 API 全部互相不可见。
- AC-064：邀请单次使用、过期、撤销和重复兑换全部符合合同。
- AC-065：角色变更立即生效，最后 owner 保护和 platform_ops 禁止调用模型生效。
- AC-066：创建、邀请、改角色、禁用和删除均有不可篡改审计链。
- AC-068：管理角色无 MFA 不能进入后台或签发高风险操作。
- 证据：`output/go-live/stage-1/` API 矩阵、浏览器 E2E、审计链校验和脱敏截图。

### Go/No-Go

阶段通过后可扩大到 3 个内部租户；不能因此开放公网自助注册。跨租户读取、角色
伪造或禁用后仍可调用任一项失败，立即回滚。

## 7. 阶段 2：共享会话、分层限流与背压

### 开发内容

- Web 会话从进程内存迁移到 Redis，令牌仅保存摘要，支持滑动过期和全局撤销。
- 任意 Web 副本都能验证、续期和退出会话；Redis 故障时禁止降级成本地会话。
- 实装 tenant、user、Relay Key、IP、alias、connection 六层限流和并发槽。
- 以最严格有效限制为准，原子扣减并返回标准 `429 + Retry-After`。
- 登录、邀请、MFA、Relay Key 创建和 Provider 验证设置独立防爆破限制。
- 限流、额度预留和断路器 Redis Key 全部包含环境、租户、用户和资源归属。
- 加入有界队列、请求体限制、SSE 连接上限和取消传播，禁止无限排队。

### 验收与证据

- AC-067：多副本会话、重启恢复、跨副本退出和禁用立即失效通过。
- AC-069：六层限制在多实例下不超发，计数与窗口可解释。
- AC-070：多个限制同时命中时选择最严格规则，响应包含正确 `Retry-After`。
- AC-071：超过并发和队列阈值时快速拒绝，服务恢复后没有积压风暴。
- 回归 AC-022、024、045、046、050-052。
- 证据：`output/go-live/stage-2/` 并发报告、Redis 原子性报告、故障注入和资源曲线。

## 8. 阶段 3：两个真实 Provider 与可靠路由

### Provider 选择

- Provider A：OpenAI-compatible API，首选 DeepSeek；若地区或条款不允许，Lead 可用
  经官方条款复核的同类 Provider 替换并记录决策。
- Provider B：Anthropic-native Messages API，用于验证非 OpenAI 适配器族。
- 两者均只能使用用户本人或组织合法持有的 API Key，通过本机或生产密钥系统注入。

### 开发内容

- 为每个 Provider 建独立原生 Adapter、能力矩阵、错误映射、流事件解析和 usage 解析。
- 完成非流式、SSE、工具调用/工具结果、JSON Schema 及不支持能力的硬阻断。
- 解析并脱敏保存 rate-limit headers、request id、usage 和下一可用时间。
- 实装连接/模型级熔断器、指数退避、随机抖动、总重试预算和半开探测。
- 401 不重试并标记连接修复；429 遵守 Retry-After；5xx/超时仅在首可见内容前有界回退。
- 路由只在用户本人渠道或已授权 `organization_api` 中回退，不跨用户借用凭证。
- 保留严格 Mock 作为确定性回归，不把真实 Provider 不稳定性写入单元测试。

### 验收与证据

- AC-072、073：两个 Provider 分别完成非流式、流式和工具调用，回执与上游 usage 对账。
- AC-074：两类 Adapter 经 Canonical fixture 回放，无静默字段丢失。
- AC-075：401、429、5xx、超时和首 Token 后中断的重试边界全部符合合同。
- AC-076：限流学习、熔断、半开恢复有效，不形成重试风暴。
- AC-077：个人渠道跨用户调用为零，组织渠道仅在同租户授权成员中可用。
- 回归 AC-005-015、026、030-040、042。
- 证据：`output/go-live/stage-3/` 脱敏回执、Adapter 契约、上游对账和故障报告。

真实 Key、提示正文和完整上游 request id 不得进入证据；只保留散列或末四位引用。

## 9. 阶段 4：生产密钥、MFA、mTLS 与安全

### 开发内容

- 选择云 KMS 或 Vault，采用 KEK 包裹租户 DEK 的信封加密；数据库只存密文和版本。
- 解密仅发生在 Transport Adapter，Gateway、Policy、Web 和 Control API 无明文读取接口。
- 实装密钥轮换、双版本解密窗口、吊销和最小权限审计。
- MFA 使用标准 TOTP/WebAuthn；恢复码仅保存哈希，敏感操作要求近期验证。
- 服务间启用 mTLS 或短期 workload identity，按服务定义独立身份和授权策略。
- 生产入口启用 TLS、HSTS、安全 Cookie、CSP、CSRF、CORS allowlist 和安全响应头。
- 完成 SAST、依赖漏洞、容器、IaC、Secret、SSRF、越权、重放和基础渗透测试。

### 验收与证据

- AC-078：KMS/Vault 禁用或无权限时 fail closed，数据库和日志无明文。
- AC-079：在线轮换不中断已授权请求，旧版本按计划失效并可审计。
- AC-080：伪造、过期或错误服务证书不能访问内部接口。
- AC-081：Critical/High 安全发现为零，Medium 有 owner、期限和缓解措施。
- 回归 AC-002-004、019、037-042、050-052、059。
- 证据：`output/go-live/stage-4/` 密钥轮换报告、mTLS 矩阵、安全扫描和渗透摘要。

## 10. 阶段 5：PostgreSQL/Redis 高可用与恢复

### 开发内容

- PostgreSQL 使用托管 HA 或主备架构，配置连接池、事务超时、慢查询和迁移锁。
- Redis 使用具备自动故障转移的主从/Sentinel 或托管集群，明确一致性和持久化策略。
- Gateway、Control、Policy、Transport 均无状态横向扩容；后台任务使用租约或幂等消费。
- 对回执、预留和审计引入 Outbox/幂等键，消除服务重启和重试造成的重复。
- 数据库备份加密，目标 RPO 不超过 15 分钟、RTO 不超过 60 分钟。
- 建立 PITR、跨故障域副本、恢复隔离环境和季度恢复演练。

### 验收与证据

- AC-082：PostgreSQL 主库故障后自动恢复，已结算回执、成员和审计无丢失或重复。
- AC-083：Redis 主节点故障转移期间 free-only 不超卖，恢复后账本一致。
- AC-084：从生产式加密备份恢复到隔离环境，实测满足 RPO/RTO 并完成校验。
- AC-085：至少三副本数据平面可扩缩容，连接池无耗尽、会话和限流保持一致。
- 证据：`output/go-live/stage-5/` 故障时间线、恢复校验、RPO/RTO 和一致性报告。

## 11. 阶段 6：WAF、可观测、SLO 与事故响应

### 开发内容

- 公网入口前置 CDN/WAF/DDoS 防护，启用 Bot、IP reputation、体积和速率限制。
- 指标覆盖请求量、错误率、Gateway 自身延迟、Provider 延迟、SSE、限流、熔断、
  Redis/PostgreSQL、队列、连接池、额度不一致、凭证解密失败和热点租户。
- Trace 使用 request_id/attempt_id 串联，但不记录正文、Authorization、Cookie 或 Key。
- 定义 Beta SLO 和正式 SLO；Provider 外部故障与 Passport 自身故障分开核算。
- 建立值班、分级告警、状态页、事故模板、用户通知、证据保全和复盘流程。
- 每个发布保留上一镜像、向后兼容 schema 和一键流量回切步骤。

### 验收与证据

- AC-086：一次请求可从入口追到回执和 Provider attempt，敏感字段扫描为零。
- AC-087：错误率、延迟、Redis、数据库、额度异常和安全事件在 5 分钟内触发告警。
- AC-088：WAF/滥用测试能阻断爆破、异常体积、路径扫描和超限流量，不误伤正常 SDK。
- AC-089：执行一次 P1 事故桌面演练和一次真实回滚，人员、命令和通信链可用。
- 证据：`output/go-live/stage-6/` 仪表盘快照、告警投递、WAF 报告和演练记录。

## 12. 阶段 7：正式容量与稳定性

### 固定环境

- 最小合同环境：4 vCPU、8GB RAM、生产构建、同版本 PostgreSQL/Redis。
- 使用生产式负载均衡、TLS/mTLS、KMS 路径和多副本配置，禁止以开发 Mock 配置代替。
- 真实 Provider 不承担破坏性长压；使用协议等价的受控上游模拟器测容量，另以小流量
  真实 Provider 测延迟和错误特征。

### 验收与证据

- AC-043/090：500 RPS 非流式持续 10 分钟，错误率低于 0.1%，Gateway 自身 P95 开销不超过 30ms。
- AC-044/091：1,000 并发 SSE 持续 10 分钟，无连接、FD、goroutine 或内存持续泄漏。
- AC-045：过载快速 429，有正确 Retry-After，不形成无限队列。
- AC-046：Redis 故障在上游派发前 fail closed。
- AC-092：60% 目标负载持续 2 小时并完成故障注入；冷却后资源回到稳定区间，账本一致。
- 测试流量至少覆盖 5 个租户、20 个用户和多种 Relay Key/别名，不接受单租户平均值替代。
- 证据：`output/go-live/stage-7/` 原始负载 JSON、资源曲线、配置快照、火焰图和结论。

任一性能阈值失败时，先定位同步热路径、连接池、锁、批写和背压，再决定扩容；
禁止删除失败报告或降低阈值后宣称通过。

## 13. 阶段 8：许可证、条款、隐私与发布演练

### 开发内容

- SBOM 中 `unknown` 许可证清零；逐项处理 GPL/LGPL/AGPL、镜像分发和 NOTICE 义务。
- 对每个 live Provider 保存官方条款、免费层、商业使用、训练、区域、数据驻留、
  pooling/resale、复核日期和证据哈希。
- 没有书面转售授权的渠道统一 `resale=false`，不进入任何商业平台池。
- 发布隐私政策、服务条款、可接受使用政策、数据保留/删除流程和安全联系渠道。
- 完成生产配置审查、域名/TLS、状态页、支持流程、容量配额、Canary 和回滚演练。
- 建立最终风险登记册；所有 Critical/High 为零，P0 全通过，P1 有 owner 和期限。

### 验收与证据

- AC-093：许可证扫描 `unknown=0`，分发义务有人工签字结论。
- AC-094：所有 live Provider 条款和授权证据可追溯，违规共享/转售候选数为零。
- AC-095：隐私、删除、导出和保留流程在测试租户上完整演练。
- AC-096：Canary 5% -> 25% -> 100% 和回滚均可执行，迁移保持向后兼容。
- AC-097：七项原始门禁、七项补充能力和 AC-001-097 全部形成最终签字报告。
- 证据：`output/go-live/stage-8/` 法务清单、许可证报告、发布清单和最终 Go/No-Go。

## 14. 多 Agent 分工

| Agent | 独占写入范围 | 主要阶段 | 交付 |
|---|---|---|---|
| Lead/Integrator | `contracts/**`、受保护 docs、迁移编号、根配置 | 全程 | 合同、集成、最终判定 |
| IAM/Tenant | `services/control-api/**` 中身份/租户模块、分配迁移 | 1 | 租户、成员、邀请、审计 |
| Web Identity | `apps/web/**` | 1、4 | 管理 UI、MFA、角色体验 |
| Session/Limit | Redis 会话和 Gateway 限流模块 | 2 | 共享会话、分层限流、背压 |
| Provider Adapter A | Provider A 独立目录与 fixture | 3 | OpenAI-compatible Adapter |
| Provider Adapter B | Provider B 独立目录与 fixture | 3 | Anthropic-native Adapter |
| Routing Reliability | `services/policy/**`、熔断/重试合同实现 | 3 | 回退、熔断、限流学习 |
| Security Platform | `infra/security/**`、`scripts/security/**` | 4 | KMS、mTLS、安全测试 |
| Data Reliability | `infra/data/**`、分配迁移、恢复脚本 | 5 | HA、Outbox、备份恢复 |
| Edge/Observability | `deploy/**`、`observability/**` | 6 | WAF、指标、告警、Runbook |
| Performance QA | `tests/load/**`、`tests/faults/**` | 7 | 长压、SSE、故障证据 |
| Compliance Review | `registry/**`、许可证/条款报告 | 8 | SBOM、条款、法务清单 |
| Independent Review | 只写 finding/proposal | 每阶段 | 安全、数据、性能独立复核 |

同一文件同一时间只有一个 owner。执行 Agent 不修改 `PRODUCT_DEVELOPMENT_SPEC.md`、
`PLATFORM_ARCHITECTURE_FINAL.md`、`TEST_MATRIX.md`、contracts 或未分配迁移号；发现
合同缺口时写 `docs/proposals/<agent>-<topic>.md` 交 Lead 决策。

## 15. 每阶段统一交付格式

每个 Agent 或阶段提交必须包含：

1. 改动文件和对应 AC 编号。
2. 实际执行命令、退出码和机器可读报告路径。
3. 数据迁移、回滚方式和兼容性影响。
4. 安全、隐私、费用和 Provider 条款影响。
5. 未完成项，状态只能是 `PASS`、`FAIL` 或 `BLOCKED`。
6. Secret scan 结果；证据中不得包含真实 Key、正文或用户隐私数据。
7. Lead 回归结果和 Independent Review finding 关闭情况。

阶段报告固定写入 `output/go-live/stage-N/`，摘要同步到本计划。生成报告不自动改变
门禁状态；只有 Lead 复验并记录证据后才能勾选通过。

## 16. 最终上线判定

公网 L2 发布必须同时满足：

- 原七项门禁：两个真实 Provider、4 vCPU/8GB 正式长压、KMS/Vault、MFA、mTLS、
  备份恢复、许可证复核全部通过。
- 补充七项：租户成员闭环、共享会话/分层限流、真实 Adapter、可靠路由、数据 HA、
  WAF/可观测/SLO、隐私/条款/安全全部通过。
- AC-001 至 AC-097 的所有 P0 均通过；P1 有明确 owner、期限和用户可见限制。
- Critical/High 安全问题为零，意外付费、跨租户泄露、跨用户凭证调用为零。
- Canary、回滚、事故通知和备份恢复都在最终环境演练过。

未满足任一条件时，只能保持 L0 或 L1，不能使用“公网生产就绪”表述。
## 17. 2026-09-01 推进状态

阶段 1-8 的所有本地非阻塞工作已推进并由 Lead 复验。阶段 2 独立门禁通过；阶段 1、3-8 因真实 Provider、生产安全/HA/容量环境和法务签字保持 `BLOCKED`。本地 Release 0 Quick Gate 通过，但当前发布范围仍限 L0 内部试运行。

统一状态与证据见 `output/go-live/STAGE_1_8_FINAL_MATRIX_20260901.md` 和同名 JSON。失败负载报告保留，不以修订阈值或删除证据换取通过。
