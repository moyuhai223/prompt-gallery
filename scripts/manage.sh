#!/usr/bin/env bash
# Shared helpers for install.sh --menu and the installed one-command updater.
set -euo pipefail
umask 077
readonly app=/opt/prompt unit=/etc/systemd/system/prompt.service
readonly marker=$app/.prompt-retained
# Pinned when this package was built. Never accept a key from the update channel.
readonly release_pub=BUILD_REQUIRED
readonly unit_sha=74c8329d1cbcf16a882bc3b7015e009c6a2cb04c3372d13cce571e5fa5d90990
fail() { printf 'Prompt: %s\n' "$*" >&2; exit 1; }
absent() { [[ ! -e $1 && ! -L $1 ]]; }
lock_management() {
  [[ $EUID == 0 && -d /run/systemd/system ]] || fail '请在 systemd 主机以 root 操作'
  exec 8>/run/prompt-gallery.manage.lock
  flock -n 8 || fail '已有管理操作正在执行'
}
healthy() {
  local i
  for i in {1..20}; do
    if systemctl is-active --quiet prompt.service && [[ $(curl -q -fsS --noproxy '*' --max-time 3 http://127.0.0.1:8899/healthz 2>/dev/null || :) == prompt-ready ]]; then return 0; fi
    sleep 1
  done
  return 1
}
check_data() {
  local dir
  [[ $(realpath -e -- "$app") == "$app" && $(stat -c %u:%a "$app") == 0:755 ]] || fail '安装目录异常，已中止'
  getent passwd promptgallery | awk -F: -v home="$app" '$1=="promptgallery" && $3>0 && $6==home && $7~/\/nologin$/ {ok=1} END{exit !ok}' || fail '服务账号不匹配'
  for dir in "$app/data" "$app/backups"; do
    [[ -d $dir && ! -L $dir && $(stat -c %U "$dir") == promptgallery ]] || fail "目录异常：$dir"
  done
  [[ -f $app/data/prompt.db && -s $app/data/prompt.db && ! -L $app/data/prompt.db ]] || fail '当前数据库缺失或不是普通文件'
}
check_install() {
  local file fragment overrides
  check_data
  absent "$marker" || fail '目录含保留标记，不能作为正常安装操作'
  for file in "$app/prompt" "$app/backup.sh" "$app/restore.sh" "$unit"; do
    [[ -f $file && ! -L $file && $(stat -c %u "$file") == 0 && $(stat -c %a "$file") =~ ^(755|644)$ ]] || fail "程序或服务文件异常：$file"
  done
  [[ -x $app/prompt && $(realpath -e "$unit") == "$unit" ]] || fail '程序或服务路径异常'
  printf '%s  %s\n' "$unit_sha" "$unit" | sha256sum --check --status || fail '非官方服务配置，请人工核对'
  fragment=$(systemctl show -p FragmentPath --value prompt.service)
  overrides=$(systemctl show -p DropInPaths --value prompt.service)
  [[ $fragment == "$unit" && -z $overrides ]] || fail '服务含覆盖配置，已中止'
}
installed_version() {
  local text
  text=$(runuser -u promptgallery -- "$app/prompt" -version) || fail '无法读取已装版本'
  [[ $text =~ ^Prompt\ ([0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?)$ ]] || fail '未知程序版本'
  printf 'v%s\n' "${BASH_REMATCH[1]}"
}
# Never follow links, managed volumes, bind mounts or unknown installations.
check_tree() {
  local path name link mounts
  mounts=$(findmnt -rn -o TARGET) || fail '无法检查挂载点'
  [[ -n $mounts ]] || fail '无法读取挂载信息'
  while IFS= read -r path; do
    [[ $path != "$app" && $path != "$app/"* ]] || fail '安装目录含挂载点，已中止'
  done <<< "$mounts"
  link=$(find "$app" -xdev -type l -print -quit) || fail '无法检查目录'
  [[ -z $link ]] || fail '安装目录含符号链接，已中止'
  shopt -s dotglob nullglob
  for path in "$app"/*; do
    name=${path##*/}
    case $name in
      data|backups) ;;
      .prompt-retained) [[ $1 == retained && -f $path && $(stat -c %u:%a "$path") == 0:600 ]] || fail '保留标记异常' ;;
      prompt|prompt.previous|backup.sh|restore.sh|manage.sh)
        [[ $1 == installed && -f $path && $(stat -c %u "$path") == 0 ]] || fail "非预期文件：$path" ;;
      *) [[ -d $path && $name =~ ^before-restore-[0-9]{8}T[0-9]{6}Z-[0-9]+$ ]] || fail "存在未知文件或目录：$path，请人工核对" ;;
    esac
  done
  shopt -u dotglob nullglob
}
reset_admin() (
  local admin pass check active=no
  read -rp '已启用的管理员账号：' admin
  [[ $admin =~ ^[a-zA-Z0-9_.-]{3,40}$ ]] || fail '账号格式错误'
  read -rsp '新密码（至少 12 个字符、最多 256 字节）：' pass; echo
  read -rsp '再次输入：' check; echo
  [[ -n $pass && $pass == "$check" ]] || fail '密码为空或不一致'
  if systemctl is-active --quiet prompt.service; then active=yes; fi
  trap 'if [[ $active == yes ]]; then systemctl start prompt.service && healthy || fail "请检查服务启动状态"; fi' EXIT
  systemctl stop prompt.service
  printf '%s\n' "$pass" | runuser -u promptgallery -- ./prompt -reset-admin "$admin"
  unset pass check
)
confirm() {
  local answer
  if ! read -rp "$1" answer || [[ $answer != "$2" ]]; then echo '已取消，未卸载。'; exit 0; fi
}
# Construct an explicit list, not a recursive delete. Unknown files even inside
# the backup folders must be moved aside manually before requesting a purge.
purge_inventory() {
  local dir path name
  files=(); folders=()
  shopt -s dotglob nullglob
  for dir in "$app/data" "$app"/before-restore-*; do
    for path in "$dir"/*; do
      name=${path##*/}
      case $name in
        prompt.db|prompt.db-wal|prompt.db-shm|ai.json|storage.json|totp.key|snapshot-status.json)
          [[ -f $path && ! -L $path ]] || fail "数据文件异常：$path"
          files+=("${path#"$app/"}") ;;
        snapshots)
          [[ -d $path && ! -L $path ]] || fail '本机快照目录异常'
          folders+=("${path#"$app/"}")
          for path in "$dir/snapshots"/*; do
            [[ -f $path && ! -L $path && ${path##*/} =~ ^auto-[0-9]{8}T[0-9]{6}Z-[a-f0-9]{16}\.db(\.age)?$ ]] || fail "未知快照：$path"
            files+=("${path#"$app/"}")
          done ;;
        *) fail "未知数据文件：$path，请先人工核对" ;;
      esac
    done
    folders+=("${dir#"$app/"}")
  done
  for path in "$app/backups"/*; do
    [[ -f $path && ! -L $path && ( ${path##*/} == .lock || ${path##*/} =~ ^prompt-[0-9]{8}T[0-9]{6}Z-[0-9]+\.db(\.age)?$ ) ]] || fail "未知备份：$path"
    files+=("${path#"$app/"}")
  done
  folders+=(backups)
  shopt -u dotglob nullglob
}
remove_install() (
  local choice=$1 was_active=no was_enabled=no stage file version
  local -a files folders programs=(prompt prompt.previous backup.sh restore.sh manage.sh)
  check_tree installed
  version=$(installed_version)
  echo "卸载预览：Prompt $version，停止并移除 $unit 和 $app 下的程序、管理脚本及旧程序。"
  echo '不处理 1Panel 反向代理、证书、计划任务、WebDAV、S3 或 R2 远端文件。'
  if [[ $choice == 9 ]]; then
    echo "原地保留 $app/data（数据库、媒体、配置）、$app/backups、before-restore-* 和专用账号。"
    echo '用同版或新版安装脚本选择 1 重新接入，无需重建管理员。'
    confirm '输入 REMOVE 仅卸载程序，其他输入取消：' REMOVE
  else
    [[ $choice == 10 ]] || fail '无效选项'
    purge_inventory
    echo "永久清除 $app：数据库、媒体、密钥配置、本地备份和旧恢复目录（当前共 ${#files[@]} 个数据文件），并移除 promptgallery 系统账号。"
    echo '无法撤销！请先将快照和密钥配置另存到安全位置。'
    confirm '第一次确认，输入 PURGE：' PURGE
    confirm "再次确认，输入 DELETE $app：" "DELETE $app"
  fi
  check_install
  check_tree installed
  if systemctl is-active --quiet prompt.service; then was_active=yes; fi
  if systemctl is-enabled --quiet prompt.service; then was_enabled=yes; fi
  local web_was=none f
  if web_owned; then
    web_was=disabled
    if systemctl is-enabled --quiet prompt-gallery-update.socket; then web_was=enabled; fi
    if [[ -f $web_state/web.lock ]]; then
      exec 7>"$web_state/web.lock"; flock -n 7 || fail '网页升级正在运行，请稍后卸载'
    fi
  fi
  cd /opt
  stage=$(mktemp -d /opt/.prompt-remove.XXXXXXXX)
  [[ $stage == /opt/.prompt-remove.???????? && $(realpath -e "$stage") == "$stage" ]] || fail '暂存目录异常'
  rollback_detach() {
    set +e
    if [[ -d $stage/home ]] && absent "$app"; then mv -T -- "$stage/home" "$app"; fi
    for file in "${programs[@]}"; do
      if [[ -f $stage/$file ]]; then mv -T -- "$stage/$file" "$app/$file"; fi
    done
    if [[ -f $stage/prompt.service ]]; then mv -T -- "$stage/prompt.service" "$unit"; fi
    if [[ -f $marker ]]; then unlink "$marker"; fi
    for f in "${web_files[@]}"; do if [[ -f $stage/$f ]]; then mv -T -- "$stage/$f" "$web_units/$f"; fi; done
    systemctl daemon-reload
    if [[ $web_was == enabled ]]; then systemctl enable --now prompt-gallery-update.socket; fi
    if [[ $was_enabled == yes ]]; then systemctl enable prompt.service; fi
    if [[ $was_active == yes ]]; then systemctl start prompt.service; fi
    rmdir -- "$stage" || echo "暂存目录保留在 $stage" >&2
    echo '卸载失败，已尝试恢复原状态，请检查服务。' >&2
  }
  trap rollback_detach EXIT
  trap 'exit 130' INT TERM
  if [[ $web_was != none ]]; then
    systemctl disable --now prompt-gallery-update.socket
    for f in "${web_files[@]}"; do mv -T -- "$web_units/$f" "$stage/$f"; done
  fi
  systemctl stop prompt.service
  systemctl disable prompt.service
  check_tree installed
  if [[ $choice == 10 ]]; then purge_inventory; fi
  mv -T -- "$unit" "$stage/prompt.service"
  for file in "${programs[@]}"; do
    if [[ -f $app/$file ]]; then mv -T -- "$app/$file" "$stage/$file"; fi
  done
  if [[ $choice == 9 ]]; then
    printf '%s\n' "$version" > "$marker"
  else
    mv -T -- "$app" "$stage/home"
  fi
  systemctl daemon-reload
  if [[ $choice == 10 ]]; then userdel promptgallery; fi
  trap - EXIT INT TERM
  trap 'echo "清理不完整，请人工检查 $stage" >&2' ERR
  if [[ $choice == 10 ]]; then
    for file in "${files[@]}"; do unlink "$stage/home/$file"; done
    for file in "${folders[@]}"; do rmdir -- "$stage/home/$file"; done
    rmdir -- "$stage/home"
  fi
  for file in "${programs[@]}" prompt.service "${web_files[@]}"; do
    if [[ -f $stage/$file ]]; then unlink "$stage/$file"; fi
  done
  rmdir -- "$stage"
  if [[ $choice == 9 ]]; then echo "程序已卸载，数据仍在 $app。"; else echo '程序、服务和安装目录内的本机数据已移除。'; fi
)
# The only privileged web entry point. No sudoers rules, HTTP listener, user
# commands, filenames or credentials. systemd binds a group-only AF_UNIX socket.
readonly web_units=/etc/systemd/system web_state=/var/lib/prompt-gallery-update
web_unit() {
  case $1 in
    prompt-gallery-update.socket) cat <<'SOCKET'
