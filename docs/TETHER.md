# Approve a phone code in Tether

On a native Linux desktop, Yggdrasil can ask Tether for one code when the password
manager has none. Both switches start off. A terminal-only Yggdrasil can use Tether's
desktop window too. Both programs need the same desktop session.

1. In Tether, enable **Two-factor codes** under Features. For SMS also enable **Messages**.
   In Settings → Agents, turn on **Approve codes for Yggdrasil**. Leave agent access off.
2. In Yggdrasil Passwords, open **Access** and click **Connect Tether**. The trusted
   terminal equivalent is `ygg tether connect`. Check `ygg status` if Tether needs an update.
3. Start a sign-in. In Tether, check the agent and site, choose Authenticator or Text
   message and click **Use code**. Refuse unexpected requests. The first authenticator
   use asks which account to remember for this login. Every code still needs a click.

![Connect Tether in Agent access](tether-access.png)

## What happens during sign-in

The site's sign-in and code rules still apply. A **never** code rule keeps the step
manual. An allow rule or automatic sign-in check cannot answer Tether. A stored
authenticator still takes precedence. The next form after the password must request a
code on the same HTTPS origin. AgentSurf must be connected. The local request names
the site, service, agent, password step time and a digest identifying the login.

Tether alone shows possible matches. Texts need a clear service or sender match,
a code label and one number. Only recent incoming messages after the password step
qualify. Android timestamps can be up to five seconds ahead. If several qualify,
pick by sender and time. Prefer an authenticator. SMS is easier to intercept and
sender names can be imitated. Approving the fill hands the browser a check you
would otherwise make yourself. Use a browser and desktop programs you trust.

The request ends 90 seconds after the password step. **Requests → Cancel**,
`ygg agents stop`, a page change or disconnecting Tether ends a pending wait.
A refused, missing, late or rejected code leaves the page for you to finish.
Yggdrasil never retries a phone code on its own. The agent gets the normal
sign-in outcome, without the phone details. To turn this off, choose
**Disconnect Tether** in Access or use `ygg tether disconnect`.
