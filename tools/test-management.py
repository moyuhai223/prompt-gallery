"""Run a disposable end-to-end management fixture with a native gallery binary.
Usage from repo root: go build -o ../test-server . && python3 tools/test-management.py ../test-server
The host systemd, accounts, download and ownership commands are NOT used.
"""
import base64, hashlib, io, json, os, re, sqlite3, subprocess, sys, tarfile, tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
BASH = 'C:/Program Files/Git/bin/bash.exe' if os.name == 'nt' else 'bash'

def posix(path):
    s = path.resolve().as_posix()
    return '/' + s[0].lower() + s[2:] if os.name == 'nt' else s

def sha(data):
    return hashlib.sha256(data).hexdigest()

def write(p, s):
    p.write_bytes(s.encode('utf-8'))

MOCK = r'''
[[ $FIXTURE == */prompt-management-* && -f $FIXTURE/fixture-only ]] || exit 96
uname() { if [[ $1 == -s ]]; then echo Linux; else echo x86_64; fi; }
stat() {
  case $2 in
    %u:%a) if [[ $3 == */.prompt-retained ]]; then echo 0:600; else echo 0:755; fi ;;
    %u) echo 0 ;;
    %a) echo 755 ;;
    %U) echo promptgallery ;;
    *) exit 96 ;;
  esac
}
getent() { [[ -e $FIXTURE/account ]] && echo "promptgallery:x:978:978::$FIXTURE/opt/prompt:/usr/sbin/nologin"; }
id() { if [[ $1 == -un ]]; then echo promptgallery; else [[ -e $FIXTURE/account ]]; fi; }
useradd() { echo yes > "$FIXTURE/account"; }
userdel() { [[ $1 == promptgallery && $TEST_FAIL != userdel ]] && echo removed > "$FIXTURE/deleted"; }
chown() { :; }
nologin() { :; }
ss() { :; }
flock() { [[ $TEST_FAIL != locked ]]; }
sleep() { :; }
findmnt() { echo /; if [[ $TEST_FAIL == mount ]]; then echo "$FIXTURE/opt/prompt/data/external"; fi; }
curl() {
  case "$*" in
    *'https://api.github.com/repos/moyuhai223/prompt-gallery/releases?per_page=100&page=1')
      [[ $TEST_FAIL != network ]] || return 22
      cat "$FIXTURE/releases.json" ;;
    *'https://github.com/moyuhai223/prompt-gallery/releases/download/v99.0.0/install.sh -o '*)
      cp "$FIXTURE/download.sh" "${!#}" ;;
    *'/v99.0.0/SHA256SUMS.txt -o '*) cp "$FIXTURE/SHA256SUMS.txt" "${!#}" ;;
    *'/v99.0.0/SHA256SUMS.txt.sig -o '*)
      [[ $TEST_FAIL != unsigned ]] || return 22
      cp "$FIXTURE/SHA256SUMS.txt.sig" "${!#}" ;;
    *'http://127.0.0.1:8899/healthz') [[ $TEST_FAIL != health ]] && echo prompt-ready ;;
    *) exit 99 ;;
  esac
}
install() {
  local dir=no
  local -a args=()
  while (( $# )); do case $1 in -d) dir=yes;shift;; -m|-o|-g) shift 2;; *) args+=("$1"); shift;; esac; done
  if [[ $dir == yes ]]; then mkdir -p "${args[@]}"; else cp "${args[@]}"; fi
}
runuser() {
  [[ $1 == -u && $2 == promptgallery && $3 == -- ]] || exit 97
  shift 3
  TEST_UID=42 "$@"
}
systemctl() {
  local service=$FIXTURE/etc/systemd/system/prompt.service
  echo "$*" >>"$FIXTURE/events"
  [[ $TEST_FAIL != "$1" ]] || return 1
  if [[ ${!#} == prompt-gallery-update.socket ]]; then return 0; fi
  case $1 in
    cat) [[ -f $service ]] ;;
    show) if [[ $3 == FragmentPath ]]; then echo "$service"; elif [[ $TEST_FAIL == override ]]; then echo unsafe; fi ;;
    status) cat "$FIXTURE/active" ;;
    is-active) [[ $(cat "$FIXTURE/active") == yes ]] ;;
    is-enabled) [[ $(cat "$FIXTURE/enabled") == yes ]] ;;
    start|restart) echo yes > "$FIXTURE/active" ;;
    stop) echo no > "$FIXTURE/active" ;;
    enable) echo yes > "$FIXTURE/enabled"; if [[ $2 == --now ]]; then echo yes > "$FIXTURE/active"; fi ;;
    disable) echo no > "$FIXTURE/enabled"; if [[ $2 == --now ]]; then echo no > "$FIXTURE/active"; fi ;;
    daemon-reload) : ;;
    *) exit 98 ;;
  esac
}
'''

