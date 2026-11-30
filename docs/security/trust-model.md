# Trust Model

Xena moves agentic coding off Taylor's desktop into a disposable, encrypted VM behind a network wall the desktop enforces. Taylor is its only user, on their own desktop. Claude sessions in the VM run with no permission prompts, so the walls around them, not the sessions, carry the protection.

## Assets

- `desktop`: Taylor's desktop account and everything it reaches, including sudo, mail, Slack, browser cookies, and claude.ai connectors. If lost, a session acts as Taylor, up to root.
- `taylor-logins`: Taylor's own gh, Jira, Google, cloud root, and claude.ai logins in the desktop keyring. If lost, accounts are taken over, including approving and merging PRs.
- `secrets-store`: the YubiKey-encrypted store with the GitHub App private key, cloud grant-issuing credentials, the VM disk key, and the Jira bot token. If lost, anyone can mint repo tokens and cloud credentials.
- `vm-tokens`: the one-hour GitHub App token, Jira bot token, VM Claude login, and cloud grants in the VM. If lost, repos or Jira can be tampered with and cloud money spent until they expire or are revoked.
- `automation-key`: the SSH key desktop services use for the VM agent's fixed commands. If lost, anyone can push secrets into or pull memory out of the VM.
- `main-branch`: reviewed code on `main` and signed `v*` tags, which `make install` runs as root. If lost, unreviewed code becomes root on the desktop.
- `private-vault`: vault notes outside the project, ideas, and security lesson folders, such as the journal and contacts. If lost, private data leaks to the VM and Anthropic.
- `project-notes`: vault notes the VM may read and write. If lost, forged reports or notes steer desktop Claude.
- `project-data`: sensitive personal data in the projects Xena is used to build, such as Halo and Little Things. If lost, health data or notes about real people leak. Real data is meant to stay on each project's host, and Xena does not enforce that.
- `money`: cloud sandbox, API, and Actions billing. If lost, a large bill.
- `walls`: firewall rules, proxy allowlist and overlay, VM managed Claude settings, and the cut state. If lost, guardrails are off without anyone noticing.
- `logs`: proxy, firewall, and gateway logs, alerts, and guard results on the desktop. If tampered with, they give a false all-clear.
- `memory`: Claude memory and claude-mem history, and the desktop copy. If poisoned, bad instructions carry into future sessions.

## Who Might Attack

- `prompt-injector`: anyone who can put text in front of a VM session, such as issue, PR, or card text, a web page, or a dependency README. Reaches the VM session.
- `hijacked-session`: a misled or hijacked VM session, or any code it runs. Taylor assumes this happens at some point. Reaches the proxy, firewall, vault gateway, anchorhold through the gateway, VM agent replies, GitHub App, VM settings, VM SSH server, cloud sandboxes, Maple through VM output, the guard, memory sync through memory exports, the VM display viewer through the screen data it reads, and backups through the memory exports and logs they archive.
- `malicious-package`: the author of a dependency, image package, or plugin, or someone who took over a registry account. Reaches the VM session and CI.
- `pr-author`: anyone who can open a PR or comment on the public repo. Reaches CI.
- `lan-device`: any device on the home network. Reaches the firewall and the `harden` script's `inet host_filter` table; `xena expose` is not built.
- `thief`: someone who steals the desktop, its disk, or a backup drive. Reaches the encrypted secrets store, VM disk, and backup archives.
- `third-party`: Anthropic, GitHub, and Atlassian, which see session content, code, and card text.

## Trust Boundaries

The desktop is trusted and the VM is not. `xena-cli`, `tokend`, `prompt`, `watch`, and `try` are reached by no attacker directly.

