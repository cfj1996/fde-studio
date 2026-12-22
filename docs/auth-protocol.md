# FDE Studio Standard Authorization Protocol Specification

Version: `1.0.0`  
Status: Production Standard (Phase 1)  
Audience: Business system teams (Java/Spring, Go, Python, Node.js) integrating AI-channel authorization.

---

## 1. Purpose & Architectural Boundary

FDE Studio defines a language-agnostic **Standard Authorization Protocol** for all AI-initiated requests to business systems. Business systems implement a lightweight HTTP interceptor/filter against this specification — the FDE Studio repository does **not** ship language-specific SDKs or Java Starters.

Core principles:

1. **AI Channel Trusts Platform Authorization Only**: Requests carrying an FDE Studio platform JWT are verified exclusively against this protocol. Once all 6 verification steps pass, the business system **allows the request directly** without re-running legacy RBAC/role checks.
2. **Channel Isolation**: The authorization filter MUST activate **only** for requests carrying a platform JWT (identified by `Authorization: Bearer <jwt>` whose issuer `iss` matches the configured FDE Auth Center issuer, or an explicit AI-channel header/route). Existing human session cookies, legacy tokens, and legacy RBAC MUST remain completely untouched.
3. **Default Deny**:
   - Any business endpoint **not** bound to a declared `module_id` MUST reject platform JWTs (`403 Forbidden`).
   - Any JWT missing a required claim (`iss`, `sub`, `aud`, `act.client_id`, `site`, `data_scope.site_ids`, `scope`, `pe`, `exp`, `jti`) MUST be rejected (`401 Unauthorized`).
   - Unknown or expired keys, unrecognized `aud`, or malformed `scope` tokens MUST be rejected.
4. **Separation of `stage` and `approve`**:
   - Agent hosts can **only** hold `read` and `stage` scopes.
   - The `approve` scope is **NEVER** issued to agent hosts. It is issued exclusively to human approval sessions and executed via the Approval Center.

---

## 2. JWT Token Format & Claims

### 2.1 Agent Access Token (RFC 8693 Token Exchange)

Issued by Auth Center (`POST /api/v1/tokens/exchange`) to an Agent Host acting on behalf of a user.

- **Algorithm**: `RS256` (asymmetric RSA-SHA256)
- **Header**: `{ "alg": "RS256", "typ": "JWT", "kid": "<key-id>" }`
- **TTL**: Short-lived, **5–10 minutes** (`300`–`600` seconds)

Example payload:

```json
{
  "iss": "https://auth.company.internal",
  "sub": "u_manager",
  "aud": "mall",
  "act": {
    "client_id": "codex"
  },
  "site": "site_001",
  "data_scope": {
    "site_ids": ["site_001", "site_002"]
  },
  "scope": "mod:mall.orders.detail:read mod:mall.orders.refund-options:read mod:mall.orders.refund:stage",
  "pe": 1,
  "exp": 1766400300,
  "jti": "9b1deb4d-3b7d-4bad-9bdd-2b0d7b3dcb6d"
}
```

#### Required Claims

| Claim | Type | Requirement | Description |
| :--- | :--- | :--- | :--- |
| `iss` | `string` (URL) | Required | Auth Center issuer URL (e.g. `https://auth.company.internal`). |
| `sub` | `string` | Required | End-user identifier (e.g. `u_manager`). |
| `aud` | `string` (`^[a-z0-9-]+$`) | Required | Target business system ID (e.g. `mall`). A token is valid for **exactly one** system. |
| `act` | `{ client_id: string }` | Required | Delegated actor (Agent Host client ID, e.g. `codex`, `sese-bot`). |
| `site` | `string` | Required | Active site/store ID for this request. MUST be a member of `data_scope.site_ids`. |
| `data_scope` | `{ site_ids: string[] }` | Required | Non-empty list of site IDs the user is authorized to access in this system. |
| `scope` | `string` | Required | Space-delimited list of `mod:<module_id>:<action>` tokens. Every `<module_id>` MUST start with `<aud>.`. MUST NOT contain `approve`. |
| `pe` | `integer >= 0` | Required | User's Policy Epoch at token issuance time. Used for immediate revocation. |
| `exp` | `integer` (Unix seconds) | Required | Expiration timestamp (5–10 minutes after issuance). |
| `jti` | `string` | Required | Unique JWT ID for audit correlation and replay tracing. |

