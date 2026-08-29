# Release 0 实施与验收状态

- 基线批准：2026-08-26
- 本次记录：2026-08-28
- 产品边界：个人或受控小团队、本人 BYOK、仅免费路由、`max_cost = 0`
- 当前结论：**本地 Release 0 P0 测试候选已形成，可开始产品测试；尚不可对外宣称生产可用或公开上线。**

## 已形成的闭环

- Control API 已从 MemoryStore-only 升级为 PostgreSQL + Redis 必选运行路径；Compose 不再静默回退到纯内存。
- BYOK、Relay Key 元数据、连接、配额检查点、预留和回执已持久化；BYOK 仍使用 AES-GCM 与 tenant/user/connection AAD 绑定。
- Redis Lua 是 reserve/dispatch/settle/release/expiry 的原子权威；Redis 不可用时在上游派发前 fail closed。
- 配额状态带单调版本，20ms 合并写 PostgreSQL 检查点；预留与回执使用 5ms 同步批写，调用仍等待数据库确认。
- PostgreSQL/Redis 启动探测带 2 分钟有界重试；全栈重启时 Redis `LOADING` 不再导致 Control API 立即退出。
- Gateway 支持 OpenAI Responses、Chat Completions 与 Anthropic Messages；官方 OpenAI/Anthropic Python SDK 的非流式、流式、鉴权失败和回执闭环均通过。
- Web 已形成 15 视图中文控制台，新增场景选型；管理数据经 Control API 和 RBAC/ABAC 读取。
- 右侧 Copilot 已升级为对话式平台助手，保留六步入门检查，并提供 read/guide/propose 三类受控工具。
- Copilot 只允许本地 Mock 执行；Groq 与 Google AI Studio 当前仅给出本人官方 Key 指引，不伪造真实接入成功。
- 失效 Relay Key 会被桥接层识别并清理，向导退回重新生成步骤，不再卡在虚假的“已完成”状态。
- 钱包、充值、平台池、订阅共享、批量注册和公共转售继续没有服务端写路径。

## 通过证据

| 门禁 | 结果 | 证据 |
|---|---:|---|
| PostgreSQL / Redis 健康 | 通过 | `/healthz`: `store=postgres+redis`，PostgreSQL、Redis、quota checkpoint 均为 ok |
| Go 全包测试与 vet | 通过 | `.tools/go/bin/go test ./...`、`.tools/go/bin/go vet ./...` |
| Web 测试 | 通过 | 14 视图、六角色管理桥接、失效 Relay 401→410→重建恢复、财务锁、1440x900 与 390x844 布局 |
| Copilot 浏览器闭环 | 6/6 | 本地 BYOK、Relay Key、Responses、回执；无横向溢出，console error 为 0 |
| 官方 SDK | 20/20 | `output/sdk/official-sdk-smoke-20260827-183716.json` |
| 原子额度 | 通过 | `output/quota/quota-race-20260828-022327.json`：200 并发，100 成功、100 个 429、最终 remaining/reserved 均为 0 |
| Redis fail closed | 通过 | `output/faults/redis-failclosed-20260828-023628.json`：Redis 暂停时非 2xx，Mock 上游 RX 增量为 0，恢复后健康 |
| 重启一致性 | 通过 | `output/restart/restart-consistency-20260828-075054.json`：Relay Key、回执跨 7 服务重启存活，重启后调用成功 |
| 最终 Quick 门禁 | 通过 | `output/release-gate/release0-quick-20260828-075008.json` |
| Quick 非流式 | 通过 | `output/load/nonstream-20260828-075207.json`：25/25，0 错误，P95 170ms |
| Quick SSE | 通过 | `output/load/sse-20260828-075240.json`：441 个完成流，0 错误，P95 279ms |
| 安全测试 | 14/14 | 源码与 live 安全矩阵，无跳过 |
| Secret 扫描 | 通过 | 未发现 provider-like credential；测试 Relay Key 均为短期创建并撤销 |
| SBOM | 已生成 | Go、Node 与容器镜像清单已生成 |

## 容量现状

正式合同要求在 4 vCPU / 8GB 环境分别完成：

1. 非流式 500 RPS、持续 10 分钟、P95 小于 2 秒。
2. SSE 1,000 并发、持续 10 分钟，并满足错误率、内存和句柄阈值。

当前 Docker Desktop 可见内存上限约 1.917 GiB，不满足合同环境，因此没有运行或宣称正式 10 分钟通过。
当前最好的 30 秒预压证据为 `output/load/nonstream-20260828-023020.json`：约 472 RPS、错误率 0.289%，吞吐、错误率、内存和句柄阈值通过，但 P95 为 3.088 秒，仍高于 2 秒门禁。该结果用于定位优化方向，**不是正式容量通过证据**。

