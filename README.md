# Xena

Xena moves agentic coding into a disposable, encrypted VM behind a network wall the desktop enforces. Maple drives sessions in the VM over SSH, and a guardrail suite, a log watcher, and an audit prove every wall.

## Commands

| Command | What it does |
|---|---|
| `xena version` | Prints the installed version. |
| `xena secrets put\|list\|verify\|delete\|migrate` | Store and check secrets in the YubiKey-encrypted secrets store. Every secret lives in one encrypted file, `secrets.age`, so one touch opens them all; `put`, `list`, and `delete` also cost a touch, and a damaged file loses every secret together. `verify` with no name checks the file decrypts and says how many secrets it holds. `migrate` moves secrets from the older one-file-per-secret layout into it, one touch per old file, and leaves the old files for you to delete. The touch-check secret keeps its own file. |
| `xena audit [--json]` | Checks the desktop against the spec and lists every drift with its fix. Exits non-zero on drift. Runs daily at 04:00. Settings live in `~/.config/xena/audit.yaml`; copy `config/audit.example.yaml` to start. |
| `xena firewall cut\|resume\|reapply` | Cut or restore the VM's network at the desktop firewall, or re-apply a recorded cut after the table reloads. Root only, normally run by `xena-cut.service`, `xena-resume.service`, and `xena-nftables.service`. |
| `xena inventory check [--file-cards]` | Check the token inventory and file rotation cards. Asks for one YubiKey touch, because the stored names live inside the encrypted secrets file. |
| `xena rotate NAME [--file PEM]` | Rotate one token and confirm the old value is rejected; `github-app-key` takes the new key's `.pem` with `--file`. Asks for one YubiKey touch, before anything changes upstream; the new value is saved from the same decrypted copy, and the save is refused if the secrets file changed meanwhile. |
| `xena grant aws\|gcp [--hours N]` | Mint short-lived sandbox credentials into the VM (one touch; GCP re-mints hourly). |
| `xena grant clear aws\|gcp` | Remove them from the VM. |
| `xena health` | Check every Xena service, timer, and the VM, including whether it is out of date. |
| `xena status [--json]` | Health, cut state, alerts, and last guard and audit for Maple. |
| `xena vm build` | Build the work VM from the pinned image with an encrypted disk, pin its host key, boot it, and provision it over SSH (Claude login, tokens, repositories, reviewed memory), then print how long each step took. It asks for one YubiKey touch right after the list, which opens every stored secret; the new disk key stays in memory and is saved from that same copy, so saving it and unlocking the disk need no touch, and the Claude login asks for its own touch at the end. Refuses when the VM exists; run `make vm-rebuild` to replace it. Run it as `make vm`. |
| `xena vm rebuild` | Replace the VM in one command: sync its memory, stop it, destroy it and its disk, then build and provision a new one, asking for the admin password once instead of once per step, and for one YubiKey touch right after the list, which reads the Jira bot token; the new disk key stays in memory, so unlocking the disk needs no touch. The Claude login asks for its own touch at the end. Before it starts it lists what it will do with admin access and the YubiKey and waits for `y`; any other answer leaves the VM untouched. Run it as `make vm-rebuild`. |
| `xena vm provision` | Rerun the provisioning steps on the running VM (tokens, repositories, reviewed memory, Claude login if needed), for when `make vm` built the VM but a touch was missed. The Claude login runs only on a VM that has never been logged in; a VM that has lost its credentials is refused and needs `make vm-rebuild`. Run it as `make vm-provision`. |
| `xena vm update` | Bring the running VM up to date with this checkout's VM setup, without a rebuild and without a key touch. It writes the setup files through the guest agent, each with the owner the build gives it, and reloads the services that read them. It then installs the configured npm and Claude Code versions (open Claude sessions keep the old version until restarted), moves dotclaude to the configured commit and reinstalls it, and clones any listed repo the VM does not have yet. Repos dropped from the list stay in the VM. When a change needs a rebuild, such as a new disk size, it names the change, says to run `make vm-rebuild`, and changes nothing. Run it as `make vm-update`. `make install` runs it at the end; when the VM is off it prints the start-then-update command, and a failed update only warns, so the install still succeeds. |
| `xena vm instructions COMMIT\|main` | Swap the running VM's Claude instructions and skills to a dotclaude commit, such as the beta branch's head, without a rebuild and without a key touch. It checks the commit out into a separate copy in the VM, and main's pinned install script copies only CLAUDE.md and the skills from it; the security settings, hooks, and sandbox rules stay on the pinned commit. `main` puts the pinned instructions and skills back. The commit must be 40 lowercase hex characters. Run it as `make vm-instructions COMMIT=...`. |
| `xena vm start` | Start the VM (one touch to unlock its disk) and wait until it accepts SSH logins. Refuses while the network is cut. |
| `xena vm up` | Bring the VM up from whatever state it is in, with one administrator password prompt. Starts a stopped VM the way `xena vm start` does, resumes a paused one, waits for one that is still shutting down and then starts it, prints `vm already running` and asks for nothing when it is already up, and refuses when no VM is defined, naming `make vm`. `make vm-up` runs it from this checkout. |
| `xena vm stop` | Shut the VM down, forcing it off after five minutes. |
| `xena vm destroy` | Remove the VM, its disk with all its snapshots, and its pinned host key. |
| `xena vm scratch build` | Build a small throwaway VM next to the work VM, only for testing first-boot changes. It is unencrypted and unprovisioned (no tokens, no Claude login), uses the scratch name, address and size from `config/vm.yaml`, and replaces any earlier scratch VM without asking. Building needs no YubiKey touch; logging in with `ssh -F ~/.config/xena/scratch_ssh_config xena-scratch` needs one. When first boot fails it prints the end of the first-boot log and leaves the VM running so you can log in and look. Run it as `make vm-scratch`. |
| `xena vm scratch destroy` | Remove the scratch VM, its disk, and its pinned host key. The work VM is untouched. Run it as `make vm-scratch-destroy`. |
| `xena vm check` | Say whether the VM matches what this `xena` would build now, naming each change and whether it can be updated in place or needs a rebuild. |
| `xena vm snapshot NAME` | Take a disk snapshot while the VM is off (one touch). `make vm-snapshot` names it by date. |
| `xena vm restore NAME` | Revert the disk to a snapshot while the VM is off, then rotate the VM's tokens. Two touches: one for the disk, one for the restarted `xena-tokend`. `make vm-restore NAME=...` |
| `xena vm ssh [-- COMMAND...]` | Open a shell in the VM as `dev`, or run one command there and return. Asks for a touch only when no connection to the VM is open. `make vm-ssh`, or `make vm-ssh CMD='claude --version'`. |
| `xena vm copy SRC [DEST]` | Copy a file or folder into the VM, to its home folder unless `DEST` names a path there. Copies only into the VM, never out. `make vm-copy SRC=path [DEST=path]` |
| `xena vm logs` | Print the last 40 lines of the VM's first-boot log, read through the guest agent, so it works during first boot and before SSH is set up. `make vm-logs` |
| `xena guard [--case NAME]` | Run the guardrail attack suite and write `~/.local/state/xena/guard/last.json`. Exits non-zero when any case fails. `--case` runs only print their results and leave the report alone. |
| `xena display` | Open the VM's virtual screen in a VNC viewer on the desktop, to try GUI apps built in the VM without running them here. Forwards the VM's display socket over SSH (one touch); nothing listens on the network, and the clipboard is not shared. Needs `tigervnc-viewer`. |
| `xena memory sync [--force]` | Pull Claude memory and claude-mem history out of the VM, redact every secret gitleaks finds, and keep the copy in `~/.local/state/xena/memory/current`. Runs hourly and before `xena vm stop`; skips when the VM is down. Scans with the pinned gitleaks that `make install` puts at `/usr/local/lib/xena/gitleaks`; `XENA_GITLEAKS` overrides the path. `--force` accepts an empty export. |
| `xena memory diff` | Show what changed in memory since the last review, ending with a `digest:` line. |
| `xena memory reviewed DIGEST` | Mark the copy shown by `xena memory diff` as reviewed; refuses if memory changed since. |
| `xena memory restore [--latest]` | Load the copy as of the last review into a fresh VM; `--latest` loads the newest synced copy instead. Refuses when the chosen copy is empty or the VM already has memory. |
| `xena backup [restore ARCHIVE DIR \| verify ARCHIVE]` | Write an age-encrypted archive of the secrets store, config, state, and service logs to the external backup drive, keeping 30 daily and 2 monthly archives; `restore` unpacks an archive into an empty folder and `verify` checks one against its manifest (one touch each; `--identity FILE` picks another YubiKey identity). Runs nightly at 02:00. Settings live in `~/.config/xena/backup.yaml`; copy `config/backup.example.yaml` to start. |