### 2.2 Permission Actions

| Action | Meaning | Who Can Hold It | Used On |
| :--- | :--- | :--- | :--- |
| `read` | Invoke read-only module endpoints | Agent Access Token | Direct read requests to business system |
| `stage` | Stage a mutation change plan | Agent Access Token | Approval Center stage endpoint |
| `approve` | Confirm & execute a staged mutation | **Human Approval Session Token only** (NEVER issued to agents) | Approval Center confirmation & business write execution |

### 2.3 Human Approval Session Token

Issued by Auth Center (`POST /api/v1/tokens/approval-session`) only to authenticated human approval UI sessions. Carries `token_use: "approval_session"` and `scope: "mod:<module_id>:approve"`. Agent hosts MUST NOT be able to obtain or forge this token; business write endpoints executing via Approval Center verify the Approval Center's authorized write context and `mod:<module_id>:approve` scope.

---

## 3. JWKS Endpoint & Key Rotation

Auth Center exposes its public signing keys at:

```http
GET /.well-known/jwks.json
```

Response (`200 OK`, `application/json`):

```json
{
  "keys": [
    {
      "kty": "RSA",
      "kid": "fde-auth-key-1",
      "use": "sig",
      "alg": "RS256",
      "n": "...",
      "e": "AQAB"
    }
  ]
}
```

Business system caching rules:
- Cache the JWKS response in memory with a TTL of 5–15 minutes.
- On encountering an unknown `kid` in a JWT header, refresh JWKS (rate-limited, e.g. at most once per 30 seconds) before rejecting.
- Reject any token whose `alg` is not `RS256` (never accept `alg: none` or symmetric `HS256`).

---

## 4. Mandatory 6-Step Verification Order

Every business system gateway/filter MUST validate incoming platform JWTs in the **exact order** below. Stop immediately and return the corresponding error on the first failure.

```mermaid
flowchart LR
    S1["1. Signature & Claims<br/>(JWKS, RS256, iss, exp)"] --> S2["2. Audience<br/>(aud == this_system)"]
    S2 --> S3["3. Scope<br/>(mod:module_id:action)"]
    S3 --> S4["4. Site & Data Scope<br/>(req.site == jwt.site ∈ site_ids)"]
    S4 --> S5["5. Policy Epoch<br/>(jwt.pe >= current_pe)"]
    S5 --> S6["6. Kill-Switch<br/>(system / module / site)"]
    S6 --> OK["Allow<br/>(Bypass legacy RBAC)"]
```

| Step | Check | Failure HTTP Status | Error Code |
| :--- | :--- | :--- | :--- |
| **1. Signature & Claims** | Verify RS256 signature via JWKS (`kid`), verify `iss` matches Auth Center, verify `exp > now`, verify all required claims are present and well-formed. | `401 Unauthorized` | `invalid_token` |
| **2. Audience (`aud`)** | Verify `claims.aud === THIS_SYSTEM_ID` (e.g. `"mall"`). | `403 Forbidden` | `invalid_audience` |
| **3. Scope & Route Binding** | Resolve endpoint's bound `(module_id, required_action)`. If endpoint has no binding, **deny** (default-deny). Verify `claims.scope` contains `mod:<module_id>:<required_action>`. For agent tokens, reject any `approve` scope. | `403 Forbidden` | `insufficient_scope` |
| **4. Site & Data Scope** | Extract target `site_id` from request (header/path/query/body, as bound by the module contract). Verify `request.site_id === claims.site` AND `claims.site` is in `claims.data_scope.site_ids`. | `403 Forbidden` | `site_scope_violation` |
| **5. Policy Epoch (`pe`)** | Look up user's current policy epoch `current_pe(claims.sub)`. Verify `claims.pe >= current_pe`. If `claims.pe < current_pe`, the user's tokens have been revoked. | `401 Unauthorized` | `token_revoked` |
| **6. Kill-Switch** | Check active kill-switch rules for: (a) `scope_type="system", target_id=aud`, (b) `scope_type="module", target_id=module_id`, (c) `scope_type="site", target_id=site`. If any matching rule has `mode="disabled"`, deny all actions. If any matching rule has `mode="readonly"` and `required_action !== "read"`, deny. | `503 Service Unavailable` | `kill_switch_active` |
| **Allow** | Populate request context (`sub`, `act.client_id`, `site`, `jti`) for audit/PII redaction and proceed directly to the business handler, skipping legacy RBAC. | — | — |