## 波次判定

| 波次 | 状态 | 判定 |
|---|---:|---|
| 波次 0：合同冻结 | 完成 | Canonical、错误、迁移、Compose、边界与测试合同已落地 |
| 波次 1：并行实现 | P0 候选完成 | PostgreSQL/Redis 热路径、三协议、管理后台、Copilot 和严格 Mock 已运行 |
| 波次 2：并行验证 | 核心通过，容量未通过 | 原子额度、重启、SDK、故障、浏览器和 Quick 门禁通过；正式长压未通过 |
| 波次 3：真实最小联调 | 未完成 | 尚未使用两个用户本人合法持有的真实 Provider Key 完成最小调用 |

准确说法是：**三波开发主链已形成，本地 P0 测试候选可以测试；Wave 2 的正式容量门禁和 Wave 3 的真实供应商联调仍未关闭。**

## 本轮回归记录

- `output/release-gate/release0-quick-20260828-073458.json` 暴露 Redis 重启时 `LOADING` 导致 Control API 退出；已通过有界依赖重试修复。
- `output/release-gate/release0-quick-20260828-074624.json` 记录一次重启后的瞬时 503；独立 Smoke/三协议立即复核通过，最终完整门禁也已全绿。
- 失败报告保留作为回归证据，不作为当前通过结论。

## 对外发布阻断项

1. 在合同硬件 4 vCPU / 8GB 上通过正式 500 RPS / 10min 与 1,000 SSE / 10min 长压；当前 30 秒 P95 仍为 3.088 秒。
2. 用两个用户本人授权、条款允许的真实免费 Provider Key 完成最小文本调用；Key 只能通过本机环境变量或密钥系统注入。
3. 完成生产 KMS/Vault、MFA、mTLS、生产认证/会话/CSRF、备份恢复和部署演练。
4. 关闭许可证门禁：当前仍有 13 个 unknown，以及 GPL/LGPL 镜像分发义务待人工复核。
5. Embeddings、Audio 与 Vision 当前仅为明确标记的 strict Mock；真实供应商适配未完成。
6. Web 当前为零依赖 TypeScript 实现，与规划中的 Next.js 选择不一致；上线前需要正式 ADR，并补齐生产认证与组件测试。
7. 算力猎手 Scout 的发布写路径继续禁用，只允许人工审批后进入 Registry。

## 发布判定

当前版本可用于本机产品测试、团队内 Mock 联调和后续 P0 性能优化。它不是公开聚合平台，也不允许批量代注册、验证码绕过、密码/Cookie/登录态采集、个人订阅共享、公共凭证池、充值或免费额度转售。

只有上述发布阻断项关闭并生成可复核证据后，才能把状态改为“Release 0 可对外发布”。

## Go-Live Gate A 增量（2026-08-28）

- A1/A2 源码已完成：邀请制邮箱密码、PBKDF2 哈希、服务端 opaque session、HttpOnly/SameSite=Lax Cookie、生产 Secure Cookie、CSRF、同源检查、登录限流、退出与过期拒绝。
- 浏览器不再提交 role；`?role=` 被服务端明确拒绝。有效角色收敛为 owner/admin/member/platform_ops，platform_ops 不得签发 Relay Key 或调用租户模型。
- Control 新增内部认证的浏览器会话签发接口，tenant/user/role actor 贯穿 Web、Control 与 Gateway；两个同角色 member 的连接与候选测试互不可见。
- `/v1/models` 源码目录扩展为十个别名，每项包含 live/mock/unavailable、输入/输出 modalities 与 model_capabilities。
- Web 技术栈 ADR 已接受 phased Next.js migration；当前 vanilla 控制台作为迁移期间可执行合同，不在其上继续扩展对话流。
- 本轮验证：全仓 Go 通过；Web 4/4 auth 单测及静态/桥接/布局全绿；合同 4/4、Secret 扫描通过；安全 QA 12 通过、2 个 live-only 用例因新镜像未部署而跳过。
- 运行态尚未切换：常规 Compose 重建连续两次因 Docker Hub metadata EOF 失败；离线 `:go-live` 镜像构建未获自动审批。当前 13000 端口仍是本轮之前的容器，不能作为本轮认证验收证据。
- 本机 `.env` 已写入一个仅哈希的 Owner 邀请配置；明文密码未写入仓库、文档或测试输出文件。

因此本轮准确状态是：**A1/A2/A3/A6 已完成源码、隔离测试和本地真实浏览器验收；正式 Compose 新镜像部署仍被 Docker Hub metadata EOF 阻断。**
## UI Parity And Intelligent Routing Increment (2026-08-28)

### Source-complete evidence

- Shared `pkg/modelcatalog` now drives both Gateway model metadata and authenticated
  Control `/api/catalog`; the Web entrypoint no longer owns a Provider candidate array.