- `xena-cli`: the `xena` command Taylor runs.
- `secrets-store`: age files encrypted to both YubiKeys.
- `tokend`: the user service that mints GitHub App tokens.
- `proxy`: the system service that is the VM's only way out.
- `prompt`: the user service that shows host questions and alerts.
- `firewall`: the `inet xena` nftables table and its cut, resume, and reapply services.
- `harden`: the `deploy/desktop/harden.sh` script Taylor runs, which writes the desktop's own `inet host_filter` nftables table and the rest of the desktop hardening.
- `guard`: the attack suite.
- `vault-gateway`: the `xena-vault` desktop user service, which serves VM vault calls over MCP on a forwarded socket, calls anchorhold, and marks every note it writes `source: xena-vm`.
- `anchorhold`: the anchorhold CLI the gateway runs as Taylor to search, read, write, and reindex vault notes, including the local embedding model.
- `watch`: planned, not built.
- `maple`: the desktop app, in its own repo, that drives VM sessions.
- `vm-session`: everything running as `dev` in the VM.
- `vm-settings`: root-owned managed Claude settings in the VM.
- `vm-sshd`: the VM's SSH server.
- `vm-display`: the `xena display` command and the desktop `vncviewer` it starts to show the VM's screen.
- `xena-agent`: the forced command for automation-key logins.
- `memory-sync`: the `xena memory` commands and hourly timer that pull Claude memory out of the VM, keep a redacted copy on the desktop, and restore it into a fresh VM.
- `github-app`: the App the VM uses on GitHub.
- `cloud-sandbox`: the AWS and GCP sandbox accounts.
- `ci`: GitHub Actions.
- `try`: `make try`, which runs a branch's proxy, prompt, and token services from the worktree.
- `backup`: the `xena backup`, `restore`, and `verify` commands and the nightly timer that archive the desktop's secrets, config, state, and log folders to the external backup drive.
- `vm-to-desktop-net`: all VM packets. Only new TCP to the proxy port passes; everything else is dropped and logged at up to 10 a second; a cut address and broadcast or multicast are dropped without logging. The bridge name, VM address, and proxy port come from `config/vm.yaml` and apply to both tables, the `inet xena` table the installer fills from the signed tag's copy and the `inet host_filter` table `harden.sh` renders from the first copy it finds. A changed port takes effect only after a tag carrying it is installed and `harden.sh` is rerun; a packet must pass both tables, so until both hold the same port the VM cannot reach the proxy.
- `vm-to-proxy`: VM web requests. Host and port checked against the allowlist, resolved only after, names under `.test`, `.invalid`, `.localhost`, and `.example` resolved only from `/etc/hosts` and never through DNS, private and metadata ranges refused, exact address dialed.
- `proxy-to-prompt`: questions about unknown hosts. Group-only socket and deny after 60 seconds. The prompt service asks for a touch before allow always; the proxy does not check it.
- `desktop-to-vm-ssh`: commands and secrets into the VM. Pinned host key, root-owned keys file, and no TCP listener can be opened in the VM. The touch keys may forward local TCP to any address the VM can reach, and local and remote Unix sockets. The automation key can forward nothing and is forced to the agent.
- `vm-to-desktop-data`: agent replies, hook events, transcripts, findings, and memory. Treated as untrusted; memory exports are unpacked by memory sync, parsed by the desktop's sqlite3, and scanned and redacted with gitleaks.
- `vm-to-xena-cli`: the SSH host key, the cloud-init result, and on a failed build the tail of the cloud-init output log, which xena copies into its own error log, read through the VM's qemu guest agent; and during build and `xena vm provision`, the output and last error line of fixed SSH commands run with Taylor's touch key, the memory import's exit code, whether the Claude credentials file is non-empty, plus a raw interactive terminal running `claude` for the login. The guest agent is read only at build and start. `xena vm provision` runs on a running VM that may already have hosted sessions, so its replies, its choice to skip the memory restore or the login, and the login terminal come from a VM a hijacked session may control. The login terminal opens only while the `vm-fresh` marker the last build wrote to the desktop's state folder is still there, out of any VM session's reach, and the marker is removed once provisioning sees the VM logged in, so a used VM with no credentials is refused and needs a rebuild; the host key is pinned at first boot before repo code runs, and a VM root compromise controls later replies. Build SSH commands use the pinned host key, no agent or X11 forwarding, and a private control socket closed before and after provisioning; the interactive terminal and error lines reach Taylor's terminal unescaped.
- `vm-display-to-desktop`: the VM's screen and the server's desktop name, forwarded over SSH by `xena display` and read by `vncviewer` on the desktop. The display listens only on a mode 0600 socket in a folder only `dev` can open, so a hijacked session can replace the server, with no TCP listener. The forward uses Taylor's touch key, the pinned host key, and no control master. Clipboard is off on both ends. The viewer parses data a hijacked session controls, so a viewer bug is the remaining way through.
- `tokend-to-github`: token requests. Only `api.github.com` through the proxy socket, fenced by nftables and AppArmor.
- `vm-to-github`: pushes and PRs with the App token. No admin and required CI checks; the `main` ruleset requires no approval today.
- `vm-to-cloud`: cloud API calls during a grant. A touch per grant, expiry, and account caps.
- `vm-to-vault`: MCP calls to the gateway. Path policy, a mode 0600 socket with a same-user peer check, a 64 KB message cap, a 10-per-second rate limit, and a log of every call.
- `pr-to-ci`: PR code in Actions. Read-only token and no secrets.

