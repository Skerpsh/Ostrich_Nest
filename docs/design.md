# How Ostrich Nest works

This is the design as planned. It will change as the stages in [roadmap.md](roadmap.md) are built.

## Words used here

- **Main server**: the Ostrich backend that runs today (accounts, messages, WebSockets, push).
- **Nest**: a volunteer node running Ostrich Nest.
- **Blob**: one encrypted file of a message (a photo, a file, a voice message), exactly as the sender's
  device encrypted it.

## What moves to nests and what does not

| Work | Today | With nests |
|---|---|---|
| Storing encrypted files | the main server's disk | object storage, with copies on nests |
| Serving encrypted files | the main server | nests first, the main server as fallback |
| Relaying calls (TURN) | coturn next to the main server | nests too (stage 3) |
| Database, accounts, keys directory, group members | main server | main server |
| Message delivery, WebSockets | main server | main server |
| Push notifications | main server through Expo | main server |
| The web app's files | main server | main server only |

Files are where the bytes are. A message is a few hundred bytes of ciphertext; one photo is as much as
thousands of messages, and in a group it is downloaded by every member.

## Why the database never goes to nests

It is tempting to spread the database too. It stays central because:

- **It holds what nests must never have**: who talks to whom, who is in which group, and for each account
  the password hash next to the encrypted private key. With a copy, anyone could try to guess OstrichIDs
  offline, at their own pace.
- **Writes need one place that decides.** Message order, group changes and sessions on untrusted nodes
  that come and go would need a consensus protocol, for little gain: the database is not where the load
  is.

The database grows by scaling it the usual way, on machines the project trusts: a larger machine, read
replicas, partitions of the messages table by month, and continuous WAL archiving for backups.

## Blobs

- A blob is addressed by the SHA-256 of its ciphertext. The hash travels inside the end-to-end encrypted
  message, next to the file's key, so the app knows what it must get before it asks anyone.
- The main server records which nests hold which blob. It never needs the file's key.
- A download link is signed by the main server and expires within minutes. A nest serves a blob only
  with a valid link, so it cannot be used as a free file host by strangers, and the link carries no user
  id.

## Joining, staying and leaving

1. **Register.** The nest makes an Ed25519 key, registers with the main server and says how much disk and
   bandwidth it offers. The main server answers with a nest id.
2. **Reachability check.** The main server connects back to the nest's public address over HTTPS. Until it
   succeeds, the nest gets no work.
3. **Heartbeat.** The nest reports every minute that it is alive and how much space is left. A nest
   silent for longer than a few minutes is taken out of the lists given to apps.
4. **Work.** The main server assigns blobs; the nest fetches them from the main server (or object
   storage) with a signed link, checks their hash and stores them under it.
5. **Proofs of storage.** At random times the main server asks for the hash of a random range of a blob it
   assigned. A wrong or missing answer lowers the nest's score; a low score removes it.
6. **Leaving.** A graceful stop tells the main server, which assigns the nest's blobs elsewhere. A sudden
   stop is treated the same once the heartbeat is missed. Either way, users notice nothing: other copies
   exist.

## Downloads

1. The app asks the main server for a blob and gets up to three nests holding it, each with a signed link,
   plus a link to the main server's copy.
2. It downloads from the first nest that answers quickly, checks the SHA-256 and decrypts.
3. On a timeout, an error or a wrong hash it tries the next one, and reports the failure so the nest's
   score drops.
4. With "Use only the main server" on, it skips nests altogether.

## Copies and how long files live

- **Stage 1:** the original always stays on the main server (its disk, or object storage once that is
  on). Nests only take download traffic. If every nest vanished, nothing would be lost.
- **Stage 2:** each blob is kept on at least three nests that pass their proofs. Files older than a set
  age can then move to cheaper cold storage, and old blobs can expire after a retention period that the
  project announces in advance.

## Reaching a nest

- **TLS.** Browsers do not accept self-signed certificates, so a nest needs a real one. Options, in order
  of preference: the nest's own domain with a certificate from Let's Encrypt; a name under a domain of
  the project, with the certificate issued for the nest; or a tunnel the operator already uses.
- **NAT.** A VPS works as it is. At home the nest tries UPnP/NAT-PMP to open a port. Behind carrier-grade
  NAT or on mobile internet that does not work, and the nest reports "not reachable" instead of joining.

## What a malicious nest can do

| Attack | Result | What limits it |
|---|---|---|
| Read files | impossible | end-to-end encryption |
| Change a file | detected | hash check in the app |
| Serve nothing or very slowly | users wait for the next copy | short timeouts, scores, proofs of storage |
| Pretend to store files | detected | proofs of storage |
| Log IP addresses and times of downloads | possible | "Use only the main server"; short-lived links carry no user id |
| Link devices that fetch the same blob | possible | same setting; a later stage may route downloads through a second nest |
| Log both IP addresses of a relayed call | possible (stage 3) | the same setting for calls; direct calls never touch a nest |
| Flood the main server with fake nests | limited | reachability check, rate limits per address, a score that starts low |

## Rough sizes (estimates, not measurements)

Assumptions: half of all users are active on a day; an active user sends about 50 messages and 3 MB of
attachments a day; each attachment is downloaded 2 to 3 times; about 30% of users are online at once.

| Users | Message text in the database | Attachments | Outgoing traffic | Open WebSockets |
|---|---|---|---|---|
| 1,000 | ~15 GB a year | ~0.5 TB a year | ~0.15 TB a month | ~300 |
| 10,000 | ~140 GB a year | ~5 TB a year | ~1.5 TB a month | ~3,000 |
| 100,000 | ~1.4 TB a year | ~55 TB a year | ~15 TB a month and more | ~30,000 |

What this means:

- Attachments are well over 90% of the bytes, and that is the part nests can carry.
- The database is not a problem for a long time, if old messages are partitioned and archived.
- Nests cannot hold everything alone: three copies of 55 TB a year is 165 TB of volunteers' disks, and
  volunteers come and go. So object storage stays the safe base, and nests carry recent files, which are
  the ones downloaded most.