- The console has 15 views with an eight-task scenario selector, catalog evidence
  labels, capability filters, server-backed empty states, and receipt-only savings.
- `/api/policies/evaluate` invokes the Policy engine's real hard filters and scorer
  without reservation or credential-grant side effects. Catalog-unavailable or
  not-yet-routed multimodal aliases fail closed before text routing.
- Copilot now has a text input and read/guide/propose tool classes. Proposals require
  human confirmation and remain no-op in Release 0. Audit events store tool/status
  metadata only and exclude prompt bodies, credentials, cookies, and model text.
- Receipts persist attempts, explicit rate-limit evidence state, cache level, and
  versioned server-side counterfactual calculation. Without a complete pricing
  version and rates, the field is unavailable and the overview does not claim savings.

### Verification run

- Go package tests for model catalog, Gateway, Control, Policy, and Policy endpoint: pass.
- Web auth, static parity, secure bridge, Copilot proposal/audit, and responsive layout:
  pass. The secure bridge test required a non-sandboxed child process because the
  workspace sandbox returned `spawn EPERM`.
- Browser checks passed for dynamic catalog, eight scenarios, route explanation,
  conversational Copilot, and exact 390x844 CSS viewport without horizontal overflow.
  Critical-view screenshots are stored under `previews/ui-parity-*`.
- Repository Quick gate passed toolchain, contracts, Go test/vet, Registry, Web smoke,
  secret scan, Compose config, protocol E2E, and security QA. New-image stack-up is
  blocked by repeated Docker Hub metadata EOF; this is not recorded as a deployment pass.

### Remaining Go-Live boundary

The current Copilot is an Alpha, non-streaming bridge on the vanilla reference UI.
The accepted Next.js migration, cancelable streaming, Redis-backed multi-instance
sessions, real-provider fallback/rate-header evidence, Docker image replacement,
long load, and external compliance review remain open. This increment is not a
production-release claim.

### UI Parity final self-review

- Browser acceptance found and fixed two startup regressions: Windows `%20` static-root decoding and `/api/client.js` colliding with authenticated API routing.
- Secure bridge smoke now asserts `/` and `/client.js` are public static assets before login.
- Docker build found and fixed a missing `COPY pkg ./pkg` in the Control API image.
- `output/release-gate/release0-quick-20260828-231940.json` keeps the failed stack-up evidence; every other stage passed.
- Two bounded full-stack rebuild attempts then failed on Docker Hub metadata EOF. The repaired Control API and Web images subsequently built on their own; existing running containers remain old and are not evidence for this increment.

## 2026-08-29 UI parity deployment audit

- A3/A4/A5/A7/D1/D4 pass in source and rebuilt Web `dist`; stale UI literals are absent.
- Docker Hub connectivity recovered and two real image pulls completed. Docker Desktop Engine later failed independently; Hub recovery is not a running-stack claim.
- A rebuilt stack briefly served the new UI on `13000`, and its static fingerprint passed catalog/scenario/Copilot/route-evaluation checks.
- Quick gate `output/release-gate/release0-quick-20260829-002033.json` passed all stages except protocol E2E. The receipt write failure was traced to an unregistered nested Gob map and fixed with a regression test.
- Current local checks pass: Go test/vet, contracts, Web test/build, secret scan and stale-marker scan. The Web image runtime-module omission is also fixed and smoke-tested.
- At this audit checkpoint the runtime gate was still open because Docker Engine was unavailable. This historical status is superseded by the successful trial-run activation recorded below.

## 2026-08-29 trial run activation

- Docker Engine recovered after one bounded restart; PostgreSQL completed automatic recovery and both named data volumes remained intact.
- The Control receipt fix was cross-compiled with project Go and deployed as scratch image `sha256:3e687d8cf219...`, avoiding the 2 GiB container linker ceiling.
- All eight Compose services are running. `scripts/trial-status.ps1` reports Gateway and Control `ok`, Control store `postgres+redis`, and Web invitation configuration present.
- Current-stack Quick Release Gate passed all required stages, including protocol E2E, security live/source checks, contracts, Go test/vet, Web smoke and secret scan. Evidence: `output/release-gate/release0-quick-20260829-104113.json`.
- Browser acceptance passed Owner login, ten server catalog entries, eight task scenarios, Policy selected/fallback/rejected evidence, conversational Copilot, and 390x844 layout without page-level horizontal overflow or console errors.
- A separate trial Owner retains tenant administration while starting with zero owned connections and receipts. Historical automated acceptance data was preserved rather than deleted.
- This is a local strict-Mock trial pass. Formal load, two user-owned real-provider calls, production secrets/security infrastructure and license review remain release blockers.
