#!/usr/bin/env bash
# Prompt. | GitHub Release bootstrap. No tokens or passwords on the command line.
set -euo pipefail
umask 077
repo=moyuhai223/prompt-gallery
version=v2.8.0-rc.1
helper=/opt/prompt/manage.sh
helper_digest=5d9e0908f95c9a8b851d29f6f6a5c23f7e736edd724747490d364b5012367d93
offline=no
channel=
mode=${1:-install}
die() { printf 'Prompt: %s\n' "$*" >&2; exit 1; }
usage() {
  printf '%s\n' 'bash install.sh [install | --menu | --update [latest|stable|preview] | --check [amd64|arm64] | --help]' \
    '  --update          升到脚本指定的版本（离线包仅支持此方式）' \
    '  --update latest   跟随已安装版本：稳定版只取稳定版，预览版也检查正式发布' \
    '  --update stable   仅检查并升级到最新稳定版' \
    '  --update preview  允许预览版，选择最高版本；不会降级'
}
helper_matches() {
  [[ -f $helper && ! -L $helper && $(realpath -e "$helper") == "$helper" && $(stat -c %u:%a /opt/prompt) == 0:755 ]] &&
    printf '%s  %s\n' "$helper_digest" "$helper" | sha256sum --check --status
}
if [[ $mode == --update && $# == 2 ]]; then
  case $2 in
    latest|stable|preview) channel=$2; shift ;;
    *) die '升级参数应为 latest、stable 或 preview' ;;
  esac
fi
# A single selection per invocation: never keep a stale menu after an upgrade.
if [[ $mode == --menu ]]; then
  (( $# == 1 )) || die '参数错误'
  [[ -f ${BASH_SOURCE[0]:-} ]] || die '请先将脚本保存到 /root，再用 bash /root/prompt-rc.sh --menu 打开。'
  printf '\nPrompt Gallery 管理工具 · 安装/升级目标 %s\n' "$version"
  cat <<'MENU'
  1. 安装程序 / 重新接入保留的数据
  2. 检查更新（只读）
  3. 升级到脚本指定版本（先备份）
  4. 查看运行状态
  5. 重启服务
  6. 备份数据
  7. 恢复数据
  8. 重置管理员密码
  9. 卸载程序（预览，默认保留数据）
 10. 彻底卸载（预览，二次确认清除本机数据）
 11. 一键更新到最新版本（跟随已装渠道，仅限在线版）
  0. 退出
MENU
  read -rp '请选择 [0]：' action || exit 0
  action=${action%$'\r'}
  case $action in
    0|'') exit 0 ;;
    1) mode=install ;;
    3) mode=--update ;;
    11) mode=--update; channel=latest ;;
    2|[4-9]|10)
      [[ $(uname -s) == Linux && -d /run/systemd/system && $EUID == 0 ]] || die '请在使用 systemd 的 Linux 主机上以 root 运行'
      [[ -f $helper && ! -L $helper && $(realpath -e "$helper") == "$helper" && $(stat -c %u:%a /opt/prompt) == 0:755 ]] || die '未找到对应的管理组件。新装或接回数据选 1，旧版升级选 3。'
      helper_matches || die '管理组件校验不符，请使用与已安装版本匹配的官方脚本。'
      exec bash "$helper" "$action" ;;
    *) die '选项无效，未执行任何操作' ;;
  esac
fi
case "$mode" in
  --help|-h) usage; exit 0 ;;
  --check) (( $# <= 2 )) || die '参数错误' ;;
  install|--update)
    (( $# <= 1 )) || die '参数错误'
    if [[ -n $channel ]]; then
      [[ $offline == no ]] || die '离线包不联网，请使用 --update 升级到内置版本。'
      echo "自动更新：$channel（已是最新时不备份、不重启）"
    fi
    [[ $(uname -s) == Linux && -d /run/systemd/system && $EUID == 0 ]] || die '请在使用 systemd 的 Linux 主机上以 root 运行'
    if [[ $mode == install ]]; then
      [[ ! -L /opt/prompt && ( ! -e /opt/prompt || -f /opt/prompt/.prompt-retained ) && ! -e /etc/systemd/system/prompt.service && ! -L /etc/systemd/system/prompt.service ]] || die '发现已有安装，不会覆盖。升级请使用 --update。'
    else
      [[ ! -L /opt/prompt && -x /opt/prompt/prompt && -f /etc/systemd/system/prompt.service ]] || die '没有检测到已安装的 Prompt'
      # Older installations have no planner. Use the pinned, verified bundle below.
      if [[ -n $channel ]] && helper_matches; then exec bash "$helper" --update "$channel"; fi
    fi ;;
  *) usage >&2; exit 2 ;;
esac
case "${2:-$(uname -m)}" in
  x86_64|amd64) arch=amd64; digest=ea93b83e6a4f29049ec34b27086a0f35d43f90323707ca724d284e9a7e4e99c6 ;;
  aarch64|arm64) arch=arm64; digest=ad2dbcf4a9fbbd1bc2c5665b248a014dc0a513d98720107c81b712856bbc8351 ;;
  *) die '不支持此 CPU；仅支持 Linux x86_64 / aarch64' ;;
esac
for cmd in sha256sum tar gzip mktemp; do command -v "$cmd" >/dev/null || die "缺少 $cmd"; done
name=prompt-linux-$arch
asset=$name.tar.gz
work=$(mktemp -d "${TMPDIR:-/tmp}/prompt.XXXXXXXX") || die '无法创建临时目录'
cleanup() { if [[ -n $work && -d $work && $work == */prompt.???????? ]]; then rm -rf -- "$work"; fi; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
archive=$work/$asset
printf 'Prompt %s · Linux %s\n' "$version" "$arch"
# BEGIN download
fetch_package() {
  local here
  if [[ $mode == --check && -f ${BASH_SOURCE[0]:-} ]]; then
    here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
    if [[ -f $here/$asset ]]; then cp -- "$here/$asset" "$archive"; return; fi
  fi
  command -v curl >/dev/null || die '缺少 curl。也可使用单文件离线安装脚本。'
  curl -q --proto '=https' --proto-redir '=https' -fsSL --retry 2 --connect-timeout 15 --max-time 240 \
    "https://github.com/$repo/releases/download/$version/$asset" -o "$archive" || die '下载失败。请检查 GitHub 网络连通性，或使用离线版 prompt-install.sh。'
}
# END download
main() {
  fetch_package
  printf '%s  %s\n' "$digest" "$archive" | sha256sum --check --status || die '安装包 SHA256 校验失败，已停止'
  tar -xzf "$archive" -C "$work" --no-same-owner
  (cd "$work/$name" && sha256sum -c --status SHA256SUMS) || die '解压文件校验失败，已停止'
  printf '%s\n' '安装包和程序文件校验通过。'
  case "$mode" in
    --check) printf '%s\n' '仅检查，未安装或修改服务。' ;;
    --update)
      if [[ -n $channel ]]; then bash "$work/$name/manage.sh" --update "$channel"
      else bash "$work/$name/update.sh"; fi ;;
    install)
      if [[ -t 0 ]]; then bash "$work/$name/install.sh"; else bash "$work/$name/install.sh" </dev/tty; fi ;;
  esac
}
main
