#!/bin/bash
# The only thing that the keys of null may run on the server:
#
#   remote.sh read      for the read key: status, logs, pending
#   remote.sh deploy    for the deploy key: everything
#
# With "person" it also knows stop. No key can say that: null uses the normal access of a
# person for it.
#
# What is asked for comes from the network as text, in SSH_ORIGINAL_COMMAND. It is
# compared with a fixed list and never executed. This file lies in the folder of the app,
# next to .env, and works only there.
#
# Exit codes: 0 good, 1 failed and what ran before still runs, 2 refused, 3 failed and
# nothing runs. Everything can be repeated after a lost connection.
set -u
# The last command of a pipe runs in this shell, so what it sets stays. "< <(...)" would need
# /dev/fd, which some shared servers do not have.
shopt -s lastpipe || exit 1
umask 077
export LC_ALL=C PATH=/usr/local/bin:/usr/bin:/bin
unset HOME
HOME=~ # of the account, whatever the caller had set
cd -P -- "${0%/*}" || exit 2
base=$PWD

# What this needs besides bash. null setup reads this line and the one in run.sh.
TOOLS='awk cat chmod curl cut date du env find flock grep head ln mkdir mktemp mv paste pgrep ps readlink rm sed sha256sum sleep sort stat tail timeout touch tr'

VERSION='([0-9]{8}-[0-9]{6}-[0-9a-f]{7,12})'
TIME='[-0-9TZ:]{20}' # as stopped prints it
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

# stopped prints since when a person wants the app to be stopped, or nothing. The file may
# also be made by hand, with touch.
stopped() {
  local since
  [ -e stopped ] || return 0
  since=$(head -n 1 stopped | grep -xE "$TIME") || since=$(date -u -r stopped +%Y-%m-%dT%H:%M:%SZ)
  echo "$since"
}

# printable drops what could control the terminal of the reader.
printable() { tr -d '\000-\010\013-\037\177'; }

# ---- What is there ----

live() { [[ $(readlink app) =~ ^releases/$VERSION/app$ ]] && echo "${BASH_REMATCH[1]}"; }
previous() { [[ $(cat previous 2>/dev/null) =~ ^$VERSION$ ]] && echo "${BASH_REMATCH[1]}"; }

