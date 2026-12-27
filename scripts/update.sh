#!/usr/bin/env bash
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")"
sha256sum -c SHA256SUMS
source ./manage.sh
lock_management
check_install
check_tree installed
old=$(installed_version)
./prompt -upgrade-from "$old"
if [[ -n ${PROMPT_UPDATE_TARGET:-} ]]; then
  [[ $(./prompt -version) == "Prompt ${PROMPT_UPDATE_TARGET#v}" ]] || fail '安装包与选定版本不一致'
  if [[ $old == "$PROMPT_UPDATE_TARGET" ]]; then echo "已是最新版本（$old），未备份、未重启。"; exit 0; fi
fi
./prompt -version
# Hold the root management lock; run the snapshot under the service account.
runuser -u promptgallery -- "$app/backup.sh"
stage=$(mktemp -d "$app/.update.XXXXXXXX")
files=(prompt backup.sh restore.sh manage.sh)
cleanup() {
  local f
  for f in "${files[@]}"; do
    if [[ -f $stage/$f ]]; then unlink "$stage/$f"; fi
    if [[ -f $stage/$f.old ]]; then unlink "$stage/$f.old"; fi
  done
  rmdir -- "$stage"
}
trap cleanup EXIT
for f in "${files[@]}"; do
  install -m 755 "$f" "$stage/$f"
  if [[ -f $app/$f ]]; then cp -p -- "$app/$f" "$stage/$f.old"; fi
done
undo_update() {
  echo '更新未完成，尝试恢复旧程序和管理脚本。若数据库版本不兼容，请使用更新前快照。' >&2
  for f in "${files[@]}"; do
    if [[ -f $stage/$f.old ]]; then mv -fT -- "$stage/$f.old" "$app/$f"
    elif [[ $f == manage.sh && -f $app/$f ]]; then unlink "$app/$f"; fi
  done
  systemctl restart prompt.service || echo '请检查服务启动状态。' >&2
  cleanup
}
trap undo_update EXIT
for f in "${files[@]}"; do mv -fT -- "$stage/$f" "$app/$f"; done
systemctl restart prompt.service
healthy || fail '新版本未通过健康检查'
mv -fT -- "$stage/prompt.old" "$app/prompt.previous"
trap cleanup EXIT
echo '更新完成。下次一键更新：bash /opt/prompt/manage.sh --update latest'
