#!/bin/sh
# Writes the code of proto/ again, Go's and Kelp's. It needs protoc,
# protoc-gen-go and protoc-gen-go-grpc on the PATH, and kelp as $KELP:
#
#   nix run .#wrappers-generate
set -eu
cd "$(dirname "$0")"
kelp=${KELP:-kelp}
"$kelp" -C ../../tools/protoc-gen-kelp build -o "${TMPDIR:-/tmp}/protoc-gen-kelp" Main.kelp
protoc -I proto --go_out=. --go_opt=module=example.org/wrappers \
  --go-grpc_out=. --go-grpc_opt=module=example.org/wrappers everything.proto shared.proto
protoc -I proto --plugin="${TMPDIR:-/tmp}/protoc-gen-kelp" --kelp_out=. everything.proto shared.proto