[Unit]
Description=Prompt Gallery stable update requests
[Socket]
ListenStream=/run/prompt-gallery-update.sock
SocketUser=root
SocketGroup=promptgallery
SocketMode=0660
Accept=yes
MaxConnections=4
RemoveOnStop=yes
[Install]
WantedBy=sockets.target
SOCKET
    ;;
    prompt-gallery-update@.service) cat <<'SERVICE'
[Unit]
Description=Prompt Gallery verified stable update
[Service]
Type=exec
ExecStart=/bin/bash /opt/prompt/manage.sh --web-update
WorkingDirectory=/opt/prompt
StandardInput=socket
StandardOutput=journal
StandardError=journal
StateDirectory=prompt-gallery-update
StateDirectoryMode=0755
UMask=0077
NoNewPrivileges=yes
PrivateTmp=yes
ProtectHome=yes
ProtectSystem=full
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
SERVICE
    ;;
    *) return 1 ;;
  esac
}
web_files=(prompt-gallery-update.socket prompt-gallery-update@.service)
web_owned() {
  local f
  for f in "${web_files[@]}"; do
    [[ -f $web_units/$f && ! -L $web_units/$f && $(stat -c %u "$web_units/$f") == 0 ]] || return 1
    web_unit "$f" | cmp -s - "$web_units/$f" || return 1
  done
}
# Only provision a missing pair. Respect operator-disabled units and never
# overwrite a custom unit. A failed optional setup must not brick CLI upgrades.
install_web() (
  local f tmp
  for f in "${web_files[@]}"; do
    if ! absent "$web_units/$f"; then
      web_owned || echo '网页升级单元不是标准配置，已保留，请使用终端升级。' >&2
      return 0
    fi
  done
  tmp=$(mktemp -d "$web_units/.pg-upgrade.XXXXXXXX") || return 1
  trap 'for f in "${web_files[@]}"; do if [[ -f $tmp/$f ]]; then unlink "$tmp/$f"; fi; done; rmdir "$tmp"' EXIT
  for f in "${web_files[@]}"; do
    web_unit "$f" > "$tmp/$f" && chmod 644 "$tmp/$f" || return 1
  done
  for f in "${web_files[@]}"; do ln "$tmp/$f" "$web_units/$f" || return 1; done
  if ! systemctl daemon-reload || ! systemctl enable --now prompt-gallery-update.socket; then
    systemctl disable --now prompt-gallery-update.socket || :
    for f in "${web_files[@]}"; do if [[ $tmp/$f -ef $web_units/$f ]]; then unlink "$web_units/$f"; fi; done
    systemctl daemon-reload || :
    return 1
  fi
)
# Atomically replace only the current job and retain the last 20 operations.
# Never persist command output, paths, arguments, session data or passwords.
web_progress() {
  [[ -n ${PROMPT_WEB_ID:-} ]] || return 0
  local tmp
  tmp=$(mktemp "$web_state/.stage.XXXXXXXX") || return 1
  {
    printf '%s %s %s %s\n' "$PROMPT_WEB_ID" "$PROMPT_WEB_OLD" "$PROMPT_WEB_TARGET" "$1"
    if [[ -f $web_state/history ]]; then
      awk -v job="$PROMPT_WEB_ID" '$1!=job && ++n<20' "$web_state/history"
    fi
  } > "$tmp" && chmod 644 "$tmp" && mv -fT -- "$tmp" "$web_state/history"
}
web_finish() {
  local job from to state
  if read -r job from to state < "$web_state/history" && [[ $job == "$PROMPT_WEB_ID" ]]; then
    case $state in done|restored|manual|current|changed) return 0 ;; esac
    case $state in rollback|restart|health) web_progress manual ;; *) web_progress failed ;; esac
  fi
}
web_update() (
  local tag request channel=stable
  [[ $EUID == 0 && -S /dev/stdin && -d $web_state && ! -L $web_state && $(stat -c %u:%a "$web_state") == 0:755 ]] || exit 1
  # Preserve the v2.9.1 stable protocol. RC requests must be explicit and
  # cannot provide a command, URL, path or arbitrary channel name.
  IFS= read -r -n 40 -t 5 request || exit 1
  if [[ $request =~ ^v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$ ]]; then
    tag=$request
  elif [[ $request =~ ^preview\ v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})-rc\.[1-9][0-9]{0,5}$ ]]; then
    tag=${request#preview }; channel=preview
  else
    exit 1
  fi
  exec 7>"$web_state/web.lock"
  flock -n 7 || { printf 'busy\n' >&0; exit 1; }
  check_install
  PROMPT_WEB_OLD=$(installed_version)
  PROMPT_WEB_ID="$(date +%s).$BASHPID"
  PROMPT_WEB_TARGET=$tag
  export PROMPT_WEB_ID PROMPT_WEB_TARGET PROMPT_WEB_OLD
  trap web_finish EXIT
  web_progress checking
  printf '%s\n' "$PROMPT_WEB_ID" >&0
  exec 0</dev/null
  update_channel "$channel"
  web_progress done
)

