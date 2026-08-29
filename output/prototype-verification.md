# Prototype Verification Evidence

- Verified: 2026-08-26
- URL: `http://127.0.0.1:8765/src/prototype.html`
- HTTP response: `200`

## Static Checks

- Inline JavaScript passed `node --check -`.
- Main views found: 5.
- Navigation targets found: 5.
- Provider connection modal found: yes.
- Request receipt drawer found: yes.
- Free-only toggle found: yes.

## Browser Checks

- Desktop viewport: 1440 x 1000.
- Desktop document width/client width: 1440 / 1440 (no horizontal overflow).
- Mobile viewport: 390 x 844 (browser content width 375).
- Mobile document width/client width: 375 / 375 (no horizontal overflow).
- Active view count: exactly 1.
- Console warnings/errors: none.

## Interaction Checks

- Clicking `模拟一次智能调用` navigated to `调用回执` and opened the
  `req_8F3A` receipt drawer.
- Clicking `供应商` opened the provider page.
- Clicking `连接新供应商` opened the connection wizard.

## Artifacts

- `previews/prototype-desktop.png`
- `previews/prototype-mobile.png`

This evidence validates the interactive prototype only. It does not validate
real provider connectivity, credential encryption, quota accuracy, New API
integration, or production routing.

## V2 Review Optimization: 2026-08-26

Accepted review coverage: REV-001～003, REV-010～012, REV-020～022,
REV-030～038, REV-060～063 and REV-070～079, with deferrals recorded in
`docs/REVIEW_RESOLUTION_2026-08.md`.

### Static Evidence

- Provider cards: 15.
- Stable alias options: 11 (`smart-auto`, three text tiers, seven multimodal).
- Duplicate HTML IDs: 0.
- Inline JavaScript: `node --check -` passed.
- Legacy contradictory values (`8.64M`, old 0 Credits copy, old quota schema,
  AC-021/022 as P1): no matches outside the advisory review.

### Browser Evidence

- Desktop: 1440 / 1440 document/client width; no horizontal overflow.
- Mobile: 375 / 375 document/client width; no horizontal overflow.
- Mobile provider metadata display: `flex`; quota display: `flex` (REV-077).
- Console warnings/errors: none.
- Screenshots: `previews/prototype-desktop-v2.png`,
  `previews/prototype-mobile-v2.png`.

### Interaction Evidence

- One-time relay key modal opened and displayed the irreversible visibility
  warning (REV-079).
- Provider search for `智谱` reduced 15 records to one; capability filters are
  present (REV-073).
- Simulated request exposed step 1 and step 2 intermediate states, then opened
  a receipt (REV-078).
- Receipt contains 429 fallback chain, rate-limit evidence, cache field and
  counterfactual paid-cost estimate (REV-075/038).
- Exhausted-state selector hid the normal ledger and showed the protected empty
  state (REV-076).
