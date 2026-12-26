#!/bin/bash
# The only thing that the keys of null may run on the server:
#
#   remote.sh read      for the read key: status, logs, pending
#   remote.sh deploy    for the deploy key: everything
#
# What is asked for comes from the network as text, in SSH_ORIGINAL_COMMAND. It is
# compared with a fixed list and never executed. This file lies in the folder of the app,
# next to .env, and works only there.
#
# Exit codes: 0 good, 1 failed and what ran before still runs, 2 refused, 3 failed and
# nothing runs. Everything can be repeated after a lost connection.
set -u
umask 077
export LC_ALL=C PATH=/usr/local/bin:/usr/bin:/bin
unset HOME
HOME=~ # of the account, whatever the caller had set
cd -P -- "$(dirname -- "$0")" || exit 2
base=$PWD

VERSION='([0-9]{8}-[0-9]{6}-[0-9a-f]{7,12})'
MAX_BYTES=200000000 # of an uploaded binary
KEEP=5              # releases, besides the live and the previous one
START_SECONDS=20    # for a version to answer; connecting to the database may take 10
WATCH_SECONDS=5     # that it then has to stay up
STOP_SECONDS=20     # for the app to end by itself; it needs up to 17

# The app gets the same few variables here as from run.sh, and the rest from .env.
clean=(env -i "PATH=$PATH" "HOME=$HOME" LC_ALL=C LOG_FILE=logs/app.log)

say() { echo "$*" >&2; }
fail() { say "$*"; exit 1; }
refuse() { say "refused: $*"; exit 2; }

# printable drops what could control the terminal of the reader.
printable() { tr -d '\000-\010\013-\037\177'; }

# ---- What is there ----

live() { [[ $(readlink app) =~ ^releases/$VERSION/app$ ]] && echo "${BASH_REMATCH[1]}"; }
previous() { [[ $(cat previous 2>/dev/null) =~ ^$VERSION$ ]] && echo "${BASH_REMATCH[1]}"; }

# releases lists the versions, the last uploaded first. The names have the time of the
# computer that built them, which may be wrong, so they do not decide.
releases() {
  local name
  while read -r _ name; do
    [[ $name =~ ^$VERSION$ ]] && echo "$name"
  done < <(find releases -mindepth 1 -maxdepth 1 -type d -printf '%T@ %f\n' 2>/dev/null | sort -rn)
}

# processes prints the IDs of processes of this app: another one may be in the account.
processes() {
  local pid
  for pid in $(pgrep -u "$UID" -xf "$1"); do
    [ "$(readlink "/proc/$pid/cwd")" = "$base" ] && echo "$pid"
  done
}
mains() { processes '\./app serve'; }                             # started by run.sh
helpers() { processes 'releases/[^/ ]+/app serve --no-jobs'; }    # started below

alive() { kill -0 "$1" 2>/dev/null; }

# healthy <port> <version>
healthy() {
  local answer
  answer=$(curl -q -s -f -m 2 --noproxy '*' "http://127.0.0.1:$1/health") || return 1
  [[ $answer == *'"ok":true'* && $answer == *"\"version\":\"$2\""* ]]
}

# listens <pid> <port>: during a switch several processes have the port, so an answer
# does not tell whether this one is ready.
listens() {
  local socket sockets port
  printf -v port ':%04X$' "$2"
  sockets=$(awk -v port="$port" '$4 == "0A" && $2 ~ port { print $10 }' /proc/net/tcp 2>/dev/null)
  if [ -z "$sockets" ]; then # some servers hide this list
    (($(ps -o etimes= -p "$1" || echo 0) >= 3))
    return
  fi
  for socket in $sockets; do
    find "/proc/$1/fd" -lname "socket:\[$socket\]" 2>/dev/null | grep -q . && return 0
  done
  return 1
}

# stays <pid> <port> <version>: it does not end within the first seconds.
stays() {
  local i
  for ((i = 0; i < WATCH_SECONDS * 5; i++)); do
    alive "$1" || return 1
    sleep .2
  done
  healthy "$2" "$3"
}

# ---- Steps ----

