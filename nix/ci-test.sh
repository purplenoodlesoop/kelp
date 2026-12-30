# ci-test.sh <ci.sh>: which artifacts ci.sh takes for a part that has passed.
set -euo pipefail
script=$1
mkdir bin
cat >bin/nix <<'END'
#!/bin/sh
echo '{"rest":"k1","tools":"k2"}'
END
cat >bin/gh <<'END'
#!/bin/sh
echo "$*" >>asked
case $* in
*actions/caches*) cat caches ;;
*name=kept-ubuntu-latest-rest-k1*) cat answer ;;
*) echo '{"artifacts":[]}' ;;
esac
END
chmod +x bin/*
export PATH=$PWD/bin:$PATH GITHUB_REPOSITORY=some/project GITHUB_REF=refs/heads/main
echo '{"actions_caches":[]}' >caches

artifact() { printf '{"expired":%s,"workflow_run":{"id":%s,"repository_id":1,"head_repository_id":%s}}' "$@"; }
# holds <which list> <the runs that it names>
holds() {
  bash "$script" plan ubuntu-latest 2>/dev/null >told
  got=$(sed -n "s/^$1=//p" told | jq -r 'map("\(.part):\(.by)") | join(" ")')
  [ "$got" = "$2" ] || { echo "$1, expected: $2"; echo "$1, got:      $got"; exit 1; }
}

fork=$(artifact false 7 2)
gone=$(artifact false 6 null)
expired=$(artifact true 8 1)
ours=$(artifact false 9 1)

echo "{\"artifacts\":[$fork,$gone,$expired,$ours]}" >answer
holds take "rest:9"
holds due "tools:"
# It is taken over once, and is not due either when it is there.
echo '{"actions_caches":[{"key":"kept-ubuntu-latest-rest-k1"}]}' >caches
holds take ""
holds due "tools:"

echo "{\"artifacts\":[$fork,$gone,$expired]}" >answer
holds take ""
holds due "rest: tools:"

# GitHub answers with nothing, or not at all.
echo '{}' >answer
holds due "rest: tools:"
rm answer
holds due "rest: tools:"

# On a machine that nobody knows nothing is said to have passed.
if bash "$script" plan ubuntu-latest amiga >/dev/null 2>&1; then
  echo "an unknown machine was accepted"
  exit 1
fi
