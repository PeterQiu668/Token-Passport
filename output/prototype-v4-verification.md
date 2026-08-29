# Token Passport V4 Prototype Verification

Verified at: 2026-08-26 (Asia/Shanghai)

## Artifact

- URL: `http://127.0.0.1:8765/src/prototype-v4.html`
- Source: `src/prototype-v4.html`
- Desktop evidence: `previews/prototype-desktop-v4.png`
- Mobile evidence: `previews/prototype-mobile-v4.png`

## Static Checks

- Embedded JavaScript passed `node --check`.
- 79 element IDs; 0 duplicates.
- 14 views; 14 unique navigation targets.
- Balanced tags: section 14/14, div 1026/1026, button 138/138,
  table 8/8, tr 53/53, td 292/292, span 471/471.
- Stale contradictory strings were absent, including `8.64M`, unsupported
  savings claims, confirmed authorization claims, subscription pools and
  successful top-up claims.

## Browser Checks

- Opened over local HTTP; no page warning or error logs.
- Clicked all 14 views and confirmed each active heading.
- Gateway mapping check: Anthropic Messages to OpenAI Compatible returned a
  strict compatibility result that still requires model capability proof.
- API test console: simulated Anthropic request completed, produced staged
  stream events and returned a zero-cost mock result.
- Operations console: benchmark demonstration reached `原型演示完成`.
- Security console: design check reached `设计覆盖 · 待自动测试`.
- Role switch: both administrator navigation containers were hidden for a
  regular member and restored for the platform administrator.
- Relay-key modal: one-time display notice, Tier 0 default and disabled R0
  platform-pool option are visible.

## Responsive Checks

- 1440 x 900 desktop screenshot reviewed visually.
- 1024 x 768: all 14 views had no document-level horizontal overflow.
- 390 x 844: all 14 views had no document-level horizontal overflow; provider
  metadata and quota elements remained visible.
- Wide tables use contained horizontal scrolling on mobile instead of growing
  the page width.

## Scope Note

This is a high-fidelity interactive prototype. It does not store credentials,
call providers, charge a wallet, execute load tests or prove production
security. Those claims remain gated by the Release 0 automated acceptance
matrix.
