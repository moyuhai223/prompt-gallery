#!/usr/bin/env bash
set -euo pipefail
umask 077
[[ $EUID == 0 && $# == 1 && -s $1 ]] || { echo '以 root 运行：bash /opt/prompt/restore.sh /绝对路径/备份.db';exit 1; }
src=$(realpath -- "$1")
cd /opt/prompt
stage=$(mktemp -d /opt/prompt/restore.XXXXXXXX)
chown promptgallery:promptgallery "$stage"
install -m 600 -o promptgallery -g promptgallery -- "$src" "$stage/prompt.db"
runuser -u promptgallery -- ./prompt -check "$stage/prompt.db"
read -rp '恢复将替换当前作品库，原目录会保留。请输入 RESTORE 确认：' ok
[[ $ok == RESTORE ]] || exit 1
old="/opt/prompt/before-restore-$(date -u +%Y%m%dT%H%M%SZ)-$$"
[[ ! -e $old ]] || exit 1
systemctl stop prompt.service
if ! mv -T -- data "$old"; then systemctl start prompt.service;exit 1;fi
if ! mv -T -- "$stage" data;then mv -T -- "$old" data;systemctl start prompt.service;exit 1;fi
if systemctl start prompt.service;then
 for i in {1..15};do if [[ $(curl -fsS --max-time 3 http://127.0.0.1:8899/healthz 2>/dev/null || :) == prompt-ready ]];then echo "恢复完成，旧目录保留在 $old";exit 0;fi;sleep 1;done
fi
systemctl stop prompt.service
mv -T -- data "$stage";mv -T -- "$old" data;systemctl start prompt.service
echo '恢复未通过健康检查，已切回旧目录';exit 1
