# ShegerPay SDK Changelog

All SDKs follow semantic versioning. Breaking changes increment the major version.

## [2.4.0] — 2026-12-31

Every SDK is 2.4.0. The WooCommerce plugin is 1.0.1. Every SDK now has the same core, its own tests and its own readme, and installs from its GitHub repo with the line the readme gives.

### Read this before you upgrade

- **An HTTP error is now an error.** Before, several SDKs gave back a normal "not valid" result (or an empty list) when the API answered 402, 403, 404, 409, 413, 422, 429 or 5xx. Now they raise or throw their error type, which carries the HTTP number, the error code and the message. A refused receipt is still a normal result with `valid: false`. This changes JavaScript/TypeScript, Python, PHP, Ruby, C#, Dart, Java, Kotlin and Android; Go did this already, except for calls that return nothing.
- **A payment link never ends unless you set the hours.** TypeScript, Python and PHP sent 24 hours when you left it out; the docs always said "leave it out and the link never ends". Pass 24 to keep the old behaviour.
- **TypeScript `verifyPaymentLink`** needs a third argument, `{ provider, amount }`. The two-argument call never worked.
- **The request timeout is 60 seconds** in every SDK, unless you set another.
- **Python and Android**: the link options `enable_cbe`, `enable_telebirr` and `enable_crypto` (`enableCbe` and so on) are still accepted but do nothing: the API has no such fields, and never had. Choose the accounts with `selected_account_ids`. In Python, `list_transactions(status, provider)` now really filters, so it can give fewer rows.
- **Kotlin**: values in the maps an answer gives are now real values. Before, a text came with quote marks inside it and a number came as text. Code that casts a number with `as String` must change. An app that has a `when` over every `PaymentProvider` without an `else` must add the new banks, and Kotlin apps must be compiled again for 2.4.0.

### Security

- **Webhook check, every SDK**: `verifyWebhookSignature` / `verify_webhook_signature` accepts the `X-ShegerPay-Signature-V2` header. It covers the time, so an old message sent again is refused after 5 minutes. The older `X-ShegerPay-Signature` still works, without that protection. Every SDK compares in constant time, and a missing or broken signature answers false instead of crashing.
- **Return-address check**: an empty secret is refused. Before, PHP, Go and Swift accepted a signature made with an empty secret, which anybody can make.
- **Go, C#, Java, Kotlin and Android** no longer follow a redirect, which could carry your key to another address.
- **Swift on Linux**: the signature checks really check. Before, they always answered false there.
- **WooCommerce plugin 1.0.1**: only `valid: true` pays an order (a status word alone no longer does); an uploaded receipt is checked before it leaves the shop (a real upload, at most 12 MB, really a picture or a PDF); the plugin is offered only in a shop that sells in birr, because it compares the order total with the birr on the receipt.

### Added, in every SDK

- `verify` takes the payer's phone (`phone_number`, for CBE Birr), the payer-name check (`expected_sender_name`) and `lookup_only`. `quickVerify` and `verifyImage` take the payer-name check too.
- `getVerificationJob`: see how a waiting check from `quickVerify` ended.
- `getProviders`: the list of banks.
- Payment links: make, list (also the put-away ones), read one, ask for the status of a link or of one order, delete.
- Webhooks: add, list, delete, send a test message, get a new secret.
- The result of a check gives the reference id, the payer-name match, the reason, the error code, `wrong_account`, the waiting job's id and the whole raw answer.
- One error type per SDK with the HTTP number, the error code, the message and, for 429, how long to wait.
- Tests that run with the language's own tools against a pretend server. `sdk/verify.sh` runs them all.
- A readme with samples that were run or compiled.

### Added, per language

