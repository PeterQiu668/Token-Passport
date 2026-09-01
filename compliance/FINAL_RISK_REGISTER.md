# 最终风险登记册

> 状态：阶段 8 初始登记。机器可读实时结果见 `output/go-live/stage-8/final-risk-register.json`。

| ID | 严重度 | 风险 | Owner | 关闭门禁 |
|---|---|---|---|---|
| R8-001 | High | SBOM 仍存在 unknown/NOASSERTION/NONE | Compliance | AC093 unknown=0 |
| R8-002 | High | Copyleft、镜像和 NOTICE 分发义务未签字 | Legal | AC093 人工结论 |
| R8-003 | High | Provider registry 无效或条款字段/证据哈希不完整 | Provider Governance | AC094 完整性报告 |
| R8-004 | High | 真实 Provider pooling/resale 未获书面授权 | Legal | AC094 授权证据 |
| R8-005 | High | 导出、删除、保留尚未在测试租户演练 | Privacy | AC095 演练报告 |
| R8-006 | High | 生产 5%-25%-100% Canary 与真实回滚未执行 | Release Manager | AC096 演练报告 |
| R8-007 | High | 前序阶段仍存在未关闭 P0 | Lead | AC097 最终签字 |

所有 High 风险关闭前只能保持本地或受邀 BYOK 试运行，不得宣称公网 SaaS 生产就绪。
