#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
report_sh="$script_dir/trace_report.sh"
failures=0

kernel_lines() {
	cat <<'EOF'
{"MESSAGE":"audit: type=1400 audit(1.2:3): apparmor=\"ALLOWED\" operation=\"open\" class=\"file\" profile=\"xena-prompt\" name=\"/sys/devices/system/cpu/cpu3/cache/index0/level\" pid=10 comm=\"xena-prompt\" requested_mask=\"r\" denied_mask=\"r\" fsuid=1000 ouid=0","PRIORITY":"5"}
{"MESSAGE":"audit: type=1400 audit(1.2:4): apparmor=\"ALLOWED\" operation=\"open\" class=\"file\" profile=\"xena-prompt\" name=\"/sys/devices/system/cpu/cpu7/cache/index0/level\" pid=10 comm=\"xena-prompt\" requested_mask=\"r\" denied_mask=\"r\" fsuid=1000 ouid=0","PRIORITY":"5"}
{"MESSAGE":"audit: type=1400 audit(1.2:5): apparmor=\"DENIED\" operation=\"open\" class=\"file\" profile=\"unconfined//&xena-vault\" name=\"/proc/4242/status\" pid=11 comm=\"python3.12\" requested_mask=\"r\" denied_mask=\"r\" fsuid=1000 ouid=1000","PRIORITY":"5"}
{"MESSAGE":"audit: type=1400 audit(1.2:6): apparmor=\"ALLOWED\" operation=\"mknod\" class=\"file\" profile=\"xena-vault\" name=\"/home/test/.cache/xena/vault/tmp-2026-11-30.log\" pid=11 comm=\"xena-vault\" requested_mask=\"c\" denied_mask=\"c\" fsuid=1000 ouid=1000","PRIORITY":"5"}
{"MESSAGE":"audit: type=1400 audit(1.2:7): apparmor=\"DENIED\" operation=\"capable\" class=\"cap\" profile=\"xena-tokend\" pid=12 comm=\"xena-tokend\" capability=12  capname=\"net_admin\"","PRIORITY":"5"}
{"MESSAGE":"audit: type=1400 audit(1.2:8): apparmor=\"DENIED\" operation=\"open\" class=\"file\" profile=\"/usr/sbin/cupsd\" name=\"/etc/paperspecs\" pid=13 comm=\"cupsd\" requested_mask=\"r\" denied_mask=\"r\" fsuid=0 ouid=0","PRIORITY":"5"}
{"MESSAGE":"audit: type=1400 audit(1.2:13): apparmor=\"STATUS\" operation=\"profile_replace\" info=\"same as current profile, skipping\" profile=\"unconfined\" name=\"xena-prompt\" pid=16 comm=\"apparmor_parser\"","PRIORITY":"5"}
{"MESSAGE":"audit: type=1400 audit(1.2:14): apparmor=\"STATUS\" operation=\"profile_load\" profile=\"xena-prompt\" name=\"xena-prompt\" pid=16 comm=\"apparmor_parser\"","PRIORITY":"5"}
{"MESSAGE":"audit: type=1400 audit(1.2:15): apparmor=\"DENIED\" operation=\"create\" class=\"net\" profile=\"xena-vault\" pid=11 comm=\"xena-vault\" family=\"inet\" sock_type=\"stream\" protocol=6 requested_mask=\"create\" denied_mask=\"create\"","PRIORITY":"5"}
{"MESSAGE":"audit: type=1326 audit(1.2:9): auid=1000 uid=1000 gid=1000 ses=2 subj=xena-prompt pid=10 comm=\"xena-prompt\" exe=\"/usr/local/bin/xena-prompt\" sig=0 arch=c000003e syscall=169 compat=0 ip=0x1 code=0x7ffc0000","PRIORITY":"5"}
{"MESSAGE":"audit: type=1326 audit(1.2:10): auid=1000 uid=1000 gid=1000 ses=2 subj=xena-prompt pid=10 comm=\"xena-prompt\" exe=\"/usr/local/bin/xena-prompt\" sig=0 arch=c000003e syscall=169 compat=0 ip=0x2 code=0x7ffc0000","PRIORITY":"5"}
{"MESSAGE":"audit: type=1326 audit(1.2:11): auid=1000 uid=1000 gid=1000 ses=2 subj=snap pid=14 comm=\"chrome\" exe=\"/opt/chrome\" sig=31 arch=c000003e syscall=169 compat=0 ip=0x3 code=0x80000000","PRIORITY":"5"}
{"MESSAGE":"audit: type=1326 audit(1.2:12): auid=1000 uid=1000 gid=1000 ses=2 subj=xena-tokend pid=15 comm=\"xena-tokend\" exe=\"/usr/local/bin/xena-tokend\" sig=0 arch=c000003e syscall=999 compat=0 ip=0x4 code=0x7ffc0000","PRIORITY":"5"}
EOF
}