# lock lets one command at a time change something, and waits up to $1 seconds for that.
# From here on a lost connection does not end this script, so nothing stops half way.
lock() {
  exec 9>> deploy.lock || fail "cannot write to the folder of the app; is the disk full?"
  flock -w "$1" 9 || refuse "another deploy is running, try again when it is done"
  trap : PIPE HUP INT TERM
}

need() { [ -x "releases/$1/app" ] || refuse "version $1 is not on the server, upload it first"; }

# app <seconds> <version> <arguments>
app() {
  local seconds=$1 version=$2
  shift 2
  timeout -k "$STOP_SECONDS" "$seconds" "${clean[@]}" "releases/$version/app" "$@" < /dev/null
}

# step <name> <seconds> <version> <arguments>: the output comes at the end, because the
# app would die if it wrote into a lost connection.
step() {
  local name=$1 output code
  shift
  output=$(app "$@" 2>&1)
  code=$?
  if ((code == 0)); then
    [ -z "$output" ] || echo "$output"
    return
  fi
  [ -z "$output" ] || say "$output"
  ((code == 124 || code == 137)) && say "it was stopped after $2 seconds"
  fail "$name failed, the version that runs was not changed"
}

# complete <version> <checksum>
complete() {
  [ "$(cat "releases/$1/app.sha256" 2>/dev/null)" = "$2" ] &&
    echo "$2  releases/$1/app" | sha256sum -c --status 2>/dev/null
}

put() {
  local version=$1 sum=$2 folder=releases/$1 known
  lock 0
  mkdir -p releases logs backups || fail "cannot make folders; is the disk full?"
  if complete "$version" "$sum"; then
    echo "uploaded: $version"
    return
  fi
  known=$(cat "$folder/app.sha256" 2>/dev/null)
  if [ -n "$known" ] && complete "$version" "$known"; then
    refuse "version $version is already on the server, with other content"
  fi
  # A connection that died without a word must not block others, so the lock is only held
  # before and after.
  flock -u 9
  find releases -maxdepth 1 -name '.put-*' -mmin +60 -delete
  upload=$(mktemp releases/.put-XXXXXX) || fail "cannot save the upload; is the disk full?"
  trap 'rm -f "$upload"' EXIT
  timeout 1800 head -c "$((MAX_BYTES + 1))" > "$upload" || fail "the upload could not be saved; is the disk full, or the connection very slow?"
  (($(stat -c %s "$upload") <= MAX_BYTES)) || refuse "the file is larger than $MAX_BYTES bytes"
  echo "$sum  $upload" | sha256sum -c --status || fail "the upload did not arrive complete, nothing was changed"
  chmod 700 "$upload"
  lock 60
  # The checksum first: a release without its binary counts as incomplete.
  if ! { mkdir -p "$folder" && echo "$sum" > "$upload.sum" && mv -f "$upload.sum" "$folder/app.sha256" && mv -f "$upload" "$folder/app"; }; then
    rm -f "$upload.sum"
    fail "the upload could not be saved; is the disk full?"
  fi
  prune
  echo "uploaded: $version"
}

prune() {
  local version n=0
  for version in $(releases); do
    ((++n > KEEP)) && [ "$version" != "$(live)" ] && [ "$version" != "$(previous)" ] && rm -rf "releases/$version"
  done
}

backup() {
  local dump
  mkdir -p backups || fail "cannot make the folder backups; is the disk full?"
  step "the backup" 3700 "$1" backup --keep backups
  dump=$(find backups -name "*-$1.dump" -size +0 -print -quit)
  [ -n "$dump" ] || fail "the backup failed: there is no file, or it is empty"
}

# launch <version> <port> <file for its output> [NAME=value]: a copy without jobs, whose
# process ID is then in $launched.
launch() {
  "${clean[@]}" "PORT=$2" "${@:4}" "releases/$1/app" serve --no-jobs < /dev/null >> "$3" 2>&1 9>&- &
  launched=$!
}

