# Contributing to Ostrich Nest

Thanks for your interest! Ostrich Nest is at the design stage, so the most useful help right now is
reading [the design](docs/design.md) and [the plan](docs/roadmap.md) and telling us what is wrong with
them.

## Reporting problems and suggesting ideas

Open an [issue](https://github.com/Skerpsh/Ostrich_Nest/issues/new/choose) and pick a template. For
security problems, including weaknesses in the design, follow [SECURITY.md](SECURITY.md) instead.

## Making a change

1. Fork the repository and create a branch from `main`.
2. Keep the change focused: one feature or fix per pull request.
3. Match the style around it. Comments and documents explain *why*, in plain English.
4. Open a pull request describing what changed and why.

Changes in the main server or the apps belong in
[Ostrich_Messenger](https://github.com/Skerpsh/Ostrich_Messenger); link the two pull requests to each
other when a change needs both.

## Things to keep in mind

- **A nest is not trusted.** Anything a nest receives, the design must assume an attacker reads, keeps
  and changes.
- **Nests must not learn more.** Anything that gives a nest new metadata about users needs a good reason
  in the pull request.
- **Nothing depends on one nest.** Any nest may vanish at any moment, without warning.
- **The people who run nests matter too.** Do not add work that puts them at more risk without saying so.

By contributing, you agree that your contributions are licensed under the [MIT License](LICENSE).
