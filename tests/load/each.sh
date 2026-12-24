#!/bin/bash
# What one request costs the server: bytes and number of allocations, and
# processor time, for examples/uptime in both builds and the same service in
# plain Go. These hold on a busy machine, unlike the rates of run.sh.
#   bash tests/load/each.sh
set -e
D=$(cd "$(mktemp -d)" && pwd -P); trap 'kill $P 2>/dev/null || true; rm -rf "$D"' EXIT
cat > "$D/prof.go" <<'G'
package main

import (
	"net/http"
	_ "net/http/pprof"
)

func init() { go http.ListenAndServe("127.0.0.1:18938", nil) }
G
go build -o "$D/load" ./tests/load/load
mkdir "$D/plain"; cp tests/load/plain/main.go "$D/prof.go" "$D/plain/"
go build -o "$D/go" "$D/plain/main.go" "$D/plain/prof.go"
# The Kelp program has it as a Go package of its own.
cp -r examples/uptime "$D/src"
mkdir "$D/src/prof"; sed 's/^package main/package prof/' "$D/prof.go" > "$D/src/prof/prof.go"
awk '/^import/ && !done { print "import go \"example.org/uptime/prof\" as Prof"; done = 1 } 1' \
  examples/uptime/Main.kelp > "$D/src/Main.kelp"
for build in development release; do
  output=default; [ $build = release ] && output=release
  ln -s "$(nix build --impure --no-link --print-out-paths --expr "
    ((builtins.getFlake \"git+file://$PWD\").lib.project { src = $D/src; main = \"Main\"; }).packages.\${builtins.currentSystem}.$output")/bin/uptime" "$D/$build"
done
allocated() { curl -s "http://127.0.0.1:18938/debug/pprof/allocs?debug=1" | awk '/^# (Mallocs|TotalAlloc) =/{printf "%s ", $4}'; }
cpu() { ps -o time= -p $P | awk -F'[:.]' '{print ($1*60+$2)*100+$3}'; }
for s in go development release; do
  UPTIME_LISTEN=127.0.0.1:18931 UPTIME_FILE="$D/sites.json" "$D/$s" 2>/dev/null & P=$!
  curl -s -o "$D/out" --retry 20 --retry-connrefused --retry-delay 1 http://127.0.0.1:18931/health
  for request in "GET /health" "DELETE /sites/0" "POST" "GET /sites"; do
    if [ "$request" = POST ]; then
      for i in $(seq 100); do curl -s -o "$D/out" -XPOST http://127.0.0.1:18931/sites -d '{"url":"http://127.0.0.1:1/","everySeconds":100000}'; done
      sleep 1; continue
    fi
    set -- $request
    a=$(allocated); c=$(cpu)
    line=$("$D/load" 3 16 $1 http://127.0.0.1:18931$2)
    echo "$a $(allocated) ${line##*requests } $c $(cpu)" | awk -v n="$s $request" \
      '{printf "%-28s %7.0f bytes %5.0f allocations %4.0f us (%d requests)\n", n, ($3-$1)/$5, ($4-$2)/$5, ($7-$6)*10000/$5, $5}'
  done
  kill $P; wait $P 2>/dev/null || true; rm -f "$D/sites.json"
done
