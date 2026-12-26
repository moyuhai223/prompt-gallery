#!/usr/bin/env bash
# Prompt. | GitHub Release bootstrap. No tokens or passwords on the command line.
set -euo pipefail
umask 077
repo=moyuhai223/prompt-gallery
version=v2.1.0-rc.1
mode=${1:-install}
die() { printf 'Prompt: %s\n' "$*" >&2; exit 1; }
usage() { printf '%s\n' 'bash install.sh [install | --update | --check [amd64|arm64] | --help]'; }
case "$mode" in
  --help|-h) usage; exit 0 ;;
  --check) (( $# <= 2 )) || die '参数错误' ;;
  install|--update)
    (( $# <= 1 )) || die '参数错误'
    [[ $(uname -s) == Linux && -d /run/systemd/system && $EUID == 0 ]] || die '请在使用 systemd 的 Linux 主机上以 root 运行'
    if [[ $mode == install ]]; then
      [[ ! -e /opt/prompt && ! -L /opt/prompt && ! -e /etc/systemd/system/prompt.service ]] || die '发现已有安装，不会覆盖。升级请使用 --update。'
    else
      [[ -x /opt/prompt/prompt && -f /etc/systemd/system/prompt.service ]] || die '没有检测到已安装的 Prompt'
    fi ;;
  *) usage >&2; exit 2 ;;
esac
case "${2:-$(uname -m)}" in
  x86_64|amd64) arch=amd64; digest=ed11d48242dd6637a83c3e9190881345bba7972a5272e66ba401991615d5d70c ;;
  aarch64|arm64) arch=arm64; digest=96a19e9085b5404d6751c760e88adf1b855dcd8b4fe0c8842671819c7cf7e744 ;;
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
