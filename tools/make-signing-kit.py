"""Freeze previously built and reviewed tarballs for one-click offline signing."""
import argparse, base64, hashlib, io, re, tarfile, zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('dist', type=Path)
parser.add_argument('output', type=Path)
parser.add_argument('--pin', required=True, help='verified SHA-256 of the existing public PEM')
a = parser.parse_args()


def sha(data):
    return hashlib.sha256(data).hexdigest()


def require(ok, msg):
    if not ok:
        raise SystemExit(msg)


def field(src, name, value):
    src, count = re.subn('^' + name + '=[^\n]*$', name + '=' + value, src, flags=re.M)
    require(count == 1, name + ' marker mismatch')
    return src


pub = (a.dist / 'release-public.pem').read_bytes()
require(sha(pub) == a.pin and pub.startswith(b'-----BEGIN PUBLIC KEY-----'), 'independent public pin mismatch')
part = r'(?:0|[1-9][0-9]{0,5})'
version_pattern = 'v' + r'\.'.join([part] * 3) + r'(?:-rc\.[1-9][0-9]{0,5})?'
ver = re.search(r'^const versionTag = "(' + version_pattern + r')"$', (ROOT / 'updates.go').read_text('utf8'), re.M)
require(ver, 'expected a stable or numbered RC release')
version = ver[1]
boot = (ROOT / 'install.sh').read_text('utf8')
require(boot.count('\nversion=' + version + '\n') == 1, 'version mismatch')
helper = (ROOT / 'scripts/manage.sh').read_bytes().replace(b'release_pub=BUILD_REQUIRED', b'release_pub=' + base64.b64encode(pub))
boot = field(field(boot, 'helper_digest', sha(helper)), 'release_pub', base64.b64encode(pub).decode())
payload = io.BytesIO()
with zipfile.ZipFile(payload, 'w') as z:
    z.writestr('release-public.pem', pub)
    for arch in ('amd64', 'arm64'):
        prefix = 'prompt-linux-' + arch
        name = prefix + '.tar.gz'
        data = (a.dist / name).read_bytes()
        with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz') as tf:
            require(tf.extractfile(prefix + '/manage.sh').read() == helper, 'wrong helper or signing key')
            require(tf.extractfile(prefix + '/prompt').read() == (a.dist / ('prompt-' + arch)).read_bytes(), 'binary mismatch')
        boot = field(boot, 'sig_' + arch, 'BUILD_REQUIRED')
        boot, n = re.subn('arch=' + arch + '; digest=[a-f0-9]{64}', 'arch=' + arch + '; digest=' + sha(data), boot)
        require(n == 1, 'archive marker mismatch')
        z.writestr(name, data)
    z.writestr('bootstrap.template', boot.encode())
raw = payload.getvalue()
script = (ROOT / 'tools/sign_offline.py').read_text('utf8').replace('@@VERSION@@', version).replace('@@PAYLOAD@@', sha(raw)).replace('@@FINGERPRINT@@', a.pin)
text = f'''Prompt Gallery {version} · 仅维护者离线签发，不是服务器安装包
在原签发电脑核对工具 ZIP 的 SHA-256、版本、发行内容和公钥指纹后断网。
解压到新的非同步本机目录（例如 C:\\PG-Sign\\{version}），不要在压缩包内运行。
双击 START.cmd → 输入原密钥口令 → 签发并导出回传包。不要新建或复制私钥。
只回传 RETURN-{version}.zip；不会自动上传、发布或升级。
需要 Python 3.10–3.14（含 Tk）与 Git for Windows。无 GUI 可用 python -I -B -X utf8 sign_offline.py --terminal。
当前公钥指纹：{a.pin}
'''
with zipfile.ZipFile(a.output, 'x') as z:
    z.writestr('START.cmd', (ROOT / 'tools/START.cmd').read_text('utf8').replace('\n', '\r\n').encode())
    z.writestr('sign_offline.py', script.encode())
    z.writestr('README.txt', text.encode('utf-8-sig'))
    z.writestr('payload.zip', raw)
print(version, sha(a.output.read_bytes()), a.output.name)