user_lines() {
	cat <<'EOF'
{"MESSAGE":"apparmor=\"ALLOWED\" operation=\"dbus_method_call\"  bus=\"session\" path=\"/org/freedesktop/portal/desktop\" interface=\"org.freedesktop.portal.Settings\" member=\"Read\" mask=\"send\" name=\"org.freedesktop.portal.Desktop\" pid=2 label=\"xena-prompt\" peer_pid=3 peer_label=\"unconfined\"","_SYSTEMD_USER_UNIT":"dbus.service","PRIORITY":"5"}
{"MESSAGE":"apparmor=\"ALLOWED\" operation=\"dbus_method_call\"  bus=\"accessibility\" path=\"/org/a11y/atspi/accessible/root\" interface=\"org.a11y.atspi.Socket\" member=\"Embed\" mask=\"send\" name=\"org.a11y.atspi.Registry\" pid=2 label=\"unconfined//&xena-prompt\" peer_pid=4 peer_label=\"unconfined\"","_SYSTEMD_USER_UNIT":"at-spi-dbus-bus.service","PRIORITY":"5"}
{"MESSAGE":"apparmor=\"ALLOWED\" operation=\"dbus_method_call\"  bus=\"session\" path=\"/org/freedesktop/portal/desktop\" interface=\"org.freedesktop.portal.Settings\" member=\"Read\" mask=\"send\" name=\"org.freedesktop.portal.Desktop\" pid=5 label=\"snap.firefox.firefox\" peer_pid=3 peer_label=\"unconfined\"","_SYSTEMD_USER_UNIT":"dbus.service","PRIORITY":"5"}
{"MESSAGE":"{\"time\":\"2026-11-30T10:00:00Z\",\"level\":\"WARN\",\"msg\":\"polling alerts\",\"error\":\"open /var/lib/xena-watch/alerts-2026-11-30.jsonl: permission denied\"}","_SYSTEMD_USER_UNIT":"xena-prompt.service","PRIORITY":"6"}
{"MESSAGE":"{\"time\":\"2026-11-30T10:00:05Z\",\"level\":\"WARN\",\"msg\":\"polling alerts\",\"error\":\"open /var/lib/xena-watch/alerts-2026-11-30.jsonl: permission denied\"}","_SYSTEMD_USER_UNIT":"xena-prompt.service","PRIORITY":"6"}
{"MESSAGE":"{\"time\":\"2026-11-30T10:00:00Z\",\"level\":\"INFO\",\"msg\":\"serving vault gateway\"}","_SYSTEMD_USER_UNIT":"xena-vault.service","PRIORITY":"6"}
{"MESSAGE":[71,116,107,45,87,65,82,78,73,78,71,58,32,110,111,32,100,105,115,112,108,97,121],"_SYSTEMD_USER_UNIT":"xena-prompt.service","PRIORITY":"6"}
{"MESSAGE":"{\"time\":\"2026-11-30T10:00:00Z\",\"level\":\"ERROR\",\"msg\":\"refreshing token\",\"error\":\"pushing token: running token-put in vm: exit status 255\"}","_SYSTEMD_USER_UNIT":"xena-tokend.service","PRIORITY":"6"}
{"MESSAGE":"{\"time\":\"2026-11-30T10:00:00Z\",\"level\":\"ERROR\",\"msg\":\"running xena\",\"error\":\"audit found drift\"}","_SYSTEMD_USER_UNIT":"xena-audit.service","PRIORITY":"6"}
{"MESSAGE":"xena-audit.service: Failed with result 'exit-code'.","USER_UNIT":"xena-audit.service","_SYSTEMD_USER_UNIT":"init.scope","PRIORITY":"4"}
{"MESSAGE":"xena-audit.service: Main process exited, code=exited, status=1/FAILURE","USER_UNIT":"xena-audit.service","_SYSTEMD_USER_UNIT":"init.scope","PRIORITY":"4"}
{"MESSAGE":"{\"time\":\"2026-11-30T10:00:00Z\",\"level\":\"ERROR\",\"msg\":\"running xena\",\"error\":\"reading audit config: permission denied\"}","_SYSTEMD_USER_UNIT":"xena-audit.service","PRIORITY":"6"}
{"MESSAGE":"Started xena-vault.service - Xena vault gateway.","USER_UNIT":"xena-vault.service","_SYSTEMD_USER_UNIT":"init.scope","PRIORITY":"6"}
EOF
}

