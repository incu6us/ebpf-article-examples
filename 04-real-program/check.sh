#!/bin/sh
# Builds the program in the probe container of the lab, runs its tests as root
# and runs it against the orders service.
# SAVE=1 ./check.sh also keeps the raw output of every step in images/src/.
set -eu
. "$(dirname "$0")/../lab/lib.sh"
in_dir() { dc exec -T -w /series/04-real-program -e SAVE="${SAVE:-}" probe sh -c "$1"; }

lab_up

in_dir "go generate ./... 2>&1 && go vet ./... 2>&1 && go build -o /tmp/tcpwait . 2>&1" > "$OUT" && echo "ok    go generate, go vet and go build" || { echo "FAIL  build"; cat "$OUT"; fail=1; }

in_dir "go test -count=1 -v ./... 2>&1" > "$OUT" || true
keep go-test
expect '^ok  	tcpwait' "go test: the wait is measured, a full ring buffer drops events, the verifier refuses four broken programs"

case $ARCH in x86_64) target=x86 ;; *) target=arm64 ;; esac
in_dir "clang -O2 -g -target bpf -D__TARGET_ARCH_$target -c bpf/big_stack.c -o /dev/null 2>&1" > "$OUT" || true
keep big-stack
expect 'Looks like the BPF stack limit is exceeded' "big_stack.c: clang refuses 600 bytes of stack"

orders=$(dc exec -T probe pgrep -xn orders)
run "/tmp/tcpwait -pid $orders" 3
keep tcpwait
n=$(grep -Ec '^remote port (5432: waited 1[7-9][0-9]|8443: waited 12[0-3][0-9]) ms$' "$OUT" || true)
if [ "$n" = 6 ]; then echo "ok    tcpwait: three requests, three waits of about 180 ms and three of about 1,200 ms"; else echo "FAIL  tcpwait: expected 6 lines, got $n"; cat "$OUT"; fail=1; fi
reject '^remote port [0-9]{5}:' "tcpwait: no line for a reused socket address"
expect '^dropped events: 0$' "tcpwait: nothing dropped"

rm -f "$OUT" "$RESP"
exit $fail
