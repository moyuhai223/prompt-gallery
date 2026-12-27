#!/usr/bin/env bash
# Prompt. | GitHub Release bootstrap. No tokens or passwords on the command line.
set -euo pipefail
umask 077
repo=moyuhai223/prompt-gallery
version=v2.7.0-rc.1
mode=${1:-install}
die() { printf 'Prompt: %s\n' "$*" >&2; exit 1; }
usage() { printf '%s\n' 'bash install.sh [install | --menu | --update | --check [amd64|arm64] | --help]'; }
# A single selection per invocation: never keep a stale menu after an upgrade.
if [[ $mode == --menu ]]; then
  (( $# == 1 )) || die '参数错误'
  [[ -f ${BASH_SOURCE[0]:-} ]] || die '请先将脚本保存到 /root，再用 bash /root/prompt-rc.sh --menu 打开。'
  printf '\nPrompt Gallery 管理工具 · 安装/升级目标 %s\n' "$version"
  cat <<'MENU'
  1. 安装程序 / 重新接入保留的数据
  2. 检查更新（只读）
  3. 升级程序（先备份）
  4. 查看运行状态
  5. 重启服务
  6. 备份数据
  7. 恢复数据
  8. 重置管理员密码
  9. 卸载程序（预览，默认保留数据）
 10. 彻底卸载（预览，二次确认清除本机数据）
  0. 退出
MENU
  read -rp '请选择 [0]：' action || exit 0
  action=${action%$'\r'}
  case $action in
    0|'') exit 0 ;;
    1) mode=install ;;
    3) mode=--update ;;
    2|[4-9]|10)
      [[ $(uname -s) == Linux && -d /run/systemd/system && $EUID == 0 ]] || die '请在使用 systemd 的 Linux 主机上以 root 运行'
      helper=/opt/prompt/manage.sh
      helper_digest=5ba12ec3f50ff115c855ca36077874005794bcd8ab61376c7ff411b12e60c189
      [[ -f $helper && ! -L $helper && $(realpath -e "$helper") == "$helper" && $(stat -c %u:%a /opt/prompt) == 0:755 ]] || die '未找到对应的管理组件。新装或接回数据选 1，旧版升级选 3。'
      printf '%s  %s\n' "$helper_digest" "$helper" | sha256sum --check --status || die '管理组件校验不符，请使用与已安装版本匹配的官方脚本。'
      exec bash "$helper" "$action" ;;
    *) die '选项无效，未执行任何操作' ;;
  esac
fi
case "$mode" in
  --help|-h) usage; exit 0 ;;
  --check) (( $# <= 2 )) || die '参数错误' ;;
  install|--update)
    (( $# <= 1 )) || die '参数错误'
    [[ $(uname -s) == Linux && -d /run/systemd/system && $EUID == 0 ]] || die '请在使用 systemd 的 Linux 主机上以 root 运行'
    if [[ $mode == install ]]; then
      [[ ! -L /opt/prompt && ( ! -e /opt/prompt || -f /opt/prompt/.prompt-retained ) && ! -e /etc/systemd/system/prompt.service && ! -L /etc/systemd/system/prompt.service ]] || die '发现已有安装，不会覆盖。升级请使用 --update。'
    else
      [[ ! -L /opt/prompt && -x /opt/prompt/prompt && -f /etc/systemd/system/prompt.service ]] || die '没有检测到已安装的 Prompt'
    fi ;;
  *) usage >&2; exit 2 ;;
esac
case "${2:-$(uname -m)}" in
  x86_64|amd64) arch=amd64; digest=b71ad6f64720ebab823c07436cefadf82e69ac1b404d0a4fe849a7cd98339153 ;;
  aarch64|arm64) arch=arm64; digest=6f800b141b3a9675ebfdf4f7e2ce5048ceae0915a08f300f4f29463c563ae9e8 ;;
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
    --update) bash "$work/$name/update.sh" ;;
    install)
      if [[ -t 0 ]]; then bash "$work/$name/install.sh"; else bash "$work/$name/install.sh" </dev/tty; fi ;;
  esac
}
main
