---
stepsCompleted: [step-01-validate-prerequisites, step-02-design-epics, step-03-create-stories, step-04-final-validation]
inputDocuments: [prd.md, architecture.md]
---

# Pet Store Application - Epic Breakdown

## Overview

This document provides the complete epic and story breakdown for Pet Store Application, decomposing the requirements from the PRD and Architecture note into implementable stories. No UX design contract exists yet for this project.

## Requirements Inventory

### Functional Requirements

FR-1: A shopper can browse Products by Category and search by keyword.
FR-2: A shopper can view a Product's detail page and select among its Variants (species/size/weight) before adding to cart.
FR-3: A shopper can add, update the quantity of, and remove lines in their Cart before checkout.
FR-4: A shopper can complete an Order by providing shipping details and payment, as a guest or an authenticated Account holder.
FR-5: A shopper can register an Account and sign in on a later visit.
FR-6: A signed-in shopper can view a list of their past Orders with status and contents.

### NonFunctional Requirements

NFR-1: No explicit NFRs were set in the PRD (hobby/learning-scope project). Baseline web-app practices are assumed rather than requested: hashed password storage, HTTPS, basic input validation on all forms.

### Additional Requirements

- **Starter template: resolved — E11 full-stack foundation.** The project's Foundry knowledge choice was switched back to "e11" (`e11_platform = true`), so Epic 1 Story 1 scaffolds the app via `e11-scaffold` (V2 platform app) rather than a hand-rolled or this-repo's-own-conventions build.
- **Payment integration required** for FR-4 — a sandbox/test-mode payment provider is assumed sufficient for this learning-scope project; no specific provider has been chosen.
- **Data model** (from Architecture): `Product`, `Category`, `Variant`, `Cart`, `Order`, `Account` — see architecture.md §2 for fields.

### UX Design Requirements

None — no UX design contract exists for this project yet.

### FR Coverage Map

FR-1: Epic 1 - Browse/search the catalog
FR-2: Epic 1 - Product detail + variant selection
FR-3: Epic 2 - Cart management
FR-4: Epic 2 (guest path) - Checkout + payment; extended in Epic 3 (authenticated path)
FR-5: Epic 3 - Register/sign in
FR-6: Epic 3 - Order history

## Epic List

### Epic 1: Product Catalog & Discovery
Shoppers can browse by category, search, and view a product's detail page with its species/size/weight variants.
**FRs covered:** FR-1, FR-2

### Epic 2: Cart & Guest Checkout
Shoppers can build a cart and complete a purchase as a guest — a complete, purchasable store with no account required.
**FRs covered:** FR-3, FR-4 (guest path)

### Epic 3: Accounts & Order History
Shoppers can register, sign in, check out faster as an authenticated account (extends FR-4), and view past orders.
**FRs covered:** FR-5, FR-6, extends FR-4 (authenticated path)

## Epic 1: Product Catalog & Discovery

Shoppers can browse by category, search, and view a product's detail page with its species/size/weight variants.

### Story 1.1: Scaffold the pet store app

As a developer,
I want the pet store app scaffolded on the E11 platform foundation,
So that subsequent stories have a working backend and frontend skeleton to build on.

**Depends on:** none

**Acceptance Criteria:**

**Given** no pet store codebase exists yet
**When** the project is scaffolded as a new E11 V2 platform app via `e11-scaffold`
**Then** a backend service and a frontend app both exist and run locally
**And** a basic end-to-end check (e.g. a health page the frontend can reach on the backend) confirms the scaffold is wired together

### Story 1.2: Browse and search the catalog

As a shopper,
I want to browse products by category and search by keyword,
So that I can find pet supplies I'm interested in.

**Depends on:** 1.1

**Acceptance Criteria:**

**Given** the catalog contains products across multiple categories
**When** a shopper opens the catalog page
**Then** products are listed grouped by category

**Given** a shopper enters a keyword
**When** they submit a search
**Then** only products whose name or description matches the keyword are shown

**Given** a shopper applies a category or species filter
**When** the filter is selected
**Then** only matching products are shown

### Story 1.3: View product detail and select a variant

As a shopper,
I want to view a product's detail page and select a specific variant,
So that I can choose the right species/size/weight option before buying.

**Depends on:** 1.2

**Acceptance Criteria:**

**Given** a product has multiple variants (species/size/weight)
**When** a shopper opens its detail page
**Then** all available variants are listed with their distinct prices

**Given** a variant is out of stock
**When** it's displayed on the detail page
**Then** it is shown as unavailable and cannot be selected

**Given** a shopper has not selected a variant
**When** they view the "Add to Cart" control
**Then** it is disabled until a variant is selected

## Epic 2: Cart & Guest Checkout

Shoppers can build a cart and complete a purchase as a guest — a complete, purchasable store with no account required.

### Story 2.1: Manage the cart

As a shopper,
I want to add, update the quantity of, and remove variants in my cart,
So that I can control what I'm about to buy.

**Depends on:** none

**Acceptance Criteria:**

**Given** a shopper adds a variant that's already in the cart
**When** they click "Add to Cart" again
**Then** its quantity increases rather than creating a duplicate line

**Given** a cart line exists
**When** the shopper changes its quantity
**Then** the cart total updates to reflect the new quantity

**Given** a cart line exists
**When** the shopper removes it
**Then** it no longer appears in the cart and the total updates accordingly

### Story 2.2: Guest checkout with payment

As a shopper,
I want to complete a purchase as a guest,
So that I can buy pet supplies without creating an account.

**Depends on:** 2.1

**Acceptance Criteria:**

**Given** a non-empty cart
**When** a shopper provides a shipping address and valid payment details and submits checkout
**Then** an order is created and the cart is emptied

**Given** a non-empty cart
**When** payment fails
**Then** the cart remains intact and an error is shown

**Given** an order was successfully placed
**When** checkout completes
**Then** the shopper sees an order confirmation

## Epic 3: Accounts & Order History

Shoppers can register, sign in, check out faster as an authenticated account, and view past orders.

### Story 3.1: Register and sign in

As a shopper,
I want to register an account and sign in on a later visit,
So that I don't have to re-enter my details every time I shop.

**Depends on:** none

**Acceptance Criteria:**

**Given** a new shopper
**When** they register with a unique email and password
**Then** an account is created and they are signed in

**Given** an existing account
**When** they sign in with correct credentials
**Then** they are authenticated and returned to the store signed in

**Given** a shopper tries to register with an email already in use
**When** they submit
**Then** registration fails with a clear error

### Story 3.2: Checkout as a signed-in account

As a signed-in shopper,
I want checkout to use my saved account details,
So that I can complete a purchase faster than as a guest.

**Depends on:** 3.1

**Acceptance Criteria:**

**Given** a signed-in shopper with saved shipping/payment details
**When** they reach checkout
**Then** those details are pre-filled

**Given** a signed-in shopper completes checkout
**When** the order is placed
**Then** the order is associated with their account

### Story 3.3: View order history

As a signed-in shopper,
I want to see a list of my past orders,
So that I can check what I've bought and when.

**Depends on:** 3.2

**Acceptance Criteria:**

**Given** a signed-in shopper has placed one or more orders
**When** they view order history
**Then** orders are listed newest-first with date, items, and total

**Given** a shopper selects an order
**When** they view its detail
**Then** the variants and quantities purchased are shown

**Given** a signed-in shopper has placed no orders
**When** they view order history
**Then** an empty state is shown
