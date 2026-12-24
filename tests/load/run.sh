#!/bin/sh
# Compares examples/uptime with the same service in plain Go: sh tests/load/run.sh
set -e
D=$(cd "$(mktemp -d)" && pwd -P); trap 'kill $A $B 2>/dev/null || true; rm -rf "$D"' EXIT
go build -o "$D/plain" ./tests/load/plain
go build -o "$D/load" ./tests/load/load
ln -s "$(nix build --no-link --print-out-paths ./examples/uptime --override-input kelp . --no-write-lock-file)/bin/uptime" "$D/uptime"
UPTIME_LISTEN=127.0.0.1:18931 UPTIME_FILE="$D/a.json" "$D/uptime" 2>"$D/a.log" & A=$!
UPTIME_LISTEN=127.0.0.1:18932 UPTIME_FILE="$D/b.json" "$D/plain" 2>"$D/b.log" & B=$!
sleep 1
one() { # name pid port label connections method path
  before=$(cpu $2)
  line=$("$D/load" 3 $5 $6 http://127.0.0.1:$3$7)
  echo "  $1 $line, $(( ($(cpu $2) - before) * 10000 / ${line##*requests } )) us of processor each"
}
both() { # label connections method path
  echo "$1"
  for round in 1 2 3; do
    one kelp $A 18931 "$@"
    one go $B 18932 "$@"
  done
}
# Processor time in ticks of 10 ms, which says more than the rate on a busy machine.
cpu() { awk '{print $14 + $15}' /proc/$1/stat; }
uptime
both "GET /health, 1 connection" 1 GET /health
both "GET /health, 64" 64 GET /health
both "DELETE of no site, through the owner, 64" 64 DELETE /sites/0
for p in 18931 18932; do
  for i in $(seq 100); do curl -s -o "$D/out" -XPOST http://127.0.0.1:$p/sites -d '{"url":"http://127.0.0.1:1/","everySeconds":100000}'; done
  sleep 1; echo "/sites on $p: $(curl -s http://127.0.0.1:$p/sites | wc -c) bytes"
done
both "GET /sites with 100 sites, 64" 64 GET /sites
grep VmHWM /proc/$A/status /proc/$B/status || true
uptime
