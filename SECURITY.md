# Security

If you find a security problem in Yggdrasil, do not open a public issue.

## How to report

Use GitHub's private vulnerability reporting:

https://github.com/mh-anwar/yggdrasil/security/advisories/new

Include what helps reproduce it:

- the versions of `ygg` and the browser extension (`ygg version`)
- your operating system, browser and password manager
- what happened and how to trigger it

## Scope

Yggdrasil is meant to keep passwords, authenticator codes and API keys out of an agent's context when it uses its tools as intended. Things outside that boundary — such as another local program running as your user, or a browser tool that records network traffic — are documented in [What it does not protect against](README.md#what-it-does-not-protect-against) and [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Supported versions

Yggdrasil is in beta. Fixes go into the latest `0.1.x` release.
