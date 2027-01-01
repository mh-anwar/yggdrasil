# <img src="icon/yggdrasil-medium.svg" alt="" width="56" align="top"> Yggdrasil

Yggdrasil lets your agent sign in to websites without putting your password or verification code in the chat. You choose which sites the agent can use and when it needs to ask.

[<img src="https://raw.githubusercontent.com/mh-anwar/agentsurf/11ececc8e88ee036e4808b9b4ad09d7812441e22/docs/screenshots/invoice-demo.png" alt="An agent opens an invoice after the owner approves a sign-in" width="390">](https://github.com/mh-anwar/agentsurf/blob/11ececc8e88ee036e4808b9b4ad09d7812441e22/docs/screenshots/invoice-demo.mp4)

[Watch the 30-second demo](https://github.com/mh-anwar/agentsurf/blob/11ececc8e88ee036e4808b9b4ad09d7812441e22/docs/screenshots/invoice-demo.mp4) · [Upgrade from 0.1.0](CHANGELOG.md)

## Install

On a Linux desktop with GTK 3, install Yggdrasil for your account. AgentSurf uses its own Chromium, so you can skip the browser extension and a separate password manager.

```sh
curl -fsSL https://github.com/mh-anwar/yggdrasil/releases/download/v0.2.0/install.sh | sh
```

Your agent needs [AgentSurf](https://github.com/mh-anwar/agentsurf) 0.8.0 or later. If it isn’t set up, run `npx -y agentsurf setup --agent claude-code,codex` with Node.js 22.15 LTS or 24 LTS, then restart your agent. Omit the client you don’t use.

1. Open **Yggdrasil Passwords** from the applications menu or run `ygg open`. Create a password file or open a KeePass 4 file. Keep the master password safe. There is no reset.
2. Choose **Add login** and save the website, username and password. Under **Give an agent access**, choose a duration and confirm your master password. Access starts off.
3. Copy the message in **Requests** to your agent, for example “Use AgentSurf with Yggdrasil to sign in to shop.example.com.” Choose **Connect** only if you started the request. Check the agent, site and account, then choose **Allow once**.

Recognized purchases, transfers, cancellations and deletions still need separate approval. Never send a password to an agent in chat.

### If you already have logins

Select a login and choose **Give an agent access** if access is off. **Site rules** lets you choose Codex, Claude Code or a custom agent name with **New rule**. Rules apply to every account at that site and its subdomains. Other agents keep their existing rules.

Run `ygg status` for the next step. If your agent cannot find Yggdrasil, check that `~/.local/bin` is on its PATH and restart the agent. If it cannot find the form, ask it to open the site's sign-in page first. Private-only mode requires the [browser extension](#ordinary-browser-tabs).

### What gets installed

The script downloads the Linux x86-64 or ARM64 archive, checks it against the release’s `SHA256SUMS` and installs `~/.local/bin/ygg` and a menu entry with its icon. On NixOS it installs the release flake in your Nix profile, including GTK 3. Review [the script](packaging/install.sh) or [download the archive](https://github.com/mh-anwar/yggdrasil/releases) yourself and verify its checksum before unpacking. Inside the unpacked Linux archive, run `sh install.sh --offline` to check and install the binary.

### Build from source

Run `make packages` with Go 1.26 or later, Node 22 or later and Make. The archives, installer, optional extensions and checksums go into `packaging/dist/`.

### Who can use a connection

**Connect** trusts this AgentSurf installation to receive the password and codes for the form. An agent name is self-reported. A program running as you can read files you can read, change rules or operate the desktop. Use agents and sites you trust. [Read the limits](#what-it-does-not-protect-against).

**Access** lets you disconnect AgentSurf, edit rules or stop all agents. `ygg disconnect agentsurf` forgets the connection without deleting site rules or signing you out of websites. [Stop all agents](#stop-agent-sign-ins-and-key-requests) also clears managed local browser profiles.

## Password window on Linux

Run `ygg open` on a desktop with GTK 3. To add **Yggdrasil Passwords** to the applications menu without connecting a browser or agent, use `ygg install --browser none --agent none`. The normal install adds it too. The window needs only the program and the desktop libraries.

Create a KeePass 4 file or open an existing password-only file. Try a copy first. Save the master password somewhere safe. There is no password reset. **Import** previews standard login fields from KeePass or a browser, 1Password or Bitwarden CSV. Import adds entries, including duplicates, and leaves out attachments, notes and custom fields. Delete the plaintext CSV afterward.

The first unlock defaults to **Not at all** for agents. You can allow access for 12 hours or until you lock the file. The choice and file path are remembered for the next unlock. The master password is never saved. A restart always needs it again.

While agent access is on, the daemon keeps the decrypted file in memory alongside your other providers. Closing the window or leaving it idle for five minutes hides your logins and discards drafts. Agents can still use the file under your rules. Reopening the window requires the master password. Check the current access with `ygg status`. **Show** reveals a login password for 15 seconds or until the window loses focus. **Lock now** or `ygg stop` revokes access and cancels ongoing fills. Previously signed-in websites may stay signed in.

The access section shows site rules for browser sign-ins. These cover all accounts on the site. Choose **Site rules** to change them. History shows recent requests across providers.

Use Ctrl+F to search, Enter to open the selected result, Ctrl+N to add, Escape to go back, Ctrl+W to close the window and Ctrl+L to lock the file. Copy clears after 30 seconds. Clipboard managers can retain copies. You can undo the last deletion until another save or lock.

Keep separate backups. Each save rotates up to three encrypted copies alongside the file. To restore, copy the desired `.ygg-1.bak`, `.ygg-2.bak` or `.ygg-3.bak` to a new `.kdbx` file and open that copy. If another editor changed the file, reopen it before making further edits.

## Ordinary browser tabs

Use the optional extension to sign in on tabs in your usual browser. The extension fills and submits the form and tells the agent how it went. For this path, use Firefox 140 or later, Chromium, Chrome, Edge or Brave. Linux is in beta. [See what has been tried](#what-has-been-tried) before using experimental platforms.

**1. Download the extension** for Firefox or Chromium from the [same release as ygg](https://github.com/mh-anwar/yggdrasil/releases). If you installed manually, put `ygg` in a permanent location before you connect a browser.

**2. Register browsers and agents.**

    ygg install

It sets up the browsers and agents it finds. You need no administrator rights. `ygg install --dry-run` shows beforehand what it would do. Browsers from Snap or Flatpak are not supported, since they start other programs differently. For an agent other than Claude Code and Codex, `ygg install` prints the command line to enter in its settings.

**3. Add the extension.** Unpack the extension package into a folder that lasts.

- *Chrome, Chromium, Edge, Brave*: open `chrome://extensions`, turn on **Developer mode**, choose **Load unpacked** and pick the folder.
- *Firefox*: the normal Firefox keeps only extensions signed by Mozilla, and this one is not signed. Open `about:debugging#/runtime/this-firefox`, choose **Load Temporary Add-on** and pick `manifest.json` in the folder. You have to repeat this each time Firefox starts.

**4. Connect KeePassXC if you use it.** In KeePassXC, turn on **Tools > Settings > Browser Integration > Enable browser integration**. Then, with your database unlocked:

    ygg pair

KeePassXC asks for a name for the connection; any name will do.

**5. Keep KeePassXC approval prompts on.** Check the requesting program and site before allowing access. The setting *Never ask before accessing credentials* affects every connected program. Leave it off. Review connected programs under **Database Settings > Browser Integration**.

### Check your setup

Start with `ygg doctor`. It checks installation records, configuration and rules on disk. It lists repairs without contacting the background process, starting a password manager or changing settings. If you installed manually, a missing installation record can be expected.

Then use `ygg status` to see live browser and password manager connections. Keep this output local. It can include paths and provider names.

Use `ygg status --json` in a host app to show whether the local browser and vault are ready. It leaves an idle daemon asleep. The [readiness contract](docs/ARCHITECTURE.md#host-readiness) explains what a host may display and when it must ask the owner to continue in Yggdrasil.

### First sign-in in an ordinary tab

1. In KeePassXC, the entry needs the address of the site in its URL field, for example `https://github.com`.
2. Open the site's sign-in page in your browser, or let your agent open it.
3. Tell the agent: *Sign in on the GitHub tab.*
4. A number appears on the Yggdrasil button in the browser. Click it. You see which agent wants to sign in where, and with which account. Choose **Allow once**, **Always allow**, **Not now** or **Never**.

On Linux, **Requests** in `ygg open` shows pending questions. If you have given agents access to a file, unlock it again to review them. Opening the same unchanged file with the same access choice keeps the original deadline. An agent that controls your mouse and keyboard can answer in the window just as it can in your browser.

You have two minutes to answer. No answer counts as no. You can also answer in a terminal window:

    ygg approve

It waits for the next question if none is open yet, so you can start it first. On Linux, a notification appears on your desktop when no browser can show the question, and its button opens Yggdrasil or, in terminal-only mode, a terminal. New requests flag the window without taking focus. Allow and Connect become available a second after a question appears or the window regains focus. Terminal answers count only from an ordinary terminal window or over ssh, not from tmux, screen or the terminal of an editor, since an agent could type there. (On macOS and Windows this is not checked.)

**Some browsers cannot answer.** Many browser tools for agents start a browser that they control completely. They could click *Allow* for you, so Yggdrasil takes no answers and no changes of rules from such a browser; signing in works there as usual. Answer in your own browser or with `ygg approve`. `ygg status` shows which browsers cannot answer.

**To require a private window**, add `"sign_in_tabs": "private"` to [`config.json`](#1password-and-bitwarden) and restart the daemon with `ygg stop` before the next sign-in. For a new file with KeePassXC, use `{"version":1,"sign_in_tabs":"private"}`. Update the extension and allow it in private windows only if you trust it with access to those pages. Open the sign-in there. Yggdrasil refuses ordinary tabs, older extensions that cannot confirm private mode, and tools that provide their own pages without the extension. The default is `"any"`. Your approval rules still apply.

If the site wants something only you can do, such as an approval on your phone, a security key or a captcha, the agent says so and the tab waits. Do that step in the tab, then tell the agent to go on. For codes from text messages or your phone's authenticator, you can [connect Tether](docs/TETHER.md) and approve each one with a click.

## When to ask about browser sign-ins

Open **Access** in the Linux window or choose **Browser sign-ins** in your own browser’s Yggdrasil popup. You can also use a local terminal. Run `ygg auto` or `ygg status` to see your choice.

| Choice | Command | When no rule applies |
| --- | --- | --- |
| Ask me | `ygg auto ask` | Ask before signing in. This is the default. |
| Ask only when unsure | `ygg auto check` | Let [Claude check ordinary requests](#fewer-questions-the-automatic-check). Review what you share in the window or a terminal. It ends when Yggdrasil stops. |
| Don't ask | `ygg auto allow` | Let **any agent** sign in to **any saved site** in a browser with the extension or in connected AgentSurf, including sensitive accounts. Confirm once. This survives a restart. |

**Don't ask** gives agents access to signed-in accounts, even in browsers they control. Use it only if you trust all your agents. Choosing **Ask me** takes effect before the next fill. It keeps existing rules and leaves signed-in sessions open.

Explicit **ask** and **never** rules still win. Yggdrasil still checks the address and records every use in `ygg history`. If several entries match, the agent must name one. Yggdrasil never picks the first account for you. Other programs with their own pages still need their own approval. Commands still ask for API keys unless you allow a specific program separately.

**KeePassXC can still ask.** Unlock your database if needed. When KeePassXC asks about an entry, check the site and account. To allow that entry for the site next time, select it, choose to remember the decision and allow access. Other entries can still prompt. Leave the global *Never ask before accessing credentials* off.

## Rules

*Always allow* and *Never* make a rule for that agent and that site. To see, add, change or remove rules, click the Yggdrasil button and open **Rules**.

- A rule says **allow**, **ask** or **never**, for one agent or all, for one site (with everything below it) or all, and for signing in, for keys for commands, or for both.
- A rule that **allows** keys for commands always names one program, see [below](#api-keys-for-commands).
- If several rules fit, the strictest wins: never, then ask, then allow.
- Your [browser sign-in choice](#when-to-ask-about-browser-sign-ins) applies when no rule covers a browser sign-in.
- Some programs browse by themselves and show pages of their own, such as agentsurf. Such a program is handed the password and the code directly, so trust it like a browser. What you allow an agent in your browser does not count there: you are asked again, about "claude through agentsurf", and rules name both. A **never** for an agent holds everywhere.
- For unattended work, an **allow** rule can limit access to one agent and one site.
- If you want to answer only in a terminal, put `"answers": "terminal"` into [`config.json`](#1password-and-bitwarden), for example `{"version": 1, "answers": "terminal"}`, and run `ygg stop`. Then neither the desktop window nor a browser can answer or change rules; you take a rule back by editing the file.

`ygg rules` prints the rules and checks them for mistakes. It cannot change them, so an agent cannot use it for that. The rules are in a file whose place `ygg rules` shows, and you can also edit that.

## Authenticator codes

If an entry in your password manager also makes the six-digit codes, Yggdrasil fills those in too, on the same page or the next one. The agent does not get the code.

To check an entry before relying on it, open your own local terminal on the browser computer and run

    ygg check-code example.org

Use the site's actual hostname. Pick the entry if asked, or supply `--account NAME`. Your password manager may ask for permission. The check confirms the manager can supply a usable code without showing it, sending it to the site or signing in. History records the site, provider and result. The check cannot tell whether the site will accept that code. On Linux, use a local terminal window outside an editor, multiplexer or SSH connection. The check is deliberately unavailable to agents.

On sign-in, Yggdrasil checks the challenge again before filling a code. If the site asks for a different method, finish it in the browser. An automatic fill needs time to complete. Where available, the Bitwarden and 1Password integrations use the period stored with the entry. Entries without that information use a 30-second period.

To move a code from your phone:

    ygg add-code github.com --image photo.png

The picture is a screenshot or a photo of the QR code that your phone app shows. Without `--image`, the command asks for the setup key instead.

- *Google Authenticator*: menu > **Transfer accounts** > **Export**. If there are several accounts in the picture, you choose one.
- *Aegis, Ente Auth, 2FAS*: open the entry and show its QR code or key.
- *Authy, Microsoft Authenticator*: they do not give codes out. Set up the authenticator again in the site's security settings, and use the new QR code or key.

Bitwarden takes the code directly. KeePassXC does not accept it from another program, so the command shows you the key and where to enter it. 1Password reads the QR code from your screen itself. Keep the code on your phone until a sign-in has worked, then delete the picture.

**Think about whether you want this.** With password and code in one place, whoever opens your password manager has both. For an account where that matters, leave the code on the phone. Or add a **never** rule for *authenticator codes*: the password is filled in, and you type the code.

## Fewer questions: the automatic check

You can let a small model of Anthropic, Claude Haiku, decide about ordinary sign-ins. It is off until you turn it on. In a terminal window:

    ygg auto check

**This sends data to Anthropic**, which nothing else in Yggdrasil does: the name of the agent, the name of the site, what kind of browser it is in, and how often and how long ago you said yes before. Never a password, a code, a key or an account name. It goes through the Claude Code program on your computer and counts towards your Claude subscription; it needs no API key. One check takes about two seconds.

The model can only say "yes, this once" or "ask the user". You are still asked

- the first time an agent wants anything, and again the first time it comes through another program such as agentsurf or a browser under remote control,
- for banks, payments, crypto, authorities and password managers, every time,
- for email, accounts such as Google or Microsoft, health, and servers and source code, until you have said yes there once in the last 90 days,
- if a rule of yours says *ask*, if your last answer for any address of the site was no, or if several accounts fit and you have not picked this one before,
- for this computer, addresses of digits and names that look unusual, and when a sign-in goes on at another host of the site,
- if the site did not accept the last sign-in, and after 10 automatic yeses in an hour, or 3 on sites that are new,
- for every command that wants an API key (*Always allow* is there for those),
- and whenever the model is unsure, slow, offline or out of usage.

**One yes to agentsurf reaches further with the check on.** agentsurf is handed the password itself. Once you have said yes to an agent through it, for any site, the check may allow it ordinary sites that are new, up to three an hour. If you do not trust it like a browser, leave the check off or make a rule that says *ask* for that agent.

A rule that says **never** always wins, and one that says **allow** needs no check. `ygg history` shows each automatic yes with the model's reason.

The check replaces your previous choice. It stays on until `ygg auto ask`, `ygg stop` or a restart of the computer. After that, Yggdrasil asks again. The old commands `ygg auto on` and `ygg auto off` still mean `check` and `ask`.

**What it can catch:** imitations of well-known sites, sensitive sites, a site that makes no sense, an agent that signs in all over the place.

**What it cannot catch:** it does not know what you asked the agent to do, and nothing on the computer could tell it reliably. An agent that a web page has talked into signing in to your forum account looks just like one that you sent there. The name of the agent is a label. And the model can be wrong about a site it does not know. For a site where one wrong sign-in would hurt, make a rule that says *ask* or *never*.

## API keys for commands

An agent can run a command that needs a key. The command gets the key in a variable, and the key is taken out of what the command prints before the agent sees it. You can do the same in a terminal:

    ygg run GH_TOKEN=github.com -- gh repo list
    ygg run GH_TOKEN=github.com#api-key -- gh repo list
    ygg run GH_TOKEN=work@example.com@github.com -- gh repo list

The first form uses the password of the entry for that site, the second an extra field of it, the third picks one of several accounts. In KeePassXC, an extra field is an additional attribute whose name starts with `KPH: `, here `KPH: api-key`.

**A command that has a key can do anything with it**, such as send it away or print it in a scrambled form. A web page could try to talk your agent into just that. So the question shows which program would run, and *Always allow* counts only for that one program, with its full path.

A shell, a language such as Python or Node, or a program that starts others (`env`, `make`, `npm`) runs whatever the agent gives it. You are asked about those every time, and no rule can change that. If an agent has to work alone with such a thing, put the commands into a script of its own and allow that script.

Before you choose *Always allow* for a program:

- It may then be used with any arguments. `curl` can send the key to any address, so think twice about it.
- Some programs can show their own key, such as `gh auth token`. In its usual forms it is still taken out of the output.
- Whoever can replace the file decides what you have allowed. For programs in your own folders, and those from Homebrew, that is every program of yours, and also an agent that may write files. So you are not offered *Always allow* for these. You can still write such a rule into the file yourself; `ygg rules` marks it with (!).

In the rules file such a rule looks like this. A rule for commands that allows without naming a program is a mistake, and then everything is refused until you add it:

```json
{"agent": "claude", "site": "github.com", "use": "command", "program": "/usr/bin/gh", "action": "allow"}
```

## 1Password and Bitwarden

Tell Yggdrasil about them in `config.json`, in the same folder as the rules (`ygg rules` shows it; usually `~/.config/yggdrasil` on Linux, `~/Library/Application Support/Yggdrasil` on macOS, `%LOCALAPPDATA%\Yggdrasil` on Windows). Leave out the lines you do not need:

```json
{"version": 1, "providers": [
  {"name": "keepassxc"},
  {"name": "1password", "command": "/usr/bin/op", "vaults": ["Agents"]},
  {"name": "bitwarden", "command": "/usr/local/bin/bw"}
]}
```

`command` is the full path of the program that 1Password or Bitwarden offers for the command line. Run `ygg stop` after a change to the file.

- **1Password** needs `op` 2.30 or newer and a service account, which you make on 1password.com. A service account cannot open your Personal, Private, Employee or default Shared vault, so keep the agents' logins in another one and name it under `vaults`. Then run `ygg unlock 1password` and paste the token.
- **Bitwarden**: run `bw login` once, then `ygg unlock bitwarden` and type your master password. Bitwarden gives out authenticator codes only on a paid plan.

What you type is not shown and not stored on disk. You have to unlock again after `ygg stop` and after a restart of the computer.

## History

    ygg history

shows when which agent used which entry on which site, and how it went, including what was refused. It holds no passwords, codes or keys and stays on your computer. `ygg history --clear` deletes it.

## Remove it

    ygg uninstall

removes the menu entry, managed Linux executable and registrations it installed. It preserves password files, rules, history and pairings. Run `ygg uninstall --purge` instead to remove settings and history too. Password files and backups stay in place.

On NixOS, follow the printed `nix --extra-experimental-features 'nix-command flakes' profile remove yggdrasil` command after uninstalling. Remove any manually installed executable, optional browser extension and KeePassXC connection separately.

## No data leaves your computer

There is one exception, which is off until you turn it on: the [automatic check](#fewer-questions-the-automatic-check).

Yggdrasil collects nothing: no usage figures, no error reports, no check for updates, no account. `ygg` itself never connects to the internet and opens no network port. The extension sends nothing except to `ygg` on the same computer. The programs `op` and `bw`, if you use them, talk to 1Password and Bitwarden as they always do, and with the automatic check on, `claude` talks to Anthropic.

You do not have to take our word for it:

- `make policy` checks the source and everything built into `ygg`. It fails if anything that could reach the network is added.
- On Linux, watch the background process while you use it. Every line with `socket(` has to say `AF_UNIX`, which cannot leave the computer:

      ygg stop
      strace -f -e trace=network ygg daemon

  With the automatic check on, the lines of the `claude` process are the exception.

- `node --test extension/test/` checks the extension's source, and that it makes no request in a running browser. In your own browser, open the extension's developer tools and look at the Network tab.

## What it does not protect against

**It keeps secrets from an agent that uses its tools as intended. It does not stop a program that is out to get them.**

- Any program that runs as you can call itself "claude", change the rules file, or ask your password manager itself. The name of an agent is a label, not a proof.
- It can also pretend to be your browser. Then `ygg` hands it the password and the current code of any site where a rule says **allow**. That is as easy as asking your password manager, which also answers it.
- **An agent might answer its own question.** One whose tool started the browser cannot: see [above](#first-sign-in-in-an-ordinary-tab). But Yggdrasil does not notice when remote debugging is switched on in a browser that is already running, or when a tool moves your mouse and types for you. And an agent that may run any command can write the rules file. It cannot simply run `ygg approve`, `ygg auto allow` or `ygg auto check`: on Linux those look at which program they were started from. One that is out to get around that can. Give an agent that much only if you trust it that much.
- A command that is given a key has that key. On Linux, other programs of yours can read it from the command while it runs.
- On Linux other programs cannot look into the memory of `ygg` itself. That closes the easiest way only; the ones above remain. On Windows not even that is so.
- The site gets your password, as always, and so do the scripts the site itself loads.
- What an agent does once it is signed in is up to the agent.

Your password is on the page for a short moment while it is filled in and sent. In that time or after it, other browser tools can see this:

| When | What can be seen | By whom |
|---|---|---|
| On an ordinary form: during one click | the password | scripts that are already in the page: the site's own, or ones that another extension or the agent's browser tool put there before |
| On a form that a script sends: until the site reacts, at most 5 seconds | the password | the same, and any tool that reads the page at that moment. A screenshot shows dots for a password, but it does show a code |
| Afterwards | the password inside the recorded request | a browser tool that records network traffic. Nothing can be done about that here |

If an agent's browser tool records traffic or puts scripts into pages, use a **never** rule for that agent on sites that matter.

Clearing a field cannot erase copies the browser has already made. Browsers may keep submitted values as part of session restore. Requiring a private window keeps Yggdrasil from filling an ordinary tab, but cannot guarantee erasure. If a secret must never reach browser-managed storage, use a **never** rule and keep it out of the browser.

Forms inside a frame of another site are not filled, nor are forms that would send the password to another site. Pages without https are not either, except on your own computer. "Signed in" means that no sign-in form is left; the agent is told to look at the page. Requests for a code by text message or email are recognised in English, German, French and Spanish.

## What has been tried

The automatic check was tried with the real Claude Haiku on about twenty sites, among them imitations and names written like instructions, and otherwise with a stand-in.

Tried with the real programs: Linux, Firefox, Chromium and KeePassXC, together, on a screen of their own; Codex and Claude Code only for adding and removing the entry in their settings.

**Never tried on a real system:** macOS, Windows, Chrome, Edge, Brave, 1Password and Bitwarden. For these there are only tests with stand-ins that follow the makers' documentation.

## More

- [How it is built](docs/ARCHITECTURE.md), with the threat model
- [What it has to do](REQUIREMENTS.md)
- [The prototype](docs/PROTOTYPE.md) it grew out of
- [Reporting a security problem](SECURITY.md)
- `make check` runs the tests, `make e2e` the ones with real browsers and KeePassXC

License: [MIT](LICENSE)

### Stop agent sign-ins and key requests

In the Linux window choose **Access → Stop all agents**, or run `ygg agents stop`, to cancel sign-ins and key requests from `ygg run`, refuse new ones and delete
the local AgentSurf profiles managed by Yggdrasil. Updated AgentSurf clients
close the associated tabs when they observe the removal. Check with
`ygg agents status`. The stop survives a restart. If agents still have file access, you can also stop them from the locked window without entering a password. Unlock the window to resume them. Choose **Allow agents again** in the same window or run `ygg agents allow` in a trusted
terminal to permit fresh requests. Terminal-only mode disables the window controls. This differs
from `ygg stop`, which just shuts down the background process.

This cannot take back keys already released, undo submitted actions, revoke sessions at a website, remove
earlier copies or close ordinary browser tabs. Use the website's own session
controls for remote sign-out. It does not stop other password-manager tools.

Recognized purchases, transfers, cancellations and deletions in an AgentSurf
profile get a separate question in **Requests** or through `ygg approve`, even with “Don't ask”
for sign-ins. Only a one-time answer counts. The surface cannot answer.
If no one answers, the step is refused. Treat page descriptions as untrusted.
The browser cannot recognize every action. Use a read-only website account
when a job should only read.
