# Protocol between a nest and the main server

Version 1, stage 1 (attachment mirrors). The main server's side is
[`apps/server/src/nests.ts`](https://github.com/Skerpsh/Ostrich_Messenger/blob/main/apps/server/src/nests.ts)
in Ostrich_Messenger; this repository's side is [`internal/`](../internal). Both are tested against the
same vectors (`shared/test-vectors/nests.json` there, a copy in
[`internal/protocol/testdata`](../internal/protocol/testdata) here).

The main server takes nests only when its operator turns it on (`NESTS=on`). Otherwise every route below
answers 404.

## Keys

- **The nest's key.** Each nest makes an Ed25519 key the first time it starts (`data/nest.key`) and is
  known by it. It signs every request it makes, so the main server's database holds nothing that lets
  anyone act as a nest.
- **The main server's link key.** The Ed25519 key that signs download links, published at
  `GET /api/blobs/key` as `{"alg":"Ed25519","key":"<base64>"}`. Nests check links with it and cannot make
  links of their own.

## Signed requests

Every request of a nest to the main server carries

```
Authorization: Nest <nest id>.<unix time>.<base64url(signature)>
```

where the signature is Ed25519, with the nest's key, over

```
"ostrich/v1 nest request" 0x00 METHOD 0x00 path-with-query 0x00 unix-time 0x00 hex(sha256(body))
```

The id is `new` when registering. The main server refuses a time more than two minutes from its own.

## Requests of the nest

### `POST /api/nests/register`

```json
{"public_key": "<base64, 32 bytes>", "url": "https://nest.example.org", "capacity_bytes": 50000000000, "version": "0.1.0"}
```

Signed with the key being registered. `url` is an origin: `https`, no path or query. If the main server
takes only invited nests, the request needs `X-Nest-Join: <invitation>`. Answer `201`:
`{"nest_id": "<uuid>", "protocol": 1}`. Registering again with the same key keeps the id; the nest
registers each time it starts.

### `POST /api/nests/heartbeat`

Every `interval_s` seconds (60), and right after a batch of fetches:

```json
{
  "capacity_bytes": 50000000000, "used_bytes": 1234567,
  "served_bytes": 98765, "served_count": 12,
  "inventory": ["<sha256>", "..."],
  "stored": ["<sha256>"], "failed": ["<sha256>"], "dropped": ["<sha256>"],
  "stopping": false
}
```

- `served_*`, `stored`, `failed` and `dropped` count what happened since the last heartbeat that was
  answered; a nest keeps them until one is.
- `inventory` (only in the first heartbeat after the nest starts) lists every file it holds. It replaces
  what the main server knows; a file it lists but was never given is in the answer's `drop`.
- `stopping: true` when the nest shuts down: it is taken out of the lists given to apps at once.

Answer:

```json
{
  "state": "active",
  "interval_s": 60,
  "fetch": [{"sha256": "<hex>", "size": 123456, "url": "/api/blobs/<id>?e=...&s=..."}],
  "drop": ["<sha256>"]
}
```

- `state`: `checking`, `active`, `unreachable` or `paused`. While it is not `active` and at least every
  30 minutes after, the main server checks that the nest answers at its address (below) before
  answering. Only an `active` nest gets work and is offered to apps.
- `fetch`: files to copy, through a link to the main server that works for five minutes (the same kind
  of link an app gets, so a nest gets nothing an app could not). The nest checks the size and the SHA-256
  before keeping a file. A file that cannot be fetched goes in `failed`; it is given again later or to
  another nest. Files not reported stored within 15 minutes are given again.
- `drop`: copies to delete: the file was deleted on the main server (its message was deleted, or it
  expired), or the nest was never given it.

A `401` means the main server no longer knows the nest (it left or was removed): it registers again.

### `POST /api/nests/leave`

The nest leaves for good (`ostrich-nest leave`): the main server forgets it and what it held. The nest
then deletes its files.

## What the main server asks of the nest

### `GET /nest/v1/check?c=<32 hex digits>`

The reachability check. The nest answers `{"nest_id": "...", "protocol": 1, "signature": "<base64url>"}`,
an Ed25519 signature with its key over `"ostrich/v1 nest check" 0x00 <challenge>`. So an address cannot
be claimed for someone else's nest. The main server follows no redirect, waits five seconds at most, and
connects only to public addresses.

## What apps ask of the nest

### `GET /b/<sha256>?e=<expires>&s=<signature>`

A file, with a link the main server gave the app next to its own (`mirrors` in the answer to
`GET /api/attachments/:id/link`). The signature is Ed25519, with the main server's link key, over

```
"ostrich/v1 nest link" 0x00 hex(sha256) 0x00 expires
```

The nest serves the file only if the signature is good, `expires` has not passed and is at most ten
minutes away. The answer carries `Content-Length`, `X-Content-SHA256`, `Cache-Control: private, no-store`
and `Access-Control-Allow-Origin: *`. A link names a file and a time, not a user, and not a nest: any nest
holding the file can serve it.

The app checks the SHA-256 against the one in the end-to-end encrypted message, and on a wrong file, an
error or a timeout tries the next nest and then the main server. It reports the failure to the main
server (`POST /api/nests/<nest id>/report`, `{"sha256": "...", "reason": "timeout" | "error" | "hash"}`),
which counts it; stage 2 turns these counts into scores.

## What stage 1 leaves for later

- **Proofs of storage.** A nest that says it stores a file and does not only costs the apps a moment
  before they move on; stage 2 asks for hashes of random ranges.
- **Popularity.** Nests are given the newest files first (they are downloaded most), not the ones that
  are actually downloaded most.
- **The web app.** Its Content-Security-Policy lets it talk only to the main server, so it does not use
  nests yet; the iOS and Android apps and the terminal client do.
