#!/usr/bin/env bash
set -euo pipefail
umask 077
[[ $EUID == 0 && $# == 1 && -s $1 ]] || { echo '以 root 运行：bash /opt/prompt/restore.sh /绝对路径/备份.db[.age]';exit 1; }
src=$(realpath -- "$1")
cd /opt/prompt
source ./manage.sh
lock_management
check_install
check_tree installed
stage=$(mktemp -d /opt/prompt/restore.XXXXXXXX)
clear_stage() {
  local f
  for f in prompt.db prompt.db-shm prompt.db-wal totp.key snapshot.age; do
    if [[ -f $stage/$f ]]; then unlink "$stage/$f"; fi
  done
  rmdir -- "$stage"
}
trap clear_stage EXIT
if [[ $src == *.age ]]; then
  install -m 600 -o promptgallery -g promptgallery -- "$src" "$stage/snapshot.age"
  chown promptgallery:promptgallery "$stage"
  read -rsp '粘贴恢复文件中的 AGE-SECRET-KEY- 行（不回显）：' recovery; echo
  printf '%s\n' "$recovery" | runuser -u promptgallery -- ./prompt -decrypt "$stage/snapshot.age" -out "$stage/prompt.db"
  unset recovery
  unlink "$stage/snapshot.age"
else
  install -m 600 -o promptgallery -g promptgallery -- "$src" "$stage/prompt.db"
  chown promptgallery:promptgallery "$stage"
fi
runuser -u promptgallery -- ./prompt -check "$stage/prompt.db"
echo '恢复将保留当前已启用的私人模式、加密公钥及匹配账号的登录安全设置。请在恢复后重新核对安全设置。'
read -rp '恢复将替换当前作品库，原目录会保留。请输入 RESTORE 确认：' ok
[[ $ok == RESTORE ]] || exit 1
old="/opt/prompt/before-restore-$(date -u +%Y%m%dT%H%M%SZ)-$$"
absent "$old" || exit 1
systemctl stop prompt.service
# Capture the final one-time-code state only after all logins have stopped.
prepare_login() {
  runuser -u promptgallery -- ./prompt -prepare-restore "$stage/prompt.db" || return 1
  if ! absent data/totp.key; then
    [[ -f data/totp.key && ! -L data/totp.key ]] || return 1
    runuser -u promptgallery -- install -m 600 -- data/totp.key "$stage/totp.key" || return 1
  fi
  runuser -u promptgallery -- ./prompt -check "$stage/prompt.db"
}
if ! prepare_login; then systemctl start prompt.service; fail '登录安全设置未能迁移，原作品库保持不变'; fi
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
