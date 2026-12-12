#!/usr/bin/env bash
set -euo pipefail

sudo_cmd=${SUDO-sudo}
unistd=${XENA_UNISTD:-/usr/include/x86_64-linux-gnu/asm/unistd_64.h}

if [[ $# -ne 1 || -z "$1" ]]; then
	echo "usage: trace_report.sh SINCE" >&2
	exit 2
fi

since=$1

as_root() {
	if [[ -n "$sudo_cmd" ]]; then
		"$sudo_cmd" "$@"
	else
		"$@"
	fi
}

journal=$(mktemp)
trap 'rm -f "$journal"' EXIT

{
	as_root journalctl -k --since "$since" -o json --no-pager
	journalctl --user --since "$since" -o json --no-pager
	as_root journalctl --system --since "$since" -o json --no-pager
} >"$journal"

report=$(python3 -I - "$unistd" "$journal" <<'PY' | LC_ALL=C sort -u | LC_ALL=C sort -s -k2,2
import json
import re
import sys

FIELD = re.compile(r'(\w+)=("([^"]*)"|\S+)')
PROBLEM = re.compile(r"warn|error|critical|fail|denied|not permitted|read-only", re.IGNORECASE)
SLOG_PROBLEM = {"WARN", "ERROR"}
EXPECTED = {
    "error xena-tokend refreshing token: pushing token: running token-put in vm: exit status 255",
    "error xena-audit running xena: audit found drift",
    "error xena-audit Failed to start xena-audit.service - Xena desktop audit.",
    "error xena-audit xena-audit.service: Failed with result 'exit-code'.",
    "error xena-audit xena-audit.service: Main process exited, code=exited, status=1/FAILURE",
}
SUPPRESSED = re.compile(r"kauditd_printk_skb: (\d+) callbacks suppressed")
TRACE_DROP_IN = re.compile(r"xena-trace\.conf:\d+: System call \S+ is not known, ignoring")

syscalls = {}
try:
    with open(sys.argv[1]) as f:
        for line in f:
            m = re.match(r"#define __NR_(\w+) (\d+)$", line.strip())
            if m:
                syscalls[m.group(2)] = m.group(1)
except OSError:
    pass


def fields(text):
    return {m.group(1): m.group(3) if m.group(3) is not None else m.group(2) for m in FIELD.finditer(text)}


def service(label):
    for part in label.split("//&"):
        part = part.split("//")[0]
        if part.startswith("xena-"):
            return part
    return None


def collapse(text):
    text = re.sub(r"/proc/\d+/", "/proc/@{pid}/", text)
    text = re.sub(r"cpu\d+", "cpu*", text)
    return re.sub(r"\d{4}-\d{2}-\d{2}", "*", text)


def apparmor(text):
    f = fields(text)
    name = service(f.get("profile") or f.get("label") or "")
    if name is None:
        return None

    operation = f.get("operation", "-")
    kind = f.get("class", "")
    if operation.startswith("dbus"):
        parts = ["dbus", f.get("bus"), f.get("path"), f.get("interface"), f.get("member"), f.get("peer_label")]
    elif kind == "cap":
        parts = ["cap", operation, f.get("capname")]
    elif kind == "net":
        parts = ["net", operation, f.get("family"), f.get("sock_type")]
    elif kind == "file" or "requested_mask" in f:
        parts = ["file", operation, f.get("name"), f.get("requested_mask")]
    else:
        parts = [kind or "-", operation, f.get("name") or f.get("peer")]

    return " ".join(["apparmor", name] + [p if p else "-" for p in parts])


def seccomp(text):
    f = fields(text)
    if f.get("code") != "0x7ffc0000":
        return None

    number = f.get("syscall", "")
    return " ".join(["seccomp", f.get("comm", "-"), syscalls.get(number, "syscall-" + number)])


def unit_error(entry, text):
    unit = next(
        (entry[k] for k in ("USER_UNIT", "UNIT", "_SYSTEMD_USER_UNIT", "_SYSTEMD_UNIT") if entry.get(k)),
        "",
    )
    if not unit.startswith("xena-") or TRACE_DROP_IN.search(text):
        return None

    try:
        record = json.loads(text)
    except ValueError:
        record = None

    if isinstance(record, dict):
        if record.get("level") not in SLOG_PROBLEM:
            return None
        text = record.get("msg", "")
        if record.get("error"):
            text += ": " + str(record["error"])
    elif int(entry.get("PRIORITY", "6")) > 4 and not PROBLEM.search(text):
        return None

    return " ".join(["error", unit.removesuffix(".service"), text])


dropped = 0
with open(sys.argv[2]) as f:
    for line in f:
        try:
            entry = json.loads(line)
        except ValueError:
            continue

        text = entry.get("MESSAGE", "")
        if isinstance(text, list):
            text = bytes(text).decode(errors="replace")
        if not isinstance(text, str):
            continue

        suppressed = SUPPRESSED.search(text)
        if suppressed:
            dropped += int(suppressed.group(1))
            continue

        if 'apparmor="ALLOWED"' in text or 'apparmor="DENIED"' in text:
            item = apparmor(text)
        elif "apparmor=" in text:
            item = None
        elif "type=1326" in text:
            item = seccomp(text)
        else:
            item = unit_error(entry, text)

        if item:
            item = collapse(" ".join(item.split()))
            if item not in EXPECTED:
                print(item)

if dropped:
    print(f"dropped kernel {dropped} log lines, so this report is incomplete")
PY
)

if [[ -n "$report" ]]; then
	printf '%s\n' "$report"
fi

if grep -q '^dropped ' <<<"$report"; then
	exit 1
fi
