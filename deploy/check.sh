#!/usr/bin/env bash
# Starts everything from nothing with the image built from this source, and then
# upgrades it, backs it up, throws it away and restores it. What has to be found
# again each time is a file, which lies in the storage, and the key of a Space,
# which is in the database and sealed with the core's own key: together they need
# all three volumes, and no model. A container for agents is made as well, from the
# image built from this source, and taken away as the guide has it.
#
# The commands are not here. They are read out of README.md and docs/guide.md and
# run as they are, so that nobody is told to do what was never tried.
#
# Several may run at once: each has a project, images and a port of its own, and
# leaves nothing but Docker's build cache.
set -euo pipefail
cd "$(dirname "$0")/.."
repository=$PWD
export COMPOSE_PROJECT_NAME=letterati-test-release-$$
image=ghcr.io/letterati/letterati
machine=ghcr.io/letterati/machine
version=0.0.0-test-release.$$
work=$(mktemp -d)

cleanup() {
  status=$?
  trap - EXIT
  set +e
  cd "$repository"
  if [ $status != 0 ]; then
    docker compose logs --tail 40
    echo "FAILED: $step" >&2
  fi
  docker compose down --volumes --remove-orphans >/dev/null 2>&1
  of=label=letterati.keeper=$COMPOSE_PROJECT_NAME-machine
  docker ps -aq --filter $of | xargs -r docker rm -f >/dev/null
  docker volume ls -q --filter $of | xargs -r docker volume rm >/dev/null
  docker network ls -q --filter $of | xargs -r docker network rm >/dev/null
  docker image rm $image:$version $image:$version.next $machine:$version >/dev/null 2>&1
  rm -rf "$work"
  exit $status
}
trap cleanup EXIT

step() { step=$*; echo "== $*"; }

# blocks FILE [HEADING] prints the shell commands in a document, all or those
# under a heading. A line of its own parts the blocks.
blocks() {
  awk -v want="${2:-}" '
    /^```sh$/ { code = 1; if (want == "" || here == want) print "#"; next }
    /^```$/ { code = 0; next }
    code { if (want == "" || here == want) print; next }
    /^#+ / { here = $0; sub(/^#+ /, "", here) }
  ' "$1"
}

# documented HEADING N runs the Nth block under a heading, which only one of the
# two documents has.
documented() {
  local commands
  commands=$(for each in README docs/guide; do blocks "$repository/$each.md" "$1"; done | awk -v n="$2" '/^#$/ { at++; next } at == n')
  [ -n "$commands" ] || { echo "README.md and docs/guide.md have no block $2 under $1" >&2; return 1; }
  echo "$commands" | sed 's/^/   $ /' >&2
  bash -euo pipefail -c "$commands"
}

address() { echo "http://$(docker compose port core 7880)"; }
web() { curl -fsS --max-time 20 -b "$work/cookies" -c "$work/cookies" "$@"; }
call() { web -H 'Content-Type: application/json' -d "$2" "$(address)/rpc/letterati.v1.$1"; }
field() { sed -nE "s/.*\"$1\": ?\"([^\"]*)\".*/\1/p"; }

# eventually COMMAND... waits until it succeeds, for a minute.
eventually() {
  for _ in $(seq 60); do
    if "$@" >/dev/null 2>"$work/why"; then return; fi
    sleep 1
  done
  cat "$work/why" >&2
  return 1
}
healthy() { web "$(address)/healthz"; }
keep_file() { web --data-binary "@$work/sent" "$(address)/files/?name=sent" > "$work/file.json"; }
same_file() { web -o "$work/got" "$(address)/files/$file" && cmp "$work/sent" "$work/got"; }
# The host does not answer. That it was tried at all means that the core could
# open the Space's private key.
same_space() {
  call SpaceService/ListSpaces '{}' > "$work/spaces.json"
  [ "$(field publicKey < "$work/spaces.json")" = "$key" ] && grep -q SPACE_STATE_FAILED "$work/spaces.json"
}
# The only one that can be connected.
container_there() { call SpaceService/ListSpaces '{}' | grep -q SPACE_STATE_CONNECTED; }
in_container() { docker exec "$(docker ps -q --filter label=letterati.keeper=$COMPOSE_PROJECT_NAME-machine)" "$@"; }
all_there() {
  eventually healthy
  eventually same_file
  eventually same_space
  eventually container_there
}

step both languages have the same commands
for each in README docs/guide; do
  diff <(blocks $each.md | sed 's/ *#.*//') <(blocks $each.zh-Hans.md | sed 's/ *#.*//')
done

step build the images
docker build --tag $image:$version --build-arg VERSION=$version .
docker build --tag $machine:$version deploy/machine

step start from nothing, with the files of a release
mkdir "$work/letterati"
sh deploy/release-files.sh $version "$work/letterati"
cd "$work/letterati"
# Docker chooses the port. Our own images are only here, and there is no need to
# ask for the others again.
cat > compose.override.yaml <<'YAML'
services:
  core:
    pull_policy: never
    ports: !override ["127.0.0.1::7880"]
  keeper:
    pull_policy: never
  postgres:
    pull_policy: missing
  storage:
    pull_policy: missing
YAML
documented "Run it" 2 > "$work/code"
eventually healthy
[ "$(docker compose exec -T core letterati version)" = $version ]

step log in, and leave something
call AuthService/Login "{\"code\": \"$(cat "$work/code")\"}" >/dev/null
head -c 3000000 /dev/urandom > "$work/sent"
eventually keep_file
file=$(field id < "$work/file.json")
call SpaceService/CreateSpace '{"place": {"name": "Attic", "host": "127.0.0.1", "port": 1, "user": "nobody"}}' >/dev/null
key=$(call SpaceService/ListSpaces '{}' | field publicKey)
[ -n "$file" ] && [ -n "$key" ]
call SpaceService/CreateContainer '{"name": "Workshop"}' >/dev/null
all_there
in_container sh -c 'echo stays > ~/kept'

step upgrade
docker tag $image:$version $image:$version.next
sed "s|:$version\$|:$version.next|" compose.yaml > "$work/next"
cp "$work/next" compose.yaml
documented Upgrade 1
[ "$(docker compose ps --format '{{.Image}}' core)" = $image:$version.next ]
all_there

step back up
documented "Back up and restore" 1
all_there

step throw everything away
cp -R backup "$work/restored"
docker compose down --volumes
[ "$(in_container sh -c 'cat ~/kept')" = stays ]
documented Machines 1
[ -z "$(docker ps -aq --filter label=letterati.keeper=$COMPOSE_PROJECT_NAME-machine)" ]
cd "$work/restored"
rm -r "$work/letterati"

step restore
documented "Back up and restore" 2
all_there

echo "== all of it was there each time"
