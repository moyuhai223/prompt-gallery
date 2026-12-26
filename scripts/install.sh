#!/usr/bin/env bash
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")"
[[ $EUID == 0 && -d /run/systemd/system ]] || { echo '请在使用 systemd 的 Linux 主机上以 root 执行'; exit 1; }
for cmd in runuser systemctl curl useradd sha256sum ss getent flock nologin; do command -v "$cmd" >/dev/null || { echo "缺少 $cmd"; exit 1; }; done
sha256sum -c SHA256SUMS
./prompt -version
[[ ! -e /opt/prompt && ! -L /opt/prompt && ! -e /etc/systemd/system/prompt.service ]] || { echo '目标或服务已存在，不覆盖。请从其他目录安装，升级使用 update.sh。'; exit 1; }
if id promptgallery >/dev/null 2>&1 || getent group promptgallery >/dev/null; then echo '账号或组 promptgallery 已存在，停止以免冲突'; exit 1; fi
if [[ -n $(ss -H -ltn 'sport = :8899') ]]; then echo '8899 端口已被占用';exit 1;fi
read -rp '管理员账号（3–40 位英文、数字、点、下划线或短横线）：' admin
[[ $admin =~ ^[a-zA-Z0-9_.-]{3,40}$ ]] || { echo '账号格式错误';exit 1; }
read -rsp '管理员密码（12–256 个 ASCII 字符，建议使用随机密码）：' pass;echo
read -rsp '再次输入：' check;echo
[[ $pass == "$check" && ${#pass} -ge 12 && ${#pass} -le 256 && $pass =~ [^[:space:]] && ! $pass =~ [^[:print:]] ]] && LC_ALL=C grep -Eq '^[ -~]{12,256}$' <<<"$pass" || { echo '密码格式错误或不一致'; exit 1; }
useradd --system --user-group --home-dir /opt/prompt --no-create-home --shell "$(command -v nologin)" promptgallery
install -d -m 755 /opt/prompt
install -d -m 700 -o promptgallery -g promptgallery /opt/prompt/data /opt/prompt/backups
install -m 755 prompt backup.sh restore.sh /opt/prompt/
install -m 644 prompt.service /etc/systemd/system/prompt.service
cd /opt/prompt
printf '%s\n' "$pass" | runuser -u promptgallery -- ./prompt -init "$admin"
unset pass check
systemctl daemon-reload
systemctl enable --now prompt.service
for i in {1..20}; do if [[ $(curl -fsS --max-time 3 http://127.0.0.1:8899/healthz 2>/dev/null || :) == prompt-ready ]];then echo '运行正常。请在 1Panel 设置反向代理 http://127.0.0.1:8899，并启用 HTTPS。';exit 0;fi;sleep 1;done
journalctl -u prompt.service -n 25 --no-pager;exit 1
