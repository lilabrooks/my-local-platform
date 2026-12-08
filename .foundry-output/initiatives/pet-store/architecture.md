---
title: Pet Store Application — Architecture Note
status: draft
created: 2026-12-01
updated: 2026-12-01
---

# Architecture Note: Pet Store Application

*Lean note to unblock epic/story generation for a hobby/learning-scope project. Nothing here was discussed in depth with the user — treat every decision below as an `[ASSUMPTION]` to confirm or override, not a committed design.*

## 1. Shape

A standard three-tier web application:

- **Frontend** — a web client for browsing the catalog, managing the cart, and checking out. [ASSUMPTION: web-only, matching the PRD's unconfirmed assumption.]
- **Backend API** — serves the product catalog, cart, checkout/payment, and account/order-history endpoints described in the PRD's FR-1 through FR-6.
- **Database** — stores Products, Variants, Categories, Carts, Orders, and Accounts.

**Resolved:** builds on the E11 full-stack foundation. The project's Foundry knowledge choice was switched from "own" back to "e11" (`e11_platform = true`), restoring the `e11-bootstrapper`/`e11-scaffold` scaffolding skills and SDK catalog. Epic 1 Story 1 scaffolds the app via `e11-scaffold` (V2 platform app) rather than hand-rolling a backend/frontend from scratch or following this repo's own Go services directly.

## 2. Data Model (from PRD Glossary)

- `Product` — id, name, description, category_id.
- `Category` — id, name.
- `Variant` — id, product_id, species/size/weight attributes, price, stock quantity.
- `Cart` — id, (nullable) account_id for guest carts, line items (variant_id, quantity).
- `Order` — id, (nullable) account_id, shipping address, payment result, line items (variant_id, quantity, price at purchase), status, created_at.
- `Account` — id, email (unique), password credential.

## 3. Integrations

- **Payment processing** — an external payment provider is required for FR-4 (checkout and payment). [ASSUMPTION: no specific provider chosen yet — a sandbox/test-mode provider is appropriate for a learning project.]
- No other external integrations are in scope (no shipping-carrier API, no email/notification provider) per the PRD's Non-Goals.

## 4. Non-Functional Notes

- No specific performance, security, or compliance requirements were set — the PRD's stakes are hobby/learning. Standard web-app baseline practices (hashed passwords, HTTPS, basic input validation) apply by default, not because they were explicitly requested.

## 5. Open Questions

1. Which payment provider (even a sandbox one) should the checkout integrate with?
