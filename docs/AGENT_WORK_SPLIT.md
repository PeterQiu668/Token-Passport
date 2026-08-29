# Token Passport 蜂群开发分工

- 版本：V1.0
- 目标：用户确认后，以多 Agent 在一个夜间窗口完成 Release 0 私有闭环候选
- 原则：并行不等于同时修改同一合同；主 Agent 是唯一集成人和发布判定人

## 1. 指挥结构

| 角色 | 责任 | 唯一权限 |
|---|---|---|
| 产品负责人（用户） | 确认范围、风险边界和发布例外 | 批准 spec 与最终上线 |
| Lead Agent | 合同、迁移编号、集成、复验、最终报告 | 修改受保护文件、合并跨模块变更 |
| 执行 Agent | 在互斥目录实现并提交证据 | 仅修改分配目录 |
| Review Agent | 安全、协议、性能独立复核 | 提交 finding，不替代 Lead 修复 |

所有 Agent 的“完成”必须包含：改动文件、对应 R0/AC 编号、运行命令、测试结果、
数据/安全影响和未完成项。只说“已完成”不进入集成。

## 2. 波次 0：合同冻结（Lead，45-60 分钟）

Lead 先创建：

```text
contracts/openapi/
contracts/canonical-ir/
contracts/events/
contracts/errors/
contracts/fixtures/
db/migrations/
.env.example
compose.yaml
```

冻结内容：Canonical IR、流事件、错误码、Redis key、数据库迁移编号、目录所有权、
feature flags 和 mock provider 行为。波次 0 未通过 schema 校验前，其他 Agent 只可
搭骨架，不可自行发明共享字段。

## 3. 波次 1：七条并行实现

| Agent | 写入范围 | 任务 | 主要验收 |
|---|---|---|---|
| A Gateway | `services/gateway/**` | OpenAI/Anthropic 入口、Canonical 转换、流式、错误出口 | R0-202, 211-214 |
| B Policy | `services/policy/**` | 硬过滤、tier gate、评分、重试边界、解释 | R0-203-207 |
| C Ledger/Auth | `services/control-api/**`, `db/migrations/**` 的已分配编号 | 用户/租户、Relay Key、凭证、额度、预留、回执 API | R0-101-105, 201, 208 |
| D Transport | `services/transport-adapter/**` | LiteLLM 隔离、原生 adapter、credential grant、mock provider | R0-104, 215-216 |
| E Web | `apps/web/**` | 基于 V4 的用户台、开发者中心、管理后台 | R0-301-310 |
| F Infra/Obs | `infra/**`, `deploy/**`, `observability/**` | Compose、Redis/Postgres、指标、trace、健康与 SBOM | R0-001, 004-006 |
| G Capacity Registry | `registry/**`, `scripts/registry/**` | 官方来源、条款、能力、reviewed_at、墓碑、Scout diff | R0-101, 105 |

边界：

- A 不读上游明文 Key，只接收 Lead 定义的 `credential_grant`。
- B 是纯确定性库，不发网络请求、不写钱包、不调用模型做路由判断。
- C 只能使用分配的迁移号；发现 schema 缺口时提交提案给 Lead。
- D 必须关闭 LiteLLM 自动 fallback；每次只执行一个精确渠道。
- E 先用生成的 TypeScript contract + mock 开发，不等待后端。
- G 不能把博客、二手清单或评审数字写成生产事实。

## 4. 波次 2：并行验证

| Agent | 写入范围 | 任务 | 主要验收 |
|---|---|---|---|
| H Protocol QA | `tests/contracts/**`, `tests/fixtures/**` | Responses/Chat/Messages、图片、工具、JSON、SSE 往返 | AC-030-036 |
| I Security | `tests/security/**`, `scripts/security/**` | 隔离、SSRF、grant 复用、密钥扫描、RBAC、重放 | AC-002-004, 037-042 |
| J Fault/Concurrency | `tests/faults/**`, `tests/load/**` | 401/429/5xx、断路器、最后额度、SSE、重启 | AC-008-013, 022-026, 043-046 |
| K Browser E2E | `tests/e2e/**`, `output/browser/**` | 连接、Key、SDK 调用、回执、后台角色与移动端 | AC-017-020, 047-049 |

Review Agent 不修改生产代码；发现失败后提交最小复现、严重度、文件/接口和建议。
Lead 将修复分派回原 owner，避免多人同时改同一模块。

## 5. 波次 3：真实最小联调（Lead）

前提：mock 全套 P0 已通过，secret scan 为零。

1. 只从 Lead 本机环境变量读取两个用户本人合法持有的 API Key。
2. 执行最小非流式、流式和一次工具调用，不把 key/正文写入证据。
3. 对照供应商 usage、Passport 回执、额度前后和上游 request id 脱敏引用。
4. 删除凭证并验证缓存/grant 立即失效。
5. 清理测试数据，不自动删除用户真实供应商 Key。

个人 ChatGPT/Codex 订阅不纳入团队联调。只有官方文档与条款明确允许的本人使用
实验适配器，才可在独立 feature flag 下测试，且 `pooling_allowed=false`。

## 6. 受保护文件

仅 Lead 可修改：

- `docs/PRODUCT_DEVELOPMENT_SPEC.md`
- `docs/PLATFORM_ARCHITECTURE_FINAL.md`
- `docs/ARCHITECTURE.md`
- `docs/RELEASE_0_BACKLOG.md`
- `docs/TEST_MATRIX.md`
- `contracts/**`
- 根级工作区/依赖配置
- 数据库迁移编号分配表

执行 Agent 发现合同问题时提交 `docs/proposals/<agent>-<topic>.md`，不直接改合同。

## 7. 集成节奏

```text
T+00:00  波次 0 合同冻结
T+01:00  波次 1 七路开工
T+03:30  首次 contract/build 集成
T+05:00  波次 2 四路验证
T+07:00  修复 P0、性能与浏览器复验
T+09:00  真实最小联调（有合法 Key 才执行）
T+10:00  发布候选报告与剩余风险
```

这是调度目标，不是“通宵必然上线”的承诺。P0 未通过则输出可运行的未发布候选，
不得通过降低安全门槛赶时间。

## 8. 停止条件

任一 Agent 发现以下情况立即停止该路径并通知 Lead：

- 明文 Key 进入代码、日志、fixture、截图、trace 或聊天。
- 跨租户读取、个人订阅池化、预算/费用合同绕过。
- 传输层自行换到未授权渠道。
- 需要批量注册、验证码绕过、共享登录或未授权转售才能继续。
- 许可证与计划中的闭源/品牌使用冲突。
- 数据迁移可能破坏现有用户数据且没有回滚。

## 9. 发布判定

只有 `TEST_MATRIX.md` 全部 P0 通过、Lead 本地复验、浏览器证据、性能报告、
secret scan、SBOM/许可证清单和未完成项同时可查，Release 0 才能标记为完成。

Release 0 完成只代表个人/受控开发小组私有闭环，不代表公共注册、收费、平台池、
白标销售或个人订阅共享已经获准。
