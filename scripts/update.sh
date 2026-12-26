#!/usr/bin/env bash
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")"
[[ $EUID == 0 && -x /opt/prompt/prompt && -f /etc/systemd/system/prompt.service ]] || exit 1
sha256sum -c SHA256SUMS
./prompt -version
# Refuse to start a fresh database if the expected data path is absent.
[[ -s /opt/prompt/data/prompt.db ]] || { echo '未找到当前数据库，已中止更新';exit 1; }
/opt/prompt/backup.sh
install -m 755 prompt /opt/prompt/prompt.next
cp -p -- /opt/prompt/prompt /opt/prompt/prompt.previous
mv -f -- /opt/prompt/prompt.next /opt/prompt/prompt
if systemctl restart prompt.service;then
 for i in {1..15};do if [[ $(curl -fsS --max-time 3 http://127.0.0.1:8899/healthz 2>/dev/null || :) == prompt-ready ]];then install -m 755 backup.sh restore.sh /opt/prompt/;echo '更新完成';exit 0;fi;sleep 1;done
fi
mv -f -- /opt/prompt/prompt.previous /opt/prompt/prompt
systemctl restart prompt.service
echo '新版本未通过健康检查，已恢复旧程序。若数据库版本不兼容，请使用更新前快照。';exit 1
