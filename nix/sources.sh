# Prints the modules of the project in a directory as the steps take them, for a
# project that is made in a build and that nix/sources.nix cannot read:
#
#   sh sources.sh <directory> >sources
set -eu
cd "$1"
find . \( -name '*.kelp' -o -name go.mod \) -type f | sed 's|^\./||' | sort | while read -r file; do
  printf '%d %d\n%s' "$(printf %s "$file" | wc -c)" "$(wc -c <"$file")" "$file"
  cat "$file"
done
