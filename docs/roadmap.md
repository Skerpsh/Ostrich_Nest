# Roadmap

Each stage is useful on its own and can be shipped and stopped at.

| Stage | State |
|---|---|
| 0. Groundwork in the main server | built, in review in Ostrich_Messenger |
| 1. Attachment mirrors | built and tested locally; not on the public network yet |
| 2 to 4 | planned |

## Stage 0: groundwork in the main server

Work in [Ostrich_Messenger](https://github.com/Skerpsh/Ostrich_Messenger), before any nest exists.

- Encrypted files move from the server's disk to S3-compatible object storage (the disk is the first
  thing that runs out as Ostrich grows, with or without nests).
- Each file is addressed by the SHA-256 of its ciphertext, and the hash is sent inside the end-to-end
  encrypted message, in the app and in the CLI, with shared test vectors.
- Downloads go through signed links that expire within minutes and carry no user id.
- An optional retention period for old files, announced to users before it applies.

**Done when** new files are stored and served this way, older ones are migrated, and the apps check the
hash of every file they download.

## Stage 1: attachment mirrors

The first nest. It takes download traffic off the main server and holds nothing that is not also kept
centrally.

- `ostrich-nest`: one Go binary (Linux, macOS, Windows) and a Docker image. Settings: public address,
  disk and bandwidth limits.
- Register, reachability check, heartbeat, a local index of blobs (SQLite) and blobs on disk.
- The main server: a directory of nests, assignment of new and often downloaded blobs, signed links
  for nests.
- The apps and the CLI: download from a nest, check the hash, fall back to the next nest or to the main
  server; the setting "Use only the main server".
- A status page for the operator: stored, served, last check.

Built so far: the nest in this repository (with a status page, Let's Encrypt and a Dockerfile, but no
published binaries or image yet), the directory of nests and signed links in the main server, and nest
downloads with fallback and the setting in the iOS and Android apps and the terminal client. Files go
to nests newest first rather than by how often they are downloaded, and the web app does not use nests
yet (its Content-Security-Policy allows only the main server). The protocol is in
[protocol.md](protocol.md).

**Done when** a nest on a VPS serves real downloads, the apps fall back without the user noticing when it
is stopped, and the share of download traffic served by nests is visible in monitoring.

## Stage 2: replicas and proofs of storage

Nests start to carry storage too, not only traffic.

- Each blob is kept on at least three nests, spread across different networks.
- Random proofs of storage, a score for each nest, removal of nests that fail.
- A graceful leave that hands blobs over before the nest stops.
- Older files move to cold storage once their copies on nests are proven.

**Done when** stopping any nest, or a third of them at once, loses no file, and cold storage holds most
older files.

## Stage 3: call relays

- A TURN relay inside the nest, with credentials the main server issues for each nest.
- The main server offers the apps nearby relaying nests next to its own coturn.
- The setting "Use only the main server" covers calls too; direct calls never touch a nest.

**Done when** relayed calls go through nests in tests from several networks, and the main server's relay
traffic drops.

## Stage 4: a switch in the desktop app

- The nest runs inside the Ostrich desktop app, turned on and off with one switch.
- UPnP/NAT-PMP to open a port at home, and a clear status: reachable, not reachable and why.
- Limits that suit a home connection (upload speed, hours, disk).

**Done when** a person can become a nest from the desktop app without reading any documentation, or is
told clearly why their connection cannot host one.

## Not planned

- **Copying the database to nests.** See [design.md](design.md#why-the-database-never-goes-to-nests).
- **Serving the web app from nests.** A nest serving JavaScript could steal keys.
- **Separate servers or federation.** Ostrich Nest is one network that shares the load, not a way to run
  an Ostrich of your own.
