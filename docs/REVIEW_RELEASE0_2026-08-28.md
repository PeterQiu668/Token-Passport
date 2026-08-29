# Release 0 全面评审与上线路线

- 日期：2026-08-28
- 评审对象：运行中的 Release 0（`apps/web`、`services/*`、`registry/providers.json`、`output/release0-verification.md`）
- 性质：建议稿。采纳项需由主 Agent 改写进 spec 与 backlog 后生效。

---

## 0. 总判定

**工程底座是真的，产品层是空的。**

先肯定证据链：200 并发额度竞争无超卖、Redis 故障在上游调用前 fail closed、
7 服务重启后 Relay Key 与回执一致、官方 SDK 20/20、安全矩阵 14/14 无跳过。
这些是同类开源中转项目普遍做不到的，说明底层抽象立住了。

但产品层存在一个结构性问题：

> **当前版本把绝大部分表达力花在「证明我没做坏事」上，很少花在「我能帮你做什么」上。**

数一下 14 个视图：`wallet()` 整页是锁定说明；`compliance()` 是闸门清单；
`scout()` 是两条只读提案；`team()` 是三行成员加一段边界声明；`overview()`
四个指标里三个标着「演示/样本」。用户打开控制台，看到的主要内容是这个产品
**不做什么**。

这就是「感觉毛坯、不如原型清晰」的根源。不是 UI 不好看，是信息密度里
**承诺占比过低**。

---

## 1. 你提的三个问题：根因定位

### 1.1 看不到模型是推理还是多模态、不知道什么场景选什么

**根因：能力数据存在于 registry，但从未进入产品语言。**

| 层 | 现状 | 证据 |
|---|---|---|
| 数据层 | ✅ 完整 | `registry/providers.json` 15 家，每家有 `capabilities: [text,image,embedding,audio]`、`free_quota_type`、`dimensions`、`training`、`pooling`、`reachability` |
| 后端暴露 | ❌ 残缺 | `services/gateway/internal/gateway/models.go:8` 的 `publicModelAliases` 只有 `free-quick / free-mid / free-brain / smart-auto` 四个文本别名 |
| 多模态 | ⚠️ 薛定谔 | `free-vision` / `free-embed` 只存在于 `mock_capabilities.go` 的 strict mock，**不出现在 `/v1/models`**，客户端无法发现 |
| 前端 | ❌ 硬编码 | `apps/web/src/main.ts:18-27` 的 `providers` 是写死的 8 项数组，每项仅 `[名称, 额度形态, "文本 / 工具", 状态]`，**完全没有读取 registry** |
| 渲染 | ❌ 过简 | `sources()` 函数 4 行，输出 logo + 名字 + 一行小字 + 一个 badge |
| 场景选型 | ❌ 不存在 | 全站没有任何「任务类型 → 推荐别名」的映射 |

所以用户看不到能力信息，是三个独立缺口叠加，不是单纯 UI 问题。

**修法（三层都要动）**

1. **模型级能力矩阵**：registry 现在是*供应商级* `capabilities`，粒度不够
   （同一家的 Qwen 和 Qwen-VL 能力完全不同）。按 `PLATFORM_ARCHITECTURE_V3.md` §9
   落地 `model_capabilities` 表：`input_modalities / output_modalities /
   context_window / tool_calling / json_schema_strict / streaming / dimension`。
2. **`/v1/models` 暴露完整别名家族**，每个别名带 `status: live | mock | unavailable`
   与 `modalities`。未适配的标 mock，**不要假装可用，也不要藏起来**。
3. **前端 `sources()` 改读 Control API**，渲染能力芯片（文本/视觉/图像/语音/嵌入/重排）
   + 额度形态 + 计量单位 + 合规标记，并支持按能力筛选。

### 1.2 Copilot 不智能

**根因：它不是 AI，是一个有六个分支的向导。**

代码事实：

- `copilotPurposes`（main.ts:29）、`copilotProviders`（:35）是硬编码数组。
- `copilot()`（:152-197）的核心是 `copilotStatus()` 算出完成步数，再用一串
  if/else 决定 `nextAction` 按钮文案。
- **没有文本输入框**（唯一输入是三个 `<select>`），没有模型调用，没有工具调用，
  没有会话历史。
- 它叫 Copilot，但它是 Onboarding Wizard。

**最大的机会（也是最大的讽刺）：这个产品本身就是 LLM 网关，Copilot 应该吃自己的狗粮。**

让 Copilot 通过自己的 `/v1` 走 `smart-auto` 别名运行，收益是复利的：

- 零额外成本 —— 走 Tier 0 免费层，`max_cost = 0` 合同天然适用。
- Copilot 的每次调用自己产生回执，成为系统最真实的持续自测。
- 免费层挂了 Copilot 就降级 —— 这本身就是最诚实的可用性信号，比任何监控面板都直观。

**建议架构**

