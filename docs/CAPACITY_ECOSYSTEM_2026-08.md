# 免费算力生态与聚合系统复核（2026-08）

> 文档性质：给主 Agent 的独立研究输入，不直接覆盖 `PRODUCT_DEVELOPMENT_SPEC.md`。
>
> 统一复核时间：`reviewed_at=2026-08-26`。免费政策、模型目录、限流和条款均可能变化；标为动态的结论必须按本文复核周期重新确认。
>
> 资料边界：只采用供应商官方定价、开发者文档、服务条款和官方 GitHub 仓库。未找到官方依据的数字不进入生产 Registry。

## 0. 执行结论

### 0.1 推荐方案

Release 0 采用“私有 BYOK 聚合”，不采用“免费账号池交易市场”：

1. **协议层**：以 LiteLLM OSS 核心作为可替换的协议转换和路由执行器，统一对外暴露 OpenAI Chat Completions、Responses、Embeddings、Images、Audio 等受控端点。
2. **控制层**：自研 Provider Registry、能力矩阵、条款状态、额度快照、预占/结算账本、硬预算、审计回执和密钥保险箱。LiteLLM/New API 的余额字段不能代替本项目的多维额度模型。
3. **账户层**：用户只绑定自己有权使用的 API key；密钥归属、调用、账单和审计都隔离到 `owner_id/team_id`。不代注册、不保管消费者账号密码、不接验证码、不抽取消费者订阅凭证。
4. **商业层**：免费额度仅用于所有者本人或获得供应商许可的同一组织。任何“平台池供其他客户使用/售卖”默认关闭，只有取得供应商书面转售、托管或 Marketplace 授权后才可单独开启。
5. **免费优先层**：路由只把 `remaining`、速率余量、活动有效期、地区、模型能力、训练政策和最大成本作为硬约束；`free_only=true` 时禁止回退到付费共享端点。

### 0.2 Release 0 首批实适配

首批建议做 8 个受控适配器，含义是“可以开发并由用户私有 BYOK 实测”，不代表允许对外转售：

| 顺序 | 平台 | 进入理由 | 上线闸门 |
|---|---|---|---|
| 1 | GroqCloud | OpenAI 兼容，免费形态是明确的速率额度 | 读取限流头；不承诺每日可用 token 总量 |
| 2 | Google Gemini API | 官方 OpenAI 兼容且有原生多模态 API | 免费层训练标记必须可见；高级能力优先原生 API |
| 3 | Cloudflare Workers AI | 每日 Neurons 免费额度可证，能力覆盖广 | Neurons 单位单独建模；付费模型硬过滤 |
| 4 | OpenRouter | OpenAI 兼容、免费模型和 BYOK 成熟 | 强制关闭共享/付费 fallback；不能把聚合器再包装为无授权公共池 |
| 5 | 阿里云百炼 Model Studio | 国内 OpenAI 兼容、试用额度文档清晰 | 必须检测或指导开启“免费额度用完即停”；区域固定 |
| 6 | 智谱 BigModel | 有明确免费模型族，OpenAI 风格端点 | 免费模型目录动态发现；不硬编码速率数字 |
| 7 | 硅基流动 SiliconFlow | OpenAI 兼容且有零价模型，覆盖多模态 | 实名状态、模型级限流和价格每次同步 |
| 8 | B.AI | 2026-08 有官方 0 Credits 限时活动，适合作为活动源 | 仅 `promo`；每日复核；活动结束自动墓碑，不作为基础容量承诺 |

### 0.3 三条硬结论

