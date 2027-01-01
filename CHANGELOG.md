# Changelog

## Unreleased

- Yggdrasil has an icon: an old tree in the wind with a red door ajar, drawn as a Japanese woodblock print to match AgentSurf's wave. You see it in the applications menu, the window and the browser toolbar. In the toolbar the door is shut and grey while the extension has no connection to Yggdrasil.

## 0.2.0

### Linux

- Install one program for your account. Open **Yggdrasil Passwords** to create or open a KeePass 4 file, save logins and review requests. The NixOS package includes GTK 3.
- Use AgentSurf’s Chromium without a browser extension. Review the connection and each sign-in in **Requests**. Start with agent access off and choose a duration for each file.
- Review recognized purchases, transfers, cancellations and deletions separately. A sign-in rule never approves one of these actions.
- Choose **Stop all agents** or run `ygg agents stop` to cancel requests and clear local managed profiles. This does not undo completed actions or end sessions on the website.
- If you use [Tether](https://github.com/mh-anwar/tether) 1.6.0 or later on Linux, let it fill a code from your phone after the password. Tether asks you every time, and the agent never sees the code. It starts off. [Connect Tether](docs/TETHER.md).
- Run `ygg status` to see the next step. Use `ygg doctor` for offline diagnosis.

### Upgrading from 0.1.0

1. Back up the password file. Finish any pending approvals, then run `ygg stop`. Do not uninstall or purge before updating.
2. Run the [Linux installer](README.md#install). It recognizes the published Linux 0.1.0 binary in `~/.local/bin`. If you installed elsewhere or built the binary yourself, replace it at its existing path or update your PATH and rerun `ygg install` to refresh browser and agent registrations. Use the flake on NixOS.
3. Restart your agent and open Yggdrasil. Rules, pairings, saved connections and password files stay in place. An unlocked file needs its master password again. Use an AgentSurf version with `signin` support and start a fresh session. Approve **Connect** only for a sign-in you requested.
4. If you use ordinary browser tabs, update the extension from the same release. No extension is needed in AgentSurf’s Chromium.
5. If you followed the old KeePassXC setup instructions, turn off **Never ask before accessing credentials** under **Tools → Settings → Browser Integration → Advanced**. It affects every connected program. Keep approval prompts on.

Agent names are self-reported. Software running under your account can read the same files and operate your desktop. See [security limits](README.md#what-it-does-not-protect-against).