## What We Trust

Any part that runs Claude can be misled, so its trust is a best effort and its limits carry the weight.

- `xena-cli`: trusted with Taylor's intent and the secrets store, one touch per decrypt. Nothing limits it; it is the trusted base. Firewall cut and resume need admin authentication.
- `secrets-store`: trusted with every long-lived secret. Limited by encryption to both YubiKeys and a touch per decrypt.
- `tokend`: trusted with the GitHub App key after a daily touch, and minting one-hour tokens. Limited by an nftables fence to VM port 22, GitHub only through the proxy socket, AppArmor, and the App's permissions.
- `proxy`: trusted with deciding every VM connection and writing the proxy log. Limited by its own user, systemd hardening, address rules allowing only the VM and the local resolver, and no write to the allowlist. It trusts any answer on the prompt socket from the xena-prompt group, which includes every process running as Taylor.
- `prompt`: trusted with showing host questions and alerts and returning Taylor's answer. Limited by Unix sockets only, an AppArmor profile that lets it run only age, the YubiKey plugin, notify-send and zenity, read only its own config, secret and alert files, and write only to its terminal, the smart-card socket and the prompt socket, plus the desktop settings and cache files the stock GTK and graphics rule sets allow, asking for a touch before it answers allow always, and deny on timeout.
- `firewall`: trusted with dropping all VM traffic but the proxy port, logging drops at up to 10 a second, and cutting the VM. Drops from a cut address and broadcast or multicast drops are not logged. Limited by root only, loading at boot before libvirt, and the audit.
- `harden`: trusted with setting the desktop's own firewall table and the rest of the desktop hardening; its system steps run as root. Limited by Taylor running it by hand, only from a clean checkout of reviewed `main`: it is never installed from a signed tag, so the script, its polkit rules, and its fallback `config/vm.yaml` come from whatever checkout it runs in, outside the signed-tag check, and its system steps run that code as root. The bridge name, VM address, proxy port, and pinned Claude Code version come only from `vm.yaml`, tried as `XENA_VM_CONFIG`, then the installed `/usr/local/share/xena/config/vm.yaml`, then the checkout's `config/vm.yaml`; the reader refuses before any change when a value is missing or fails its bridge-name, IPv4, port, prefix, and Claude Code version checks, and reads the file with `python3 -I`. `nft -c` checks the rules before they are written, and they load only when they changed; `--check` changes nothing; it never writes the `inet xena` table. Its `inet host_filter` table is the desktop's only filter against home-network devices, and the daily audit and `--check` read only `/etc/nftables.conf` and whether the nftables service is enabled, never the live table, so a flushed table or a failed load at boot leaves desktop services open to the LAN with no alert.
- `guard`: trusted with proving each wall holds. Limited by judging from desktop logs, counters, and the bridge's IPv6 address and neighbor tables (read with `ip` on the desktop), never the VM's answer; persistence cases still trust the VM until the libguestfs check exists.
- `vault-gateway`: trusted with VM reads and writes in the project, ideas, and lesson notes, except Xena reports. Limited by the path policy, a socket only Taylor can open, size and rate caps, and a log of every call.
- `anchorhold`: trusted with note paths the gateway already checked, and VM-written note text and search queries to parse, store, and embed. Limited by the gateway's path policy, its own refusal of dot-dot, hidden, and symlinked paths, safe YAML loading, no network (the unit allows only Unix sockets and sets `HF_HUB_OFFLINE`), and a 60-second timeout per call. It runs as Taylor with no file confinement.
- `watch`: trusted with spotting misbehavior and cutting the network on high alerts. Limited by its own user, read-only logs, and only the cut hook as write power.
- `maple`: trusted with Taylor's gh login and the merge decision. Limited by its own trust model treating VM content as untrusted, and merges pinned to the head commit.
- `vm-session`: trusted with a best-effort try at the card's task, never an honest report on its own work. Limited by the VM with no sudo, the managed sandbox and write list, the deny list, the proxy allowlist, and no desktop tokens. Its GitHub token lasts an hour and cloud grants end with the grant, but its Jira bot token rotates every 90 days and its Claude login lasts until rebuild.
- `vm-settings`: trusted with keeping the sandbox, deny list, hooks, no connectors, and proxy settings in force. Limited by root ownership, changes only by merged dotclaude PR, and the guard; deny rules match text only.
- `vm-sshd`: trusted with letting in only the desktop's keys. Limited by the pinned host key, root-owned keys file, no password, root, agent, X11, or tunnel, no TCP listener can be opened in the VM, and the firewall. The touch keys may forward local TCP to any address the VM can reach, and local and remote Unix sockets, so any of them can open any Unix socket `dev` can reach in the VM; the automation key can forward nothing. A VM root compromise gets past it.
- `vm-display`: trusted with the VM's screen data and desktop name, which a hijacked session fully controls, and Taylor's keyboard and mouse while the window has focus. Limited by the touch key and pinned host key on the forward, no control master, agent, or X11 forwarding, a local socket in a private folder, clipboard off on both ends, an unshared viewer, and escaping on the viewer's log output. The viewer is the distro `tigervnc-viewer`, unpinned and unscanned, and runs as Taylor with no sandbox, so a viewer bug reaches the desktop.
- `xena-agent`: trusted with running its fixed automation commands. Limited by the forced command and fixed verb and name checks; its replies are untrusted.
- `memory-sync`: trusted with VM memory exports, which it unpacks, dumps to SQL with sqlite3, redacts with the pinned gitleaks at `/usr/local/lib/xena/gitleaks` (`XENA_GITLEAKS` overrides the path), and can load back into a fresh VM. Limited by keeping only memory notes and the claude-mem database, refusing links and paths that climb out, caps of 10,000 files and 1 GiB (applied after the whole export is in memory), sqlite3 read-only safe mode with no sandbox, refusing a copy that still has secrets, escaping hidden characters in the diff, accepting a review only for the digest Taylor saw, and loading only the reviewed copy into a new VM during `xena vm build`. It runs as Taylor.
- `github-app`: trusted with pushing branches and opening PRs. Limited by no admin permission, one-hour tokens, required CI checks, and only Taylor's signed tags installing; the `main` ruleset requires no approval today, so the App could merge.
- `cloud-sandbox`: trusted with whatever cloud work a grant allows. Limited by touch-gated expiring grants, the AWS SCP and GCP deny policy, quotas, and a GCP budget that cuts billing.
- `ci`: trusted with running checks on every PR. Limited by a read-only token, no persisted credentials, SHA-pinned actions, and no secrets.
- `try`: `make try`, which runs a branch's proxy, prompt, and token services from the worktree. Trusted with copies of the config folder and encrypted secrets store, the automation key in that copy, and the GitHub App key once the try token service is unlocked with a touch. Limited only by Taylor typing the branch name to confirm they reviewed the listed commits and files, private copy and socket folders removed when the shell exits, and loopback VM addresses so it cannot reach the real VM. It has no AppArmor profile, no egress fence, and no system user.
- `backup`: trusted with reading every file in the secrets, config, state, proxy, watch, and gateway log folders as Taylor, including the plaintext automation key, VM memory exports whose names and text the VM chooses, and logs the VM shapes, and with writing plaintext copies into a restore folder Taylor names or a temporary verify folder under the system temp directory, which an interrupted verify leaves behind. Limited by refusing to run unless the drive path is a mount point, skipping links and special files, encrypting to the secrets-store YubiKeys so the drive never holds plaintext, and restoring only regular files and folders into an empty target, mode 0600 and 0700. Archives are not signed: the manifest proves an archive is intact, not who made it, so anyone holding the drive can swap in an older archive under a newer date. File names are quoted in the manifest, and control characters are escaped in its errors. A failed nightly run raises no desktop alert; it shows only in the journal and `xena health`.

