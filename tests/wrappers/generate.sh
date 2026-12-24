#!/bin/sh
# Writes the code of proto/, Go's and Kelp's, into a directory, and the modules of
# Google's messages, which come with Kelp, into another, by default over what is
# committed. It needs protoc, protoc-gen-go, protoc-gen-go-grpc,
# protoc-gen-kelp and kelp on the PATH:
#
#   nix run .#wrappers-generate
set -eu
cd "$(dirname "$0")"
to=${1:-.}
library=${2:-../../lib}
files="everything.proto known.proto shared.proto typed.proto other/shared.proto"
protoc -I proto --go_out="$to" --go_opt=module=example.org/wrappers \
  --go-grpc_out="$to" --go-grpc_opt=module=example.org/wrappers $files
protoc -I proto --kelp_out="$to" --kelp_opt=types=proto/typed.types $files
kelp fmt "$to/Everything.kelp" "$to/Known.kelp" "$to/Shared.kelp" "$to/Typed.kelp" "$to/Other"
# All of Google's in proto3.
google=
for name in any api duration empty field_mask source_context struct timestamp type wrappers; do
  google="$google google/protobuf/$name.proto"
done
protoc --kelp_out="$library" $google
kelp fmt "$library/Lib/Protobuf"
