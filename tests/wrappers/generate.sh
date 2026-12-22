#!/bin/sh
# Writes the code of proto/, Go's and Kelp's, into a directory, by default over
# what is committed. It needs protoc, protoc-gen-go, protoc-gen-go-grpc,
# protoc-gen-kelp and kelp on the PATH:
#
#   nix run .#wrappers-generate
set -eu
cd "$(dirname "$0")"
to=${1:-.}
files="everything.proto shared.proto other/shared.proto"
protoc -I proto --go_out="$to" --go_opt=module=example.org/wrappers \
  --go-grpc_out="$to" --go-grpc_opt=module=example.org/wrappers \
  --kelp_out="$to" $files
kelp fmt "$to/Everything.kelp" "$to/Shared.kelp" "$to/Other/Shared.kelp"