- GitHub Models 已于 2026-07-30 全面退役，必须作为 `ended` 墓碑保留，不能继续列为免费来源。[GitHub Models 官方退役说明](https://docs.github.com/en/github-models)
- Cerebras 当前不是永久免费层；新账户试用为需验证支付方式的 30 天、5 美元额度，应从“长期免费”降级为“短期试用”。[Cerebras Rate Limits](https://inference-docs.cerebras.ai/support/rate-limits)
- ChatGPT/Codex 消费者订阅不是 API 额度，也不是可共享中转凭证；个人账号仅供账号本人使用，API 与 ChatGPT 分开计费。[OpenAI 账号共享政策](https://help.openai.com/en/articles/10471989-openai-account-sharing-policy) [ChatGPT 与 API 计费分离](https://help.openai.com/en/articles/9039756-managing-billing-settings-on-chatgpt-web-and-platform)

## 1. 分类、字段与判定规则

### 1.1 接入类型

| 类型 | 定义 | Release 0 处理 |
|---|---|---|
| `api_key_byok` | 用户提供其本人/组织合法持有的 API key | 主路径；密钥加密、所有权隔离、可撤销 |
| `official_openai_compatible` | 供应商官方提供 OpenAI SDK/协议兼容端点 | 优先走统一适配器，仍做差异能力探测 |
| `native_api` | 供应商原生协议，含独有多模态或工具能力 | 用专用 adapter 转换；保留供应商扩展字段 |
| `subscription_oauth_high_risk` | 消费者订阅、网页登录、OAuth 或本地登录凭证 | 仅允许官方明确授权的本人使用；不得提取、共享、池化或转售 |
| `platform_pool_requires_authorization` | 平台自有 key 供多个外部客户共同消费 | 默认关闭；需书面转售/托管授权、账务与数据责任审查 |

### 1.2 免费额度模型

| `quota_type` | 含义 | 典型计量维度 |
|---|---|---|
| `one_time` | 注册或验证后一次性额度 | `input_tokens`、`output_tokens`、`credits`、`images`、`audio_minutes` |
| `daily_refill` | 每日重置 | `requests_per_day`、`neurons_per_day`、`tokens_per_day` |
| `rate_only` | 没有余额，只有限流 | `RPM`、`RPD`、`TPM`、`TPD`、并发数 |
| `always_free` | 指定模型零价，但仍有限流或公平使用规则 | 模型级 `requests/tokens/images` |
| `promo` | 活动期零价或临时赠送 | `credits`、模型价、`valid_until` |
| `none_confirmed` | 未找到官方免费 API 依据 | 只可作为付费 BYOK 或测试基线 |

### 1.3 合规状态表达

- `商用=可/受限/未知` 只描述官方材料能支持的结论；“API 可用”不自动等于“可转售”。
- `转售=未授权` 表示本次未找到允许二次销售的官方授权，不等同于对所有合同形态作法律判断。
- `池化=禁止` 是本产品的默认安全策略：在没有书面许可前，不把一个主体的 key/额度供其他主体消费。
- `训练=免费层会用于改进/默认会用于训练/不用于训练/未知` 必须进入路由过滤器和用户确认页。
- 地区、实名、绑卡没有公开统一结论时写 `控制台复核`，不得猜测。

## 2. 三档准入清单

| 档位 | 平台/来源 | 允许动作 | 禁止动作 | 下次复核 |
|---|---|---|---|---|
| A：Release 0 实适配 | Groq、Gemini API、Cloudflare Workers AI、OpenRouter、阿里云百炼、智谱 BigModel、SiliconFlow、B.AI | 私有 BYOK、沙箱探测、免费优先路由、用户本人/授权团队使用 | 默认禁止平台公共池、无授权售卖、付费自动回退 | B.AI 每日；其余 2026-09-09 |
| B：待复核测试适配 | Cerebras、Hugging Face、Vercel AI Gateway、Scaleway、Mistral、SambaNova、NVIDIA NIM、Cohere、百度千帆、腾讯混元、讯飞星火、火山方舟、Kimi、DeepSeek、MiniMax、OpenAI API、Anthropic API | 技术 PoC、契约测试、付费 BYOK 基线 | 未通过条款/计费/停止条件测试前不进入免费路由 | 2026-09-09 |
| C：禁止池化/禁止对外售卖 | ChatGPT/Codex 个人订阅、Claude/Gemini 等消费者订阅、MiniMax Token Plan、阿里 Coding/Token Plan、任何 OAuth/网页登录凭证、所有未获书面转售授权的免费额度；已结束的 GitHub Models | 账号本人按官方产品使用；组织采用官方席位或独立 API | 提取会话凭证、共享登录、代注册、验证码自动化、跨主体池化、售卖额度、规避限流 | 条款变更时；至少每月 |

## 3. 海外供应商候选

> 表中“可进入 A”仅代表可开发私有 BYOK 适配器。所有行的公共转售默认均为 `未授权`。

| 官方名称与接入类型 | 能力/端点 | 免费额度形态与计量 | 合规状态（地区/实名/绑卡/训练/商用/转售/池化） | 档位 | `reviewed_at` / 置信度 | 官方来源 |
|---|---|---|---|---|---|---|
| **Cloudflare Workers AI** `api_key_byok` `official_openai_compatible` `native_api` | 文本、图像、Embedding、音频；Workers AI 原生 REST；AI Gateway 提供 OpenAI 兼容路由 | `daily_refill`：免费计划每日 **10,000 Neurons**，00:00 UTC 重置；模型按 Neurons、tokens、images、audio minutes、characters 等计量 | 地区=全球边缘网络/产品可用区复核；实名=账户策略；绑卡=免费层通常不要求、付费层要求；训练=官方数据政策复核；商用=受 Cloudflare 条款；转售=未授权；池化=禁止 | A | 2026-08-26 / 高；下次 2026-09-09 | [定价与 Neurons](https://developers.cloudflare.com/workers-ai/platform/pricing/) [AI Gateway REST/OpenAI 兼容](https://developers.cloudflare.com/ai-gateway/usage/rest-api/)
| **GroqCloud** `api_key_byok` `official_openai_compatible` | Chat Completions、音频等；OpenAI SDK 兼容；响应头暴露限流状态 | `rate_only`：免费计划按模型给出 RPM/RPD/TPM/TPD，音频另按秒；具体值从官方限流页/响应头动态同步 | 地区=控制台可用区复核；实名/绑卡=免费计划控制台复核；训练=数据政策复核；商用=条款复核；转售=未授权；池化=禁止 | A | 2026-08-26 / 高；下次 2026-09-09 | [Groq 概览与 OpenAI 兼容](https://console.groq.com/docs/overview) [官方限流](https://console.groq.com/docs/rate-limits)
| **Google Gemini Developer API** `api_key_byok` `official_openai_compatible` `native_api` | 文本、多模态、Embedding、图片/视频/音频相关模型；OpenAI 兼容端点及原生 SDK/REST | 免费层按具体模型提供免费输入/输出或免费限流；计量 RPM、TPM、RPD，项目级；未将动态模型数字写入本报告 | 地区=支持地区列表；实名/绑卡=项目/计费层决定；训练=免费层内容可用于改进产品，付费层不用于改进产品；商用=按 Gemini API 条款；转售=未授权；池化=禁止 | A | 2026-08-26 / 高；下次 2026-09-09 | [官方定价](https://ai.google.dev/gemini-api/docs/pricing) [OpenAI 兼容](https://ai.google.dev/gemini-api/docs/openai) [限流](https://ai.google.dev/gemini-api/docs/rate-limits)
| **OpenRouter** `api_key_byok` `official_openai_compatible` `platform_pool_requires_authorization` | `/api/v1/chat/completions`、模型目录、统一路由；支持用户 BYOK | 免费模型当前为 25+，默认 **50 requests/day**；账户累计购买至少 10 美元 credits 后免费模型上限 **1,000 requests/day**；BYOK 每月首 100 万请求免平台费，之后收取官方公布的平台费 | 地区/实名/绑卡=账户与上游决定；训练=按所选上游；商用=按 OpenRouter 与上游条款；转售=未授权；池化=禁止；关键风险=BYOK 可回退共享上游 | A | 2026-08-26 / 高；下次 2026-09-09 | [FAQ 与免费限额](https://openrouter.ai/docs/faq) [BYOK 与 fallback](https://openrouter.ai/docs/guides/overview/auth/byok) [定价](https://openrouter.ai/pricing)
| **Cerebras Inference** `api_key_byok` `official_openai_compatible` | Chat Completions、流式、工具等 OpenAI 兼容能力 | `one_time`：新账户在验证支付方式后可得 **5 美元**，**30 天**过期；免费试用限流当前为 5 RPM、30K TPM、1M TPH、1M TPD；不是永久免费层 | 地区/实名=控制台复核；绑卡=试用需验证支付方式；训练/商用=条款复核；转售=未授权；池化=禁止 | B | 2026-08-26 / 高；下次 2026-09-09 | [官方 Inference 文档](https://inference-docs.cerebras.ai/) [试用与限流](https://inference-docs.cerebras.ai/support/rate-limits)
| **Hugging Face Inference Providers** `api_key_byok` `official_openai_compatible` `platform_pool_requires_authorization` | 统一访问 200+ 模型/供应商；chat、image、audio 等；支持集中结算和 BYOK | `monthly_refill`：Free 用户当前每月 **0.10 美元** credits，官方注明可能变化；PRO/Team 更高；BYOK 费用由上游承担 | 地区/实名/绑卡=HF 与上游；训练=模型/供应商分别判断；商用=模型许可证和上游条款；转售=未授权；池化=禁止 | B | 2026-08-26 / 高；下次 2026-09-09 | [Inference Providers 定价](https://huggingface.co/docs/inference-providers/pricing) [Hub 集成/BYOK](https://huggingface.co/docs/inference-providers/hub-integration)
| **Vercel AI Gateway** `api_key_byok` `official_openai_compatible` `platform_pool_requires_authorization` | OpenAI Chat/Responses、Anthropic Messages、Embeddings、多上游 fallback、BYOK | Hobby/Free team 当前每月 **5 美元** gateway credits；购买付费 credits 后该月度赠送停止；BYOK 不收 gateway markup | 地区/实名/绑卡=Vercel team/账单设置；训练=由上游决定；商用=按 Vercel 与上游条款；转售=未授权；池化=禁止 | B | 2026-08-26 / 中；下次 2026-09-09 | [AI Gateway 文档](https://vercel.com/docs/ai-gateway) [官方定价说明](https://examples.vercel.com/docs/ai-gateway/pricing)
| **Scaleway Generative APIs** `api_key_byok` `official_openai_compatible` | OpenAI 兼容文本、Embedding、音频转写等，欧盟数据中心 | `one_time`：官方 FAQ 当前列出 **1,000,000 tokens + 60 audio transcription minutes**；超额会自动计费 | 地区=法国/欧洲；实名/绑卡=云账户/KYC 与支付方式；训练=隐私条款复核；商用=可按云服务条款；转售=未授权；池化=禁止；无硬账单上限，仅告警 | B | 2026-08-26 / 高；下次 2026-09-09 | [官方 FAQ](https://www.scaleway.com/en/docs/generative-apis/faq/) [模型定价](https://www.scaleway.com/en/pricing/model-as-a-service/)
| **Mistral AI La Plateforme** `api_key_byok` `official_openai_compatible` `native_api` | Chat、Embedding、OCR、Agents 等；提供 OpenAI 迁移指导 | `rate_only`/试用：免费模式仅用于评估和原型，限制较低；公开文档未给可稳定写入 Registry 的统一数字 | 地区=支持区域复核；实名/绑卡=控制台复核；训练=免费模式数据默认用于训练，可选择退出；PayGo 不用于训练；ZDR 仅 PayGo；商用=免费模式不作为生产承诺；转售=未授权；池化=禁止 | B | 2026-08-26 / 高；下次 2026-09-09 | [OpenAI 迁移](https://docs.mistral.ai/resources/migration-guides) [免费模式限流说明](https://help.mistral.ai/en/articles/698531-why-am-i-hitting-api-rate-limits-and-how-do-i-increase-them) [数据训练政策](https://help.mistral.ai/en/articles/347617-do-you-use-my-user-data-to-train-your-artificial-intelligence-models) [ZDR](https://help.mistral.ai/en/articles/347612-can-i-activate-zero-data-retention-zdr)
| **SambaNova Cloud** `api_key_byok` `official_openai_compatible` | 文本推理、OpenAI 风格调用 | `rate_only`：Free Tier 无需支付方式；当前生产模型免费限流页列出 20 RPM、20 RPD、200K TPD/模型，模型与限制可变 | 地区/实名=账户复核；绑卡=Free Tier 不要求；训练/商用=条款复核；转售=未授权；池化=禁止 | B | 2026-08-26 / 中；下次 2026-09-09 | [官方模型限流](https://docs.sambanova.ai/docs/en/models/rate-limits)
| **NVIDIA NIM API** `api_key_byok` `native_api` | NVIDIA 托管 NIM 原型端点；可迁移到自托管 NIM | Developer Program 成员可免费使用托管端点做原型；生产部署要求相应 NVIDIA AI Enterprise 授权；未写入统一 token 数字 | 地区/实名=开发者计划；绑卡=计划规则复核；训练=模型条款；商用=原型受限，生产需许可证；转售=未授权；池化=禁止 | B/C | 2026-08-26 / 高；下次 2026-09-09 | [NIM Run Anywhere](https://docs.api.nvidia.com/nim/docs/run-anywhere)
| **Cohere API** `api_key_byok` `native_api` | Chat、Embed、Rerank、Classify 等 v2 API | `rate_only`：Trial key 免费且限流，当前官方表列 Chat 20 RPM，试用每月 **1,000 API calls**；明确不得用于 production/commercial | 地区/实名/绑卡=控制台复核；训练=数据政策复核；商用=试用禁止；转售=禁止；池化=禁止 | B/C | 2026-08-26 / 高；下次 2026-09-09 | [官方定价与 Trial 限制](https://cohere.com/pricing) [官方限流](https://docs.cohere.com/v2/docs/rate-limits)
| **OpenAI API** `api_key_byok` `native_api` | Responses、Chat Completions、Embeddings、Images、Audio、Realtime、Batch 等行业基准端点 | `none_confirmed`：未找到可作为长期免费 API 池的官方额度；按量付费 | 地区=支持国家/地区；实名/绑卡=账户和计费要求；训练=API 默认数据使用政策按官方文档；商用=按 Business Terms；转售/转移 key=受限；池化=仅合法应用后端内按授权使用 | B（付费基线） | 2026-08-26 / 高；下次 2026-09-26 | [API 定价](https://platform.openai.com/pricing) [端点数据使用政策](https://platform.openai.com/docs/models/default-usage-policies-by-endpoint) [Business Terms](https://openai.com/policies/may-2025-business-terms/)
| **Anthropic API** `api_key_byok` `native_api` | Messages、Tool use、Vision、Prompt caching、Batch 等 | `none_confirmed`：未找到长期免费 API 额度；API 按商业条款和用量计费 | 地区/实名/绑卡=Console 规则；训练=官方数据政策复核；商用=Commercial Terms；转售=未授权；池化=禁止跨主体共享 key | B（付费基线） | 2026-08-26 / 中；下次 2026-09-26 | [Anthropic API 个人使用说明](https://support.anthropic.com/en/articles/8987200-can-i-use-the-anthropic-api-for-individual-use)
| **GitHub Models** `ended` | 原 Playground、模型目录、Inference API、BYOK | 已于 **2026-07-30** 退役，无可接入额度 | 不适用；保留墓碑，禁止路由 | C/墓碑 | 2026-08-26 / 高；下次无需常规复核 | [GitHub Models 官方文档/退役说明](https://docs.github.com/en/github-models)

## 4. 国内供应商候选

| 官方名称与接入类型 | 能力/端点 | 免费额度形态与计量 | 合规状态（地区/实名/绑卡/训练/商用/转售/池化） | 档位 | `reviewed_at` / 置信度 | 官方来源 |
|---|---|---|---|---|---|---|
| **阿里云百炼 Model Studio** `api_key_byok` `official_openai_compatible` `native_api` | 文本、多模态、Embedding、图片/音视频；OpenAI 兼容和 DashScope 原生 API | `one_time`：新用户免费额度按模型独立，常见为 **100 万 tokens/模型**，北京地域，有效期 **90 天**；最终按模型定价页；Batch 不消耗该免费额度 | 地区=中国内地北京；实名=阿里云账户；绑卡/超额=已实名账户可能转按量计费，必须启用“免费额度用完即停”；训练=产品数据政策复核；商用=按云产品条款；转售=未授权；池化=禁止 | A | 2026-08-26 / 高；下次 2026-09-09 | [新用户免费额度](https://help.aliyun.com/zh/model-studio/new-free-quota) [OpenAI 兼容工具](https://help.aliyun.com/zh/model-studio/more-tools)
| **智谱 BigModel 开放平台** `api_key_byok` `official_openai_compatible` `native_api` | `/api/paas/v4/chat/completions`；文本、视觉、图片生成等；GLM-4.7-Flash、GLM-4.6V-Flash、CogView-3-Flash 有免费模型页 | `always_free`：指定 Flash 模型免费；限流和模型目录动态，未找到可稳定硬编码的统一 token 数字 | 地区=中国平台；实名/绑卡=控制台复核；训练=数据政策复核；商用=模型/平台条款复核；转售=未授权；池化=禁止 | A | 2026-08-26 / 高；下次 2026-09-09 | [免费 GLM-4.7-Flash](https://docs.bigmodel.cn/cn/guide/models/free/glm-4.7-flash) [免费视觉模型](https://docs.bigmodel.cn/cn/guide/models/free/glm-4.6v-flash) [免费图片模型](https://docs.bigmodel.cn/cn/guide/models/free/cogview-3-flash) [模型总览](https://docs.bigmodel.cn/cn/guide/start/model-overview)
| **硅基流动 SiliconFlow** `api_key_byok` `official_openai_compatible` `native_api` | Chat、Embedding、Rerank、Image、Audio、多模态；OpenAI SDK 兼容 | `always_free`：模型市场中标记为免费的模型调用价格为 0；免费模型限制按账户和模型固定，具体数字以模型市场/限流页实时值为准 | 地区=中国平台；实名=调用免费模型需实名认证；绑卡=付费能力另行要求；训练=数据政策复核；商用=模型许可证和平台条款；转售=未授权；池化=禁止 | A | 2026-08-26 / 高；下次 2026-09-09 | [Quickstart/OpenAI 兼容](https://docs.siliconflow.cn/cn/userguide/quickstart) [免费模型与限流](https://docs.siliconflow.cn/cn/userguide/rate-limits/rate-limit-and-upgradation) [能力介绍](https://docs.siliconflow.cn/cn/userguide/introduction)
| **B.AI** `api_key_byok` `official_openai_compatible` `promo` | DeepSeek 系列等 OpenAI 兼容调用；Base URL 与集成指南可用 | `promo`：截至复核日，官方公告显示 DeepSeek-V4-Flash API/Chat、部分 Vision/Hy3 能力为 **0 Credits** 限时活动；没有可承诺的结束日期，平台实时展示优先 | 地区/实名/绑卡=账户控制台复核；训练=具体模型/服务政策复核；商用=条款复核；转售=未授权；池化=禁止；活动结束必须自动停路由 | A（实验） | 2026-08-26 / 高；**每日复核** | [活动与价格公告](https://docs.b.ai/llmservice/promotions-and-pricing-notices/) [价格与用量](https://docs.b.ai/llmservice/pricing-and-usage/) [OpenAI 兼容集成](https://docs.b.ai/llmservice/deepseek-harness/integration-guide/)
| **百度智能云千帆** `api_key_byok` `official_openai_compatible` `native_api` | 文本、多模态、图片等；v2 OpenAI 兼容接口 | `one_time`：新用户活动页当前列出多款模型 **100 万 tokens/模型**、有效期 **3 个月**；另有实名代金券活动，活动条件独立 | 地区=中国内地；实名=云账户/活动要求；绑卡/超额=计费设置复核；训练=数据政策复核；商用=云条款；转售=未授权；池化=禁止 | B | 2026-08-26 / 高；下次 2026-09-09 | [产品概览](https://cloud.baidu.com/doc/WENXINWORKSHOP/s/Bllz001ff) [新用户免费额度](https://cloud.baidu.com/doc/qianfan/s/Imi2rpirg) [v2 OpenAI 兼容](https://cloud.baidu.com/doc/qianfan/s/Smoghsq3g)
| **腾讯混元/TokenHub** `api_key_byok` `official_openai_compatible` `native_api` | 文本、多模态、图片等；官方文档提供 OpenAI SDK 调用方式 | `one_time`：当前图片 API 文档列出两个接口各 **50 次**免费调用、有效期 **1 年**；未确认稳定的通用文本免费 token 池 | 地区=中国内地；实名=腾讯云账户；绑卡/超额=图片接口默认不自动后付费，开启后另计；训练=政策复核；商用=云条款；转售=未授权；池化=禁止 | B | 2026-08-26 / 中；下次 2026-09-09 | [混元产品/API 文档](https://cloud.tencent.com/document/product/1729) [图片免费额度](https://cloud.tencent.com/document/product/1729/105925)
| **讯飞星火大模型 API** `api_key_byok` `official_openai_compatible` `native_api` | 文本、多模态；官方 OpenAI 兼容 HTTP 文档 | `always_free`/领取额度：Spark Lite 文档标注免费使用；具体可用量需在控制台领取并读取，未写入统一数字 | 地区=中国内地；实名=开放平台要求复核；绑卡=套餐决定；训练/商用=服务协议复核；转售=未授权；池化=禁止 | B | 2026-08-26 / 中；下次 2026-09-09 | [OpenAI 兼容 HTTP 文档](https://www.xfyun.cn/doc/spark/HTTP%E8%B0%83%E7%94%A8%E6%96%87%E6%A1%A3.html) [Spark X2-Flash](https://www.xfyun.cn/doc/spark/X2-Flash.html)
| **DeepSeek 开放平台** `api_key_byok` `official_openai_compatible` `native_api` | OpenAI 兼容与部分 Anthropic 兼容；Chat/Responses 等按模型开放 | `none_confirmed`：官方定价为按 token 计费，未确认持续免费 API 额度 | 地区=中国平台；实名/绑卡=账户/充值规则；训练=隐私政策复核；商用=平台条款；转售=未授权；池化=禁止 | B（付费基线） | 2026-08-26 / 高；下次 2026-09-26 | [官方 API 文档](https://api-docs.deepseek.com/zh-cn/) [官方定价](https://api-docs.deepseek.com/zh-cn/quick_start/pricing/) [限流说明](https://api-docs.deepseek.com/zh-cn/quick_start/rate_limit/)
| **Kimi 开放平台** `api_key_byok` `official_openai_compatible` `native_api` | OpenAI 兼容文本/多模态 API | `none_confirmed`：官方价格页按 token 计费，本次未确认持续免费 API 额度 | 地区=中国平台；实名/绑卡=控制台规则；训练=数据政策复核；商用=平台条款；转售=未授权；池化=禁止 | B（付费基线） | 2026-08-26 / 高；下次 2026-09-26 | [Kimi API 概览](https://platform.kimi.com/docs/overview) [Chat 定价](https://platform.kimi.com/docs/pricing/chat)
| **火山引擎方舟** `api_key_byok` `official_openai_compatible` `native_api` | Responses API、OpenAI SDK、多模态和模型服务 | `none_confirmed`：本次未从官方文档确认可长期使用的通用免费 token 池；活动需单独登记 | 地区=中国云地域；实名/绑卡=火山引擎账户；训练/商用=云条款；转售=未授权；池化=禁止 | B | 2026-08-26 / 中；下次 2026-09-09 | [OpenAI Responses 兼容](https://www.volcengine.com/docs/82379/1795150)
| **MiniMax 开放平台** `api_key_byok` `official_openai_compatible` `native_api` `subscription_oauth_high_risk` | 文本、语音、图片、视频、音乐；OpenAI/Anthropic SDK 集成 | API 按量计费；免费用户存在速率限制但未确认持续免费 token 余额。Token Plan 属订阅计划，不能等同可转售 API 池 | 地区=中国/国际站区分；实名/绑卡=控制台规则；训练=数据政策；商用=按 API 条款；转售=未授权；池化=禁止；团队应使用官方 Team 计划/席位 | B/C | 2026-08-26 / 中；下次 2026-09-09 | [API 概览](https://platform.minimaxi.com/docs/api-reference/api-overview) [限流](https://platform.minimaxi.com/docs/guides/rate-limits) [Token Plan](https://platform.minimaxi.com/docs/guides/pricing-token-plan)

## 5. 订阅、OAuth 与账号池红线

### 5.1 Codex/ChatGPT 的正确边界

| 场景 | 可行性 | 产品处理 |
|---|---|---|
| 用户本人在自己的设备登录 ChatGPT/Codex | 可，按订阅和账号政策 | 不读取浏览器 cookie，不导出本地登录凭证，不转成 Relay key |
| 同一人多设备使用 | 官方账号政策允许合理的本人多设备使用 | 仍不得多人共用账号 |
| 小团队使用 ChatGPT | 采用 ChatGPT Business/Enterprise 官方 workspace 和成员席位 | 每人独立身份；Business 订阅不包含 API credits |
| 应用后端调用 OpenAI | 单独开通 OpenAI API，按 API 账单和限制 | 使用服务端密钥保险箱、租户隔离、预算和审计 |
| 把个人 Codex/ChatGPT 订阅包装为中转 API 给他人 | 不允许 | 系统层面禁止导入这类凭证，禁止售卖 |

官方依据：OpenAI 说明账号面向创建者本人，禁止共享登录；Business workspace 用成员席位管理团队；ChatGPT 与 API 是独立平台和账单，Business 订阅不含 API 用量。[账号共享政策](https://help.openai.com/en/articles/10471989-openai-account-sharing-policy) [Business workspace 管理](https://help.openai.com/en/articles/8542216-workspace-management-for-chatgpt-business) [Business 不含 API](https://help.openai.com/en/articles/8542115) [Codex CLI 登录说明](https://help.openai.com/en/articles/11381614-api-codex-cli-and-sign-in-with-chatgpt)

OpenAI Business Terms 还禁止共享账户凭证，以及买卖或转移 API keys；因此 Passport 只能提供合法应用层代理，不能成为凭证交易市场。[OpenAI Business Terms](https://openai.com/policies/may-2025-business-terms/)

### 5.2 全平台统一禁止项

- 批量注册免费账号、购买账号、养号、接码、代过实名或绕过 CAPTCHA。
- 导入浏览器 cookie、消费者 OAuth refresh token、本地 CLI 会话文件或账号密码作为共享上游。
- 将一个自然人的免费/订阅额度跨主体池化，或以“代充、共享车、公益池”规避供应商限制。
- 伪造地区、设备、组织身份，或通过轮换 key/账户规避速率、日限额和公平使用规则。
- 在未获书面授权前，对外承诺“无限免费”、出售免费 token，或将活动价格写成长期 SLA。

## 6. 开源聚合系统复核

| 系统 | 许可证与义务 | 协议转换 | 动态 BYOK/多租户 | 路由/账本 | 采用建议 | 官方来源 |
|---|---|---|---|---|---|---|
| **LiteLLM** | 仓库 `enterprise/` 之外为 MIT；企业目录采用单独许可，不能笼统称整个仓库全 MIT | 100+ provider；OpenAI Chat/Responses/Embedding/Images/Audio/Batch/Rerank，并支持 Anthropic `/messages` 等 | Proxy 有 virtual keys、团队/用户、预算和管理 API；可为请求选择模型/凭证 | 支持 fallback、负载均衡、重试、spend tracking；但其余额模型不足以表达本项目五种额度形态 | **采用 OSS Core 作为协议执行器**，版本固定并封装在 `relay-adapter` 后；不用其 DB 作为权威 Registry/账本；企业目录能力另行采购评估 | [LiteLLM 官方 GitHub](https://github.com/BerriAI/litellm) [许可证](https://github.com/BerriAI/litellm/blob/main/LICENSE)
| **New API** | 仓库 LICENSE 为 AGPL-3.0；官方文档另有品牌与商业授权说明，两处要求需在 fork/联网部署前由法务合并审查 | OpenAI 与 Claude 转换、OpenAI 到 Gemini；当前 README 对 Gemini 到 OpenAI 和 Responses 的部分能力仍标进行中/有限 | 用户、令牌、渠道、分组、费率、多节点，适合中文运营后台参考 | 有渠道调度、额度/计费展示和日志；无法直接表达多维免费额度、训练标记和授权边界 | **不作为 Release 0 内核**；可参考渠道管理、模型映射和中文后台交互。若 fork/部署，先做 AGPL、品牌与商业授权审查 | [New API 官方 GitHub](https://github.com/QuantumNous/new-api)
| **One API** | 仓库声明 MIT，同时 README 要求保留页脚归属链接；分发/改版前需核对两者 | 统一 OpenAI 风格接口，支持多上游渠道 | 用户、令牌、额度、渠道、OAuth 登录等；偏成熟的单体管理面 | 轮询、优先级、额度日志；对多维 quota、强一致预占结算支持不足 | **仅作历史兼容和交互参考**；不新建核心依赖。采用前复现官方 issue 中的租户/渠道安全问题并完成渗透测试 | [One API 官方 GitHub](https://github.com/songquanpeng/one-api) [官方安全 issue #2410](https://github.com/songquanpeng/one-api/issues/2410)
| **Portkey AI Gateway** | MIT | 通用 OpenAI 兼容 gateway，多供应商适配、guardrails、重试/fallback | API key/配置驱动，BYOK 适合应用层；完整企业多租户控制面需单独评估 | 擅长路由、可观测和防护；不是本项目免费额度权威账本 | **作为网关/guardrail 备选与实现参考**；若 LiteLLM 某协议路径不稳定，可按适配器接口替换，不双内核同时上线 | [Portkey Gateway 官方 GitHub](https://github.com/Portkey-AI/gateway)

### 6.1 最终技术选型

```text
Client SDK / Codex / team app
        |
        v
OpenAI-compatible Public API
        |
        v
Self-developed Auth + Policy + Quota Reservation + Audit
        |
        v
Relay Adapter Interface
        |
        +--> LiteLLM OSS core (default transport)
        +--> Native provider adapters (Gemini advanced multimodal, provider-specific APIs)
        +--> Portkey-compatible adapter (optional future replacement)
        |
        v
User-owned API keys / authorized organization keys
```

选择 LiteLLM 而不直接以 New API 为内核的原因：协议覆盖与替换性更强，且可把控制权留在自研账本；New API 的 AGPL、品牌/商业授权说明和当前部分协议转换状态会增加今晚直接 fork 的法律与技术耦合。New API 的中文运营后台、渠道配置和模型映射仍值得借鉴。

## 7. Registry 导入草案

### 7.1 生产结构建议

```json
{
  "provider_id": "cloudflare_workers_ai",
  "display_name": "Cloudflare Workers AI",
  "status": "candidate",
  "release_tier": "A_PRIVATE_BYOK",
  "source_type": "api_key_byok",
  "protocols": ["native", "openai_compatible_via_ai_gateway"],
  "endpoints": {
    "base_url": null,
    "chat_completions": "discovered_by_adapter",
    "responses": null
  },
  "capabilities": ["text", "image", "embedding", "audio"],
  "quota_policy": {
    "quota_type": "daily_refill",
    "dimensions": ["neurons"],
    "amount": 10000,
    "reset_rule": "00:00 UTC",
    "source_url": "https://developers.cloudflare.com/workers-ai/platform/pricing/",
    "verified_at": "2026-08-26",
    "valid_until": "2026-09-09",
    "is_production_fact": true
  },
  "terms": {
    "region": "verify_at_onboarding",
    "real_name_required": "unknown",
    "payment_method_required": "depends_on_plan",
    "training_policy": "verify_current_official_policy",
    "commercial_use": "subject_to_provider_terms",
    "resale_authorized": false,
    "pooling_authorized": false,
    "credential_sharing_allowed": false
  },
  "routing_guards": {
    "owner_scope_required": true,
    "free_only_blocks_paid_fallback": true,
    "hard_stop_on_expiry": true
  },
  "confidence": "high",
  "reviewed_at": "2026-08-26",
  "next_review_at": "2026-09-09"
}
```

### 7.2 未证实数字的导入方式

不得把评审、搜索摘要、控制台截图或营销文案中的数字直接写入 `amount`。未知值使用：

```json
{
  "quota_type": "rate_only",
  "dimensions": ["rpm", "rpd", "tpm", "tpd"],
  "amount": null,
  "discovery_mode": "provider_console_or_rate_limit_headers",
  "is_production_fact": false,
  "source_url": null,
  "source_required_before_enable": true,
  "verified_at": null,
  "valid_until": null
}
```

### 7.3 建议枚举

```text
provider.status:
  active | degraded | paused | ended | terms_blocked

release_tier:
  A_PRIVATE_BYOK | B_TEST_ONLY | C_PROHIBITED | TOMBSTONE

quota_type:
  one_time | daily_refill | monthly_refill | rate_only | always_free | promo | none_confirmed

terms.resale_status:
  authorized | contract_required | not_authorized | prohibited | unknown

training_policy:
  not_used | used_by_default | may_be_used | opt_out_available | unknown
```

### 7.4 同步与墓碑规则

1. 每个 provider、model、promotion 都保存 `source_url`、`reviewed_at`、`next_review_at`、`confidence` 和原始证据哈希。
2. 活动源 `promo` 的 `valid_until` 不明确时，生产默认只发放 24 小时有效的内部快照，次日重新抓取官方页并人工/自动复核。
3. 官方页面消失、模型下线或价格变为非零时，先置 `paused`，停止新预占；在途请求结算后转 `ended`，保留墓碑和历史账本。
4. 只有同时满足 `resale_status=authorized`、合同证据有效、数据处理完成、账务规则完成，才允许 `platform_pool`。
5. 额度总量不得跨 `quota_type` 和维度直接相加；Neurons、tokens、requests、credits、images、audio minutes 必须分别展示。

## 8. Release 0 适配与验收建议

### 8.1 每个适配器的最小契约

- `discoverModels()`：返回模型、能力、上下文、协议和价格/免费状态来源。
- `probeCredential()`：只验证密钥权限，不记录明文，不产生不必要费用。
- `getQuotaSnapshot()`：优先官方余额 API，其次限流响应头，再次用户确认的控制台快照；注明证据级别。
- `estimateCost()`：按输入、输出、缓存、图片、音频等独立维度估算；未知时拒绝 `free_only` 自动路由。
- `reserve()` / `settle()` / `release()`：请求前预占，流式结束结算，异常释放；通过幂等键防双扣。
- `invoke()`：支持超时、取消、流式、工具调用和供应商错误归一化；保留原始 request ID。
- `termsGuard()`：地区、训练、商用、所有权、活动有效期和转售授权任一不满足即拒绝。

### 8.2 关键验收用例

| ID | 验收条件 |
|---|---|
| CE-001 | `free_only=true` 且 OpenRouter BYOK 失败时，不得回退到 OpenRouter 共享付费端点 |
| CE-002 | 阿里云百炼未确认“额度用完即停”时，不得标记为零风险免费路由 |
| CE-003 | B.AI 官方活动价格从 0 变更后，24 小时内自动暂停，并且不再接收新预占 |
| CE-004 | Cerebras 试用必须显示支付方式、5 美元和 30 天到期，不得标成永久免费 |
| CE-005 | Gemini 免费层请求必须显示“内容可能用于改进产品”，可被隐私策略硬过滤 |
| CE-006 | Cloudflare Neurons 不得与 tokens 直接相加为“总 token 容量” |
| CE-007 | GitHub Models Registry 状态为 `ended/TOMBSTONE`，任何路由都不可选中 |
| CE-008 | Cohere Trial 与 NVIDIA 原型端点不可通过 `commercial_production=true` 过滤器 |
| CE-009 | ChatGPT/Codex/消费者 OAuth 凭证导入被 API 和 UI 双重拒绝，并记录无敏感值审计事件 |
| CE-010 | 两个租户绑定同一 key 时默认拒绝；经同组织授权的共享也必须使用独立团队策略和审计 |
| CE-011 | 未获书面转售授权的 provider 不可开启 `platform_pool` 或生成可售卖套餐 |
| CE-012 | 所有展示数字均可回溯到官方 URL、复核日期和原始证据；过期数字不参与确定性容量汇总 |
| CE-013 | OpenAI Chat Completions 与 Responses 的流式、工具调用、usage 和错误映射通过契约测试 |
| CE-014 | Native Gemini 多模态能力不能因 OpenAI 兼容层不支持而被错误宣传为已完整转换 |
| CE-015 | 预占后上游超时/取消会释放余额；收到 usage 时准确结算；重试不重复扣账 |

## 9. 未确认项与复核队列

以下事项没有足够官方证据，不应成为上线承诺：

| 未确认项 | 当前处理 | 负责人建议 | 最迟复核 |
|---|---|---|---|
| 各供应商是否允许平台代客户托管 key、向第三方转售推理能力 | 全部 `not_authorized`，公共池关闭 | 法务/商务向供应商取得书面许可 | 商业池开发前 |
| Groq、智谱、SiliconFlow、讯飞的账户级实时免费限流数字 | 通过控制台和响应头探测，不硬编码 | Adapter Agent | 2026-09-09 |
| B.AI 0 Credits 活动结束时间及商用范围 | 仅 24 小时活动快照 | Registry Agent + 法务 | 每日 |
| 腾讯混元通用文本免费额度、火山方舟当前活动 | `none_confirmed`/测试档 | Research Agent | 2026-09-09 |
| 各免费层训练、日志保留、跨境传输和 ZDR 的完整矩阵 | 未知即不能处理敏感数据 | Security/Compliance Agent | 上线前 |
| Vercel 月度赠送与团队账户关系、地区差异 | 测试账户核验，禁止对外承诺 | Adapter Agent | 2026-09-09 |
| One API issue #2410 是否影响拟采用版本/部署方式 | 不采用为内核；独立复现 | Security Agent | 任何试部署前 |
| OpenAI/Anthropic 等付费 API 是否存在个别账户促销 credit | 不作为 Registry 公共事实 | Billing Agent | 账户绑定时 |

## 10. 给主 Agent 的落地顺序

1. 先落 Registry 与条款闸门，再写 provider adapter；没有条款字段的 adapter 不允许合并。
2. 第一天完成 Groq、Gemini、Cloudflare、OpenRouter 的契约适配和免费回退阻断。
3. 第二批完成阿里云百炼、智谱、SiliconFlow、B.AI，并实现活动墓碑、实名提示和“用完即停”证明。
4. LiteLLM 固定版本并置于内部适配层后；为 Chat Completions、Responses、Embeddings、Images/Audio 分别写 golden contract tests。
5. 上线只开放私有 BYOK 和组织内授权团队；“出售平台池额度”功能保持 feature flag 永久关闭，直到逐家取得合同。
6. UI 不展示跨单位“总免费 token”；只展示已证实、未过期、同一维度的余额，并明确“估算/活动/限流”标签。

## 11. 来源与置信度说明

- `高`：官方定价/限流/条款或官方开发者文档直接支持核心结论。
- `中`：官方文档支持技术能力，但免费数字、账户条件或商用边界仍需控制台/合同复核。
- 本文没有把第三方博客、搜索摘要、社交媒体或非官方榜单作为事实来源。
- 所有 URL 均在对应结论附近列出；动态供应商统一在 2026-09-09 前复核，B.AI 活动每日复核，稳定付费基线最迟 2026-09-26 复核。
