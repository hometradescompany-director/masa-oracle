# Atlas adapter contract v0.2

The v0.2 integration contract exposes Masa's existing worker system through one authenticated endpoint. It does not add a second worker registry or persist request payloads.

## Configure the API

Set a high-entropy API key before starting an API-enabled node:

```dotenv
API_KEY=<random-secret-at-least-32-characters>
API_ALLOWED_ORIGINS=http://localhost:3000
API_TOKEN_TTL=15m
API_MAX_REQUEST_BYTES=1048576
```

`API_ALLOWED_ORIGINS` is optional and comma-separated. Leaving it empty disables cross-origin browser requests. Use `*` only when intentionally exposing the API to any browser origin.

## Exchange the API key

Send the long-lived API key only to the token endpoint:

```bash
curl --request POST http://127.0.0.1:8080/auth \
  --header 'X-API-Key: <api-key>'
```

The response contains a short-lived `accessToken`. Send it as a bearer token on protected routes.

## Submit work

```bash
curl --request POST http://127.0.0.1:8080/api/v1/work \
  --header 'Authorization: Bearer <accessToken>' \
  --header 'Content-Type: application/json' \
  --data '{
    "workType": "web",
    "data": {
      "url": "https://example.com",
      "depth": 1
    }
  }'
```

The v0.2 contract accepts `web`, `twitter`, `twitter-followers`, and `twitter-profile`. A successful response includes:

```json
{
  "version": "0.2",
  "requestId": "c1b527d9-3460-41fd-92af-8f43349a420b",
  "workType": "web",
  "data": {},
  "workerPeerId": "16Uiu2..."
}
```

`requestId` correlates the request with Masa's existing work lifecycle events. Raw request data is not copied into the event payload.

Web requests accept only `http` and `https` URLs, reject embedded credentials, and reject hostnames that fail to resolve or resolve to any private, loopback, link-local, CGNAT, or otherwise non-public address, and cap depth at 3. Twitter result counts are capped at 100.

## Security behavior

- Protected routes reject missing, malformed, expired, incorrectly signed, or wrong-node bearer tokens.
- Tokens use HS256, include issuer, audience, subject, issued-at, not-before, and expiry claims, and expire after `API_TOKEN_TTL`.
- Request bodies are capped by `API_MAX_REQUEST_BYTES`, with a hard maximum of 10 MiB.
- Staked nodes do not bypass API authentication.
- `/health`, `/status`, `/swagger`, and `POST /auth` remain public; `/auth` requires the configured `X-API-Key`.
- Keep the default loopback listener or terminate TLS in front of the node before sending `X-API-Key` over a network.
- `POST /auth` is limited to 10 requests per minute and `POST /api/v1/work` to 60 per minute per client IP (TCP peer address; forwarded headers are not trusted). Excess requests receive `429` with `Retry-After`.
- All responses carry `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `Cache-Control: no-store`.
- Request contexts, including DNS resolution, are bounded by a 2-minute request timeout.
- Resolution is validated at request time only. Worker egress must still pin the validated address to prevent DNS rebinding between this check and the fetch.

## Changes from v0.1

- Contract `version` is `0.2`.
- Web URL validation now resolves hostnames and fails closed.
- Added per-client rate limiting, security headers, and request timeout.
