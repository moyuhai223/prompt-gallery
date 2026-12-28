#!/usr/bin/env bash
set -euo pipefail
umask 077
cd /opt/prompt
if [[ $EUID == 0 ]]; then
  source ./manage.sh
  lock_management
  check_install
  runuser -u promptgallery -- /opt/prompt/backup.sh
  exit 0
fi
[[ $(id -un) == promptgallery && -s data/prompt.db ]] || exit 1
exec 9>backups/.lock
flock -n 9 || { echo '另一备份或恢复正在执行';exit 1; }
file="backups/prompt-$(date -u +%Y%m%dT%H%M%SZ)-$$.db"
[[ ! -e $file && ! -e $file.age ]] || exit 1
./prompt -backup "$file"
if [[ -f $file.age ]]; then file="$file.age"; fi
[[ -s $file ]] || exit 1
echo "快照：/opt/prompt/$file"
find backups -maxdepth 1 -type f \( -name 'prompt-????????T??????Z-*.db' -o -name 'prompt-????????T??????Z-*.db.age' \) -mmin +10080 -delete
