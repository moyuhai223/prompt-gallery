#!/usr/bin/env bash
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")"
[[ $EUID == 0 && -d /run/systemd/system ]] || { echo '请在使用 systemd 的 Linux 主机上以 root 执行'; exit 1; }
for cmd in runuser systemctl curl useradd sha256sum ss getent flock nologin findmnt realpath awk stat find; do command -v "$cmd" >/dev/null || { echo "缺少 $cmd"; exit 1; }; done
sha256sum -c SHA256SUMS
./prompt -version
bundle=$PWD
source ./manage.sh
lock_management
[[ $(realpath -e /opt) == /opt && $(realpath -e /etc/systemd/system) == /etc/systemd/system ]] || fail '安装或服务目录不是标准路径'
absent "$unit" || fail '发现已有服务，不覆盖。升级请用 --update。'
if systemctl cat prompt.service >/dev/null 2>&1; then fail '存在同名服务，请人工核对'; fi
ports=$(ss -H -ltn 'sport = :8899')
[[ -z $ports ]] || fail '8899 端口已被占用'
reattach=no
if ! absent "$app"; then
  [[ -f $marker && ! -L $marker ]] || fail '已有目录且无保留标记，不覆盖'
  check_data
  check_tree retained
  old=$(<"$marker")
  [[ -n $old ]] || fail '保留版本标记缺失'
  ./prompt -upgrade-from "$old"
  echo "找到保留的 $old 作品库。将接回原账号、媒体和配置，不新建管理员。"
  read -rp '输入 RECONNECT 确认重新接入：' answer
  [[ $answer == RECONNECT ]] || fail '已取消，保留目录不变'
  reattach=yes
  undo_reattach() {
    if [[ -f $unit ]]; then
      systemctl disable --now prompt.service || { echo '无法确认服务已停止，请人工核对。' >&2; return 1; }
      unlink "$unit"
      systemctl daemon-reload
    fi
    for file in prompt backup.sh restore.sh manage.sh; do
      if [[ -f $app/$file ]]; then unlink "$app/$file"; fi
    done
    echo '重新接入未完成，仍保留数据和标记，请检查后重试。' >&2
  }
  trap undo_reattach EXIT
else
  if id promptgallery >/dev/null 2>&1 || getent group promptgallery >/dev/null; then echo '账号或组 promptgallery 已存在，停止以免冲突'; exit 1; fi
  read -rp '管理员账号（3–40 位英文、数字、点、下划线或短横线）：' admin
  [[ $admin =~ ^[a-zA-Z0-9_.-]{3,40}$ ]] || { echo '账号格式错误';exit 1; }
  read -rsp '管理员密码（12–256 个 ASCII 字符，建议使用随机密码）：' pass;echo
  read -rsp '再次输入：' check;echo
  [[ $pass == "$check" && ${#pass} -ge 12 && ${#pass} -le 256 && $pass =~ [^[:space:]] && ! $pass =~ [^[:print:]] ]] && LC_ALL=C grep -Eq '^[ -~]{12,256}$' <<<"$pass" || { echo '密码格式错误或不一致'; exit 1; }
  useradd --system --user-group --home-dir /opt/prompt --no-create-home --shell "$(command -v nologin)" promptgallery
  install -d -m 755 /opt/prompt
  install -d -m 700 -o promptgallery -g promptgallery /opt/prompt/data /opt/prompt/backups
fi
install -m 755 prompt backup.sh restore.sh manage.sh "$app/"
cd "$app"
if [[ $reattach == yes ]]; then
  runuser -u promptgallery -- ./prompt -check data/prompt.db
else
  printf '%s\n' "$pass" | runuser -u promptgallery -- ./prompt -init "$admin"
  unset pass check
fi
install -m 644 "$bundle/prompt.service" "$unit"
systemctl daemon-reload
systemctl enable --now prompt.service
healthy || fail '启动健康检查失败，请查看 journalctl -u prompt.service'
install_web || echo '网页升级服务未启用，可继续使用终端升级。' >&2
if [[ $reattach == yes ]]; then
  unlink "$marker"
  trap - EXIT
  echo '已重新接入保留的作品库，请使用原账号登录。'
else
  echo '运行正常。请在 1Panel 设置反向代理 http://127.0.0.1:8899，并启用 HTTPS。'
fi
