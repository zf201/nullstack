#!/bin/bash
# Keeps the app running: starts ./app again when it ends. After a crash it waits, longer
# each time, up to a minute.
#
# cron, start.php and remote.sh call it without knowing whether it already runs: the lock
# allows one. It returns at once and goes on in the background.
#
# As long as the file stopped is there, nobody starts the app: a person has stopped it with
# null stop. remote.sh takes the file away before it starts a version.
set -u
umask 077
export LC_ALL=C PATH=/usr/local/bin:/usr/bin:/bin
unset HOME
HOME=~ # of the account, whatever the caller had set
cd -P -- "${0%/*}" || exit 1

# What this needs besides bash. null setup reads this line and the one in remote.sh.
TOOLS='cat date env flock mkdir setsid sleep stat tail'

errors=logs/stderr.log # crashes, and problems before the log is open
ERRORS_BYTES=2500000   # of this file, and of the older one beside it: 5 MB together

# linked changes with every deploy, also with one of the same version.
linked() { stat -c '%i %z' app 2>/dev/null; }

limit_errors() {
  while sleep 10 && kill -0 "$$" 2>/dev/null; do
    if (($(stat -c %s "$errors" 2>/dev/null || echo 0) > ERRORS_BYTES)); then
      tail -c "$ERRORS_BYTES" "$errors" > "$errors.1"
      : > "$errors"
    fi
  done
}

# complain writes to the file that null logs shows, but not the same again and again: start.php
# may call this often.
complain() {
  [[ $({ cat "$errors"; } 2>/dev/null) == *"$1" ]] || echo "$1" >> "$errors"
  echo "$1" >&2
  exit 1
}

# The whole file is read before anything runs, so replacing it does no harm.
main() {
  local fd link begin code i pid='' limiter='' stopping='' pause=1 tool missing=''
  [ ! -e stopped ] || exit 0

  for tool in $TOOLS; do
    command -v "$tool" > /dev/null || missing+=" $tool"
  done
  [ -z "$missing" ] || complain "the app was not started, because this server lacks:$missing"

  if [ "${1-}" != clean ]; then
    # Without the caller's environment: it wins over .env, and PHP may put headers of a
    # visitor there.
    env -i "PATH=$PATH" "HOME=$HOME" LC_ALL=C LOG_FILE=logs/app.log \
      setsid bash "$PWD/run.sh" clean < /dev/null > /dev/null 2>&1 &
    exit 0
  fi
  for fd in "/proc/$$/fd/"*; do # such as sockets of the web server
    fd=${fd##*/}
    ((fd > 2 && fd != 255)) && eval "exec $fd>&-"
  done

  # The app keeps the lock too: if only this script is killed, nobody starts a second app
  # beside the first.
  exec 9>> run.lock || exit 1
  flock -n 9
  case $? in
    0) ;;
    1) exit 0 ;; # it already runs
    *) complain "the app was not started, because this server cannot lock files in its folder" ;;
  esac
  trap 'stopping=1; [ -z "$pid" ] || kill "$pid"' TERM
  mkdir -p logs
  : >> "$errors" || errors=/dev/null
  limit_errors 9>&- &
  limiter=$!

  while [ -z "$stopping" ] && [ ! -e stopped ] && [ -x app ]; do
    link=$(linked)
    begin=$SECONDS
    ./app serve < /dev/null >> "$errors" 2>&1 &
    pid=$!
    wait "$pid"
    code=$?
    while kill -0 "$pid" 2>/dev/null; do # a signal interrupts wait
      wait "$pid"
      code=$?
    done
    pid=''
    ((SECONDS - begin >= 10)) && pause=1
    [ ! -e stopped ] || break
    if [ "$(linked)" != "$link" ]; then # another version
      pause=1
      continue
    fi
    [ -z "$stopping" ] || break
    echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) the app ended with exit code $code, next start in $pause s" >> "$errors"
    for ((i = 0; i < pause; i++)); do
      [ -z "$stopping" ] && [ ! -e stopped ] && [ "$(linked)" = "$link" ] || break
      sleep 1
    done
    pause=$((pause < 30 ? pause * 2 : 60))
  done
  kill "$limiter" 2>/dev/null
}
main "$@"
exit
