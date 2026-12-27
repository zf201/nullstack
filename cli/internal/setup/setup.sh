#!/bin/bash
# What null setup and null env do on a server. null sends this file through ssh as the
# input of bash, with a call of main behind it, so nothing of it stays there. The arguments
# are in that input too, and not in a command line, which every user of the server can see.
#
# Everything that null should read is printed with tell. Whatever else appears, such as from
# a .bashrc, is ignored. Values of settings are never printed.
#
# Exit codes: 0 good, 1 failed, 2 somebody else has changed something since null looked, 3
# this account may not set a group or a mode. restart ends with the codes of remote.sh.
#
# shellcheck disable=SC2015 # in "a && b || fail", fail ends the script, which is what is meant
set -u
# The last command of a pipe runs in this shell, so what it sets stays. "< <(...)" would need
# /dev/fd, which some shared servers do not have.
shopt -s lastpipe || exit 1
umask 077
export LC_ALL=C PATH=/usr/local/bin:/usr/bin:/bin
unset HOME BASH_ENV ENV
HOME=~ # of the account, whatever the caller had set

TRY_SECONDS=45 # without a word from null, a try is given up; it asks the web server twice in between

fail() { echo "$*" >&2; exit 1; }
moved() { echo "$* has changed since null looked at it, so nothing was done there" >&2; exit 2; }
tell() { printf '@null %s %s\n' "$1" "$(printf %s "$2" | base64 -w 0)"; }
has() { command -v "$1" > /dev/null; }
denied() { echo "$*" >&2; exit 3; }
sum() { if [ -f "$1" ]; then sha256sum < "$1" | cut -d ' ' -f 1; else echo none; fi; }

# trim sets REPLY to a text without the spaces around it.
trim() {
  REPLY=${1#"${1%%[![:space:]]*}"}
  REPLY=${REPLY%"${REPLY##*[![:space:]]}"}
}

# replace <file> <mode> <content> [group]: writes a new file and moves it into place, so
# that a full disk or a lost connection never leaves half a file.
replace() {
  prepare "$@"
  mv -f "$NEXT" "$1" && return
  rm -f "$NEXT"
  fail "cannot write $1; is the disk full?"
}

# prepare does the part of replace that needs space on the disk, and sets NEXT to the new
# file. Its name begins like .htaccess, which web servers never show to visitors.
prepare() {
  local next
  next=$(mktemp "${1%/*}/.htaccess-null-XXXXXX") || fail "cannot write to ${1%/*}; is the disk full?"
  if printf %s "$3" > "$next" 2>/dev/null && [ "$(stat -c %s "$next")" = "${#3}" ] &&
    chmod "$2" "$next"; then
    if [ -n "${4-}" ] && [ "$(stat -c %g "$next")" != "$4" ] && ! chgrp "$4" "$next" 2>/dev/null; then
      rm -f "$next"
      denied "this account may not give $1 the group $4"
    fi
    NEXT=$next
    return
  fi
  rm -f "$next"
  fail "cannot write $1; is the disk full?"
}

# slurp <file> sets CONTENT to a file, or to nothing if there is none. What cannot be read
# completely must never count as empty: null would then write it without what was there.
slurp() {
  CONTENT=''
  [ -e "$1" ] || return 0
  { CONTENT=$(cat -- "$1" && echo x); } 2>/dev/null || fail "cannot read $1, so nothing was changed there. Look at its rights: ls -l"
  CONTENT=${CONTENT%x}
  [ "$(stat -L -c %s "$1")" = "${#CONTENT}" ] || fail "cannot read all of $1, so nothing was changed there. Does it have zero bytes, or does somebody write to it?"
}

# split <begin> <end> reads a file and sets $before, $part and $after. $part is what lies
# between two lines, with them, and is empty if they are missing. $broken is set if they do
# not fit together: then nobody knows what belongs to whom.
split() {
  local line state=before
  before='' part='' after='' broken=''
  while IFS= read -r line || [ -n "$line" ]; do
    case ${line%$'\r'} in
      "$1") [ "$state" = before ] && state=part || broken=1 ;;
      "$2") [ "$state" = part ] && state=end || broken=1 ;;
    esac
    case $state in
      before) before+=$line$'\n' ;;
      part) part+=$line$'\n' ;;
      end) part+=$line$'\n' state=after ;;
      after) after+=$line$'\n' ;;
    esac
  done
  [ "$state" != part ] || broken=1
}

# ---- .env, read as the app reads it ----

