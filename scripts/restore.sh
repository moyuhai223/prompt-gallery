#!/usr/bin/env bash
set -euo pipefail
umask 077
[[ $EUID == 0 && $# == 1 && -s $1 ]] || { echo '以 root 运行：bash /opt/prompt/restore.sh /绝对路径/备份.db';exit 1; }
src=$(realpath -- "$1")
cd /opt/prompt
source ./manage.sh
lock_management
check_install
check_tree installed
stage=$(mktemp -d /opt/prompt/restore.XXXXXXXX)
clear_stage() {
  local f
  for f in prompt.db prompt.db-shm prompt.db-wal; do
    if [[ -f $stage/$f ]]; then unlink "$stage/$f"; fi
  done
  rmdir -- "$stage"
}
trap clear_stage EXIT
install -m 600 -o promptgallery -g promptgallery -- "$src" "$stage/prompt.db"
chown promptgallery:promptgallery "$stage"
runuser -u promptgallery -- ./prompt -check "$stage/prompt.db"
read -rp '恢复将替换当前作品库，原目录会保留。请输入 RESTORE 确认：' ok
[[ $ok == RESTORE ]] || exit 1
old="/opt/prompt/before-restore-$(date -u +%Y%m%dT%H%M%SZ)-$$"
absent "$old" || exit 1
systemctl stop prompt.service
if ! mv -T -- data "$old"; then systemctl start prompt.service;exit 1;fi
if ! mv -T -- "$stage" data;then mv -T -- "$old" data;systemctl start prompt.service;exit 1;fi
if systemctl start prompt.service && healthy; then
  trap - EXIT
  echo "恢复完成，旧目录保留在 $old。AI 和存储密钥请按需单独重新配置。"
  exit 0
fi
systemctl stop prompt.service
mv -T -- data "$stage"
mv -T -- "$old" data
systemctl start prompt.service
fail '恢复未通过健康检查，已切回旧目录'
