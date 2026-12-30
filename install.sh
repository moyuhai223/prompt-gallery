#!/usr/bin/env bash
# Prompt. | GitHub Release bootstrap. No tokens or passwords on the command line.
set -euo pipefail
umask 077
repo=moyuhai223/prompt-gallery
version=v3.3.0-rc.3
helper=/opt/prompt/manage.sh
helper_digest=b2decc6b3a4c3bfb5a37b309ce064ac79bf0e76df44be44dfcfde04ae8a57c9d
# Public material is generated at release time. Verify this installer using the
# independently pinned key and signed SHA256SUMS.txt BEFORE its first execution.
release_pub=LS0tLS1CRUdJTiBQVUJMSUMgS0VZLS0tLS0KTUlJQm9qQU5CZ2txaGtpRzl3MEJBUUVGQUFPQ0FZOEFNSUlCaWdLQ0FZRUFvTFN4bVRkYnduNDlvVzNuV1pqcAprOUdGSGhZc1hiMEF6SDVMY25TUTVjSGxNZHArMkU2ZkI4clh5b205Q2xvL2xiOTFiZWQ2b25TaVdneS81b1ZwCmpHUzBFNjJvOWFWMWhKKzdHUzVLUm53bTlwc0pEUm5leU52clAzQTBMNWdHbTR5YlVTUkZIUGN2c2t6cVFkaFUKS2YvRlY1VGVGdDVDbzNyS0FQdUtLZVcxWFpjc0YzaVBPWDhWcWk5bEI2T1d0N3dubTdyMzFYRWgvSktHbTFSbwptRFUwQVFmekdKM3lHVzIvTHBTYXFjeHZRZHVOSmFnR3lQa3Q3SFQvVVlQM1JZcWxWZGw0TzhvMVlxWmQ1LzM1CnBrZUh4cDM2b3BNbHRVV05qdUloWWZMR0JnM0tWWk50clluQ2VQQ2ZONVc2S2JJSitZWUNwSVFaNXdaTlozVGIKT2MvelozWE1qQVdiM0JEQXh5b2pSNlpRQmlFdWtHM3pGOVcwb2hJV0pFRW14ZHVIdWFJM3RtanpiNnNVeVFYLwp4cHB4cGpkVlFsV3ZiNGtGbFVGbFNnckN1dHNqV1VnSkI4bDZiRCs0eW9EMUFVeXJSOVdQc1NsbkIwNi9kc1VaCjRyejZRa0JGbklZUVNCazJJdUZ4OHVTR2dVS1k5WVlOY0lYS2x1dVRxTzhQQWdNQkFBRT0KLS0tLS1FTkQgUFVCTElDIEtFWS0tLS0tCg==
sig_amd64=axsT4/Qlvq8+rxer4VU0DfPMJIwAu1WaakunoaVYWY5oux3+gZWek1VFc+oJUxyFjb+JXfYYI2ZZLlOfbL2mo7Rp2Hok5O9GtgnPgf1jZY/bJ9X2JSex1ceVkW6eevg/hx86JuIo8ua9TaZsr2ienzCTVSfh7DgXQBakUFXcdYbfe4moFv8UwIgge3eaF8BfhVkxlDvwkjoVahcUIo8BgL5Pw61b7Hv5BmdtE/QSR0NbOTtAiUgQ/SNfl58vU2T+EyiaIhtOrwJD5jS2BxQImyZ5jhTxVPxOcW74wWK0hQLhXxkdvlmXsHkfFqualMVBq31ACSbmMEPVpxMLNLPC6jnfko8ghlrkFt6jILwsKbnE/MDkq2+Lzp7fWGFJotEi5sETEmAIzWEc0hUUBKW2Gdto4oouF140NCIzUA8qvJdnxg8S2yE3nx3xeLk8k/EsqHPZBRo3TGGzg9EgKCN+HIsNa+wocqW3P521K1uZq6B44Wvg0EdJv6pDREZ7HH7D
sig_arm64=YGOguiLjVQ/vu12ESXGSxUpVJ8r5Oihoncyp6kImhuZzZv6xI9FedlAW2s5/jGHhtW05wn4ga750AwgHa5rvj+JdNEQtKfncAZ8rK/LJ0l/K8RV30QGszxLNsnE6t6svH9JIMcVOP6HSSFwQrRXZpwaHoAM+O4H9EMAvm7Ax6obldHMQDnm2/Po5zUijeXyu+HdoCQp4emk5U8IL7+xAYQFKPPzEHRpGFFcus0DyAYMKnDOl3YfcUZor4H4c5+moyrlU8ODlA6xfgnR3nU1PS5ype34C9jRtHiCntZsPzIL4B4xFl/xHLaHG31YT6lmshhNgfuduzsO5j0s41M1Igq47BcYloh3LJnrWc4gCm0Uv30pWbfbOJaJnHWSV0VRqg8OpDrylRiksnJF6YQBe6aswAsWS3bNeshGQDw+FUOa6uPjgP1t6Rt1aWbSLS80pwnTfADli+E9KxnfagpYUucwo3R+wZ6J8v7NvoEuCU0zrruTWWckmKSfcyGxx4y2e
offline=no
channel=
mode=${1:-install}
die() { printf 'Prompt: %s\n' "$*" >&2; exit 1; }
[[ $sig_amd64 != BUILD_REQUIRED && $sig_arm64 != BUILD_REQUIRED ]] || die '未签发的源码模板，请使用已验签的 GitHub 正式版附件。'
usage() {
  printf '%s\n' 'bash install.sh [install | --menu | --update [latest|stable|preview] | --check [amd64|arm64] | --help]' \
    '  --update          升到脚本指定的版本（离线包仅支持此方式）' \
    '  --update latest   跟随已安装版本：稳定版只取稳定版，预览版也检查正式发布' \
    '  --update stable   仅检查并升级到最新稳定版' \
    '  --update preview  只选尚未被正式版取代的测试版；不会改装正式版或降级'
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
  7. 恢复数据（.db / .db.age）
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
  x86_64|amd64) arch=amd64; digest=44544d49fb69a32bd03b64339da5652a89b816d6282cbc9e3f61d05c5d362662 ;;
  aarch64|arm64) arch=arm64; digest=540a3368c626e906a302ceb8600c3f6658b5f9c1148599b3f2c374d511664549 ;;
  *) die '不支持此 CPU；仅支持 Linux x86_64 / aarch64' ;;
esac
for cmd in sha256sum tar gzip mktemp openssl base64; do command -v "$cmd" >/dev/null || die "缺少 $cmd"; done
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
  # Only unpack an archive signed by the key bound to this trusted installer.
  local sig=$sig_amd64
  if [[ $arch == arm64 ]]; then sig=$sig_arm64; fi
  printf '%s' "$release_pub" | base64 -d > "$work/verify.pem" || die '发行公钥格式错误'
  printf '%s' "$sig" | base64 -d > "$work/package.sig" || die '安装包签名格式错误'
  openssl dgst -sha256 -verify "$work/verify.pem" -signature "$work/package.sig" "$archive" >/dev/null || die '安装包签名校验失败，已停止'
  printf '%s\n' '安装包独立签名验证通过。'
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