# setting sets NAME and VALUE from a line of .env, or fails if it has none.
setting() {
  trim "$1"
  [[ $REPLY == *=* && $REPLY != '#'* ]] || return 1
  local line=$REPLY
  trim "${line%%=*}"
  NAME=$REPLY
  trim "${line#*=}"
  VALUE=$REPLY
  if ((${#VALUE} >= 2)) && [[ ${VALUE:0:1} == [\"\'] && ${VALUE:0:1} == "${VALUE: -1}" ]]; then
    VALUE=${VALUE:1:${#VALUE}-2}
  fi
}

# value sets REPLY to a setting, or to nothing.
value() {
  local line found=''
  slurp "$base/.env"
  printf %s "$CONTENT" | while IFS= read -r line || [ -n "$line" ]; do
    setting "$line" && [ "$NAME" = "$1" ] && found=$VALUE
  done
  REPLY=$found
}

# put <name> <line>: the line takes the place of the setting. Without a line it is removed.
put() {
  local line content='' placed=''
  [ ! -L "$base/.env" ] || fail "$base/.env is a link: put the file itself there, so that null does not take its place"
  slurp "$base/.env"
  printf %s "$CONTENT" | while IFS= read -r line || [ -n "$line" ]; do
    if setting "$line" && [ "$NAME" = "$1" ]; then
      [ -n "$placed" ] || [ -z "$2" ] || content+=$2$'\n'
      placed=1
    else
      content+=$line$'\n'
    fi
  done
  [ -n "$placed" ] || [ -z "$2" ] || content+=$2$'\n'
  replace "$base/.env" 600 "$content"
}

# due notes that the app has to start again to read its settings. It comes before a change of
# .env, so that a cut in between is only a restart too many. The text is new each time:
# remote.sh deletes the note after a good start, but not one that came while it worked.
due() { replace "$base/restart-due" 600 "$(date +%s)-$$-$RANDOM"; }

# tell_settings says for each setting whether it is set.
tell_settings() {
  local line
  local -A known=()
  slurp "$base/.env"
  printf %s "$CONTENT" | while IFS= read -r line || [ -n "$line" ]; do
    setting "$line" && [ -n "$NAME" ] && known[$NAME]=${VALUE:+set}
  done
  for line in "${!known[@]}"; do tell setting "$line ${known[$line]:-empty}"; done
}

# lock lets one null at a time change something. From here on a lost connection does not
# end the script, so no step stops half way.
lock() {
  exec 8>> "$base/setup.lock" || fail "cannot write to $base; is the disk full?"
  flock -w 20 8 || fail "another null setup or null env is running for this app"
  trap '' HUP INT TERM PIPE
}

# ---- Looking ----

# hello <tools>: the first look, before anybody has said where the folders are.
hello() {
  local tool dir missing='' domain=$1
  shift
  tell home "$HOME"
  tell system "$(uname -s) $(uname -m)"
  for tool in "$@"; do has "$tool" || missing+=" $tool"; done
  tell missing "${missing# }"
  for dir in "$HOME/domains/$domain/public_html" "$HOME/public_html/$domain" "$HOME/$domain/public_html" "$HOME/$domain" \
    "$HOME/public_html" "$HOME/www" "$HOME/htdocs" "$HOME/httpdocs" "$HOME/web"; do
    [ -d "$dir" ] && tell web "$dir" && break
  done
}

# listening <port>: somebody has it. Some servers hide the list of sockets, so it also
# tries to connect.
listening() {
  local hex
  printf -v hex ':%04X$' "$1"
  awk -v port="$hex" '$4 == "0A" && $2 ~ port { found = 1 } END { exit !found }' /proc/net/tcp /proc/net/tcp6 2>/dev/null ||
    (exec 3<> "/dev/tcp/127.0.0.1/$1") 2>/dev/null
}

running() {
  local pid
  for pid in $(pgrep -u "$UID" -xf './app serve'); do
    [ "$(readlink "/proc/$pid/cwd")" = "$(realpath "$base")" ] && return
  done
  return 1
}

live() {
  local version='^releases/([0-9]{8}-[0-9]{6}-[0-9a-f]{7,12})/app$'
  [[ $(readlink "$base/app") =~ $version ]] && echo "${BASH_REMATCH[1]}"
}

# shared <group ID>: other customers may be in this group. If the server hides its other
# users, only the name of the account's own group can tell.
shared() {
  local me name members member id first
  me=$(id -un)
  # From this number on, users are people and not programs of the system.
  first=$(awk '$1 == "UID_MIN" { print $2 }' /etc/login.defs 2>/dev/null)
  [[ $first =~ ^[0-9]+$ ]] || first=1000
  if [ "$1" = "$(id -g)" ] && [ "$(id -gn)" != "$me" ]; then return 0; fi
  { getent passwd || cat /etc/passwd; } 2>/dev/null |
    awk -F : -v group="$1" -v me="$me" -v first="$first" '$4 == group && $1 != me && $3 >= first + 0 && $3 < 65534 { found = 1 } END { exit !found }' && return 0
  { getent group "$1" || grep "^[^:]*:[^:]*:$1:" /etc/group; } 2>/dev/null | IFS=: read -r name _ _ members
  for member in ${members//,/ }; do
    id=$(id -u "$member" 2>/dev/null) || continue
    [ "$member" != "$me" ] && ((id >= first && id < 65534)) && return 0
  done
  return 1
}

# may <group or -> <4 to read, 1 to enter> <mode> <group of the file>: what a neighbour may
# do. The group counts before the rest, as in the system.
may() {
  local bits=$((8#$3))
  [ "$1" != "$4" ] || bits=$((bits >> 3))
  ((bits & $2))
}

# neighbours: the kinds of other customers, by the group that they share with this account.
# One without such a group is written -.
neighbours() {
  local group dir=$web_real
  echo -
  {
    id -G | tr ' ' '\n'
    while :; do
      stat -c %g "$dir"
      [ "$dir" != / ] || break
      dir=$(dirname "$dir")
    done
    [ ! -f "$web/.htaccess" ] || stat -c %g "$web/.htaccess"
  } | sort -u | while read -r group; do ! shared "$group" || echo "$group"; done
}

# open_to <neighbour>: they can enter the web folder.
open_to() {
  local dir=$web_real mode group
  while :; do
    stat -c '%a %g' "$dir" | read -r mode group
    may "$1" 1 "$mode" "$group" || return 1
    [ "$dir" != / ] || return 0
    dir=$(dirname "$dir")
  done
}

# exposed <mode> <group>: some neighbour could read .htaccess if it had these.
exposed() {
  local who
  for who in $intruders; do may "$who" 4 "$1" "$2" && return 0; done
  return 1
}

# rights tells the ways in which .htaccess can be kept from the neighbours, the best first:
# mode of the file, its group (- is left as it is), mode of the web folder (- likewise).
# Only a request can show with which of them the web server still reads it.
rights() {
  local mine folder_mode folder_group group='' mode='' who
  intruders=$(for who in $(neighbours); do ! open_to "$who" || echo "$who"; done)
  mine=$(id -g)
  stat -c '%a %g' "$web_real" | read -r folder_mode folder_group
  if [ -f "$web/.htaccess" ]; then
    stat -c '%a %g' "$web/.htaccess" | read -r mode group
    exposed "$mode" "$group" && tell exposed yes
    exposed "$mode" "$group" || tell way "$mode $group -"
  fi
  [ -n "$intruders" ] || tell way '644 - -'
  tell way '600 - -'
  group=$mine
  (((8#$folder_mode & 8#2000) == 0)) || group=$folder_group # new files get it
  exposed 640 "$group" || tell way '640 - -'
  if [ "$folder_group" != "$mine" ] && ! shared "$folder_group"; then
    [[ " $(id -G) " != *" $folder_group "* ]] || tell way "640 $folder_group -"
    ((8#$folder_mode & 7)) && [ -O "$web_real" ] && tell way '644 - 750'
  fi
}

# look <sums of remote.sh, run.sh and start.php> <the call in start.php> <template of
# .htaccess> <part of the crontab> <address> <two lines for authorized_keys>
look() {
  local remote=$1 run=$2 page=$3 call=$4 template=$5 cron=$6 address=$7 name port='' mount options
  shift 7
  local names=()
  repair ''

  # The disk.
  tell free "$(df -Pk "$HOME" | awk 'NR == 2 { print $4 }')"
  mount=$(df -Pk "$HOME" | awk 'NR == 2 { print $6 }')
  options=$(awk -v mount="$mount" '$2 == mount { last = $4 } END { print last }' /proc/self/mounts 2>/dev/null)
  [[ ",$options," != *,noexec,* ]] || tell noexec yes
  if has pg_dump; then tell pg_dump "$(pg_dump --version | grep -o '[0-9][0-9.]*' | head -n 1)"; fi

  # The folder of the app.
  local base_real
  base_real=$(realpath -m "$base")
  if [ -e "$base" ]; then
    if [ ! -d "$base" ]; then
      tell base other
    elif [ -f "$base/remote.sh" ]; then
      tell base ours
    elif [ -z "$(find "$base" -mindepth 1 -maxdepth 1 ! -name '.htaccess-null-*' ! -name setup.lock | head -n 1)" ]; then
      tell base empty
    else
      tell base other
    fi
    tell base_mode "$(stat -c %a "$base")"
  else
    tell base missing
  fi
  [ "$(sum "$base/remote.sh")" = "$remote" ] && [ "$(sum "$base/run.sh")" = "$run" ] && tell scripts same
  tell live "$(live)"
  [ ! -e "$base/stopped" ] || tell stopped yes
  [ ! -e "$base/restart-due" ] || tell restart_due yes

  # Settings.
  if [ -L "$base/.env" ]; then
    tell env_link yes
  elif [ -e "$base/.env" ]; then
    tell env_mode "$(stat -L -c %a "$base/.env")"
    tell_settings
    value ENV
    [ "$REPLY" = production ] || tell other_env yes
    value BASE_URL
    [ "$REPLY" = "$address" ] || tell other_address yes
    value PORT
    port=$REPLY
  fi
  if [ -z "$port" ]; then
    # Not from 20000 to 32000, where deploys try a version, nor above, where Linux takes
    # ports for connections.
    for _ in {1..200}; do
      port=$((10000 + RANDOM % 10000))
      listening "$port" || break
      port=''
    done
  elif [[ $port =~ ^[1-9][0-9]{3,4}$ ]] && listening "$port" && ! running; then
    tell port_taken yes
  fi
  tell port "$port"

  # The web folder.
  if [ ! -d "$web" ]; then
    tell web missing
    return
  fi
  web_real=$(cd -P -- "$web" && pwd)
  tell web "$web_real"
  tell web_mode "$(stat -c %a "$web_real")"
  [ "$(cat "$base/web-folder" 2>/dev/null)" != "$web" ] || tell web_known yes
  tell page_sum "$(sum "$web/start.php")"
  [[ "$base_real/" != "$web_real/"* && "$web_real/" != "$base_real/"* ]] || tell nested yes
  [ -w "$web" ] || tell web_closed yes
  find "$web_real" -mindepth 1 -maxdepth 1 \
    ! -name .htaccess ! -name '.htaccess-null-*' ! -name start.php ! -name .well-known ! -name cgi-bin -printf '%f\0' | sort -z |
    while IFS= read -r -d '' name; do names+=("$name"); done
  tell files "${#names[@]}"
  for name in "${names[@]:0:6}"; do tell file "$name"; done
  if [ -e "$web/start.php" ]; then
    if [ "$(sum "$web/start.php")" = "$page" ]; then
      tell page same
    elif grep -qF -- "$call" "$web/start.php"; then
      tell page old
    elif own_page; then
      tell page neighbour # of another app that null has set up
    else
      tell page other
    fi
  fi
  [ "$(cat "$base/proven" 2>/dev/null)" = "$address $web" ] && tell proven yes
  if [ -L "$web/.htaccess" ]; then
    tell htaccess_link yes
    return
  elif [ -e "$web/.htaccess" ] && ! cat "$web/.htaccess" > /dev/null 2>&1; then
    tell htaccess_unreadable yes
    return
  fi
  tell htaccess "$(sum "$web/.htaccess")"
  if [ -e "$web/.htaccess" ]; then
    slurp "$web/.htaccess"
    printf %s "$CONTENT" | split "$begin" "$end"
    [ -z "$broken" ] || tell htaccess_broken yes
    [ -z "$part" ] || tell part yes
    if [[ $before$after == *[![:space:]]* ]]; then
      tell other_lines yes
      printf %s "$before$after" |
        grep -oiE '^[[:space:]]*(RewriteEngine[[:space:]]+off|DirectoryIndex|ErrorDocument|Redirect[a-z]*|Require|Deny|AuthType|RequestHeader|Options)' | tr -s '[:space:]' ' \n' | sed 's/^ //' | sort -u |
        while read -r name; do tell directive "$name"; done
    fi
    # In a process of its own, because block ends the script if .env is not good.
    if [ -n "$part" ] && [ "$(block "$template" 2>/dev/null && printf %s "$BLOCK")" = "${part%$'\n'}" ]; then tell part same; fi
  fi
  rights

  # cron.
  if ! has crontab; then
    tell cron missing
  elif ! read_crontab; then
    tell cron refused
  else
    split "$cron_begin" "$cron_end" <<< "$crontab"
    if [ -n "$broken" ]; then tell cron broken
    elif [ "$part" = "$cron" ]; then tell cron same
    else tell cron ready; fi
  fi

  # Keys.
  if [ -L "$HOME/.ssh/authorized_keys" ] && [ ! -e "$HOME/.ssh/authorized_keys" ]; then
    tell keys_link yes
    return
  fi
  slurp "$HOME/.ssh/authorized_keys"
  for name in "$@"; do
    [ -n "$name" ] && [[ $'\n'$CONTENT$'\n' == *$'\n'"$name"$'\n'* ]] && tell key "$name"
  done
}

# read_crontab sets $crontab. It fails if the crontab cannot be read: writing it then could
# delete the lines of others.
read_crontab() {
  local problem
  problem=$(mktemp) || return 1
  if ! crontab=$(crontab -l 2> "$problem") && ! grep -qi 'no crontab' "$problem"; then
    rm -f "$problem"
    return 1
  fi
  rm -f "$problem"
}

# ---- Changing ----

# folder <remote.sh> <run.sh>: the folder of the app and its scripts.
folder() {
  mkdir -p "$base" && chmod 700 "$base" || fail "cannot make the folder $base"
  lock
  find "$base" -maxdepth 1 -name '.htaccess-null-*' -mmin +60 -delete
  # remote.sh first: it shows that the folder belongs to null.
  [ "$(sum "$base/remote.sh")" = "$(printf %s "$1" | sha256sum | cut -d ' ' -f 1)" ] || replace "$base/remote.sh" 700 "$1"
  [ "$(sum "$base/run.sh")" = "$(printf %s "$2" | sha256sum | cut -d ' ' -f 1)" ] || replace "$base/run.sh" 700 "$2"
}

random() { head -c 32 /dev/urandom; }

# settings <address> <port>: what is missing or empty in .env. The two secrets are made
# here, and never leave the server.
settings() {
  local name line noted=''
  lock
  [ ! -L "$base/.env" ] || fail "$base/.env is a link: put the file itself there, so that null does not take its place"
  [ ! -e "$base/.env" ] || chmod 600 "$base/.env" || fail "cannot protect $base/.env"
  for name in ENV BASE_URL PORT APP_KEY PROXY_SECRET; do
    value "$name"
    [ -z "$REPLY" ] || continue
    case $name in
      ENV) line=production ;;
      BASE_URL) line=$1 ;;
      PORT) line=$2 ;;
      APP_KEY) line=$(random | base64 -w 0) ;;
      PROXY_SECRET) line=$(random | sha256sum | cut -d ' ' -f 1) ;;
    esac
    [ -n "$line" ] || fail "cannot make a value for $name"
    [ -n "$noted" ] || due
    noted=1
    put "$name" "$name=$line"
  done
}

# block <template>: sets BLOCK to the part of .htaccess.
block() {
  local port secret
  value PORT
  port=$REPLY
  value PROXY_SECRET
  secret=$REPLY
  [[ $port =~ ^[1-9][0-9]{3,4}$ ]] && ((port >= 1024 && port <= 65535)) || fail "PORT in .env must be a number from 1024 to 65535"
  [[ $secret =~ ^[A-Za-z0-9+/=_-]{32,200}$ ]] || fail "PROXY_SECRET in .env must have 32 to 200 characters, only letters, digits and + / = _ -"
  BLOCK=${1//@PORT@/"$port"}
  BLOCK=${BLOCK//@SECRET@/"$secret"}
}

# keep <file>: a copy in the folder of the app, where nobody else can read it. It sets COPY
# to its path, or to - if there is no such file.
keep() {
  COPY=-
  [ -f "$1" ] || return 0
  mkdir -p "$base/before-setup" || fail "cannot make a copy of $1"
  COPY=$base/before-setup/${1##*/}-$(date -u +%Y%m%d-%H%M%S)-$$
  cp -p "$1" "$COPY" && cmp -s "$1" "$COPY" || fail "cannot make a copy of $1; is the disk full?"
}

# ---- Trying ----
#
# A try is a folder that is only there to ask the web server. It is below .well-known, which
# .htaccess leaves alone, also the one of null. The file tries/<token> says in which web
# folder, and which mode that had if the try has changed it. As long as the file is there, a
# process on the server watches it and ends the try if null says nothing any more. If that
# process was killed too, the next look ends the try.

# note_mode <token> <mode or nothing>
note_mode() {
  printf '%s\n%s\n' "$web" "$2" > "$base/tries/$1" 2>/dev/null &&
    [ "$(tail -n 1 "$base/tries/$1")" = "$2" ] || fail "cannot write to $base; is the disk full?"
}

try_begin() {
  local dir=$web/.well-known file=$base/tries/$1
  # Two at once would each take the mode of the other for the one of before.
  repair all
  lock
  [ -z "$(find "$base/tries" -type f 2>/dev/null | head -n 1)" ] || fail "another null setup is trying this web folder: wait until it is done"
  mkdir -p "$base/tries" || fail "cannot write to $base; is the disk full?"
  note_mode "$1" ''
  exec 7< "$file"
  flock -n 7
  (
    trap '' HUP INT TERM PIPE
    exec 8>&-
    idle=0 seen=''
    while [ -e "$file" ] && ((idle < TRY_SECONDS)); do
      sleep 1 7>&-
      now=$(stat -c %y "$file" 2>/dev/null)
      if [ "$now" = "$seen" ]; then ((++idle)); else idle=0 seen=$now; fi
    done
    [ ! -e "$file" ] || { lock && settle "$1"; }
  ) < /dev/null > /dev/null 2>&1 &
  exec 7>&-
  umask 022 # and not chmod, which can take away that new files get the group of the folder
  [ -d "$dir" ] || { mkdir -p "$dir" && : > "$dir/.null-made"; } || fail "cannot write to $web"
  mkdir -p "$dir/$1" && printf %s "$1" > "$dir/$1/plain.txt" || fail "cannot write to $web"
}

# give_back <token>: the web folder gets the mode that it had before the try.
give_back() {
  local where mode
  { read -r where; read -r mode; } < "$base/tries/$1"
  [ -n "$mode" ] && [ -d "$where" ] || return 0
  chmod "$mode" "$where" || fail "cannot give $where its mode $mode back: chmod $mode $where"
  web=$where note_mode "$1" ''
}

# settle <token>: nothing is left of a try.
settle() {
  local where
  [ -e "$base/tries/$1" ] || return 0
  give_back "$1"
  read -r where < "$base/tries/$1"
  where=$where/.well-known
  rm -rf "${where:?}/$1"
  if [ -e "$where/.null-made" ] && [ -z "$(find "$where" -mindepth 1 -maxdepth 1 -name 'null-*')" ]; then
    rm -f "$where/.null-made"
    rmdir "$where" 2>/dev/null
  fi
  rm -f "$base/tries/$1"
  rmdir "$base/tries" 2>/dev/null
  return 0
}

try_end() { lock; settle "$1"; }
try_back() { lock; still_trying "$1"; give_back "$1"; }

# still_trying <token>: the server has not given up the try.
still_trying() { [ -e "$base/tries/$1" ] && [ -d "$web/.well-known/$1" ] || fail "the try took too long, so the server has ended it. Is the connection slow? Run null setup again"; }

# repair <all or nothing> ends the tries that nobody watches any more. For one that has
# changed the mode of the web folder it waits, because what is seen meanwhile is not how the
# account is. With all it waits for the others too.
repair() {
  local file mode
  for file in "$base/tries/"*; do
    [ -f "$file" ] || continue
    mode=$(tail -n 1 "$file" 2>/dev/null)
    exec 7< "$file" || continue
    if flock -n 7 || { [ -n "$mode$1" ] && flock -w "$((TRY_SECONDS + 5))" 7; }; then
      (lock && settle "${file##*/}") || exit 1
      [ -z "$mode" ] || tell repaired "$mode"
    fi
    exec 7>&-
  done
}

# try_way <token> <mode> <group> <mode of the web folder> <content>: puts an .htaccess with
# these rights there.
try_way() {
  local mode
  lock
  still_trying "$1"
  touch "$base/tries/$1"
  if [ "$4" != - ]; then
    [ -O "$web" ] || denied "this account may not change the mode of $web"
    mode=$(stat -L -c %a "$web")
    note_mode "$1" "$mode"
    chmod "$4" "$web" || denied "this account may not change the mode of $web"
  fi
  replace "$web/.well-known/$1/.htaccess" "$2" "$5" "${3#-}"
}

# proven <address>: the address shows this web folder.
proven() { lock; replace "$base/proven" 600 "$1 $web"; }

# ---- The web server ----

# own_page: start.php is from null, for this or another app.
own_page() { grep -q '^// The web server shows this page when the app does not answer' "$web/start.php" 2>/dev/null; }

# connect <token> <expected sum> <mode> <group> <mode of the web folder> <template>
# <start.php> <restart or nothing>: from here on the visitors get the app. What was there before is written down
# first: before-setup/last has the copy of .htaccess (or -), that of start.php (or -, or null
# if it was from null), and the mode of the web folder. before-setup/first is the same from
# the last time when null was not connected. Until connect is done it is called first.next:
# if connect stops half way, the next one takes from it what the first one has changed.
#
# With restart, an app that visitors see gets new settings, perhaps another secret or port.
# Then .htaccess changes in the moment in which remote.sh switches, and not at all if the app
# does not start with them. Both are in one call, so a lost connection cannot part them.
connect() {
  lock
  local token=$1 new page='' state mode old_page='' old_mode='' notes=$base/before-setup
  shift
  still_trying "$token" # else the mode of the web folder may be that of another try
  touch "$base/tries/$token"
  [ "$(sum "$web/.htaccess")" = "$1" ] || moved "$web/.htaccess"
  block "$5"
  weave || fail "the part of null in $web/.htaccess is damaged"
  find "$web" -maxdepth 1 -name '.htaccess-null-*' -delete # of one that was killed

  mode=$(tail -n 1 "$base/tries/$token" 2>/dev/null)
  [ -n "$mode" ] || mode=$(stat -L -c %a "$web")
  if own_page; then
    page=null
  else
    keep "$web/start.php"
    page=$COPY
    [ "$page" = - ] || tell copy "$page"
  fi
  keep "$web/.htaccess"
  [ "$COPY" = - ] || tell copy "$COPY"
  mkdir -p "$notes" || fail "cannot write to $base; is the disk full?"
  if [ -z "$part" ] && { read -r _ && read -r old_page && read -r old_mode; } 2>/dev/null < "$notes/first.next"; then
    [ "$page" != null ] || page=$old_page
    [ "$mode" != 750 ] || mode=$old_mode
  fi
  state=$COPY$'\n'$page$'\n'$mode$'\n'
  replace "$notes/last" 600 "$state"
  [ -n "$part" ] || replace "$notes/first.next" 600 "$state"

  if [ "$4" != - ]; then
    chmod "$4" "$web" || fail "cannot change the mode of $web"
  fi
  # Now the mode stays, also if this is the last thing that happens: the web server can work
  # with it, and with the old one others could read the file that comes next.
  [ ! -e "$base/tries/$token" ] || note_mode "$token" ''
  [ "$(sum "$web/start.php")" = "$(printf %s "$6" | sha256sum | cut -d ' ' -f 1)" ] || replace "$web/start.php" 644 "$6"
  # From here on remote.sh compares .env with that file.
  replace "$base/web-folder" 600 "$web"
  # Before the restart, because after it a full disk would leave visitors with an error.
  local link code=0 pid='' next
  prepare "$web/.htaccess" "$2" "$new" "${3#-}"
  next=$NEXT
  if [ "${7-}" = restart ]; then
    link=$(stat -c '%i %z' "$base/app")
    (restart both) 8>&- &
    pid=$!
    while [ "$(stat -c '%i %z' "$base/app" 2>/dev/null)" = "$link" ]; do
      kill -0 "$pid" 2>/dev/null || break
      sleep .05
    done
    if [ "$(stat -c '%i %z' "$base/app" 2>/dev/null)" = "$link" ]; then
      wait "$pid"
      code=$?
      rm -f "$next"
      exit "$((code == 0 ? 1 : code))"
    fi
    # That took a while. Lines that somebody has changed meanwhile stay.
    if [ "$(sum "$web/.htaccess")" != "$1" ]; then
      if new=$(keep "$web/.htaccess" && weave && printf %sx "$new") && (prepare "$web/.htaccess" "$2" "${new%x}" "${3#-}" && mv -f "$NEXT" "$next"); then
        tell changed yes
      else
        # Both must fit now, so the file of before the restart goes there all the same.
        tell changed lost
      fi
    fi
  fi
  mv -f "$next" "$web/.htaccess" || fail "cannot write $web/.htaccess. The app may have other settings than the web server now, and visitors get an error: run null setup again"
  [ -z "$pid" ] || wait "$pid" || exit
  [ ! -e "$notes/first.next" ] || mv -f "$notes/first.next" "$notes/first"
  tell sum "$(sum "$web/.htaccess")"
  tell page_sum "$(sum "$web/start.php")"
  tell web_mode "$(stat -L -c %a "$web")"
}

# weave sets new to .htaccess with BLOCK in it, and part. It fails if the part is damaged.
weave() {
  slurp "$web/.htaccess"
  printf %s "$CONTENT" | split "$begin" "$end"
  [ -z "$broken" ] || return 1
  # In front of other lines: rules before it could catch the requests.
  if [ -n "$part" ]; then new=$before$BLOCK$after
  elif [ -n "$before" ]; then new=$BLOCK$'\n'$before
  else new=$BLOCK; fi
}

# back <copy or -> <file>
back() {
  if [ "$1" = - ]; then
    rm -f "$2"
  else
    cp -p "$1" "$web/.htaccess-null-back" && mv -f "$web/.htaccess-null-back" "$2"
  fi || fail "cannot put the old $2 back${1:+ from $1}"
}

# disconnect <sum of .htaccess> <sum of start.php> <mode of the web folder> <last or first>:
# everything in the web folder as it was, if it still is as null has seen it. What goes is
# kept, because somebody may have changed their own lines since. If a copy is missing, at
# least the part of null goes.
disconnect() {
  lock
  local copy page mode note=$base/before-setup/$4
  [ "$(sum "$web/.htaccess")" = "$1" ] || moved "$web/.htaccess"
  [ "$(sum "$web/start.php")" = "$2" ] || moved "$web/start.php"
  [ "$(stat -L -c %a "$web")" = "$3" ] || moved "the mode of $web"
  [ "$4" != first ] || [ ! -e "$note.next" ] || note=$note.next # connect was cut off at its very end
  { read -r copy && read -r page && read -r mode; } 2>/dev/null < "$note" && [[ $mode =~ ^[0-7]{3,4}$ ]] ||
    fail "there is no note of how the web folder was before. To disconnect the app, delete the lines from $begin to $end in $web/.htaccess"
  if [ "$4" = first ]; then
    own_page || keep "$web/start.php"
    keep "$web/.htaccess"
    tell copy "$COPY"
  fi
  if [ "$copy" = - ] || [ -f "$copy" ]; then
    back "$copy" "$web/.htaccess"
  else
    tell lacking "$copy"
    slurp "$web/.htaccess"
    printf %s "$CONTENT" | split "$begin" "$end"
    [ -z "$broken" ] || fail "the part of null in $web/.htaccess is damaged, and the copy of before is missing: $copy"
    if [ -n "$before$after" ]; then replace "$web/.htaccess" 644 "$before${after#$'\n'}"; else rm -f "$web/.htaccess"; fi
  fi
  if [ "$page" = - ] || [ -f "$page" ]; then
    back "$page" "$web/start.php"
  elif [ "$page" != null ]; then
    tell lacking "$page"
    back - "$web/start.php"
  fi
  # Last, because it can let others in again, and the secret is gone only now.
  [ "$3" = "$mode" ] || chmod "$mode" "$web" || fail "cannot give $web its mode $mode back"
  rm -f "$base/before-setup/first.next"
}

# unstart: makes sure that the next visitor starts run.sh, and that started can tell. Only
# while no version is live, and if nobody has the lock. The second file is that of start.php,
# which starts nothing for two seconds after a visit.
unstart() {
  [ -z "$(live)" ] || return 0
  [ ! -e "$base/run.lock" ] || flock -n "$base/run.lock" rm -f "$base/run.lock"
  rm -f "$base/start.lock"
}

# started: start.php has started run.sh, which makes its lock.
started() {
  for _ in {1..20}; do
    [ -e "$base/run.lock" ] && tell started yes && return
    sleep .1
  done
}

# kept <name>: there is a copy from before the first change.
kept() { [ -n "$(find "$base/before-setup" -name "$1-*" 2>/dev/null | head -n 1)" ]; }

schedule() {
  local wanted new
  lock
  read_crontab || fail "the crontab cannot be read"
  { [ -z "$crontab" ] || printf '%s\n' "$crontab"; } | split "$cron_begin" "$cron_end"
  [ -z "$broken" ] || fail "the part of null in the crontab is damaged"
  if [ -n "$crontab" ] && ! kept crontab; then
    mkdir -p "$base/before-setup" || fail "cannot make a copy of the crontab"
    replace "$base/before-setup/crontab-$(date -u +%Y%m%d-%H%M%S)-$$" 600 "$crontab"$'\n'
  fi
  wanted=$(mktemp "$base/.htaccess-null-XXXXXX") || fail "cannot write to $base; is the disk full?"
  new=$before$1$after
  printf %s "$new" > "$wanted" && crontab "$wanted"
  local code=$?
  rm -f "$wanted"
  ((code == 0)) || fail "this server does not accept a crontab"
  read_crontab && [[ $crontab == *"${1%$'\n'}"* ]] || fail "the crontab was not saved"
}

# keys <add or drop> <line>...: adds lines to authorized_keys, or takes them out. A line
# with the same key goes in any case, because it may allow something else.
keys() {
  local file=$HOME/.ssh/authorized_keys line new content='' blob='' mode=600 what=$1
  shift
  lock
  mkdir -p "$HOME/.ssh" || fail "cannot make the folder $HOME/.ssh"
  [ -e "$file" ] || [ ! -L "$file" ] || fail "$file is a link to a file that does not exist: delete the link or make the file"
  [ ! -e "$file" ] || { file=$(realpath "$file") && mode=$(stat -c %a "$file"); } # may be a link
  slurp "$file"
  if [ -n "$CONTENT" ] && ! kept authorized_keys; then
    mkdir -p "$base/before-setup" || fail "cannot make a copy of $file"
    replace "$base/before-setup/authorized_keys-$(date -u +%Y%m%d-%H%M%S)-$$" 600 "$CONTENT"
  fi
  printf %s "$CONTENT" | while IFS= read -r line || [ -n "$line" ]; do
    for new in "$@"; do
      [[ ${new##*\" } =~ ^[^\ ]+\ ([^\ ]+) ]] && blob=${BASH_REMATCH[1]}
      [[ $line != *"$blob"* ]] || continue 2
    done
    content+=$line$'\n'
  done
  [ "$what" = drop ] || for new in "$@"; do content+=$new$'\n'; done
  replace "$file" "$mode" "$content"
}

# restart <both or nothing>: starts the live version again, so that it reads its settings. It
# is tried first, and if it does not work, what runs goes on. remote.sh refuses if .htaccess
# has another PORT or PROXY_SECRET than .env; both says that the caller changes it now.
restart() {
  local version
  version=$(live)
  [ -n "$version" ] || fail "no version is live"
  SSH_ORIGINAL_COMMAND="activate $version" bash "$base/remote.sh" deploy "${1-}" >&2
  local code=$?
  ((code <= 3)) || code=1
  ((code == 0)) || exit "$code"
}

# stop stops the app, until a person starts it again. The keys of null cannot do that.
stop() {
  SSH_ORIGINAL_COMMAND=stop bash "$base/remote.sh" person >&2
  local code=$?
  ((code == 0)) || exit "$((code <= 3 ? code : 1))"
}

# reach <DATABASE_URL> tells psql and pg_restore about a database through their environment,
# which other users cannot see. It fails if it does not understand the address.
reach() {
  local form='^postgres(ql)?://([^:@/?]*)(:([^@/?]*))?@(\[[^]]*\]|[^:/?]*)(:([0-9]+))?/([^?]*)(\?(.*))?$'
  [[ $1 =~ $form ]] || return 1
  local user=${BASH_REMATCH[2]} password=${BASH_REMATCH[4]} host=${BASH_REMATCH[5]} port=${BASH_REMATCH[7]} name=${BASH_REMATCH[8]} query=${BASH_REMATCH[10]} ssl='' path
  [[ "&$query" =~ \&(host|hostaddr|port|user|dbname|database)= ]] && return 1
  [[ "&$query&" =~ \&sslmode=([a-z-]+)\& ]] && ssl=${BASH_REMATCH[1]}
  decode "$user" && user=$REPLY
  decode "$password" && password=$REPLY
  decode "$name" && name=$REPLY
  host=${host#[} host=${host%]}
  # Where the app looks for its tables. In PGOPTIONS a backslash stands before a space.
  unset PGOPTIONS
  if [[ "&$query" =~ \&search_path=([^&]*) ]]; then
    path=${BASH_REMATCH[1]}
    decode "$path" && path=$REPLY
    path=${path//\\/\\\\}
    export PGOPTIONS="-c search_path=${path// /\\ }"
  fi
  export PGUSER=$user PGPASSWORD=$password PGHOST=$host PGPORT=${port:-5432} PGDATABASE=$name PGSSLMODE=${ssl:-prefer} PGCONNECT_TIMEOUT=10 PGPASSFILE=/dev/null
}

# query <DATABASE_URL> <SQL>: the answer, with spaces between the columns, or what psql says.
query() { (reach "$1" && psql -X -w -A -t -F ' ' -c "$2" 2>&1); }

# kind <what psql says> sets REPLY to the kind of an error: the text can have the address and
# the name, so it is not passed on. It fails if the text is an answer.
kind() {
  case $1 in
    [0-9]*\ *) return 1 ;;
    *'password authentication failed'* | *'no password supplied'*) REPLY=password ;;
    *'role "'*'" does not exist'*) REPLY=user ;;
    *'database "'*'" does not exist'*) REPLY=name ;;
    *'could not translate host name'*) REPLY=host ;;
    *'onnection refused'*) REPLY=refused ;;
    *'no pg_hba.conf entry'* | *'permission denied for database'*) REPLY=forbidden ;;
    *SSL*) REPLY=ssl ;;
    *) REPLY=silent ;;
  esac
}

# database: whether the database fits.
database() {
  local url answer file=pg_dump
  value DATABASE_URL
  url=$REPLY
  [ -n "$url" ] || return
  has psql && (reach "$url") || { tell database unknown; return; }
  answer=$(query "$url" "SELECT current_setting('server_version_num'), pg_encoding_to_char(encoding), datcollate FROM pg_database WHERE datname = current_database()")
  if kind "$answer"; then tell database "$REPLY"; else tell database "$answer"; fi
  value BACKUP_PG_DUMP
  [ -z "$REPLY" ] || file=$REPLY
  tell pg_dump "$("$file" --version 2>/dev/null | grep -o '[0-9][0-9.]*' | head -n 1)"
}

# ---- null restore ----
#
# Everything here is for a new database: the one that the app has is only asked what it is.
# The app is stopped before, and each step makes sure that it still is.

# dumps tells the backups that deploys have left here, the newest first.
dumps() {
  local line
  find "$base/backups" -maxdepth 1 -type f -name '*.dump' -printf '%T@ %s %f\n' 2>/dev/null | sort -rn |
    while IFS= read -r line; do tell dump "$line"; done
}

# tool sets RESTORE to pg_restore, better the one beside the pg_dump of the app.
tool() {
  RESTORE=pg_restore
  value BACKUP_PG_DUMP
  [[ $REPLY != */* || ! -x ${REPLY%/*}/pg_restore ]] || RESTORE=${REPLY%/*}/pg_restore
  has "$RESTORE"
}
version_of() { "$1" --version 2>/dev/null | grep -o '[0-9][0-9.]*' | head -n 1; }

# What belongs to the user of a database: tables and the like, functions, types.
OBJECTS="(SELECT count(*) FROM (
  SELECT 'pg_class'::regclass AS class, oid, relnamespace AS schema FROM pg_class WHERE relkind IN ('r', 'p', 'v', 'm', 'S', 'f')
  UNION ALL SELECT 'pg_proc'::regclass, oid, pronamespace FROM pg_proc
  UNION ALL SELECT 'pg_type'::regclass, oid, typnamespace FROM pg_type
    WHERE typtype IN ('d', 'e', 'r') OR EXISTS (SELECT FROM pg_class AS c WHERE c.oid = typrelid AND c.relkind = 'c')) AS o
  JOIN pg_namespace AS n ON n.oid = o.schema
  WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
    AND NOT EXISTS (SELECT FROM pg_depend AS d WHERE d.classid = o.class AND d.objid = o.oid AND d.deptype = 'e'))"
IDENTITY="(SELECT oid FROM pg_database WHERE datname = current_database()) || '-' || extract(epoch FROM pg_postmaster_start_time())"

# try_new <DATABASE_URL>: whether a backup can go there. It tells "fits" with the version of the
# server, its identity, whether the user is a superuser and may make tables, and the
# number of things in it. The schema of the address may not be there yet: the backup makes it.
try_new() {
  local answer old
  tool && tell pg_restore "$(version_of "$RESTORE")"
  has psql || { tell database no_psql; return; }
  (reach "$1") || { tell database unknown; return; }
  answer=$(query "$1" "SELECT current_setting('server_version_num'), $IDENTITY,
    (SELECT rolsuper FROM pg_roles WHERE rolname = current_user), coalesce(has_schema_privilege(current_schema(), 'CREATE'), has_database_privilege(current_database(), 'CREATE')), $OBJECTS")
  if kind "$answer"; then tell database "$REPLY"; return; fi
  tell fits "$answer"
  has "$RESTORE" && older "${answer%% *}" && tell older yes
  value DATABASE_URL
  old=$REPLY
  if [ "$old" = "$1" ]; then
    tell same yes
  elif [ -n "$old" ]; then
    old=$(query "$old" "SELECT 1, $IDENTITY")
    [ "${old#1 }" != "$(cut -d ' ' -f 2 <<< "$answer")" ] || tell same yes
  fi
}

# token tells what is in the file stopped now, see held.
token() { tell token "$(tail -n 1 "$base/stopped" 2>/dev/null)"; }

# held <token> keeps deploys away until the end of this call, and makes sure that nobody has
# started the app since null has stopped it.
held() {
  exec 9>> "$base/deploy.lock" || fail "cannot write to $base; is the disk full?"
  flock -w 20 9 || { echo "another deploy is running" >&2; exit 2; }
  [ -n "$1" ] && [ "$(tail -n 1 "$base/stopped" 2>/dev/null)" = "$1" ] || { echo "somebody has started the app in the meantime, so nothing more was done" >&2; exit 2; }
  trap '' HUP INT TERM PIPE
}

# load <token> <DATABASE_URL> <file in backups, or - for what null sends> <keep or drop>: all
# or nothing. It ends when null is gone, because then nobody knows of it and the lock would
# keep the app from starting. See attend.
load() {
  local pid to code
  held "$1"
  tool || fail "this server has no pg_restore"
  [ "$3" = - ] || [ -r "$base/backups/$3" ] || fail "cannot read backups/$3"
  exec 5>&1
  set -m # a group of its own, so that all of it can be ended
  coproc LOADING { exec >&5 5>&-; fill "$2" "$3" "$4"; }
  set +m
  pid=$LOADING_PID
  exec 5>&- 6>&"${LOADING[1]}"
  to=${LOADING[1]}
  exec {to}>&-
  if attend "$pid"; then
    wait "$pid"
    code=$?
    ((code == 0)) || exit "$code"
    return
  fi
  # pg_restore and psql end their transaction at this signal. They have not sent COMMIT
  # then, or everything is in the database.
  kill -INT -- "-$pid" 2>/dev/null
  for ((code = 0; code < 50; code++)); do
    kill -0 "$pid" 2>/dev/null || break
    sleep .1
  done
  kill -KILL -- "-$pid" 2>/dev/null
  fail "the connection to null has ended, so the loading was stopped"
}

# attend <pid> passes on what null sends to file descriptor 6, until that process ends. It
# fails if null is gone: the connection has ended, or there was no sign of life for a minute.
#
# A line is a number, and so many bytes of the backup follow; or 0, which is its end; or a
# dot, which only says that null is still there.
attend() {
  local line='' part status silent=0
  while kill -0 "$1" 2>/dev/null; do
    part=''
    IFS= read -r -t 1 part
    status=$?
    line+=$part
    if ((status > 128)); then
      ((++silent < 60)) || return 1
      continue
    fi
    ((status == 0)) || return 1
    silent=0
    if [ "$line" = 0 ]; then
      exec 6>&-
    elif [[ $line =~ ^[1-9][0-9]{0,7}$ ]]; then
      # The second cat takes the rest if nobody wants it any more.
      timeout 900 head -c "$line" | { cat >&6 || cat > /dev/null; } 2>/dev/null
    elif [ "$line" != . ]; then
      return 1
    fi
    line=''
  done
}

# fill <DATABASE_URL> <file or -> <keep or drop> does what load is for. It tells "empty" if
# it has failed and has seen that nothing is in the database.
fill() {
  local url=$1 file=$2 said code server answer
  [ "$file" = - ] || exec < "$base/backups/$file" || fail "cannot read backups/$file"
  server=$(query "$url" "SHOW server_version_num")
  [[ $server =~ ^[0-9]+$ ]] || fail "the new database does not answer"
  said=$(mktemp "$base/.htaccess-null-XXXXXX") || fail "cannot write to $base; is the disk full?"
  if older "$server"; then
    load_older "$url" > /dev/null 2> "$said"
  else
    # The name of the database comes from the environment too.
    (reach "$url" && timeout --foreground 10800 "$RESTORE" --single-transaction --no-owner --no-privileges --no-comments --no-password --dbname=connect_timeout=10) > /dev/null 2> "$said"
  fi
  code=$?
  answer=$(tidy < "$said")
  rm -f "$said"
  ((code != 124)) || answer="it took longer than 3 hours"
  if ((code != 0)); then
    [[ $(query "$url" "SELECT $OBJECTS, ''") != '0 '* ]] || tell empty yes
    fail "$answer"
  fi
  answer=$(query "$url" "SELECT 1, quote_ident(schemaname) FROM pg_tables WHERE tablename = 'goose_db_version' AND to_regclass('goose_db_version') IS NULL LIMIT 1")
  [[ $answer != '1 '* ]] || fail "it is loaded, but its tables are in the schema ${answer#1 }, where the app does not look: the address has to end with ?search_path= and this name"
  [[ $(query "$url" "SELECT count(*), '' FROM goose_db_version") == [1-9]* ]] || fail "it is loaded, but has no migrations, so it is no backup of this app"
  [ "$3" = keep ] || answer=$(query "$url" "SET lock_timeout = '10s'; TRUNCATE river_job") && [[ $answer != *ERROR* ]] || fail "it is loaded, but the jobs that were waiting could not be deleted"
  rows "$url" 60 480
}

# rows <DATABASE_URL> <seconds for each table> <seconds for all> tells the largest tables of
# people, each with its number of rows in front, or with ? if that took too long or something
# holds a lock. It tells "known" if it has the names, so that no table is missing silently.
rows() {
  local line i names=() counts=()
  { reach "$1" && timeout "$3" psql -X -w -A -t -q -v seconds="$2s" 2>/dev/null << 'END'
SET statement_timeout = :'seconds';
SET lock_timeout = '2s';
-- The size of a table waits for its lock too, so a locked one counts as the largest.
WITH people AS (
  SELECT row_number() OVER (ORDER BY size DESC, relname) - 1 AS i, translate(relname, E'\r\n', '  ') AS name, format('%I.%I', nspname, relname) AS full_name
  FROM (SELECT relname, nspname, CASE WHEN EXISTS (SELECT FROM pg_locks WHERE relation = c.oid AND mode = 'AccessExclusiveLock')
      THEN 9e18 ELSE pg_table_size(c.oid) END AS size
    FROM pg_class AS c JOIN pg_namespace AS n ON n.oid = relnamespace
    WHERE relkind IN ('r', 'p') AND nspname !~ '^pg_' AND nspname <> 'information_schema' AND relname !~ '^(goose_|river_)') AS sized
  ORDER BY 1 LIMIT 8)
SELECT command FROM (
  SELECT 0 AS step, 0 AS i, $$SELECT 'known'$$ AS command
  UNION ALL SELECT 1, i, format('SELECT %L', '- ' || name) FROM people
  UNION ALL SELECT 2, i, format($$SELECT '%s ' || count(*) FROM %s$$, i, full_name) FROM people) AS steps
ORDER BY step, i \gexec
END
  } | while IFS= read -r line; do
    case $line in
      known) tell known yes ;;
      '- '*) names+=("${line#- }") ;;
      *) counts[${line%% *}]=${line#* } ;;
    esac
  done
  for i in "${!names[@]}"; do tell rows "${counts[i]:-?} ${names[i]}"; done
}

# present [DATABASE_URL]: what is in that database now, or in the one of the app, and where
# that is. Without an answer it does not tell "known": a restore may be needed just because
# of that. A person waits for this, so it does not take long.
present() {
  local url=${1-}
  [ -n "$url" ] || { value DATABASE_URL; url=$REPLY; }
  [ -n "$url" ] && has psql && (reach "$url") || return 0
  (reach "$url"; [[ $PGHOST != *:* ]] || PGHOST="[$PGHOST]"; tell host "$PGHOST:$PGPORT")
  rows "$url" 10 30
}

# contents <file in backups> tells each table in it with its number of rows, and "counted" if
# it has seen all of it. pg_restore only writes SQL here, which awk counts as it passes:
# nothing gets on a disk or into a database.
contents() {
  local all line
  tool || return 0
  all=$(
    set -o pipefail
    timeout 60 "$RESTORE" --data-only --file=- < "$base/backups/$1" 2>/dev/null | LC_ALL=C awk '
      inside && $0 == "\\." { inside = 0; print n, name; next }
      inside { n++; next }
      /^COPY .* FROM stdin;$/ {
        name = $0; n = 0; inside = 1
        sub(/^COPY (public\.)?/, "", name); sub(/ \(.*$/, "", name); sub(/ +FROM stdin;$/, "", name)
      }' | sort -rn
  ) || return 0
  while IFS= read -r line; do [ -z "$line" ] || tell rows "$line"; done <<< "$all"
  tell counted yes
}

# older <version of the server as a number>: it does not know all that this pg_restore says.
older() { (($(version_of "$RESTORE" | cut -d . -f 1) >= 17 && $1 < 170000)); }

# tidy shortens what pg_restore and psql say to what helps. The rest can have rows of people:
# DETAIL, CONTEXT, LINE, the command, and values in an error. Names of the user, the
# database and the host go too.
tidy() {
  local text
  text=$(sed -E -n '
    /^pg_restore[^ ]*: (from TOC entry|while |detail: )/d
    /^(pg_restore[^ ]*: |psql[^ ]*: |(ERROR|FATAL|HINT):|this pg_restore is |the backup is )/{
      s/connection to server .* failed: /connection to server failed: /
      s/(user|role|database|host|host name) "[^"]*"/\1/g
      s/for database .*/for the database/
      s/value "[^"]*"/value/g
      s/: ".*$//
      p
    }' | tail -n 5 | cut -c 1-300)
  echo "${text:-pg_restore did not say a reason that null can show}"
}

# readable <file in backups, or - for the beginning of a backup>: whether pg_restore here can
# read it. It is asked before the app stops, and nothing of the backup gets on a disk. It tells
# "unreadable" and why, and "unsafe" if load_older would refuse.
readable() {
  local said
  tool || return 0 # try_new says it
  [ "$1" = - ] || exec < "$base/backups/$1" || fail "cannot read backups/$1"
  # The beginning is not a whole backup, so another error says nothing.
  said=$(timeout 60 "$RESTORE" --schema-only --no-owner --no-comments --file=- 2>&1 | head -n 60 | cut -c 1-300)
  if [[ $said =~ (unsupported version|valid archive|not support compression) ]]; then
    tell unreadable "$(tidy <<< "$said")"
  elif [[ $said == *$'\n''SET '* && $said != *$'\n''\restrict '* ]]; then
    tell unsafe yes
  fi
}

# load_older is for a pg_restore from version 17 on and an older server, which does not know
# one of the settings that it makes. psql gets the SQL without it, and all of it or no COMMIT.
# \restrict keeps SQL that somebody has hidden in a backup from giving orders to psql.
load_older() {
  local psql=psql
  [[ $RESTORE != */* || ! -x ${RESTORE%/*}/psql ]] || psql=${RESTORE%/*}/psql
  (
    reach "$1" || exit 1
    set -o pipefail
    {
      echo 'BEGIN;'
      if timeout --foreground 10800 "$RESTORE" --no-owner --no-privileges --no-comments --file=- | awk '
        /^\\restrict / { safe = 1 }
        !safe && !/^(--.*)?$/ { print "this pg_restore is too old to be safe here" > "/dev/stderr"; exit 1 }
        NR < 60 && $0 == "SET transaction_timeout = 0;" { next }
        { print }'; then echo 'COMMIT;'; else echo "the backup is not complete" >&2; false; fi
    } | "$psql" -X -w -q -v ON_ERROR_STOP=1
  )
}

# upgrade <token> <DATABASE_URL>: the migrations of the live version, which may be newer than
# the backup. The address is only in the environment, where it wins over .env.
upgrade() {
  held "$1"
  local name version
  version=$(live)
  [ -n "$version" ] || fail "no version is live"
  cd "$base" || exit 1
  (
    for name in $(compgen -e); do export -n "${name?}"; done
    export PATH HOME LC_ALL=C LOG_FILE=logs/app.log DATABASE_URL=$2
    exec timeout -k 20 3600 "releases/$version/app" migrate < /dev/null >&2
  ) || fail "the migrations failed"
}

# save <token> <line for .env>: the app has the new database from its next start on. The
# address of the old one stays in a file, because nobody may have it elsewhere.
save() {
  local old
  held "$1"
  lock
  value DATABASE_URL
  old=$REPLY
  due
  if [ -n "$old" ] && [ "DATABASE_URL=$old" != "$2" ]; then
    replace "$base/database-before-$(date -u +%Y%m%d-%H%M%S)" 600 "DATABASE_URL=$old"$'\n'
    tell old "$(find "$base" -maxdepth 1 -name 'database-before-*' | sort | tail -n 1)"
  fi
  put DATABASE_URL "$2"
  rm -f "$base/tables" # the next start writes down those of this database
}

# decode sets REPLY to a text without its %40 and the like.
decode() {
  local text=${1//\\/\\\\}
  printf -v REPLY %b "${text//%/\\x}"
}

# main <folder of the app> <web folder> <what to do> <arguments>
main() {
  base=$1 web=$2
  local what=$3
  shift 3
  # The name is in the markers, because two apps can share a crontab.
  begin='# BEGIN nullstack' end='# END nullstack'
  cron_begin="# BEGIN nullstack $base" cron_end="# END nullstack $base"
  case $what in
    look | folder | settings | try_begin | try_way | try_back | try_end | proven | connect | disconnect | unstart | started | schedule | keys | restart | stop | database | dumps | readable | contents | present | try_new | token | load | upgrade | save | hello) "$what" "$@" ;;
    list) [ -e "$base/remote.sh" ] || fail "there is no app of null in $base"; tell live "$(live)"
      [ ! -e "$base/restart-due" ] || tell restart_due yes
      [ ! -e "$base/stopped" ] || tell stopped yes
      tell scripts "$(cat "$base/remote.sh" "$base/run.sh" | sha256sum | head -c 12)"
      # Those of an older null: they may know how to stop the app, and to leave it so.
      grep -qF '"person stop"' "$base/remote.sh" && grep -q stopped "$base/run.sh" && tell can_stop yes
      tell web "$(SSH_ORIGINAL_COMMAND=web bash "$base/remote.sh" read 2>/dev/null)"
      tell_settings ;;
    set) lock; due; put "$1" "$2"; tell live "$(live)" ;;
    *) fail "unknown: $what" ;;
  esac
  exit 0 # what goes wrong ends in fail
}
