#!/bin/sh
# Writes the code of proto/, Go's and Kelp's, into a directory, by default over
# what is committed. It needs protoc, protoc-gen-go, protoc-gen-go-grpc,
# protoc-gen-kelp and kelp on the PATH:
#
#   nix run .#wrappers-generate
set -eu
cd "$(dirname "$0")"
to=${1:-.}
files="everything.proto known.proto shared.proto typed.proto other/shared.proto"
protoc -I proto --go_out="$to" --go_opt=module=example.org/wrappers \
  --go-grpc_out="$to" --go-grpc_opt=module=example.org/wrappers $files
# Go has the messages of Google's in a library, Kelp writes them like others.
for name in any duration field_mask struct timestamp wrappers; do
  files="$files google/protobuf/$name.proto"
done
protoc -I proto --kelp_out="$to" --kelp_opt=types=proto/typed.types $files
kelp fmt "$to/Everything.kelp" "$to/Known.kelp" "$to/Shared.kelp" "$to/Typed.kelp" "$to/Other" "$to/Google"