```text
Copilot = 对话 UI + 会话状态 + 工具注册表 + 自有 relay key(tier 0, max_cost=0)

工具分三类，权限递增：
  read_*     只读，直接执行
             查回执 / 查额度 / 查 registry / 查用量 / 解释某次路由为何这样选
  guide_*    引导，返回 UI 动作而非数据
             打开连接向导 / 跳转视图并高亮 / 填充表单草稿
  propose_*  写操作，必须产出提案卡片 → 人工确认 → 才调 Control API
             改预算 / 启停渠道 / 调整策略
```

关键约束：**Copilot 不直接写库，只产出提案。** 这与已经给 Scout 定的规矩
（Agent 只提案不上线）保持一致，安全模型不用重新论证。

现有的 6 步向导是好东西，**不要删** —— 把它降级为 Copilot 的一个技能
（onboarding skill），在新用户 0 连接时自动触发，而不是 Copilot 的全部。

### 1.3 没有做角色分层

**根因：服务端有 RBAC，客户端有下拉框，中间没有认证。这是当前最严重的问题。**

代码事实：

```text
main.ts:375   api(`/dev/admin/${resource}?role=${state.role}`)
              ↑ 角色是 URL 查询参数，值来自一个用户可以随便选的下拉框

apps/web/scripts/server.mjs
              ↑ dev bridge 持有全部角色 token，按 query param 代理

main.ts:342   const userNav  = views.filter(item => item[3] === "user")
main.ts:343   const adminNav = views.filter(item => item[3] === "admin")
              ↑ 完全不看 state.role，member 也能看见 4 个管理后台入口，点进去吃 403

全站无登录页、无 session、无 CSRF
```

准确表述：**Control API 的六角色 RBAC/ABAC 是真的**（`admin_test.go` 用每角色
独立 token 测过，`store.go` 有 tenant 过滤），**但 Web 侧是一个角色扮演器，
不是权限系统。**

验收报告里「管理数据经 Control API 和六角色 RBAC/ABAC 读取」这句话，容易被
读成「控制台已有权限体系」。建议在报告里改写为：「Control API 具备六角色
RBAC/ABAC；Web 控制台当前无认证，角色由开发桥接以查询参数模拟，仅限本机开发」。

**修法（上线硬前提，且必须最先做）**

1. 真登录：邮箱密码或 OAuth → 服务端会话（HttpOnly + SameSite=Lax）+ CSRF token。
2. **角色只能来自服务端会话，彻底删除 `?role=` 这条路径**，不接受任何客户端传入的角色。
3. 导航按有效角色过滤（member 不应看见管理后台入口），服务端 403 作为第二道防线。
4. 「角色切换」降级为仅开发环境的调试开关，由环境变量控制，生产构建剔除。
5. 角色语义重新设计 —— 六个角色（owner/admin/member/auditor/platform_ops/
   security_admin）对 ≤20 人团队过重。建议精简为四个：

   | 角色 | 面向 | 能力 |
   |---|---|---|
   | `owner` | 团队创建者 | 全部 + 计费 + 成员管理 |
   | `admin` | 协管 | 渠道、策略、成员用量；不含计费 |
   | `member` | 普通成员 | 自己的连接、Key、回执；只读团队额度 |
   | `platform_ops` | 平台方 | 跨租户运营；**不能调用任何租户的模型** |

   `auditor` 与 `security_admin` 合并为 `platform_ops` 的只读子权限，
   用权限位而非独立角色表达。

---

## 2. 评审中主动发现的问题（不在你提的三点内）

### 高优先级

**2.1 死代码会误导后续开发**

`apps/web/src/api/client.ts`（95 行）与 `src/api/mock.ts`（71 行）定义了完整的
`ApiClient` 接口、live/mock 双实现和 fixtures，**但 `main.ts` 从不 import 它们**
（main.ts 自己写了一个 `api()` 函数）。`types.ts` 129 行同理大半未使用。

后果：任何人接手都会以为存在一层 API 抽象，实际没有。**删掉，或者接上。**
建议接上 —— 那个接口设计得比 main.ts 里的裸 fetch 好。

**2.2 P95 3.088s 的第一嫌疑人是请求路径里的同步库确认**

`services/control-api/persistent_store.go:395` 有 5ms 批写窗口，报告第 13 行写明
「预留与回执使用 5ms 同步批写，**调用仍等待数据库确认**」。472 RPS 下，请求路径
同步等 PostgreSQL 是尾延迟的典型来源。

但**先别优化**。当前数字是在 Docker Desktop 1.917 GiB 内存下测的，本身不可信。
正确顺序：

```text
① 先在合同硬件 4 vCPU / 8GB 上重测，拿到可信基线
② 火焰图定位，确认是否真是同步库确认
③ 再改：预留/结算保持同步（正确性要求），回执改异步落库（最终一致即可）
④ 连接池与批写窗口自适应
```

不要先加机器。

**2.3 多模态处于薛定谔状态**

`free-vision` / `free-embed` 在 mock 里能跑，但 `/v1/models` 不返回。
对客户端等于不存在，对文档等于已存在。二选一：暴露并标注 `mock`，
或者从产品叙事里明确移除多模态承诺。**当前状态最糟**。