system_lines() {
	cat <<'EOF'
{"MESSAGE":"xena-proxy.service: Failed with result 'exit-code'.","UNIT":"xena-proxy.service","_SYSTEMD_UNIT":"init.scope","PRIORITY":"4"}
{"MESSAGE":"open /var/lib/xena/cut: read-only file system","_SYSTEMD_UNIT":"xena-cut.service","PRIORITY":"3"}
{"MESSAGE":"/etc/systemd/system/xena-cut.service.d/xena-trace.conf:3: System call fstatat is not known, ignoring.","UNIT":"xena-cut.service","_SYSTEMD_UNIT":"init.scope","PRIORITY":"4"}
{"MESSAGE":"Failed to start xena-audit.service - Xena desktop audit.","UNIT":"xena-audit.service","_SYSTEMD_UNIT":"init.scope","PRIORITY":"3"}
{"MESSAGE":"cupsd failed","_SYSTEMD_UNIT":"cups.service","PRIORITY":"3"}
{"MESSAGE":"apparmor=\"DENIED\" operation=\"dbus_method_call\"  bus=\"system\" path=\"/org/freedesktop/login1\" interface=\"org.freedesktop.login1.Manager\" member=\"Inhibit\" mask=\"send\" name=\"org.freedesktop.login1\" pid=6 label=\"xena-tokend\" peer_pid=1 peer_label=\"unconfined\"","_SYSTEMD_UNIT":"dbus.service","PRIORITY":"5"}
EOF
}

setup() {
	work=$(mktemp -d)
	export FAKE_LOG="$work/fake.log"
	: >"$FAKE_LOG"
	mkdir -p "$work/fakebin"

	cat >"$work/fakebin/journalctl" <<EOF
#!/usr/bin/env bash
echo "journalctl \$*" >>"\$FAKE_LOG"
case " \$* " in
*" -k "*) cat "$work/kernel.json" ;;
*" --user "*) cat "$work/user.json" ;;
*" --system "*) cat "$work/system.json" ;;
esac
EOF
	chmod +x "$work/fakebin/journalctl"

	kernel_lines >"$work/kernel.json"
	user_lines >"$work/user.json"
	system_lines >"$work/system.json"
	printf '%s\n' '#define __NR_read 0' '#define __NR_reboot 169' >"$work/unistd_64.h"
}

teardown() {
	rm -rf "$work"
}

run_report() {
	SUDO="" \
		XENA_UNISTD="$work/unistd_64.h" \
		PATH="$work/fakebin:$PATH" \
		"$report_sh" "$@"
}

fail() {
	echo "  $*" >&2
	return 1
}