### Standard Error Response Body

```json
{
  "error": "site_scope_violation",
  "message": "Requested site site_002 does not match token site site_001",
  "step": 4,
  "jti": "9b1deb4d-3b7d-4bad-9bdd-2b0d7b3dcb6d"
}
```

---

## 5. Real-Time Sync for `pe` and Kill-Switches

Target propagation SLA: **<= 3 seconds** across all business systems and the Approval Center, without redeploying module packs.

### 5.1 Primary Channel: Redis (Recommended for Production)

| Data | Redis Key / Channel | Value Format |
| :--- | :--- | :--- |
| User Policy Epoch | `fde:auth:pe:<userId>` | Integer string (e.g. `"42"`). Missing key defaults to `0`. |
| Active Kill-Switches | `fde:auth:kill_switches` (Hash: `rule_id -> JSON`) | JSON matching `KillSwitchRule`: `{ rule_id, scope_type, target_id, mode, reason, created_by, created_at }` |
| Push Invalidations | Pub/Sub `fde:auth:events` | `{ "type": "pe_updated" \| "kill_switch_changed", "target_id": "...", "timestamp": "..." }` |

Business systems maintain a lightweight local in-memory cache of active kill-switches and recent `pe` values, updated immediately on Pub/Sub messages and refreshed periodically (e.g. every 5 seconds).

### 5.2 Fallback / Polling Channel: Auth Center HTTP API

For systems without direct Redis access (or on cache miss / startup):

- **Policy Epoch**: `GET /api/v1/users/:userId/policy-epoch` -> `{ "userId": "u_manager", "pe": 2 }`
- **Kill-Switches**: `GET /api/v1/kill-switches` -> `{ "kill_switches": [ ... ] }`

### 5.3 Failure & Degradation Policy

- **Fail-closed for writes**: If neither Redis nor Auth Center HTTP is reachable for `pe` / kill-switch checks, write/mutation requests MUST fail closed (`503 Service Unavailable`).
- **Bounded fallback for reads**: Short JWT TTL (5–10 minutes) bounds maximum exposure during transient control-plane partitions.

---

## 6. Reference Integration Checklist (Java / Spring Example)

1. Register a `OncePerRequestFilter` **before** Spring Security's legacy session/RBAC filter.
2. Inspect `Authorization: Bearer <token>`. If absent or `iss` does not match `fde.auth.issuer`, pass through to the legacy filter chain unchanged (**channel isolation**).
3. Maintain a route-to-module registry mapping `(HTTP method, path pattern)` -> `(module_id, required_action, site_extractor)`. Unmapped routes return `403` (**default deny**).
4. Execute Steps 1–6 strictly in order using Nimbus JOSE+JWT (or equivalent) against `GET /.well-known/jwks.json`.
5. On pass, attach an `FdePrincipal(sub, clientId, site, jti)` to `SecurityContext` and bypass legacy `@PreAuthorize` checks for this request.
6. Log `jti`, `sub`, `act.client_id`, `site`, `module_id`, and `required_action` in structured access logs.