def exercise(tmp, binary):
    base = posix(tmp)
    assert tmp.name.startswith('prompt-management-') and tmp.resolve() == tmp and not re.search(r'[^a-zA-Z0-9/_.-]', base), base
    app = tmp / 'opt/prompt'
    db = app / 'data/prompt.db'
    unit = tmp / 'etc/systemd/system/prompt.service'
    for d in (app.parent, unit.parent, tmp/'run/systemd/system', tmp/'scratch'):
        d.mkdir(parents=True)
    for n in ('fixture-only', 'active', 'enabled', 'events', 'offsite', '1Panel'):
        write(tmp/n, 'no')
    write(tmp/'mocks', MOCK)
    env = dict(os.environ, FIXTURE=base, BASH_ENV=base+'/mocks', TEST_UID='0', TEST_CLI=posix(binary), TMPDIR=base+'/scratch')
    def fixture(s):
        s = re.sub(r'/(opt|etc/systemd|run)/?', lambda m: base+m.group(), s).replace('$EUID', '$TEST_UID')
        assert not re.search(r'(^|[\s"=])/(opt|etc/systemd|run)(/|\s|$)',s,re.M)
        if s.startswith('#!/usr/bin/env bash'):
            guard = 'for cmd in systemctl useradd userdel chown runuser install; do [[ $(type -t "$cmd") == function ]] || exit 95; done'
            s = s.replace('set -euo pipefail', guard+'\nset -euo pipefail', 1)
        return s
    def source(p):
        return (ROOT/p).read_text(encoding='utf-8')
    # Disposable key, unrelated to any release or installed service.
    key=tmp/'fixture-key.pem'
    subprocess.run(['openssl','genpkey','-algorithm','RSA','-pkeyopt','rsa_keygen_bits:3072','-out',str(key)],check=True,stderr=subprocess.DEVNULL)
    public=base64.b64encode(subprocess.check_output(['openssl','pkey','-in',str(key),'-pubout']))
    def sign(path):
        return subprocess.check_output(['openssl','dgst','-sha256','-sign',str(key),str(path)])
    payload = {p.name:fixture(source(p)).encode() for p in (ROOT/'scripts').glob('*.sh')}
    payload['manage.sh']=payload['manage.sh'].replace(b'release_pub=BUILD_REQUIRED',b'release_pub='+public)
    payload['prompt.service'] = fixture(source('prompt.service')).encode()
    payload['manage.sh'] = payload['manage.sh'].replace(sha((ROOT/'prompt.service').read_bytes()).encode(),sha(payload['prompt.service']).encode())
    payload['prompt'] = b'''#!/usr/bin/env bash
if [[ $1 == -check-updates ]]; then echo 'fixture check only'; exit 0; fi
if [[ $1 == -backup && $TEST_FAIL == backup ]]; then exit 43; fi
exec "$TEST_CLI" "$@"
'''
    payload['SHA256SUMS'] = ''.join(f'{sha(data)}  {n}\n' for n,data in payload.items()).encode()
    with tarfile.open(tmp/'fixture.tar.gz','w:gz') as tar:
        for name,data in payload.items():
            item = tarfile.TarInfo('prompt-linux-amd64/'+name)
            item.size = len(data)
            item.mode = 0o755
            tar.addfile(item, io.BytesIO(data))
    boot = fixture(source('install.sh')).replace('if [[ -t 0 ]];','if true;')
    boot = re.sub('helper_digest=(?:[a-f0-9]{64}|BUILD_REQUIRED)', 'helper_digest='+sha(payload['manage.sh']), boot)
    boot = re.sub('arch=amd64; digest=[a-f0-9]{64}', 'arch=amd64; digest='+sha((tmp/'fixture.tar.gz').read_bytes()), boot)
    boot = boot[:boot.index('# BEGIN download')] + 'fetch_package() { cp -- "$FIXTURE/fixture.tar.gz" "$archive"; }\n' + boot[boot.index('# END download'):]
    boot=re.sub(r'^release_pub=.*$', 'release_pub='+public.decode(), boot, flags=re.M)
    boot=re.sub(r'^sig_amd64=.*$', 'sig_amd64='+base64.b64encode(sign(tmp/'fixture.tar.gz')).decode(), boot, flags=re.M)
    boot=re.sub(r'^sig_arm64=.*$', 'sig_arm64=UNUSED', boot, flags=re.M)
    write(tmp/'install.sh', boot)
    pw = 'fixture-only-local-4567'
    def action(name, answers, fail='', ok=True, expect='', args=('--menu',)):
        p = subprocess.run([BASH, 'install.sh', *args], cwd=tmp, env=dict(env, TEST_FAIL=fail), input=(answers+'\n').encode(), capture_output=True, timeout=65)
        p.stdout=p.stdout.decode('utf-8', errors='replace').replace('\r\n','\n')
        p.stderr=p.stderr.decode('utf-8', errors='replace').replace('\r\n','\n')
        assert pw not in p.stdout+p.stderr
        print('CASE', name, 'exit', p.returncode, flush=True)
        print(p.stdout.split('0. 退出\n')[-1].strip(),flush=True)
        if p.stderr: print(p.stderr.strip(),file=sys.stderr,flush=True)
        assert (p.returncode == 0) == ok and expect in p.stdout+p.stderr, (name,p.stdout,p.stderr)
    def live():
        assert all((tmp/n).read_text().strip() == 'yes' for n in ('active','enabled'))
        assert unit.is_file() and db.is_file() and (app/'manage.sh').is_file()
    def query(sql):
        with sqlite3.connect(db) as conn:
            row = conn.execute(sql).fetchone()
        conn.close()
        return row
    def preserved():
        assert query('SELECT id,name FROM users') == (1,'owner')
        assert query('SELECT original FROM media') == (b'original',)
        assert query('SELECT doc FROM works') == ('fixture',)
    action('cancel empty', '')
    action('invalid option', '42', ok=False, expect='选项无效')
    action('fresh install', '1\nowner\n'+pw+'\n'+pw, expect='运行正常')
    live()
    query("INSERT INTO media VALUES(1,'id','image/png',x'6f726967696e616c',x'61',0)")
    query("INSERT INTO works VALUES(1,'id','fixture')")
    for n in ('ai.json','storage.json'):
        write(db.parent/n,'{}')
    action('existing installation protected','1',ok=False,expect='不会覆盖')
    action('check only','2',expect='fixture check only')
    action('status','4',expect='yes')
    action('restart','5',expect='运行正常')
    action('backup','6',expect='快照')
    saved = next((app/'backups').glob('*.db'))
    snapshot = posix(saved)
    old_hash = query('SELECT hash FROM users')
    query("INSERT INTO sessions VALUES (x'01',1,9999)")
    action('password mismatch','8\nowner\n'+pw+'\nwrong',ok=False,expect='不一致')
    action('not administrator','8\nunknown\n'+pw+'\n'+pw,ok=False,expect='未找到')
    live()
    assert query('SELECT hash FROM users') == old_hash and query('SELECT count(*) FROM sessions') == (1,)
    action('password reset','8\nowner\n'+pw+'2\n'+pw+'2',expect='已重置')
    assert query('SELECT hash FROM users') != old_hash and query('SELECT count(*) FROM sessions') == (0,)
    live()
    restore = '7\n'+snapshot+'\n'
    action('restore cancelled',restore+'no',ok=False)
    action('restore rejected','7\n'+base+'/offsite\nRESTORE',ok=False)
    action('restore health failure',restore+'RESTORE','health',False,'已切回')
    assert query('SELECT hash FROM users') != old_hash and not any(p.is_dir() for p in app.glob('restore.*'))
    action('restore works',restore+'RESTORE',expect='恢复完成')
    assert query('SELECT hash FROM users') == old_hash
    assert any((p/'storage.json').exists() for p in app.glob('before-restore-*'))
    live(); preserved()
    print('PASS real SQLite restore of administrator, original and work; old configuration retained',flush=True)
    for n in ('ai.json','storage.json'): write(db.parent/n,'{}')
    # Simulate the previous official layout, with no helper and a 2.6 version response.
    (app/'manage.sh').unlink()
    old_backup = '#!/usr/bin/env bash\ncd "'+base+'/opt/prompt"\nif [[ $TEST_FAIL == backup ]]; then exit 43; fi\nexec ./prompt -backup "backups/prompt-20261227T000000Z-$$.db"\n'
    write(app/'backup.sh',old_backup)
    write(app/'prompt',payload['prompt'].decode().replace('exec "$TEST_CLI"', 'if [[ $1 == -version ]]; then echo "Prompt 2.6.0-rc.1";exit 0;fi\nexec "$TEST_CLI"'))
    previous = (app/'prompt').read_bytes()
    action('backup failure prevents update','3','backup',False)
    action('failed upgrade restores binary + scripts','3','health',False,'尝试恢复旧程序')
    assert not (app/'manage.sh').exists() and (app/'prompt').read_bytes()==previous and (app/'backup.sh').read_text()==old_backup
    def release(tag, digest):
        asset = dict(name='install.sh', state='uploaded', digest='sha256:'+digest)
        write(tmp/'releases.json', json.dumps([dict(tag_name=tag, prerelease='-rc.' in tag, draft=False, assets=[asset])]))
    tag = re.search(r'^version=(v[^\n]+)', boot, re.M)[1]
    release(tag, sha(boot.encode()))
    auto = ('--update', 'latest')
    action('upgrade older layout', '', expect='更新完成', args=auto)
    def current_state():
        return ((tmp/'events').read_text().count('restart prompt.service'), sorted((app/'backups').glob('*.db')), (app/'prompt').read_bytes())
    before = current_state()
    action('already current from menu', '11', expect='未备份、未重启')
    action('already current from saved script', '', expect='未备份、未重启', args=auto)
    action('reject bad channel', '', ok=False, expect='升级参数', args=('--update', 'nightly'))
    action('fail closed on network error', '', 'network', False, '无法读取 GitHub', auto)
    write(tmp/'releases.json', '[{')
    action('reject malformed response', '', ok=False, expect='发布信息不完整', args=auto)
    release('v99.0.0', '1'*64)
    download = tmp/'download.sh'
    write(download, 'version=v98.0.0\nexit 90\n')
    action('reject wrong script hash', '', ok=False, expect='SHA256 校验失败', args=auto)
    release('v99.0.0', sha(download.read_bytes()))
    action('reject wrong script version', '', ok=False, expect='更新脚本版本不匹配', args=auto)
    write(download, 'version=v99.0.0\n[[ $# == 1 && $1 == --update && $PROMPT_UPDATE_TARGET == v99.0.0 ]] && echo pinned-only\n')
    release('v99.0.0', sha(download.read_bytes()))
    manifest=tmp/'SHA256SUMS.txt'; signature=tmp/'SHA256SUMS.txt.sig'
    write(manifest,'0'*64+'  install.sh\n')
    signature.write_bytes(sign(manifest))
    action('reject absent detached signature', '', 'unsigned', False, '缺少签名', auto)
    action('reject wrong signed installer digest', '', ok=False, expect='签名清单不一致', args=auto)
    write(manifest,sha(download.read_bytes())+'  install.sh\n')
    action('reject unsigned manifest change', '', ok=False, expect='签名校验失败', args=auto)
    assert before == current_state()
    signature.write_bytes(sign(manifest))
    action('verified future installer invoked exactly once in pinned mode', '', expect='pinned-only', args=auto)
    assert before == current_state() and not list((tmp/'scratch').glob('prompt-update.*'))
    print('PASS no repeat restart, snapshot, program change or leftover download',flush=True)
    assert (app/'prompt.previous').read_bytes()==previous
    live(); preserved()
    helper = app/'manage.sh'
    helper_data = helper.read_bytes()
    write(helper, 'exit 0')
    action('helper integrity', '9\nREMOVE', ok=False, expect='校验不符')
    helper.write_bytes(helper_data)
    action('management lock','9\nREMOVE','locked',False,'已有管理操作')
    action('refuse bind mount','9\nREMOVE','mount',False,'挂载点')
    action('refuse drop-in','9\nREMOVE','override',False,'覆盖配置')
    old_unit=unit.read_bytes(); write(unit,'foreign unit')
    action('refuse foreign service','9\nREMOVE',ok=False,expect='非官方')
    unit.write_bytes(old_unit)
    write(app/'unknown','unrecognized')
    action('refuse unknown file','9\nREMOVE',ok=False,expect='未知')
    (app/'unknown').unlink()
    write(app/'data/notes.txt','unrecognized')
    action('refuse unexpected data','10',ok=False,expect='未知数据')
    (app/'data/notes.txt').unlink()
    try:
        (app/'backups/link').symlink_to(tmp/'offsite')
    except OSError:
        if os.name != 'nt': raise
        print('SKIP OS symlink creation: no Windows symlink privilege')
    else:
        action('refuse symlink','10',ok=False,expect='符号链接')
        (app/'backups/link').unlink()
    action('cancel removal','9\nno',expect='已取消')
    action('cancel first confirmation','10\nno',expect='已取消')
    action('cancel second confirmation','10\nPURGE\nno',expect='已取消')
    action('uninstall stop fails','9\nREMOVE','stop',False,'卸载失败')
    action('uninstall reload fails','9\nREMOVE','daemon-reload',False,'卸载失败')
    live(); preserved()
    before = {p:sha(p.read_bytes()) for p in app.rglob('*') if p.is_file() and p.parent != app}
    action('keep','9\nREMOVE',expect='程序已卸载')
    marker = app/'.prompt-retained'
    assert marker.is_file() and not unit.exists() and not (app/'prompt').exists()
    assert before == {p:sha(p.read_bytes()) for p in app.rglob('*') if p.is_file() and p.parent != app}
    print('PASS byte-for-byte retained data, private settings, media, snapshots and restore history',len(before),flush=True)
    retained = marker.read_bytes()
    write(marker, 'v9.0.0')
    action('no downgrade', '1\nRECONNECT', ok=False, expect='目标版本过旧')
    marker.write_bytes(retained)
    action('cancel reconnect','1\nno',ok=False,expect='已取消')
    action('failed reconnect','1\nRECONNECT','health',False,'仍保留数据')
    assert marker.is_file() and not unit.exists() and not (app/'prompt').exists()
    action('reconnect','1\nRECONNECT',expect='已重新接入')
    live(); preserved()
    assert (unit.parent/'prompt-gallery-update.socket').is_file()
    assert (unit.parent/'prompt-gallery-update@.service').is_file()
    assert not marker.exists() and query('SELECT hash FROM users')==old_hash and saved.is_file()
    assert (db.parent/'storage.json').read_text()=='{}' and (db.parent/'ai.json').read_text()=='{}'
    purge='10\nPURGE\nDELETE '+base+'/opt/prompt'
    action('account removal fails',purge,'userdel',False,'卸载失败')
    live(); preserved()
    assert not (tmp/'deleted').exists()
    action('confirmed purge of fixture only',purge,expect='本机数据已移除')
    assert not (unit.parent/'prompt-gallery-update.socket').exists() and not (unit.parent/'prompt-gallery-update@.service').exists()
    assert (tmp/'deleted').is_file() and not app.exists() and not unit.exists() and not list(app.parent.iterdir())
    assert (tmp/'offsite').read_text()=='no' and (tmp/'1Panel').read_text()=='no'
    print('PASS verified isolation: 1Panel and remote storage sentinels untouched')

if __name__=='__main__':
    binary = Path(sys.argv[1]).resolve(strict=True)
    with tempfile.TemporaryDirectory(prefix='prompt-management-') as directory:
        exercise(Path(directory).resolve(), binary)