# stop ends processes, by force if they do not end by themselves.
stop() {
  local i pid left=("$@")
  (($# > 0)) || return 0
  kill "$@" 2>/dev/null
  for ((i = 0; i < STOP_SECONDS * 10 + 20; i++)); do
    left=()
    for pid in "$@"; do alive "$pid" && left+=("$pid"); done
    ((${#left[@]} == 0)) && return
    ((i == STOP_SECONDS * 10)) && say "the app did not stop within $STOP_SECONDS seconds and was killed" && kill -9 "${left[@]}" 2>/dev/null
    sleep .1
  done
}
# shellcheck disable=SC2046 # one argument for each process
stop_helpers() { stop $(helpers); }

# try runs a version on a port of its own, where no visitor comes.
try() {
  local i port worked=1
  for ((i = 0; i < 50; i++)); do
    port=$((20000 + RANDOM % 12000))
    [ "$port" != "$PORT" ] && ! (exec 3<> "/dev/tcp/127.0.0.1/$port") 2>/dev/null && break
  done
  rm -f logs/try.log
  launch "$1" "$port" logs/try.log LOG_FILE=
  for ((i = 0; i < START_SECONDS * 10; i++)); do
    alive "$launched" || break
    if healthy "$port" "$1"; then
      stays "$launched" "$port" "$1" && worked=0
      break
    fi
    sleep .1
  done
  stop "$launched"
  ((worked == 0)) && return
  say "version $1 does not work, so it does not go live. The end of its output:"
  tail -n 5 logs/try.log 2>/dev/null | printable >&2
  return 1
}

# started <version> <pids of before>: waits until run.sh has started it and it stays up.
started() {
  local i pid main seen=''
  for ((i = 0; i < START_SECONDS * 10; i++)); do
    main=''
    for pid in $(mains); do
      [[ " $2 " == *" $pid "* ]] && continue
      if [ "$(readlink "/proc/$pid/exe")" = "$base/releases/$1/app" ]; then
        main=$pid
      else
        kill "$pid" # it began in the moment before the link changed
      fi
    done
    [ -n "$seen" ] && [ "$main" != "$seen" ] && return 1 # it crashed
    seen=$main
    if [ -n "$main" ] && listens "$main" "$PORT" && healthy "$PORT" "$1"; then
      stays "$main" "$PORT" "$1"
      return
    fi
    sleep .1
  done
  return 1
}

# switch makes a version the live one. A helper copy of it answers visitors on the same
# port while the old one finishes its requests and run.sh starts the new one. If it does
# not work, the helper stays, so that somebody answers while the old one is put back.
# Returns 2 if nothing has changed.
switch() {
  local i before ready=''
  if [ -n "$(mains)$(helpers)" ]; then
    launch "$1" "$PORT" logs/stderr.log
    for ((i = 0; i < START_SECONDS * 10; i++)); do
      alive "$launched" || return 2
      listens "$launched" "$PORT" && ready=1 && break
      sleep .1
    done
    [ -n "$ready" ] || return 2
  fi
  # run.sh notices a new link, also to the same version, and then does not wait.
  ln -sfn "releases/$1/app" app.next && mv -Tf app.next app || return 2
  before=$(mains | tr '\n' ' ')
  # shellcheck disable=SC2086 # one argument for each process
  stop $before
  bash run.sh 9>&-
  started "$1" "$before" || return 1
  stop_helpers
  healthy "$PORT" "$1"
}

# remember writes the version that rollback goes to. An empty one: there is none.
remember() {
  if [ -z "$1" ]; then rm -f previous; else echo "$1" > previous.next && mv -f previous.next previous; fi
}

# change <version> <activate or rollback> ends the script.
change() {
  local version=$1 old kept back result
  # As the app reads it: spaces and quotes may be around it, and the last one counts.
  PORT=$(sed -n "s/^[[:space:]]*PORT[[:space:]]*=[[:space:]]*[\"']\{0,1\}\([1-9][0-9]\{0,4\}\)[\"']\{0,1\}[[:space:]]*\$/\1/p" .env 2>/dev/null | tail -n 1)
  [ -n "$PORT" ] || refuse "there is no PORT in .env"
  mkdir -p logs
  old=$(live)
  kept=$(previous)
  back=$old
  [ "$old" != "$version" ] || back=$kept
  try "$version" || failed
  if [ "$2" = activate ] && [ -n "$old" ] && [ "$old" != "$version" ]; then
    if ! remember "$old"; then
      say "cannot write to the folder of the app; is the disk full?"
      failed
    fi
  fi
  switch "$version"
  result=$?
  if ((result == 0)); then
    prune
    echo "live: $version"
    exit 0
  fi
  say "version $version did not work when it went live. The end of its output:"
  tail -n 5 logs/stderr.log 2>/dev/null | printable >&2
  remember "$kept"
  if ((result == 1)) && [ -n "$back" ] && [ "$back" != "$version" ]; then
    switch "$back" && say "put back: $back"
  fi
  failed
}

# failed ends the script and says whether the app still runs.
failed() {
  stop_helpers
  [ -n "$(mains)" ] && exit 1
  say "nothing runs now"
  exit 3
}

rollback() {
  local version main
  version=$(previous)
  [ -n "$version" ] || refuse "there is no previous version"
  need "$version"
  # After a rollback the previous version is the live one. So a repeated rollback stays
  # there, and does not go forward again to the version that was left.
  if [ "$version" = "$(live)" ] && [ -z "$(helpers)" ]; then
    main=$(mains)
    if [ -n "$main" ] && [ "$(readlink "/proc/$main/exe")" = "$base/releases/$version/app" ]; then
      echo "live: $version"
      return
    fi
  fi
  change "$version" rollback
}

# ---- Only reading ----

quote() { if [ -n "$1" ]; then echo "\"$1\""; else echo null; fi; }

status() {
  local version app=null main running=false uptime=0 memory=0 disk list before
  version=$(live)
  before=$(previous)
  [ "$before" != "$version" ] || before='' # gone back to it already
  if [ -n "$version" ]; then
    app=$(app 40 "$version" status --json 2>/dev/null) || app=null
    [[ $app == "{"*"}" ]] || app=null
  fi
  main=$(mains | head -n 1)
  if [ -n "$main" ]; then
    running=true
    read -r uptime memory < <(ps -o etimes=,rss= -p "$main")
  fi
  disk=$(du -sk . 2>/dev/null | cut -f 1)
  list=$(releases | sed 's/.*/"&"/' | paste -sd , -)
  printf '{"app": %s, "running": %s, "live": %s, "previous": %s, "releases": [%s], "uptimeSeconds": %d, "memoryBytes": %d, "diskBytes": %d}\n' \
    "$app" "$running" "$(quote "$version")" "$(quote "$before")" "$list" "${uptime:-0}" "$((${memory:-0} * 1024))" "$((${disk:-0} * 1024))"
}

# logs prints the log, and to standard error what does not get into it: crashes, and
# problems at the start.
logs() {
  cat logs/app.log.2 logs/app.log.1 logs/app.log 2>/dev/null | tail -n "$1"
  if [ -s logs/stderr.log ]; then
    say "standard error of the app, last lines:"
    tail -n 20 logs/stderr.log | printable >&2
  fi
}

# The whole file is read before anything runs, so replacing it does no harm.
main() {
  local asked=${SSH_ORIGINAL_COMMAND-}
  case ${1-} in read | deploy) ;; *) refuse "remote.sh needs read or deploy" ;; esac

  if [[ $asked == status ]]; then
    status
  elif [[ $asked =~ ^logs\ ([1-9][0-9]{0,3})$ ]] && ((BASH_REMATCH[1] <= 5000)); then
    logs "${BASH_REMATCH[1]}"
  elif [[ $asked =~ ^pending\ $VERSION$ ]]; then
    need "${BASH_REMATCH[1]}"
    app 60 "${BASH_REMATCH[1]}" migrate --status || exit 1
  elif [ "$1" = read ]; then
    refuse "this key may: status, logs <1 to 5000>, pending <version>"
  elif [[ $asked =~ ^put\ $VERSION\ ([0-9a-f]{64})$ ]]; then
    put "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}"
  elif [[ $asked =~ ^(check|backup|migrate|activate)\ $VERSION$ ]]; then
    local version=${BASH_REMATCH[2]}
    need "$version"
    lock 0
    case ${BASH_REMATCH[1]} in
      check) step "the check" 60 "$version" check ;;
      backup) backup "$version" ;;
      migrate) step "the migration" 3600 "$version" migrate ;;
      activate) change "$version" activate ;;
    esac
  elif [[ $asked == rollback ]]; then
    lock 0
    rollback
  else
    refuse "this key may: status, logs <1 to 5000>, pending, check, backup, migrate or activate <version>, put <version> <sha256>, rollback"
  fi
}
main "$@"
exit
