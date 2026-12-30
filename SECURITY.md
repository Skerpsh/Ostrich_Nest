# Security policy

Ostrich Nest serves files of an end-to-end encrypted messenger from machines nobody vouches for, so its
design has to hold even when a nest is run by an attacker. Reports about it matter to us more than any
other kind.

## Reporting a vulnerability

**Do not open a public issue.** Report it privately through GitHub:
**Security** tab → **Report a vulnerability**
([direct link](https://github.com/Skerpsh/Ostrich_Nest/security/advisories/new)),
or by email to **[security@ostrich-messenger.com](mailto:security@ostrich-messenger.com)**.

Please include:

- what an attacker can do and what they need for it (running a nest, many nests, a member of the chat,
  network access, ...);
- steps to reproduce or a proof of concept, or, while there is no code yet, the part of the design it
  breaks;
- the affected part: the nest, the main server's directory of nests, or the apps.

You should get an answer within a few days. Once a fix is released, we are happy to credit you in the
release notes if you want.

## Scope

Especially interesting:

- anything that lets a nest read or change a file, or make an app accept a file that is not the one sent;
- anything that lets a nest learn more than [the design says](docs/design.md#what-a-malicious-nest-can-do),
  such as who a user is or what a file is;
- ways to make files disappear for good, or to keep a lying nest in the network;
- ways for strangers to use nests as free file hosting;
- anything that endangers the people who run nests.

Weaknesses of Ostrich itself go to
[Ostrich_Messenger's security policy](https://github.com/Skerpsh/Ostrich_Messenger/blob/main/SECURITY.md).

## Known limits

- A nest sees the IP address of each device that downloads from it, when, and the file's size, and
  devices fetching the same file are likely in the same chat. A relaying nest sees both addresses of a
  call. The apps' "Use only the main server" setting avoids nests entirely.
- A nest can refuse to serve files; other copies and the main server's copy cover for it.

## Status

The project is at the design stage; there is no code to attack yet.
