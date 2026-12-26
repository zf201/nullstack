#!/bin/bash
# Keeps the app running: starts ./app again when it ends. After a crash it waits, longer
# each time, up to a minute.
#
# cron, start.php and remote.sh call it without knowing whether it already runs: the lock
# allows one. It returns at once and goes on in the background.
set -u
umask 077
export LC_ALL=C PATH=/usr/local/bin:/usr/bin:/bin
unset HOME
HOME=~ # of the account, whatever the caller had set
cd -P -- "$(dirname -- "$0")" || exit 1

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

# The whole file is read before anything runs, so replacing it does no harm.
main() {
  local fd link begin code i pid='' limiter='' stopping='' pause=1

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
  flock -n 9 || exit 0
  trap 'stopping=1; [ -z "$pid" ] || kill "$pid"' TERM
  mkdir -p logs
  : >> "$errors" || errors=/dev/null
  limit_errors 9>&- &
  limiter=$!

  while [ -z "$stopping" ] && [ -x app ]; do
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
    if [ "$(linked)" != "$link" ]; then # another version
      pause=1
      continue
    fi
    [ -z "$stopping" ] || break
    echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) the app ended with exit code $code, next start in $pause s" >> "$errors"
    for ((i = 0; i < pause; i++)); do
      [ -z "$stopping" ] && [ "$(linked)" = "$link" ] || break
      sleep 1
    done
    pause=$((pause < 30 ? pause * 2 : 60))
  done
  kill "$limiter" 2>/dev/null
}
main "$@"
exit