# releases lists the versions, the last uploaded first. The names have the time of the
# computer that built them, which may be wrong, so they do not decide.
releases() {
  local name
  find releases -mindepth 1 -maxdepth 1 -type d -printf '%T@ %f\n' 2>/dev/null | sort -rn | while read -r _ name; do
    [[ $name =~ ^$VERSION$ ]] && echo "$name"
  done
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

# version_of prints the version of processes. It is not always the live one: the script may
# have been killed during a switch.
version_of() {
  local pid file
  for pid in "$@"; do
    file=$(readlink "/proc/$pid/exe")
    [[ ${file#"$base/"} =~ ^releases/$VERSION/app ]] && echo "${BASH_REMATCH[1]}"
  done
}

# ---- The web server ----

# setting <name> sets REPLY as the app reads it: spaces and quotes may be around it, and the
# last one counts.
setting() {
  REPLY=$(sed -n "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*//p" .env 2>/dev/null | tail -n 1)
  REPLY=${REPLY%"${REPLY##*[![:space:]]}"}
  if ((${#REPLY} >= 2)) && [[ ${REPLY:0:1} == [\"\'] && ${REPLY:0:1} == "${REPLY: -1}" ]]; then
    REPLY=${REPLY:1:${#REPLY}-2}
  fi
}

# web_differs: the web server would not reach an app that starts with .env as it is now,
# because its part in .htaccess has another PORT or PROXY_SECRET. null setup writes the folder
# into web-folder before it connects the web server; without a part there is nothing to
# compare. Both values stay in this shell, so no list of processes shows them.
web_differs() {
  local web part port
  web=$(cat web-folder 2>/dev/null) || return 1
  part=$(sed -n '/^# BEGIN nullstack\r*$/,/^# END nullstack\r*$/p' "$web/.htaccess" 2>/dev/null)
  [ -n "$part" ] || return 1
  setting PORT
  port=$REPLY
  setting PROXY_SECRET
  [[ $part != *"http://127.0.0.1:$port/"* || $part != *"X-Proxy-Secret \"$REPLY\""* ]]
}

# seconds counts from the start of the server. SECONDS of bash follows the time of day, so
# a clock set back would make a wait much longer. It sets $now, to save a process.
seconds() { read -r now _ 2>/dev/null < /proc/uptime || now=$SECONDS; now=${now%.*}; }

# healthy <port> <version>
healthy() {
  local answer
  answer=$(curl -q -s -f -m 2 --noproxy '*' "http://127.0.0.1:$1/health") || return 1
  [[ $answer == *'"ok":true'* && $answer == *"\"version\":\"$2\""* ]]
}

# answers <port> <version> <times>: so many good answers in a row, each on a new
# connection. A slow or a wrong one starts the count again, until START_SECONDS are over.
answers() {
  local n=0 now end
  seconds
  end=$((now + START_SECONDS))
  while ((n < $3)); do
    if healthy "$1" "$2"; then
      ((++n))
    else
      n=0
      seconds
      ((now < end)) || return 1
      sleep .1
    fi
  done
}

# sockets lists those that listen on the live port. Some servers hide them.
sockets() {
  local port
  printf -v port ':%04X$' "$PORT"
  awk -v port="$port" '$4 == "0A" && $2 ~ port { print $10 }' /proc/net/tcp 2>/dev/null
}

# listens <pid> <log> <place>: this very process has the live port. An answer does not tell,
# because during a switch several processes have it, often of the same version. If the server
# hides the sockets, the line that the app writes to its log tells, after a place in it.
listens() {
  local socket
  if [ -n "$hidden" ]; then
    since "$2" "$3" | grep -q '"msg":"listening"'
    return
  fi
  for socket in $(sockets); do
    find "/proc/$1/fd" -lname "socket:\[$socket\]" 2>/dev/null | grep -q . && return 0
  done
  return 1
}

# place and since: what was added to a log, also if the app has begun a new file.
place() { stat -c '%i %s' "$1" 2>/dev/null || echo '0 0'; }
since() {
  local file=${2% *} bytes=${2#* } now
  now=$(place "$1")
  if [ "${now% *}" = "$file" ] || [ "$file" = 0 ]; then
    tail -c "+$((bytes + 1))" "$1" 2>/dev/null
  else
    tail -c "+$((bytes + 1))" "$1.1" 2>/dev/null
    cat "$1" 2>/dev/null
  fi
}

# stays <pid> <port> <version> <times>: it does not end within the first seconds, and then
# still answers.
stays() {
  local now end
  seconds
  end=$((now + WATCH_SECONDS))
  while seconds && ((now < end)); do
    alive "$1" || return 1
    sleep .2
  done
  answers "$2" "$3" "$4" && alive "$1"
}

# ---- Steps ----

# lock lets one command at a time change something, and waits up to $1 seconds for that.
# From here on a lost connection does not end this script, so nothing stops half way.
lock() {
  exec 9>> deploy.lock || fail "cannot write to the folder of the app; is the disk full?"
  flock -w "$1" 9
  case $? in
    0) ;;
    1) refuse "another deploy is running, try again when it is done" ;;
    *) fail "this server cannot lock files in the folder of the app" ;;
  esac
  trap : PIPE HUP INT TERM
}

need() { [ -x "releases/$1/app" ] || refuse "version $1 is not on the server, upload it first"; }

# app <seconds> <version> <arguments>
app() {
  local seconds=$1 version=$2
  shift 2
  timeout -k "$STOP_SECONDS" "$seconds" "${clean[@]}" "releases/$version/app" "$@" < /dev/null
}

# step is attempt, and ends the script if it fails.
step() { attempt "$@" || fail "$1 failed, the version that runs was not changed"; }

# attempt <name> <seconds> <version> <arguments>: the output comes at the end, because the
# app would die if it wrote into a lost connection.
attempt() {
  local output code
  shift
  output=$(app "$@" 2>&1)
  code=$?
  if ((code == 0)); then
    [ -z "$output" ] || echo "$output"
    return
  fi
  [ -z "$output" ] || say "$output"
  ((code == 124 || code == 137)) && say "it was stopped after $1 seconds"
  return 1
}

# complete <version> <checksum>
complete() {
  [ "$(cat "releases/$1/app.sha256" 2>/dev/null)" = "$2" ] &&
    echo "$2  releases/$1/app" | sha256sum -c --status 2>/dev/null
}

# present <version> <checksum> ends the script if there is nothing to upload.
present() {
  local known
  if complete "$1" "$2"; then
    echo "uploaded: $1"
    exit 0
  fi
  known=$(cat "releases/$1/app.sha256" 2>/dev/null)
  if [ -n "$known" ] && complete "$1" "$known"; then
    refuse "version $1 is already on the server, with other content"
  fi
}

put() {
  local version=$1 sum=$2 folder=releases/$1 newest
  lock 0
  mkdir -p releases logs backups || fail "cannot make folders; is the disk full?"
  present "$version" "$sum"
  # A connection that died without a word must not block others, so the lock is only held
  # before and after.
  flock -u 9
  find releases -maxdepth 1 -name '.put-*' -mmin +60 -delete
  upload=$(mktemp releases/.put-XXXXXX) || fail "cannot save the upload; is the disk full?"
  trap 'rm -f "$upload" "$upload.sum"' EXIT
  timeout 1800 head -c "$((MAX_BYTES + 1))" > "$upload" || fail "the upload could not be saved; is the disk full, or the connection very slow?"
  (($(stat -c %s "$upload") <= MAX_BYTES)) || refuse "the file is larger than $MAX_BYTES bytes"
  echo "$sum  $upload" | sha256sum -c --status || fail "the upload did not arrive complete, nothing was changed"
  chmod 700 "$upload"
  lock 60
  present "$version" "$sum" # somebody may have been faster
  newest=$(releases | head -n 1)
  [ -z "$newest" ] || newest=$(stat -c %Y "releases/$newest")
  # The checksum first: a release without its binary counts as incomplete.
  if ! { mkdir -p "$folder" && echo "$sum" > "$upload.sum" && mv -f "$upload.sum" "$folder/app.sha256" && mv -f "$upload" "$folder/app"; }; then
    fail "the upload could not be saved; is the disk full?"
  fi
  # The last upload stays the newest, also if the clock was set back.
  ((newest < $(stat -c %Y "$folder"))) || touch -d "@$((newest + 1))" "$folder"
  prune
  echo "uploaded: $version"
}

prune() {
  local version n=0 used
  # shellcheck disable=SC2046 # one argument for each process
  used=" $(live) $(previous) $(version_of $(mains) $(helpers) | tr '\n' ' ') "
  for version in $(releases); do
    ((++n > KEEP)) && [[ $used != *" $version "* ]] && rm -rf "releases/$version"
  done
}

backup() {
  local dump before new=''
  mkdir -p backups || fail "cannot make the folder backups; is the disk full?"
  before=$(find backups -name "*-$1.dump")
  step "the backup" 3700 "$1" backup --deploy backups
  find backups -name "*-$1.dump" -size +0 | while read -r dump; do
    [[ $'\n'$before$'\n' == *$'\n'"$dump"$'\n'* ]] || new=$dump
  done
  [ -n "$new" ] || fail "the backup failed: there is no new file, or it is empty"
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

# The file tables has the names of the tables that the database had after the last migration.
# So status notices if some are gone, such as after somebody has deleted the database. If
# they are gone on purpose, delete the file: the next deploy writes it again.
#
# A name stays everywhere as the app writes it: a text in JSON, with its quotes. It can have
# every character, and so nothing here has to understand it.
JSON_TEXT='"([^"\]|\\.)*"'

# The table of migrations, without which no version could have been live. It is not always
# in the schema public: Postgres prefers one with the name of the user, and the address can
# name another. The schema stands in front, with a dot. A name that only ends like it, such as
# "x.goose_db_version", would have a quote at its end.
MIGRATIONS='"(.*\.)?goose_db_version"'
migrated() { grep -qxE "$MIGRATIONS" <<< "$1"; }

# tables <answer to app status> prints the names, and fails if they are not known.
tables() {
  [[ $1 =~ \"tables\":\[(($JSON_TEXT,?)*)\] ]] || return 1
  grep -oE "$JSON_TEXT" <<< "${BASH_REMATCH[1]}"
  return 0
}

# lost <answer of the live version to app status> prints those that are gone. The table of
# migrations is one of them also if the file does not name it.
lost() {
  local now name known
  now=$(tables "$1") || return 0
  known=$(cat tables 2>/dev/null)
  migrated "$known"$'\n'"$now" || echo '"goose_db_version"'
  while read -r name; do
    [[ $name =~ ^$JSON_TEXT$ && $'\n'$now$'\n' != *$'\n'"$name"$'\n'* ]] && echo "$name"
  done <<< "$known"
}

# remember <version> [names] writes them down, and also those names.
remember() {
  local now
  now=$(tables "$(app 40 "$1" status --json 2>/dev/null)") && migrated "$now" &&
    printf '%s\n' "$now" ${2:+"$2"} | awk '!seen[$0]++' > tables.next && mv -f tables.next tables
  return 0
}

migrate() {
  local live gone='' answer code file
  live=$(live)
  if [ -n "$live" ]; then
    answer=$(app 40 "$live" status --json 2>/dev/null)
    # A version from before the names were in the answer. The new one can say them.
    tables "$answer" > /dev/null || answer=$(app 40 "$1" status --json 2>/dev/null)
    # Without an answer a loss would stay unseen, and then be forgotten below.
    tables "$answer" > /dev/null || [[ $answer == *'"database":"ok"'* ]] ||
      refuse "the database does not answer, so it was not changed. Try again when it does; null status shows more"
    gone=$(lost "$answer")
  fi
  # Migrations would make empty tables, and hide that the data is gone.
  if migrated "$gone"; then
    file=$PWD/tables
    refuse "the database lacks a table of migrations that it had when version $live went live. Is it the right one? null restore brings the data back from a backup. Only if you know that nothing of this app is missing, such as after another app was deleted from the database: rm '${file//\'/\'\\\'\'}' on the server, and then again"
  fi
  attempt "the migration" 3600 "$1" migrate
  code=$?
  # Also after a failure: the migrations before it stay, and what they have renamed or
  # deleted is not lost.
  remember "$1" "$gone"
  ((code == 0)) || fail "the migration failed, the version that runs was not changed"
}

# shut <since> stops the app, and keeps run.sh, start.php and cron from starting it. The
# second line of the file is new each time, so that null restore notices if somebody has
# started and stopped the app in between.
shut() {
  local i
  { echo "$1"$'\n'"$$-$RANDOM$RANDOM" > stopped.next && mv -f stopped.next stopped; } || return 1
  for ((i = 0; i < 20; i++)); do # run.sh may just start one
    # shellcheck disable=SC2046 # one argument for each process
    stop $(mains) $(helpers)
    flock -w 1 run.lock true && [ -z "$(mains)" ] && return
  done
  return 1
}

halt() {
  local since
  [ -n "$(live)" ] || refuse "no version is live, so there is nothing to stop"
  since=$(stopped)
  since=${since:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
  shut "$since" || fail "the app could not be stopped; is the disk full?"
  echo "stopped: $since"
}

# try runs a version on a port of its own, where no visitor comes.
try() {
  local i port worked=1 now end
  for ((i = 0; i < 50; i++)); do
    port=$((20000 + RANDOM % 12000))
    [ "$port" != "$PORT" ] && ! (exec 3<> "/dev/tcp/127.0.0.1/$port") 2>/dev/null && break
  done
  rm -f logs/try.log
  launch "$1" "$port" logs/try.log LOG_FILE=
  seconds
  end=$((now + START_SECONDS))
  while seconds && ((now < end)); do
    alive "$launched" || break
    if healthy "$port" "$1"; then
      stays "$launched" "$port" "$1" 3 && worked=0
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

# started <version> <pids of before> <place in the log> <place in stderr.log>: waits until
# run.sh has started it and it stays up.
started() {
  local pid main seen='' now end
  seconds
  end=$((now + START_SECONDS))
  while seconds && ((now < end)); do
    main=''
    for pid in $(mains); do
      [[ " $2 " == *" $pid "* ]] && continue
      if [ "$(version_of "$pid")" = "$1" ]; then
        main=$pid
      else
        kill "$pid" # it began in the moment before the link changed
      fi
    done
    [ -n "$seen" ] && [ "$main" != "$seen" ] && return 1 # it crashed
    # Or so fast that it was never seen; this line is from run.sh.
    since logs/stderr.log "$4" | grep -q '^[-0-9TZ:]* the app ended ' && return 1
    seen=$main
    if [ -n "$main" ] && { [ -n "$alone" ] || listens "$main" logs/app.log "$3"; } && healthy "$PORT" "$1"; then
      # The helper has the same version. If this one gave wrong answers, ten good ones in a
      # row would be very unlikely.
      stays "$main" "$PORT" "$1" 10
      return
    fi
    sleep .1
  done
  return 1
}

# cover starts a helper: a copy of the new version on the live port, which answers visitors
# while the old one ends and run.sh starts the new one. It succeeds only if the helper has
# the port and the new version was seen answering there.
cover() {
  local strays times=3 log=logs/stderr.log option=LOG_FILE=logs/app.log now end
  strays=$(helpers) # of a script that was killed; they may be all that answers now
  hidden=''
  if [ -z "$(sockets)" ]; then
    hidden=1
    log=logs/helper.log option=LOG_FILE=
    rm -f "$log"
  fi
  launch "$1" "$PORT" "$log" "$option"
  seconds
  end=$((now + START_SECONDS))
  until listens "$launched" "$log" '0 0'; do
    seconds
    alive "$launched" && ((now < end)) || return 1
    sleep .1
  done
  # shellcheck disable=SC2086 # one argument for each process
  stop $strays
  # shellcheck disable=SC2046
  [[ $(version_of $(mains)) == *"$1"* ]] && times=10 # the old one gives the same answer
  answers "$PORT" "$1" "$times" && alive "$launched"
}

# switch <version> <previous version> [force] makes a version the live one. If it does not
# work, its helper stays, so that somebody answers while the old one is put back.
# Returns 2 if nothing has changed. With force it goes on without a helper.
switch() {
  local before place errors
  alone=1
  if [ -n "$(mains)$(helpers)" ]; then
    alone=''
    cover "$1" || [ -n "${3-}" ] || return 2
  fi
  # Both files are written before anything changes, because the disk may be full.
  { echo "$2" > previous.next && ln -sfn "releases/$1/app" app.next; } || [ -n "${3-}" ] || return 2
  # Before the link changes: from then on the new version may start at any moment, and write
  # that it listens before the next line here runs.
  place=$(place logs/app.log)
  # run.sh notices a new link, also to the same version, and then does not wait.
  mv -Tf app.next app || { [ -n "${3-}" ] && ln -sfn "releases/$1/app" app; } || return 2
  mv -f previous.next previous
  before=$(mains | tr '\n' ' ')
  # shellcheck disable=SC2086 # one argument for each process
  stop $before
  errors=$(place logs/stderr.log)
  rm -f stopped
  bash ./run.sh 9>&-
  started "$1" "$before" "$place" "$errors" || return 1
  stop_helpers
  [ -z "$hidden" ] || { cat logs/helper.log >> logs/app.log && rm -f logs/helper.log; } 2>/dev/null
  answers "$PORT" "$1" 3
}

# last_words shows why a version failed. If the sockets are hidden, the helper has a log of
# its own.
last_words() {
  tail -n 5 logs/stderr.log 2>/dev/null | printable >&2
  [ -z "$hidden" ] || tail -n 5 logs/helper.log 2>/dev/null | printable >&2
}

# change <version> <activate or rollback> ends the script.
change() {
  local version=$1 old kept next back='' due pid again='' since
  # null writes a new text there before it changes .env.
  due=$(cat restart-due 2>/dev/null)
  since=$(stopped)
  hidden='' alone=''
  if [ "$both" != both ] && web_differs; then
    refuse "the web server has another PORT or PROXY_SECRET than .env, so visitors would get an error. null setup changes both together"
  fi
  setting PORT
  PORT=$REPLY
  [[ $PORT =~ ^[1-9][0-9]{0,4}$ ]] || refuse "there is no PORT in .env"
  mkdir -p logs
  # What runs, which is not the live version if a script was killed in the middle.
  # shellcheck disable=SC2046 # one argument for each process
  old=$(version_of $(mains) | head -n 1)
  [ -n "$old" ] || old=$(live)
  kept=$(previous)
  next=$kept
  if [ -n "$old" ] && [ "$old" != "$version" ]; then
    back=$old
    [ "$2" = rollback ] || next=$old
  elif [ "$kept" != "$version" ]; then
    back=$kept
  fi
  # Live already, so this is a restart: it is about the settings, and never brings another
  # version back.
  [ "$(live)" != "$version" ] || again=1 back=''
  try "$version" || failed "$old"
  switch "$version" "$next"
  case $? in
    0)
      [ "$(cat restart-due 2>/dev/null)" != "$due" ] || rm -f restart-due
      prune
      [ -e tables ] || remember "$version"
      [ -z "$since" ] || say "the app was stopped since $since, and runs again now"
      echo "live: $version"
      exit 0
      ;;
    2)
      say "version $version did not get ready beside the one that runs, or the disk is full. The end of its output:"
      last_words
      failed "$old"
      ;;
  esac
  say "version $version did not work when it went live. The end of its output:"
  last_words
  if [ -n "$since" ]; then
    # It runs no more than before. The next start is again that of the version of then.
    shut "$since"
    [ -z "$back" ] || { echo "$kept" > previous; ln -sfn "releases/$back/app" app.next && mv -Tf app.next app; }
  elif [ -n "$back" ]; then
    switch "$back" "$kept" force && say "put back: $back"
  elif [ -n "$again" ]; then
    # The reason may pass, such as a slow database: run.sh goes on trying, and cron and
    # start.php can start it too. Perhaps it only needed longer.
    stop_helpers
    for pid in $(mains); do
      if [ "$(version_of "$pid")" = "$version" ] && stays "$pid" "$PORT" "$version" 3; then
        [ "$(cat restart-due 2>/dev/null)" != "$due" ] || rm -f restart-due
        echo "live: $version"
        exit 0
      fi
    done
    say "nothing runs now; version $version is started again and again until it works"
    exit 3
  else
    # A first version, which never worked: nobody may start it again. Without its link run.sh ends. The app holds the lock too, so then nothing runs.
    rm -f app
    # shellcheck disable=SC2046 # one argument for each process
    stop $(mains)
    flock -w "$STOP_SECONDS" run.lock true
  fi
  failed "$back"
}

# failed <version> ends the script and says whether that version still runs.
failed() {
  local pid
  stop_helpers
  if [ -e stopped ]; then
    say "nothing runs: the app stays stopped, as before"
  elif [ -n "$1" ]; then
    for pid in $(mains); do
      [ "$(version_of "$pid")" = "$1" ] && answers "$PORT" "$1" 1 && exit 1
    done
    say "nothing runs now; version $1 is started again and again until it works"
  else
    say "nothing runs now"
  fi
  exit 3
}

# agreed <expected> <version> [running or since when it was stopped]: somebody has agreed to
# replace the version that was live then. It is compared under the lock, so nobody can come in
# between. The version itself may be live already: then a command is repeated after a lost
# connection. And who has stopped the app since then did not want it to start again.
agreed() {
  local now since
  since=$(stopped)
  [ -z "${3-}" ] || [ -z "$since" ] || [ "$since" = "$3" ] || refuse "a person has stopped the app in the meantime, so it stays stopped"
  now=$(live)
  now=${now:-none}
  [ "$now" = "$1" ] || [ "$now" = "$2" ] || refuse "version $now is live now, and not $1, so nothing was changed"
}

rollback() {
  local version
  version=$(previous)
  [ -n "$version" ] || refuse "there is no previous version"
  need "$version"
  [ -z "$1" ] || agreed "$1" "$version" "${2-}"
  # After a rollback the previous version is the live one. So a repeated rollback stays
  # there, and does not go forward again to the version that was left.
  # shellcheck disable=SC2046 # one argument for each process
  if [ "$version" = "$(live)" ] && [ -z "$(helpers)" ] && [ "$(version_of $(mains))" = "$version" ]; then
    echo "live: $version"
    return
  fi
  change "$version" rollback
}

# ---- Only reading ----

# list makes a JSON list of lines.
list() { echo "[$(sed '/^$/d; s/.*/"&"/' | paste -sd , -)]"; }
quote() { if [ -n "$1" ]; then echo "\"$1\""; else echo null; fi; }

# status: alsoRunning has the versions of all processes besides the app that run.sh started
# from the live version. It is empty, except during a deploy or if one was killed: then
# visitors may get several versions, and repeating the deploy or a rollback ends that.
# stopped is since when a person has stopped the app, or null. missingTables are gone from the
# database.
status() {
  local version app=null main='' pid others='' running=false uptime=0 memory=0 disk before differs=false scripts
  version=$(live)
  before=$(previous)
  [ "$before" != "$version" ] || before='' # gone back to it already
  if [ -n "$version" ]; then
    app=$(app 40 "$version" status --json 2>/dev/null) || app=null
    [[ $app == "{"*"}" ]] || app=null
  fi
  for pid in $(mains) $(helpers); do
    if [ -z "$main" ] && [ "$(version_of "$pid")" = "$version" ] && [[ " $(mains | tr '\n' ' ') " == *" $pid "* ]]; then
      main=$pid
    else
      others+=$(version_of "$pid")$'\n'
    fi
  done
  if [ -n "$main" ]; then
    running=true
    ps -o etimes=,rss= -p "$main" | read -r uptime memory
  fi
  disk=$(du -sk . 2>/dev/null | cut -f 1)
  if web_differs; then differs=true; fi
  scripts=$(cat remote.sh run.sh | sha256sum | head -c 12) # null compares them with its own
  printf '{"app": %s, "running": %s, "live": %s, "previous": %s, "releases": %s, "alsoRunning": %s, "uptimeSeconds": %d, "memoryBytes": %d, "diskBytes": %d, "webServerDiffers": %s, "scripts": "%s", "stopped": %s, "missingTables": %s}\n' \
    "$app" "$running" "$(quote "$version")" "$(quote "$before")" "$(releases | list)" "$(list <<< "$others")" "${uptime:-0}" "$((${memory:-0} * 1024))" "$((${disk:-0} * 1024))" "$differs" "$scripts" "$(quote "$(stopped)")" "[$(lost "$app" | paste -sd , -)]"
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
  local asked=${SSH_ORIGINAL_COMMAND-} tool missing=''
  both=${2-} # null setup says so, which changes .htaccess in the same moment. No key can
  case ${1-} in read | deploy | person) ;; *) refuse "remote.sh needs read or deploy" ;; esac
  for tool in $TOOLS; do
    command -v "$tool" > /dev/null || missing+=" $tool"
  done
  [ -z "$missing" ] || refuse "this server lacks what null needs:$missing"

  if [[ $asked == status ]]; then
    status
  elif [[ $asked == web ]]; then
    if web_differs; then echo differs; else echo fits; fi
  elif [[ $asked =~ ^logs\ ([1-9][0-9]{0,3})$ ]] && ((BASH_REMATCH[1] <= 5000)); then
    logs "${BASH_REMATCH[1]}"
  elif [[ $asked =~ ^pending\ $VERSION$ ]]; then
    need "${BASH_REMATCH[1]}"
    app 60 "${BASH_REMATCH[1]}" migrate --status || exit 1
  elif [ "$1" = read ]; then
    refuse "this key may: status, web, logs <1 to 5000>, pending <version>"
  elif [ "$1 $asked" = "person stop" ]; then
    lock 0
    halt
  elif [[ $asked =~ ^put\ $VERSION\ ([0-9a-f]{64})$ ]]; then
    put "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}"
  elif [[ $asked =~ ^(check|backup|migrate|activate)\ $VERSION$ ]]; then
    local version=${BASH_REMATCH[2]}
    need "$version"
    lock 0
    case ${BASH_REMATCH[1]} in
      check) step "the check" 60 "$version" check ;;
      backup) backup "$version" ;;
      migrate) migrate "$version" ;;
      activate) change "$version" activate ;;
    esac
  elif [[ $asked =~ ^activate\ $VERSION\ ($VERSION|none)(\ (running|$TIME))?$ ]]; then
    local version=${BASH_REMATCH[1]} expected=${BASH_REMATCH[2]} was=${BASH_REMATCH[5]}
    need "$version"
    lock 0
    agreed "$expected" "$version" "$was"
    change "$version" activate
  elif [[ $asked =~ ^rollback(\ $VERSION(\ (running|$TIME))?)?$ ]]; then
    local expected=${BASH_REMATCH[2]} was=${BASH_REMATCH[4]}
    lock 0
    rollback "$expected" "$was"
  else
    refuse "this key may: status, web, logs <1 to 5000>, pending, check, backup, migrate or activate <version>, put <version> <sha256>, rollback; activate and rollback also with the version that must be live now, and then with running or the time since which the app is stopped"
  fi
}
main "$@"
exit