- **TypeScript**: `verifyImage` takes a file path or bytes; `rotateWebhookSecret`; link options `linkType`, `selectedAccountIds`, `requirePayerPhone`/`Email`/`Telegram`; types for `nodenext` projects.
- **Python**: `verify_image` takes a `Path` too; `test_webhook(..., event_type)`; `list_payment_links(include_archived)`; `Provider` has every bank; errors carry `error_code`, `retry_after` and `raw`.
- **PHP**: `verifyImage` takes bytes as well as a path; exceptions have `getStatusCode()`, `getErrorCode()`, `getResponse()`, `getRetryAfter()`.
- **Go**: `QuickVerifyWithOptions`, `VerifyImageWithOptions`, `VerifyImageFile`, `CreatePaymentLinkWithOptions`, `ListPaymentLinksWithArchived`; types `APIError`, `Webhook`, `VerificationJob`.
- **Ruby**: `verify_redirect_signature`; `quick_verify` takes named options; works on Ruby 2.6 and newer.
- **C#**: `VerifyImageFileAsync`, a `VerificationJob` class, constructors with a timeout.
- **Swift**: `verify` and `quickVerify` also take the bank as text (for `cbebirr`, `ebirr_kaafi`, `ebirr_coop`); works on Linux.
- **Dart**: the source moved to `lib/shegerpay.dart`, where Dart expects it; `httpClient` can be passed in; `deletePromoCode`.
- **Java, Kotlin, Android**: install with JitPack from the GitHub tag. Each has a build file that JitPack can build (`pom.xml`, or the Gradle wrapper).
- **Java**: request objects `VerifyRequest`, `QuickVerifyRequest`, `VerifyImageRequest`, `PaymentLinkRequest`, and the short call `verify(id, amount, provider)`.
- **Kotlin**: `verifyAsync` can name the bank; more options on `verifyAsync` and `verifyImageAsync`.
- **Android**: `ShegerPay.withoutKey()` for the three calls the API allows with no key (the bank list, reading a link, a link's status), so an app never has to carry a secret key; the banks `CBEBIRR`, `EBIRR_KAAFI`, `EBIRR_COOP`; `deletePaymentLink`.

### Fixed

- **Order status**: asking for one order on a link now goes to `/payment-links/{code}/orders/{order_id}/status`. The link's own status address ignores an order id, so the old call kept answering `active` for a link that is used many times.
- **Payment links could not be made** in Go, C#, Swift, Java, Kotlin and Android (the address lacked the last slash, and Go, C# and Java sent a form instead of JSON). Python and PHP sent empty fields the API refuses.
- **Webhook add and list** in TypeScript, Python and PHP called an address that only works through a redirect.
- **`VerifyRedirectSignature`** in Go and C# used an old list of values and refused every genuine return address.
- **C#** did not compile at all for netstandard2.0. It builds now with no warnings. Amounts no longer follow the computer's country (1500,5 instead of 1500.5).
- **TypeScript**: `transactionId`, `referenceId`, `link.url`, `link.shortCode` were always empty; the server's own error code was replaced by a made-up one; the timeout stopped counting once the headers came; signature checks crashed on Node 18.
- **Ruby**: the webhook check crashed on Ruby 2.6; `create_payment_link` dropped `currency`, `redirect_url`, `webhook_url` and `link_type`.
- **Python**: link options such as `link_type`, `selected_account_ids` and `require_payer_phone` were dropped without a word; `Provider.CBE` given as an argument was sent as the text "Provider.CBE"; a 401 always said "Invalid API key" and now gives the server's own message.
- **Dart**: `verify` and `quickVerify` sent form data instead of JSON; `listPromoCodes` always crashed; there was no timeout at all.
- **Swift**: `generateCryptoIntent` and `verifyCrypto` could never read the answer.
- **Android**: the library did not compile at all, and its JSON writer could not have worked for any POST. `verifyImage` ran on the caller's thread and now runs in the background. A lost connection in the Java-style calls crashed the app and now goes to `onError`.
- **Kotlin**: any field the SDK did not know made reading the answer crash, so real answers failed. `transactionId` was never filled.
- **Python, PHP, Ruby, TypeScript**: `getHistory` / `history` ignored the limit.
- **PHP, Dart**: changing a promo code could turn a fixed discount into a percent one.
- **WooCommerce plugin**: a receipt link with `%2F` in it lost that part; an error whose detail was not text crashed the checkout; the list offered a bank we do not support there.

### Changed

- Versions and User-Agent strings: `ShegerPay-<Language>/2.4.0` everywhere.
- Readmes give install lines that work today. Where there is no registry account yet (PyPI, Packagist, RubyGems, pub.dev, NuGet), that is the GitHub line.
- Swift and Dart no longer send a made-up `merchant_name`.

### Known limits

- Swift: the 401 and 429 error cases carry no error code. Changing them would break existing code, so it waits for the next major version.
- WooCommerce plugin: uploading a receipt file does not work in the standard WooCommerce checkout, which sends the form without files. Ask for the receipt number or link. The plugin needs the classic checkout, not the block checkout.

## [2.3.1] — 2026-12-24

Released as TypeScript 2.3.1 and Python 2.3.1; PHP, Ruby and the legacy JavaScript SDK as 2.2.2.

### Deprecated
- PayPal is not available: the API answers 404 on every `/api/v1/paypal/*` call. The PayPal methods in the TypeScript, JavaScript, Python and PHP SDKs are marked deprecated and kept, so existing code still loads. Nothing was removed.
- The wallet-balance and payout helpers that call the same API (`getWalletBalance` / `get_wallet_balance`, `requestPayout` / `request_payout`, `listPayouts` / `list_payouts` in JavaScript, Python, PHP; `get_wallet_balance` in Ruby) are marked deprecated for the same reason.

### Changed
- Readmes no longer list PayPal.

## [2.3.0] — 2026-08-29

### Added
- **Sender-name check** (TypeScript, Python): pass `expectedSenderName` / `expected_sender_name` on `verify()`, `quickVerify()` / `quick_verify()`, and `verifyImage()` / `verify_image()` to reject a payment whose receipt sender name does not match. First name alone is enough ("Abebe" matches "Abebe Kebede"); case, word order, and small typos are tolerated. A mismatch fails with `provider_status: "sender_name_mismatch"` **without consuming the transaction ID**; a receipt with no readable sender name still verifies with `sender_name_match: null`. Omit the field and nothing changes.
- Result objects expose the outcome: `sender_name_match` (TS `VerificationResult`, Python `VerificationResult.sender_name_match`).
- Other SDKs (Go, PHP, Ruby, Java, Kotlin, C#, Swift, Dart): pass `expected_sender_name` through each client's request body — the API accepts it on any verify endpoint; dedicated typed parameters will follow.

## [2.2.1] — 2026-08-21

Full cross-SDK repair pass, verified per-SDK against the live backend contract.

### Fixed — correctness
- **Wrong endpoints** in JS, Python, PHP: refunds now post to `/api/v1/refunds/request` with the backend's `RefundRequest` shape (`amount` maps to `partial_amount` — previously a partial refund silently refunded the full amount); 2FA setup uses `/two-factor/enable`; login validation uses `/two-factor/validate`; all passkey routes corrected to `/register/options`, `/register/verify`, `/authenticate/options`, `/authenticate/verify`, `/list`.
- **Redirect-signature verifiers** in PHP, Swift, iOS, and Dart rewritten to the backend contract (`status|short_code|transaction_id|amount_paid|currency`, HMAC-SHA256 hex, amount verbatim) — the pre-audit payload they shipped could never validate a genuine redirect.
- **Constant-time signature comparison** everywhere (JS/TS manual XOR, PHP `hash_equals`, Ruby `OpenSSL.secure_compare`, Java `MessageDigest.isEqual`).
- PHP: removed a full stale duplicate of both classes that made any `require` fatal; Ruby: removed the Rack dependency and the timing-unsafe `==` fallback.
- Go/Java/Kotlin/C#: `listPaymentLinks` now reads the backend's `links` key (was `items`/bare-array — always returned empty).
- Java: replaced the naive JSON parser (broke on any nested response) with a correct recursive-descent parser; safe `amount` number handling.
- Kotlin: fixed the `verifyImageAsync` String/ByteArray type mismatch (did not compile).
- Dart: PATCH/DELETE no longer silently sent as GET; redirect verifier fixed.
- Python: `None` signatures return `False` instead of raising.

### Fixed — packaging & installability
- **TypeScript is the canonical `@shegerpay/sdk` npm package**: real dual ESM/CJS build with an `exports` map, WebCrypto-only signature helpers (Node ≥ 18), verified by installing the packed tarball in both module systems. The legacy `sdk/javascript` package is marked `private` to prevent the name collision.
- Python: wheel no longer builds empty (flat-module hatchling config); readme path fixed so the build runs at all.
- New manifests: PHP `composer.json` (php ≥ 7.4, `str_starts_with` 8.0-ism removed), Ruby `shegerpay.gemspec`, Dart `pubspec.yaml`, Go `go.mod`, C# `.csproj` (netstandard2.0).
- iOS SwiftPM package builds and its 8 new XCTests pass (the declared `Tests` target previously didn't exist); Android Gradle no longer references missing proguard files.
- Deleted orphan `*_update` patch fragments (JS/PHP/Ruby/Go), including a leftover `KyneSDK` class from the project's previous branding.
- WooCommerce: test mode targets the real API host (test behavior is keyed off `sk_test_` keys; the advertised sandbox host never existed).

### Changed
- All SDK versions and User-Agent strings aligned to 2.2.1 (Go was 1.0.0, Android 2.0.0, several UAs said 1.0).
- TypeScript: `amount` now optional in `verify()` for lookup-only checks (matching Python and the backend); added `getProviders()` and `getHistory()`.
- Examples corrected to call methods that actually exist with real signatures.

### Corrections to the 2.2.0 notes below
The 2.2.0 entry overstated: `verifyImage` accepts multipart bytes (not base64/URL) in most SDKs; `getProviders()` and optional `amount` existed only in Python; versions were not aligned. As of 2.2.1 those claims are true (except `getProviders()`, still absent in Go/Java/Kotlin/C#/legacy-swift).

---

## [2.2.0] — 2026-05-12

### Added
- `verifyImage()` — verify payment from receipt screenshot (base64 or URL) across all SDKs
- `getProviders()` — list supported payment providers and their status
- Payment links API (`createPaymentLink`, `listPaymentLinks`, `deletePaymentLink`) now in all SDKs
- Webhook helpers (`createWebhook`, `listWebhooks`, `deleteWebhook`, `testWebhook`) in Python + PHP
- `verifyWebhookSignature()` static method for HMAC verification in all SDKs
- **WordPress/WooCommerce plugin** — `sdk/wordpress/shegerpay-woocommerce/`

### Changed
- `amount` is now optional in `verify()` and `quickVerify()` across all SDKs — useful for lookup-only checks
- Consistent versioning across all SDKs (all now at 2.2.0)
- PHP SDK: amount no longer throws ValidationException when omitted

### Fixed
- `proxy/verify.php`: secret key now loaded from `SHEGERPAY_PROXY_KEY` env var instead of hardcoded

---

## [2.1.0] — 2026-04-01

### Added
- Crypto payment support (USDT TRC-20, BEP-20)
- PayPal subscription and wallet APIs (Python, PHP, TypeScript)
- Multi-currency wallet
- Refunds and disputes API

---

## [2.0.0] — 2026-01-15

### Added
- Payment links API
- Webhook management
- OCR/image verification (Python, TypeScript)
- Android and iOS native SDKs

---

## [1.0.0] — 2025-10-01

### Added
- Initial release: verify, quickVerify, history
- Ethiopian bank support: CBE, Telebirr, BOA, Awash