# The planner returns only a validated tag and SHA-256, never a URL or shell code.
# Use the same pinned --update path for the actual backup, lock and health check.
update_channel() (
  local channel=$1 tool old work page plan tag digest
  case $channel in latest|stable|preview) ;; *) fail '升级参数应为 latest、stable 或 preview' ;; esac
  [[ $(uname -s) == Linux && -d /run/systemd/system && $EUID == 0 ]] || fail '请在使用 systemd 的 Linux 主机上以 root 运行'
  tool=$(cd -- "$(dirname -- "$0")" && pwd -P)
  cd "$tool"
  check_install
  check_tree installed
  old=$(installed_version)
  echo "已装 $old，正在检查 GitHub 发布版本（$channel）…"
  work=$(mktemp -d "${TMPDIR:-/tmp}/prompt-update.XXXXXXXX")
  trap 'for f in releases.json install.sh SHA256SUMS.txt SHA256SUMS.txt.sig verify.pem; do if [[ -f $work/$f ]]; then unlink "$work/$f"; fi; done; rmdir -- "$work"' EXIT
  local -a planner=(./prompt -plan-update "$channel" "$old")
  if [[ $tool == "$app" ]]; then planner=(runuser -u promptgallery -- "${planner[@]}"); fi
  for page in {1..10}; do
    curl -q --proto '=https' -fsS --retry 2 --connect-timeout 10 --max-time 45 --max-filesize 8388608 \
      "https://api.github.com/repos/moyuhai223/prompt-gallery/releases?per_page=100&page=$page" >> "$work/releases.json" || fail '无法读取 GitHub 发布信息，未更改服务。'
    plan=$("${planner[@]}" < "$work/releases.json") || fail '发布信息不完整，未更改服务。'
    [[ $plan == more ]] || break
  done
  [[ $plan != more ]] || fail '发布列表过长，无法确认最新版本。'
  if [[ $plan == current ]]; then
    if [[ -n ${PROMPT_WEB_ID:-} ]]; then web_progress current; exit 1; fi
    echo "已是最新版本或高于所选渠道（$old），未备份、未重启。"; return 0; fi
  read -r tag digest <<< "$plan"
  [[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$ && $digest =~ ^[0-9a-f]{64}$ ]] || fail '更新计划无效'
  local planned_channel=stable
  if [[ $tag == *-rc.* ]]; then planned_channel=preview; fi
  if [[ -n ${PROMPT_WEB_ID:-} && ( $tag != "$PROMPT_WEB_TARGET" || $old != "$PROMPT_WEB_OLD" || $channel != "$planned_channel" ) ]]; then
    web_progress changed; fail '待升级版本已发生变化，请重新确认'
  fi
  web_progress download
  echo "准备升级：$old → $tag"
  export PROMPT_UPDATE_TARGET=$tag
  if [[ $tool != "$app" && -f SHA256SUMS && $(./prompt -version) == "Prompt ${tag#v}" ]]; then
    bash ./update.sh
    return
  fi
  curl -q --proto '=https' --proto-redir '=https' -fsSL --retry 2 --connect-timeout 15 --max-time 90 --max-filesize 1048576 \
    "https://github.com/moyuhai223/prompt-gallery/releases/download/$tag/install.sh" -o "$work/install.sh" || fail '下载更新脚本失败'
  printf '%s  %s\n' "$digest" "$work/install.sh" | sha256sum --check --status || fail '更新脚本 SHA256 校验失败'
  grep -Fxq "version=$tag" "$work/install.sh" || fail '更新脚本版本不匹配'
  web_progress verify
  local asset
  command -v openssl >/dev/null && command -v base64 >/dev/null || fail '验签需要 openssl 和 base64，未启动升级'
  printf '%s' "$release_pub" | base64 -d > "$work/verify.pem" || fail '未配置有效的发行公钥'
  for asset in SHA256SUMS.txt SHA256SUMS.txt.sig; do
    curl -q --proto '=https' --proto-redir '=https' -fsSL --retry 2 --connect-timeout 15 --max-time 90 --max-filesize 65536 \
      "https://github.com/moyuhai223/prompt-gallery/releases/download/$tag/$asset" -o "$work/$asset" || fail '缺少签名或清单，未启动升级'
  done
  openssl dgst -sha256 -verify "$work/verify.pem" -signature "$work/SHA256SUMS.txt.sig" "$work/SHA256SUMS.txt" >/dev/null || fail '发行清单签名校验失败，未启动升级'
  grep -Fxq "$digest  install.sh" "$work/SHA256SUMS.txt" || fail '安装脚本与签名清单不一致，未启动升级'
  echo '发行清单签名验证通过。'
  web_progress package
  bash "$work/install.sh" --update
)
manage() {
  if [[ $# == 1 && ${1:-} == --web-update ]]; then web_update; return; fi
  if [[ ${1:-} == --update ]]; then
    [[ $# == 2 ]] || fail '用法：bash /opt/prompt/manage.sh --update latest|stable|preview'
    update_channel "$2"
    return
  fi
  [[ $# == 1 && $EUID == 0 ]] || fail '请通过官方安装脚本 --menu 操作'
  cd "$app"
  case $1 in
    6|7) check_install ;;
  esac
  case $1 in
    6) exec bash ./backup.sh ;;
    7) read -rp '可信快照的绝对路径（.db 或 .db.age）：' snapshot
       [[ $snapshot == /* && -f $snapshot ]] || fail '请填写快照的绝对路径'
       exec bash ./restore.sh "$snapshot" ;;
  esac
  lock_management
  check_install
  case $1 in
    2) runuser -u promptgallery -- ./prompt -check-updates ;;
    4) installed_version; systemctl status --no-pager --lines=0 prompt.service ;;
    5) systemctl restart prompt.service; healthy || fail '重启后健康检查失败'; echo '服务运行正常。' ;;
    8) reset_admin ;;
    9|10) remove_install "$1" ;;
    *) fail '无效操作' ;;
  esac
}
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then manage "$@"; fi
