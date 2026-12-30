<div align="center">

# 🪺 Ostrich Nest

**Volunteer nodes that carry part of the [Ostrich](https://github.com/Skerpsh/Ostrich_Messenger) network's load.**
Run a nest on your PC, homelab or VPS, and it serves encrypted files and relays calls for everyone.
It never sees a message, and you can turn it off at any moment.

![Status: planned](https://img.shields.io/badge/status-planned-lightgrey)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
![Go](https://img.shields.io/badge/Go-00ADD8?logo=go&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-2496ED?logo=docker&logoColor=white)

[**The plan**](docs/roadmap.md) ·
[How it works](docs/design.md) ·
[What a nest can see](#security-and-privacy) ·
[Ostrich Messenger](https://github.com/Skerpsh/Ostrich_Messenger)

</div>

---

> **Status: planned.** Nothing here runs yet. This repository holds the design and the staged plan;
> the code comes stage by stage, starting with the work in the main server that nests need.

## Contents

- [Why](#why)
- [What a nest does](#what-a-nest-does)
- [What stays on the main server](#what-stays-on-the-main-server)
- [How it works](#how-it-works)
- [Security and privacy](#security-and-privacy)
- [Running a nest](#running-a-nest)
- [Roadmap](#roadmap)
- [Contributing](#contributing)
- [Security](#security)
- [License](#license)

## Why

Ostrich runs on one server today. Messages are small: one server handles them for a long time. What
grows fast is the bytes around them: encrypted photos, files and voice messages, and call audio and
video relayed when two devices cannot reach each other directly. That is where nearly all of the
storage and traffic goes, and it is also the part that needs no trust: it is already encrypted on the
sender's device.

Ostrich Nest lets anyone lend some disk and bandwidth to the network, the way people run Tor relays or
seed torrents. It is **one shared network**: there is no "your server" and "my server", every user is
still on Ostrich, and every nest helps all of them.

## What a nest does

- 📦 **Mirrors encrypted attachments.** A nest keeps copies of files that are already end-to-end
  encrypted and serves them to the apps. Each file is addressed by its hash, so the app checks every
  byte it gets and a nest cannot swap a file.
- 📞 **Relays calls** (later stage). A nest can act as a TURN relay for calls whose audio and video are
  already encrypted between the two devices.
- 🔌 **Comes and goes freely.** Start it and it joins; stop it and the network moves on. Every file is
  kept in more than one place, so a nest that disappears loses nothing.
- 🪶 **Holds no accounts and no database.** Only encrypted files on disk and a small local index.

## What stays on the main server

Some parts must stay where they can be trusted, and nests never get them:

| Part | Why it stays central |
|---|---|
| The database: accounts, usernames, chats, group members, messages | It holds metadata (who talks to whom) and, for each account, the password hash next to the encrypted private key. A copy would let anyone try to guess OstrichIDs offline. |
| Login, sessions, WebSockets, message delivery and order | One place has to decide what happened and in which order; small messages cost little to deliver. |
| Push notifications | They go through Expo with the project's own access token. |
| The web app's files | A nest serving JavaScript could steal keys. The web app is only ever served by the main server. |
| The directory of nests | The main server decides which nests hold which files and checks that they do. |

## How it works

```mermaid
flowchart TB
    subgraph Apps
        M["iOS / Android"]
        D["Desktop app"]
        W["Web app"]
        C["Terminal client"]
    end
    subgraph Main["Main server"]
        API["Backend<br/>accounts, messages, directory of nests"]
        PG[(PostgreSQL)]
        OBJ[("Object storage<br/>encrypted files")]
    end
    subgraph Nests["Volunteer nests"]
        N1["Nest"]
        N2["Nest"]
        N3["Nest"]
    end
    M & D & W & C -->|"messages, login, keys"| API
    API --> PG
    API --> OBJ
    N1 & N2 & N3 -->|"register, heartbeat,<br/>fetch assigned files"| API
    M & D & W & C -.->|"download a file,<br/>check its hash"| N1 & N2 & N3
    M & D & W & C -.->|"fallback"| OBJ
```

1. A nest makes its own Ed25519 key, registers with the main server and says how much disk and
   bandwidth it offers.
2. The main server checks that the nest can be reached from outside, then assigns it files. The nest
   fetches them (they are already encrypted) and keeps them.
3. When an app needs a file, the server gives it a short list of nests holding it and a signed,
   short-lived link. The app downloads from the nearest one, checks the hash and, on any problem, tries
   the next nest or the main server.
4. The main server keeps asking nests for proof that they still hold what they claim (the hash of a
   random part of a file). A nest that lies or keeps vanishing is dropped.

More detail in [docs/design.md](docs/design.md).

## Security and privacy

A nest is **not trusted**. Here is what one run by an attacker could and could not do:

| | |
|---|---|
| ❌ Read a file or a message | Files are encrypted on the sender's device; a nest never gets keys or messages. |
| ❌ Change a file | The app checks the hash of every file it downloads. |
| ⚠️ Delete a file or refuse to serve it | Every file has other copies; the app moves on, and the nest is dropped. |
| ⚠️ See who downloads | A nest sees the IP address of each device that downloads from it, when, and the file's size. Devices fetching the same file are likely in the same chat. |
| ⚠️ See who calls whom (call relays) | A relaying nest sees the IP addresses of both devices and how long the call lasts. |

So the apps will have a setting **"Use only the main server"** for anyone who does not want their IP
address seen by volunteers, and the app will say plainly what changes when it is off.

Running a nest has its own risks: its address becomes public to the apps (and so to anyone who wants to
flood it), and it stores files whose content its owner cannot know. Each operator decides whether that
is acceptable where they live.

## Running a nest

Not available yet. The plan is:

- a single binary for Linux, macOS and Windows, and a Docker image, for PCs, homelabs and VPSs;
- later, a switch in the Ostrich desktop app;
- a nest needs to be reachable from the internet over HTTPS. Behind a home router it tries UPnP; behind
  carrier-grade NAT or on mobile internet it cannot be a nest, and it says so instead of failing quietly.

## Roadmap

In short (the full plan with goals and what is done when is in [docs/roadmap.md](docs/roadmap.md)):

0. **Groundwork in the main server**: encrypted files move to object storage, are addressed by hash, and
   are downloaded through signed short-lived links
1. **Attachment mirrors**: the first nest, a binary and a Docker image that serve copies of files; the
   originals stay on the main server, so nothing is lost if every nest goes away
2. **Replicas and proofs of storage**: each file on at least three nests, checked regularly, so the main
   server can move older files to cold storage
3. **Call relays**: nests act as TURN relays for calls
4. **A switch in the desktop app**, with UPnP and a clear "reachable / not reachable" status

## Contributing

Ideas and reviews of the design are the most useful thing right now: open an
[issue](https://github.com/Skerpsh/Ostrich_Nest/issues/new/choose). See [CONTRIBUTING.md](CONTRIBUTING.md).

## Security

Please **do not** open public issues for vulnerabilities, including weaknesses in the design. Report them
privately as described in [SECURITY.md](SECURITY.md) or by email to
[security@ostrich-messenger.com](mailto:security@ostrich-messenger.com).

## License

[MIT](LICENSE)