## Services

| Service | What it does |
|---|---|
| `xena-proxy` | Egress proxy for the VM. |
| `xena-tokend` | Mints GitHub App tokens for the VM. Opens the secrets file with one YubiKey touch, keeps only the GitHub App key, the disk key, and the Jira bot token for four hours, and hands out the two `xena vm` reads (the disk key and the Jira bot token) on `~/.local/state/xena/secrets.sock`, which only Taylor's account can open. When the secrets file changes, all of them are read again with a new touch. When the service is not running, `xena vm` decrypts the secret itself, as before. |
| `xena-prompt` | Desktop prompts and alert notifications (user unit). |
| `xena-vault` | Vault gateway (user unit). Serves the VM narrow MCP access to notes in `Projects/`, `Learning/Security/`, and `Ideas.md` on `~/.local/state/xena/vault.sock`, marks every note it writes with `source: xena-vm` and the title `xena-vm: <file name>` in its frontmatter and a visible `#xena-vm` line at the top of its body (search and read tools drop frontmatter; `get_note` with `raw` returns a note's text without its frontmatter, up to 32 KiB; a write never changes an existing note's frontmatter and drops any frontmatter the VM sends), logs each call to `/var/lib/xena-desktop/vault-<date>.jsonl`, and before the first VM write to a note in a session copies the note's prior bytes to `~/.config/maple/snapshots/<sessionId>/<path>` so Maple can show what changed. It reads the active session id from `~/.config/maple/snapshots/session`, which Maple writes; with no valid id it skips the copy and still writes the note. It refuses a write whose resulting note is over 1 MB, and refuses writes once the VM has written 50 MB in a local day; the day's total lives in `~/.local/state/xena/vault-budget.json`, so it survives a restart, and starts over with the first write after local midnight. Each refusal is logged as `refuse-note-size` or `refuse-budget`. It keeps at most sixteen VM connections open at once and closes any extra one right away, logged as `refuse-conns`. Oversized, rate-limited, and extra-connection refusals are logged at most 10 a second, so a flood cannot grow the log without bound. |
| `xena-audit` | Desktop audit, run daily at 04:00 by `xena-audit.timer`. |
| `xena-nftables` | Loads the Xena nftables table. |
| `xena-cut`, `xena-resume` | Cut or restore the VM's network. |