test_report_lists_items_grouped_by_service() {
	local got want

	want=$(
		cat <<'EOF'
error xena-audit running xena: reading audit config: permission denied
error xena-cut open /var/lib/xena/cut: read-only file system
apparmor xena-prompt dbus accessibility /org/a11y/atspi/accessible/root org.a11y.atspi.Socket Embed unconfined
apparmor xena-prompt dbus session /org/freedesktop/portal/desktop org.freedesktop.portal.Settings Read unconfined
apparmor xena-prompt file open /sys/devices/system/cpu/cpu*/cache/index0/level r
error xena-prompt Gtk-WARNING: no display
error xena-prompt polling alerts: open /var/lib/xena-watch/alerts-*.jsonl: permission denied
seccomp xena-prompt reboot
error xena-proxy xena-proxy.service: Failed with result 'exit-code'.
apparmor xena-tokend cap capable net_admin
apparmor xena-tokend dbus system /org/freedesktop/login1 org.freedesktop.login1.Manager Inhibit unconfined
seccomp xena-tokend syscall-999
apparmor xena-vault file mknod /home/test/.cache/xena/vault/tmp-*.log c
apparmor xena-vault file open /proc/@{pid}/status r
apparmor xena-vault net create inet stream
EOF
	)

	got=$(run_report "2026-11-30 10:00:00")

	[[ "$got" == "$want" ]] || fail $'got:\n'"$got"$'\nwant:\n'"$want"
}

test_report_reads_every_journal_since() {
	run_report "2026-11-30 10:00:00" >/dev/null

	grep -qxF -- "journalctl -k --since 2026-11-30 10:00:00 -o json --no-pager" "$FAKE_LOG" || fail "kernel log not read"
	grep -qxF -- "journalctl --user --since 2026-11-30 10:00:00 -o json --no-pager" "$FAKE_LOG" || fail "user log not read"
	grep -qxF -- "journalctl --system --since 2026-11-30 10:00:00 -o json --no-pager" "$FAKE_LOG" ||
		fail "system log not read"
}

test_report_prints_nothing_when_clean() {
	local got

	: >"$work/kernel.json"
	: >"$work/user.json"
	: >"$work/system.json"

	got=$(run_report "2026-11-30 10:00:00")

	[[ -z "$got" ]] || fail "got '$got', want nothing"
}

test_report_fails_when_kernel_dropped_lines() {
	local got status=0

	printf '%s\n' \
		'{"MESSAGE":"kauditd_printk_skb: 293 callbacks suppressed","PRIORITY":"4"}' \
		'{"MESSAGE":"kauditd_printk_skb: 7 callbacks suppressed","PRIORITY":"4"}' >"$work/kernel.json"
	: >"$work/user.json"
	: >"$work/system.json"

	got=$(run_report "2026-11-30 10:00:00") || status=$?

	[[ "$got" == "dropped kernel 300 log lines, so this report is incomplete" ]] || fail "got '$got'"
	[[ $status -ne 0 ]] || fail "report succeeded, want failure"
}

test_report_fails_when_journal_fails() {
	printf '#!/usr/bin/env bash\nexit 1\n' >"$work/fakebin/journalctl"

	if run_report "2026-11-30 10:00:00" >/dev/null 2>&1; then
		fail "report succeeded, want failure"
	fi
}

test_report_needs_since() {
	if run_report >/dev/null 2>&1; then
		fail "report succeeded without a start time"
	fi
}

run_test() {
	local name=$1

	setup

	local status=0
	set +e
	(
		set -e
		"$name"
	)
	status=$?
	set -e

	if [[ $status -eq 0 ]]; then
		echo "PASS $name"
	else
		echo "FAIL $name"
		failures=$((failures + 1))
	fi
	teardown
}

tests=(
	test_report_lists_items_grouped_by_service
	test_report_reads_every_journal_since
	test_report_prints_nothing_when_clean
	test_report_fails_when_kernel_dropped_lines
	test_report_fails_when_journal_fails
	test_report_needs_since
)

for t in "${tests[@]}"; do
	run_test "$t"
done

if [[ $failures -gt 0 ]]; then
	echo "$failures test(s) failed"
	exit 1
fi
