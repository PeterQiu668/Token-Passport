# 公网 SaaS 上线验收矩阵

本矩阵承接 `TEST_MATRIX.md` 的 AC-001 至 AC-060，定义 L2 公网发布新增的
AC-061 至 AC-097。除非另有标记，失败即禁止公网发布。

| 编号 | 等级 | 场景 | 操作/输入 | 预期结果 | 证据 |
|---|---|---|---|---|---|
| AC-061 | P0 | 基线回归 | 在冻结提交运行 Release 0 全套门禁 | 原有 P0 全绿，Mock 闭环、协议、安全和数据路径无回退 | Stage 0 gate JSON |
| AC-062 | P0 | 迁移与回滚 | 空库、带样本库执行 0004+ 迁移并回滚 | schema、数据和版本符合合同；不可逆项有备份恢复方案 | schema diff、迁移报告 |
| AC-063 | P0 | 租户生命周期与隔离 | 创建租户 A/B，分别创建连接、Key、回执并交叉枚举/读取 | 所有跨租户请求 403/404；列表、缓存、搜索和后台均不泄露 | API/RBAC/ABAC 测试 |
| AC-064 | P0 | 成员邀请 | 创建、兑换、重复兑换、过期、撤销邀请 | 邀请单次、限时、仅存摘要；无效邀请不能建立成员或会话 | 身份集成测试 |
| AC-065 | P0 | 角色与禁用 | 变更角色、删除最后 owner、禁用成员后继续使用会话/Key | 最后 owner 受保护；权限立即更新；禁用后所有会话、Key、grant 失效 | 权限矩阵、缓存失效测试 |
| AC-066 | P0 | 身份审计闭环 | 创建租户、邀请、改角色、禁用、删除 | 每次变更都有 actor、reason、before/after hash，审计 append-only | 审计链校验 |
| AC-067 | P0 | Redis 共享会话 | 两个 Web 副本交叉登录、刷新、退出、重启和全局撤销 | 任意副本可验证；退出/禁用立即全局失效；Redis 故障不降级本地会话 | 多副本会话测试 |
| AC-068 | P0 | MFA | owner/admin/platform_ops 登录和执行敏感操作 | 未完成 MFA 拒绝；TOTP/WebAuthn、恢复码、重放和近期验证符合合同 | MFA E2E、安全测试 |
| AC-069 | P0 | 多维分布式限流 | 并发命中 tenant/user/Relay Key/IP/alias/connection 限制 | 多实例原子计数，不超发；所有 Key 含环境和归属 | Redis 并发报告 |
| AC-070 | P0 | 限流优先级 | 同一请求同时命中多个层级 | 最严格限制生效，返回 429、正确 Retry-After 和可解释原因 | Gateway 契约测试 |
| AC-071 | P0 | 过载背压 | 超过并发槽、队列、SSE 和请求体限制 | 快速拒绝、取消传播、无无限队列；恢复后无积压风暴 | 负载/资源曲线 |
| AC-072 | P0 | 真实 OpenAI-compatible Provider | 本人 Key 调用非流式、SSE、工具调用 | 对象/事件被官方 SDK 解析；usage 与脱敏回执对账 | 真实 Provider 脱敏报告 |
| AC-073 | P0 | 真实 Anthropic-native Provider | 本人 Key 调用 Messages 非流式、SSE、工具调用 | 原生 Adapter 正确映射 stop、usage、tool 事件；回执一致 | 真实 Provider 脱敏报告 |
| AC-074 | P0 | Adapter 契约 | 两类 Adapter 回放 Canonical 文本、工具、JSON、错误 fixture | 可表达字段无损；不可表达字段硬阻断，不静默丢弃 | Adapter fixture 测试 |
| AC-075 | P0 | 真实故障回退 | 注入 401、429、5xx、超时、首 Token 后中断 | 按合同修复/等待/有界回退；首可见内容后锁线；不越过费用和归属边界 | 故障时间线、回执 |
| AC-076 | P0 | 限流学习与熔断 | 连续 429/5xx 后等待并半开探测 | 学习 Retry-After，熔断及时，半开恢复；无重试风暴 | 熔断指标、故障测试 |
| AC-077 | P0 | 凭证授权范围 | member_owned 与 organization_api 混合候选并跨成员调用 | 个人凭证只服务 owner；组织凭证只服务同租户授权成员 | 策略/安全测试 |
| AC-078 | P0 | KMS/Vault 信封加密 | 保存、调用并禁用 KMS/Vault 权限 | DB 仅密文/版本；只在 Transport 解密；密钥服务失败时派发前关闭 | KMS 审计、数据库扫描 |
| AC-079 | P0 | 密钥轮换 | 在线轮换 KEK/DEK 并撤销旧版本 | 合法请求不中断；旧版本按窗口失效；全过程可审计 | 轮换演练报告 |
| AC-080 | P0 | 服务间 mTLS | 正确、错误、过期、伪造服务身份访问内部端点 | 仅受信服务和最小权限调用成功；无万能内部 Token 绕过 | mTLS 权限矩阵 |
| AC-081 | P0 | 生产安全复核 | SAST、依赖、容器、IaC、Secret、渗透测试 | Critical/High 为零；Medium 有 owner、期限和缓解；敏感数据命中为零 | 安全汇总报告 |
| AC-082 | P0 | PostgreSQL 高可用 | 负载中停止主库并完成自动故障转移 | 服务在预算内恢复；已结算回执、成员、审计无丢失或重复 | HA 故障时间线 |
| AC-083 | P0 | Redis 高可用 | 预留和限流中触发 Redis 主节点切换 | free-only 不超卖；故障期安全关闭；恢复后 Redis/PostgreSQL 对账一致 | Redis HA 报告 |
| AC-084 | P0 | 备份恢复 | 从加密备份/PITR 恢复到隔离环境 | 实测 RPO <=15 分钟、RTO <=60 分钟，租户、Key 元数据、回执和审计校验通过 | 恢复演练报告 |
| AC-085 | P0 | 横向扩缩容 | 至少三副本数据平面扩容、缩容和滚动升级 | 会话、限流、预留、SSE 和回执一致；连接池无耗尽 | 编排事件、资源报告 |
| AC-086 | P0 | 可观测链路 | 通过 request_id 查询一次成功、回退和阻断请求 | 入口、Policy、Transport、Provider attempt、回执可关联；无正文或 Secret | 指标/Trace 脱敏扫描 |
| AC-087 | P0 | SLO 与告警 | 注入错误率、延迟、Redis、DB、额度和安全异常 | 5 分钟内告警到达正确渠道，包含 Runbook 和影响范围 | 告警演练报告 |
| AC-088 | P0 | WAF 与滥用防护 | 爆破、扫描、超大请求、异常 IP 和正常 SDK 流量 | 恶意流量阻断并审计；正常 SDK 不被误伤 | WAF/DDoS 测试报告 |
| AC-089 | P0 | 事故与回滚 | 执行一次 P1 桌面演练和一次真实版本回滚 | 负责人、止损、通知、证据、回滚和复盘链路可用 | Incident/rollback 记录 |
| AC-090 | P0 | 多租户非流式长压 | 4 vCPU/8GB、5 租户/20 用户、500 RPS 持续 10 分钟 | 错误率 <0.1%，Gateway 自身 P95 <=30ms，无租户串扰 | 原始负载 JSON、火焰图 |
| AC-091 | P0 | 多租户 SSE 长压 | 4 vCPU/8GB、1,000 SSE 持续 10 分钟并滚动副本 | 无持续内存、goroutine、连接或 FD 泄漏；流完成率符合合同 | 资源曲线、SSE 报告 |
| AC-092 | P0 | 稳定性浸泡 | 60% 目标负载 2 小时并注入 DB/Redis/Provider 故障 | 冷却后资源回稳，额度/回执最终一致，无跨租户或意外付费 | soak/chaos 报告 |
| AC-093 | P0 | 许可证门禁 | 扫描源码、依赖、镜像、前端资产和分发物 | unknown=0；NOTICE 和 copyleft 分发义务有人工结论 | SBOM、许可证签字表 |
| AC-094 | P0 | Provider 条款 | 逐个复核 live Provider 官方条款和授权范围 | 来源、reviewed_at、证据哈希齐全；未授权 pooling/resale 为零 | Registry/法务清单 |
| AC-095 | P0 | 隐私和数据权利 | 测试租户执行导出、删除、保留到期和审计保全 | 流程与公开政策一致；删除可证明，依法保留数据受控 | 隐私演练报告 |
| AC-096 | P0 | Canary 与回滚 | 5% -> 25% -> 100% 放量并执行回滚 | 健康阈值自动阻断；旧版本兼容 schema；回滚不丢数据 | 发布演练报告 |
| AC-097 | P0 | 最终上线判定 | 汇总七项原门禁、七项补充能力和全部 P0 | 所有证据可查，Critical/High=0，Lead 和产品负责人签字后才标记 L2 | 最终 Go/No-Go 报告 |

## 证据规则

1. 阶段报告写入 `output/go-live/stage-N/`，并保留原始机器可读数据。
2. 真实 Provider 证据只保留脱敏 request id、usage、状态和对账摘要。
3. 任何真实 Key、正文、Cookie、密码、验证码或用户隐私进入证据即判失败。
4. 状态只能是 `PASS`、`FAIL` 或 `BLOCKED`；Mock 不得替代 live 门禁。
5. AC-097 只有在 AC-001 至 AC-096 的所有 P0 有可查证据后才能执行。
