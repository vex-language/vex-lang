# Governance

Vex is open source and built in the open. Anyone can contribute, and anyone who contributes well and keeps contributing can join the team. This page says how.

## Roles

| Role | Who | Can |
|---|---|---|
| **Contributor** | Anyone who contributes: code, docs, reviews, bug reports, answers | Everything that's open to everyone: issues, pull requests, reviews, design discussions |
| **Core contributor** | A contributor who looks after an area | Triage access to the repository, used in their area; appears on the [team page](https://vexlang.org/team) |
| **Maintainer** | A core contributor trusted with the project | Write access to the repository, used to merge in their area; changes outside it are reviewed by that area's maintainer; appears on the team page |
| **Lead maintainer** | Irshad | Final say on design, releases and the project's direction |

An **area** is a part of the project someone looks after, such as the type checker, the runtime, a standard library module, the Windows port, the editor plugins or the docs.

## Becoming a core contributor

There's no application form. The team notices good work and invites you. What counts:

- **Merged work:** about five or more merged pull requests, at least one of them more than a small fix.
- **Care in one area:** you've fixed bugs, reviewed changes or answered issues there, and you know it well.
- **Quality:** your changes come with tests, follow [CONTRIBUTING.md](CONTRIBUTING.md), and read well.
- **How you work with others:** helpful reviews and discussions, in line with the [code of conduct](CODE_OF_CONDUCT.md).

A maintainer proposes the invitation, the lead maintainer agrees, and we ask you. If you say yes, you get triage access and a place on the team page.

## Becoming a maintainer

Core contributors who have looked after their area for at least three months, reviewed others' work well and shown good judgment on design are invited to become maintainers, the same way. Maintainers get write access and merge in their area. When the first area maintainers join, each area gets code owners and `main` requires their review.

## Being featured

- **Team page:** core contributors and maintainers appear on [vexlang.org/team](https://vexlang.org/team), with their name, role, area and links.
- **Release notes:** every release names the people whose first contribution is in it, and thanks everyone whose work it includes.
- **Launch posts and the blog:** notable work is called out by name.

## How decisions are made

- **Day-to-day changes** are decided in review: a maintainer of the area approves and merges. Until there are area maintainers, the lead maintainer approves every merge.
- **Language and standard library changes** start as a written proposal (an issue or a design document in `docs/design/`), are discussed in the open, and are decided by the lead maintainer after hearing the maintainers.
- **Until 1.0** the language and its APIs change only to fix bugs, apart from the changes the release notes list.

## Stepping back

People's time changes, and that's fine. Someone who has been inactive for six months, or who asks, moves to **emeritus**: still thanked on the team page, without triage or write access. Coming back is welcome; access returns on request.

Access can also be removed under the [code of conduct](CODE_OF_CONDUCT.md)'s enforcement steps; reports go to conduct@vexlang.org.

## Changing this document

This document changes through a pull request, approved by the lead maintainer.
