#!/usr/bin/env bash
# Runs a command under a low-end or mid-range machine emulation (plans/06 section 2.8).
#
#   lowend-run.sh [--print] low|mid [--] command [args...]
#
# low  2 CPUs,  150% CPU quota,  6 GiB memory, 1 GiB swap, GOMAXPROCS=2
# mid  8 CPUs,  600% CPU quota, 14 GiB memory, 2 GiB swap, GOMAXPROCS=6
#      (clamped to this machine's CPU count)
#
# The command gets OMNIVIEW_PERF_EMULATE=<profile>. A development host then reports that
# tier with omniview.machine.emulated=true; a release host ignores the variable.
# --print shows what would run and changes nothing.
set -eu

print_only=false
if [ "${1:-}" = "--print" ]; then
  print_only=true
  shift
fi
profile="${1:-}"
[ $# -gt 0 ] && shift
[ "${1:-}" = "--" ] && shift
if [ $# -eq 0 ]; then
  echo "usage: lowend-run.sh [--print] low|mid [--] command [args...]" >&2
  exit 2
fi

case "$profile" in
  low) want_cpus=2; quota=150; mem=6G; swap=1G; gomaxprocs=2 ;;
  mid) want_cpus=8; quota=600; mem=14G; swap=2G; gomaxprocs=6 ;;
  *) echo "lowend-run: PROFILE must be low or mid, not '$profile'" >&2; exit 2 ;;
esac

host_os="$(uname -s)"
available="$( (nproc 2>/dev/null || sysctl -n hw.logicalcpu 2>/dev/null) || echo "$want_cpus")"
cpus=$(( want_cpus < available ? want_cpus : available ))
if [ $(( quota )) -gt $(( cpus * 100 )) ]; then quota=$(( cpus * 100 )); fi
if [ "$gomaxprocs" -gt "$cpus" ]; then gomaxprocs="$cpus"; fi
cpu_list="0-$(( cpus - 1 ))"
[ "$cpus" -eq 1 ] && cpu_list="0"

export OMNIVIEW_PERF_EMULATE="$profile"
export GOMAXPROCS="$gomaxprocs"

case "$host_os" in
  Linux)
    for tool in systemd-run; do
      command -v "$tool" >/dev/null 2>&1 || { echo "lowend-run: $tool not found; the Linux emulation needs systemd" >&2; exit 1; }
    done
    uid="$(id -u)"
    manager="/sys/fs/cgroup/user.slice/user-${uid}.slice/user@${uid}.service"
    if ! $print_only; then
      if [ ! -f /sys/fs/cgroup/cgroup.controllers ]; then
        echo "lowend-run: cgroup v2 is not mounted at /sys/fs/cgroup; boot with systemd.unified_cgroup_hierarchy=1" >&2
        exit 1
      fi
      if [ ! -r "$manager/cgroup.controllers" ]; then
        echo "lowend-run: no systemd user manager for uid $uid; log in with a systemd session or run 'loginctl enable-linger $(id -un)'" >&2
        exit 1
      fi
      controllers=" $(cat "$manager/cgroup.controllers") "
      for need in cpu memory; do
        case "$controllers" in
          *" $need "*) ;;
          *) echo "lowend-run: cgroup v2 controller '$need' is not delegated to your user manager. Add a drop-in with 'Delegate=cpu memory cpuset' to user@.service (systemctl edit user@.service), then log in again." >&2; exit 1 ;;
        esac
      done
    fi
    scope=(systemd-run --user --scope --quiet -p "CPUQuota=${quota}%" -p "MemoryMax=${mem}" -p "MemorySwapMax=${swap}")
    pin=()
    if $print_only || case "${controllers:-}" in *" cpuset "*) true ;; *) false ;; esac; then
      scope+=(-p "AllowedCPUs=${cpu_list}")
    else
      # Without cpuset delegation systemd drops AllowedCPUs without an error; pin with the scheduler instead.
      echo "lowend-run: cpuset is not delegated; pinning to CPUs ${cpu_list} with taskset" >&2
      command -v taskset >/dev/null 2>&1 || { echo "lowend-run: taskset not found" >&2; exit 1; }
      pin=(taskset -c "$cpu_list")
    fi
    if $print_only; then
      echo "OMNIVIEW_PERF_EMULATE=$profile GOMAXPROCS=$gomaxprocs ${scope[*]} $*"
      exit 0
    fi
    exec "${scope[@]}" ${pin[@]+"${pin[@]}"} "$@"
    ;;
  Darwin)
    echo "lowend-run: macOS has no hard CPU or memory limits. The host runs with 'taskpolicy -c background' (lowest QoS clamp)." >&2
    echo "lowend-run: caveat: WebKit's WebContent process is not a child of the host and is not throttled; the webview runs at full speed." >&2
    if $print_only; then
      echo "OMNIVIEW_PERF_EMULATE=$profile GOMAXPROCS=$gomaxprocs taskpolicy -c background $*"
      exit 0
    fi
    exec taskpolicy -c background "$@"
    ;;
  *)
    echo "lowend-run: low-end emulation is not supported on $host_os yet" >&2
    exit 1
    ;;
esac