## Users and Access

- `taylor`: owner, can do everything. Desktop login with Xena's groups, YubiKey touches, polkit admin for libvirt and firewall cuts, YubiKey second factor on every account, and a touch-required key into the VM.
- `dev`: the VM user sessions run as. Writes sandbox paths, pushes and opens PRs, uses Jira as the bot and cloud grants. Locked password, no sudo.
- `automation`: desktop services with the automation key. Only the agent's commands, by forced command.
- `jira-bot`: the Atlassian bot. Works cards in Taylor's projects, no admin, token rotated every 90 days.
- `github-app`: the App on xena, dotclaude, and maple. Contents, pull requests, checks, and workflows, no administration, one-hour tokens.
- `service-users`: `xena-proxy` and `xena-watch` system users with no login.

## Build, Deploy, and Monitor

Built with `make pre-pr` locally and the same jobs in GitHub Actions on PRs, pushes to `main`, and nightly, with Dependabot weekly. The vulnerability scan covers only the main module, and Dependabot skips the pinned tool modules in `modfiles/`. Taylor signs a `v*` tag on `main`, and `make install` builds only from a verified signed tag reachable from `main`, and also builds the gitleaks pinned in `modfiles/gitleaks` and installs it root-owned to `/usr/local/lib/xena`; `make rollback` reinstalls an earlier one. The VM is built from a prepared image that Xena makes from the base image pinned by SHA-256 by installing the seed's packages through the proxy. It is remade when the base image, mirror, proxy, or package list changes, or when it is over seven days old, and it is unencrypted because it holds only public packages. npm, dotclaude, and Claude Code are pinned, the seed refuses an unpinned npm version, first boot fails when the npm it installed is not the pinned one, and that npm applies the seven-day minimum release age from `/etc/npmrc` to the Claude Code install, with pip taking only built wheels, pnpm waiting seven days, and uv excluding anything newer than seven days. The image's own npm installs the pin and ignores that rule. `xena vm build` then restarts `xena-tokend`, pushes the Jira bot token, clones the configured repos over HTTPS, loads the reviewed memory copy, and runs an interactive Claude login. `xena vm provision` reruns those steps on a running VM, skipping the reviewed memory when the VM already has memory and the login when the VM is already logged in. The login runs only on a VM that has never been logged in; a used VM with no credentials is refused. `make vm`, `make vm-provision`, `make vm-snapshot`, and `make vm-restore` run xena from the current checkout, with its config and an agent built from it, outside the signed-tag check, so Taylor runs them only from a clean checkout of reviewed `main`. `deploy/desktop/harden.sh` likewise runs as root from the current checkout outside the signed-tag check, under the same rule. `make try` builds the current checkout and runs its proxy, prompt, and token services as Taylor's transient user units against copies of the config and secrets in the worktree, outside the token service's slice and AppArmor profile and outside the signed-tag check. Its token service unlocks the real GitHub App key, so try first lists the branch's commits and changed files and runs only after Taylor types the branch name. Taylor installs `tigervnc-viewer` on the desktop from the distro, outside the signed-tag install with no pin or scan, and the prepared VM image adds the VNC server, openbox, and GUI libraries. Watched through proxy logs and journald kept 90 days, firewall drop logs, a daily audit, an hourly memory sync that records `last-sync.json`, nightly age-encrypted backups of the secrets store, config, state, and service logs to the external drive that fail when the drive is not mounted, `xena health` and `xena status`, and `xena guard` by hand. Nightly guard, weekly report, and the watch service are not built yet.

## Accepted Risks

None recorded yet. The design spec accepts these, and they come back as findings to decide: exfiltration to allowed hosts, an unencrypted desktop home folder, an infostealer taking browser cookies, a VM session deleting or rewriting its own findings, a VM session writing a wrong lesson, and approve and merge not being testable in the VM.
- Claude login shows raw VM terminal output on Taylor's desktop terminal after repos and memory are loaded (XENA-29 F4): A raw terminal is needed for login. Record that it is raw, that it opens only on a VM that has never been logged in, and that the link must still be checked against claude.ai before opening.
- The VM can draw fake desktop prompts in the viewer window and capture what Taylor types (XENA-86 F6): This comes with any remote screen. Write the risk into the model and make the window clearly marked as the VM; no code change fully closes it.
- The VM can draw fake desktop prompts in the viewer window and capture what Taylor types into them (XENA-86 F10): Any remote screen has this risk. Marking the window clearly as the VM reduces it, and writing the risk into the model covers the rest.

## Severity Overrides

None yet.