**2.4 Web 技术栈 ADR 缺失，且顺序会反过来咬人**

563 行 `main.ts` + `innerHTML` 全量重渲染 + 每次 `bind()` 重绑全部事件。
14 视图时能跑，但对话式 Copilot 需要局部更新与流式渲染，这个架构会很痛苦。

**这是一个顺序问题：先定栈再写 Copilot，比反过来省一次重写。**
ADR 必须在关卡 D 之前完成。

### 中优先级

**2.5** `overview()` 四个指标里三个标注「演示/样本」。诚实是对的，但满屏
「这是假数据」无法让人判断产品好坏。**没有真实数据时应显示空状态 + 引导**，
而不是显示被标注为假的假数据。

**2.6** `wallet()` 整页是锁定说明。Release 0 不做钱包是对的，但它不该占一个
一级导航入口。折叠成设置页里的一行说明即可。

**2.7** `routing()` 的候选解释硬编码了两条（`mock-free/deepseek-r1` 与
`paid-baseline`）。V3 原型里最有价值的「被淘汰候选 + 逐条淘汰原因」退化了 ——
而这恰恰是可解释性的核心画面。

**2.8** REV-072（额度重置倒计时含时区）在 `REVIEW_RESOLUTION` 里已采纳，
但 UI 未落地。临期提示（`expiry_boost` 的用户可见形态）同样缺失。

---

## 3. 上线路线：四道关卡

不建议按「把 7 个阻断项一次性关掉」推进。分四关，每关有独立可交付价值。

### 关卡 A：能上手（约 2 周）

目标：一个没读过文档的人能自己跑通。

| 编号 | 任务 | 依赖 |
|---|---|---|
| A1 | 真登录 + 服务端会话 + CSRF；**删除 `?role=`** | 无（最先做） |
| A2 | 导航按角色过滤；角色精简为 4 个 | A1 |
| A3 | `sources()` 接 registry，能力芯片 + 按能力筛选 | 无 |
| A4 | 新增「场景选型」视图：任务类型 → 推荐别名 → 可用渠道 | A3 |
| A5 | 空状态设计（0 连接 / 0 回执 / 0 额度） | 无 |
| A6 | 删除或接上死代码；产出 Web 栈 ADR | 无 |

### 关卡 B：能信任（约 2-3 周）

目标：真实供应商 + 真实数据。对应报告阻断项 2、3、4。

| 编号 | 任务 |
|---|---|
| B1 | 两个本人授权真实 Provider 完成最小联调（Wave 3） |
| B2 | `/v1/models` 暴露完整别名家族并标注 live/mock |
| B3 | 回执补齐：被淘汰候选、限流头快照、反事实费用 |
| B4 | 生产 KMS/Vault、MFA、mTLS、备份恢复演练 |
| B5 | 许可证门禁：13 个 unknown 清零 + GPL/LGPL 分发义务复核 |

### 关卡 C：能扛住（约 2 周）

目标：关闭容量门禁。**必须在 B 之后** —— 真实 Provider 会改变延迟特征，
在 mock 上调优出来的结论不可迁移。

| 编号 | 任务 |
|---|---|
| C1 | 合同硬件 4 vCPU / 8GB 重测，拿到可信基线 |
| C2 | 火焰图定位 P95，优先验证同步库确认假设 |
| C3 | 500 RPS / 10min 非流式 + 1,000 SSE / 10min 正式通过 |

### 关卡 D：能留住（约 3 周）

目标：产品差异化。

| 编号 | 任务 |
|---|---|
| D1 | Copilot 重做为真对话（吃自己狗粮，走 `smart-auto`，三类工具） |
| D2 | Scout 从静态提案升级为真巡检 + diff + 人工审批 |
| D3 | 团队协作：成员用量看板、贡献授权、`pooling_allowed` 可视化 |

### 并行与排序

```text
A ──┬──> C ──> 公开上线
B ──┘
D 可与 C 并行，但需在 A6（栈 ADR）之后启动
```

**A 和 B 可并行；C 必须在 B 之后；D 需等 A6。**

---

## 4. 一条战略建议

**关卡 A 完成后就可以邀请 5-10 个真实用户内测，不必等 C 和 D。**

理由：对内测用户而言，P95 3 秒是可以接受的，但「没有登录」和「看不懂该选
什么模型」是不可接受的。优先级应当按这个排，而不是按技术难度排。

## 5. 一条产品判断

当前的产品叙事是「我很安全，我什么都不做」。这在 Release 0 是正确的工程纪律，
**但它不能成为产品价值主张**。用户装这个东西是为了省钱和省事，不是为了阅读
边界声明。

建议在关卡 A 就把首页主视觉换成一个数字：

> **本月你省了 ¥X**

用已经设计好的 `counterfactual_paid_cost` 字段计算。这一个数字比 14 处
boundary 提示更能留住用户 —— 而且它同样是诚实的，因为它有可复核的计算依据。

边界声明不要删，把它们收进「合规中心」和折叠区即可。诚实应当体现在
**数字可复核**，而不是**每屏都道歉**。