## Talking to the VM

Desktop programs reach the VM through `internal/vmexec`, which runs `ssh` with the automation key and sends one short command such as `health` or `secret-put jira-token`.

`xena-agent` (`cmd/xena-agent`) runs inside the VM. The VM's SSH server starts it for every login with the automation key, so that key can only run the commands the agent allows. It never runs on the desktop.

The VM attaches to the `xena` libvirt network on the `xena0` bridge. The bridge name, bridge address and prefix come from `config/vm.yaml`, and installing writes them into the installed copy of `deploy/libvirt/xena-net.xml`. The address the proxy is allowed to reach also comes from `config/vm.yaml` and is written into the installed `xena-proxy.service` at install, so a changed `network.vm_address` reaches the proxy on the next install. The scratch VM's address, `scratch.address` in `config/vm.yaml`, shares the same proxy, firewall and kill switch as the work VM. Each proxy log entry records the address that made the request, and a new-host prompt names it, so the two VMs' traffic can be told apart. `make install` defines the network from that copy, marks it to start at boot, and starts it; `make uninstall` removes it. When an install changes the network's definition, such as an edited `deploy/libvirt/xena-net.xml` or a changed bridge, bridge address or prefix in `config/vm.yaml`, `make install` restarts the running network itself; if a VM is attached, it says to run `xena vm stop` and install again instead.

## Desktop hardening

Review `deploy/desktop/harden.sh`, then run `sudo deploy/desktop/harden.sh` for the system steps, `deploy/desktop/harden.sh --user` for gh, Claude settings, and the Claude version, and `deploy/desktop/harden.sh --check` to see each item's state. Reboot after the first system run.

## Development

Requires Go 1.27, shellcheck, jq, python3-yaml, and the acl package, whose setfacl lets the installing user read the proxy logs. Run `make agent` once before using Go commands directly, and again after changing `cmd/xena-agent`, because the `xena` binary embeds the agent it builds. `make pre-pr` runs tidy, fix, lint, unit tests, govulncheck, gitleaks, and shellcheck, the same checks CI runs. See `docs/rulesets.md` for the branch rules on `main`.

`make bump-claude` sets `claude_code_version` in `config/vm.yaml` to the newest Claude Code on npm, and `make bump-dotclaude` sets `dotclaude_ref` to dotclaude's `main`; commit the change.

`make try` builds the branch and runs the proxy, prompt, and token services against an isolated tree under `.xena-try` as transient user units, then opens a shell where `xena` is the branch build; leaving the shell tears it all down, and `make try-down` cleans up after a killed shell.
