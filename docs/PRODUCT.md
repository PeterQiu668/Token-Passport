# Free Token Passport

## Product Promise

把分散、易变、计量单位互不相同的免费额度，变成可预算、可解释、绝不误扣费的
统一资源池。用户只管理一个 Passport 账号，通过一个兼容入口使用本人合规持有的
供应商凭证；系统记录额度证据、路由理由和零费用合同。

## Product Boundary

- Passport opens official provider registration/console pages; it does not
  automate third-party account creation or capture provider passwords.
- Every upstream request uses only the authenticated user's own eligible
  credential. Quota is never pooled or shared.
- The first release is a private personal or small-team deployment. Every team
  member uses a member-owned credential or an explicitly authorized
  organization/API credential; consumer subscription accounts are never pooled.
- Public resale needs a separate upstream-authorization, wallet/payment and
  regulatory review.

## Core Outcomes

1. Connect and verify a provider in minutes.
2. Call `free-quick`, `free-mid`, `free-brain`, or `smart-auto` through one
   relay endpoint.
3. Inspect an understandable request receipt: route, reason, usage, fallback,
   and charge status.
4. Keep paid fallback disabled by default and impossible without budget policy.
