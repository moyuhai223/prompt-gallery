"""Offline maintainer signer. Never generate, rotate, export or upload private keys.
Only the frozen copy made by make-signing-kit.py is runnable.
"""
import base64, getpass, hashlib, io, os, re, subprocess, sys, tempfile, zipfile
from pathlib import Path

BASE = Path(__file__).resolve().parent
PAYLOAD_SHA256 = '@@PAYLOAD@@'
PIN = '@@FINGERPRINT@@'
VERSION = '@@VERSION@@'
ARCHES = ('amd64', 'arm64')
NAMES = tuple('prompt-linux-' + a + '.tar.gz' for a in ARCHES)
MANIFEST = 'SHA256SUMS.txt'
PUB = 'release-public.pem'
PRIVATE = 'release-private.pem'
RETURN = 'RETURN-' + VERSION + '.zip'


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def checked_data():
    require(re.fullmatch(r'v(?:0|[1-9][0-9]{0,5})(?:\.(?:0|[1-9][0-9]{0,5})){2}(?:-rc\.[1-9][0-9]{0,5})?', VERSION), '仅可签发正式版或编号 RC 测试版。')
    raw = (BASE / 'payload.zip').read_bytes()
    require(digest(raw) == PAYLOAD_SHA256, '输入内容变动，请重新核对离线包。')
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        require(sorted(z.namelist()) == sorted([PUB, 'bootstrap.template', *NAMES]), '离线包内容异常。')
        data = {n: z.read(n) for n in z.namelist()}
    require(digest(data[PUB]) == PIN, '发行公钥指纹不匹配。')
    script = data['bootstrap.template'].decode('utf-8')
    require(script.count('\nversion=' + VERSION + '\n') == 1, '版本不匹配。')
    for a, name in zip(ARCHES, NAMES):
        require(('arch=' + a + '; digest=' + digest(data[name]) + ' ') in script, '归档摘要不匹配。')
    return data


def openssl_path():
    if os.name == 'nt':
        roots = [Path(os.environ.get('ProgramFiles', r'C:\Program Files'))]
        candidates = [r / suffix for r in roots for suffix in ('Git/usr/bin/openssl.exe', 'Git/mingw64/bin/openssl.exe', 'OpenSSL-Win64/bin/openssl.exe')]
    else:
        candidates = [Path('/usr/bin/openssl'), Path('/usr/local/bin/openssl')]
    for p in candidates:
        if p.is_file():
            return p.resolve()
    raise ValueError('没有找到系统 OpenSSL。Windows 请先准备好受信任的 Git for Windows（默认安装目录）。')


def ssl(cwd, *args, password=None):
    op = openssl_path()
    # stdin only; no passphrase in argv, environment variables, transcript or temporary files.
    p = subprocess.run([str(op), *args], cwd=cwd, input=b'' if password is None else password + b'\n',
                       stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120)
    require(p.returncode == 0, 'OpenSSL ' + args[0] + ' 失败，请核对口令和本机工具。未覆盖现有私钥。')
    return p.stdout


def vault_path():
    root = Path(os.environ['LOCALAPPDATA']) if os.name == 'nt' else Path.home()
    raw = root / ('PromptGallery-Release' if os.name == 'nt' else '.prompt-gallery-release')
    require(root.is_dir() and root.is_absolute() and not raw.is_symlink(), '需要独立的本机密钥目录。')
    vault = raw.resolve()
    require(vault.parent == root.resolve() and not str(vault).startswith('\\\\'), '密钥目录不能重定向或位于共享盘。')
    for p in (vault, BASE):
        require(not any(s in str(p).lower() for s in ('onedrive', 'dropbox', 'icloud', 'google drive', 'googledrive', 'syncthing')), '请移到不同步的本机目录。')
    require(vault != BASE and vault not in BASE.parents and BASE not in vault.parents, '密钥目录必须与签发工具分开。')
    return vault


def exclusive(path, body):
    with path.open('xb') as f:
        f.write(body)
        f.flush()
        os.fsync(f.fileno())


def identity(vault, password):
    key = vault / PRIVATE
    require(vault.is_dir() and not vault.is_symlink(), '没有找到原发行密钥目录。请在原设备上运行，不会创建新密钥。')
    require(key.is_file() and not key.is_symlink() and key.read_bytes().startswith(b'-----BEGIN ENCRYPTED PRIVATE KEY-----'),
            '缺少加密密钥。不要删除或覆盖既有目录，请先检查备份。')
    if os.name != 'nt':
        require(not (vault.stat().st_mode & 0o077 or key.stat().st_mode & 0o077) and key.stat().st_uid == os.getuid(), '请核查密钥目录所有者和访问权限。')
    public = ssl(vault, 'pkey', '-in', PRIVATE, '-passin', 'stdin', '-pubout', password=password)
    require(digest(public) == PIN, '不是此版本的发行密钥，已停止。')
    require(not (vault / PUB).is_symlink() and (vault / PUB).read_bytes() == public, '现有公钥与私钥不匹配。')
    return public


def field(script, name, value):
    script, n = re.subn('^' + name + '=[^\n]*$', name + '=' + value, script, flags=re.M)
    require(n == 1, '安装器字段不匹配。')
    return script


def offline(script, archives):
    require(script.count('offline=no') == 1, '离线模板不匹配。')
    script = script.replace('offline=no', 'offline=yes', 1)
    parts = [script[:script.index('# BEGIN download')], 'fetch_package() {\n  case "$arch" in\n']
    for arch, name in zip(ARCHES, NAMES):
        parts.append(f'''    {arch}) base64 -d > "$archive" <<'PROMPT_{arch}'\n''')
        parts.append(base64.encodebytes(archives[name]).decode('ascii'))
        parts.append(f'PROMPT_{arch}\n      ;;\n')
    parts.append('  esac\n}\n' + script[script.index('# END download'):])
    return ''.join(parts).encode()


def sign_release(data, vault, public, password):
    with tempfile.TemporaryDirectory(prefix='verify-', dir=vault) as temp:
        stage = Path(temp)
        def sign(name, content):
            # Relative names keep OpenSSL compatible with non-ASCII user profiles.
            target = stage / name
            exclusive(target, content)
            rel = stage.name + '/' + name
            signature = ssl(vault, 'dgst', '-sha256', '-sign', PRIVATE, '-passin', 'stdin', rel, password=password)
            exclusive(stage / (name + '.sig'), signature)
            ssl(vault, 'dgst', '-sha256', '-verify', PUB, '-signature', rel + '.sig', rel)
            return signature
        boot = field(data['bootstrap.template'].decode(), 'release_pub', base64.b64encode(public).decode())
        archives = {name: data[name] for name in NAMES}
        response = {PUB: public}
        for arch, name in zip(ARCHES, NAMES):
            signature = sign(name, archives[name])
            response[name + '.sig'] = signature
            boot = field(boot, 'sig_' + arch, base64.b64encode(signature).decode())
        files = {'install.sh': boot.encode(), 'prompt-install.sh': offline(boot, archives), **archives}
        manifest = ''.join(digest(b) + '  ' + n + '\n' for n, b in files.items()).encode()
        response[MANIFEST] = manifest
        response[MANIFEST + '.sig'] = sign(MANIFEST, manifest)
        require(len(response) == 5 and all(b'PRIVATE KEY' not in b for b in response.values()), '回传文件检查失败。')
        output = io.BytesIO()
        with zipfile.ZipFile(output, 'w') as z:
            for name, content in response.items():
                z.writestr(name, content)
        return output.getvalue()


def issue(data, password):
    result = BASE / RETURN
    require(not result.exists() and not result.is_symlink(), '回传包已存在，不会覆盖。')
    require(16 <= len(password) and len(password.encode()) <= 256 and not any(x in password for x in '\n\r\0'), '请输入原发行密钥口令。')
    vault = vault_path()
    password = password.encode()
    public = identity(vault, password)
    bundle = sign_release(data, vault, public, password)
    # Never expose a partially written response as a completed zip.
    with tempfile.TemporaryDirectory(dir=BASE) as temp:
        temp = Path(temp) / 'signed.zip'
        exclusive(temp, bundle)
        os.link(temp, result)
    return result


def window(data):
    import tkinter as tk
    from tkinter import ttk, messagebox
    root = tk.Tk()
    root.title('Prompt Gallery · 离线签发')
    root.resizable(False, False)
    wrap = ttk.Frame(root, padding=24)
    wrap.grid()
    def line(text, **kw):
        ttk.Label(wrap, text=text, **kw).grid(sticky='w', pady=5)
    line(('签发测试版  ' if '-rc.' in VERSION else '签发正式版  ') + VERSION, font=('Microsoft YaHei UI', 15, 'bold'))
    line('离线模式  ·  已校验两种架构  ·  不上传、不发布')
    line('核对公钥 SHA-256（须与原发行记录一致）')
    line(PIN, font=('Consolas', 10))
    line('仅在已断网且审核过发行内容的本机签发。请输入原密钥口令：')
    entry = ttk.Entry(wrap, show='●', width=52)
    entry.grid(sticky='ew', pady=8)
    entry.focus_set()
    def submit():
        secret = entry.get()
        entry.delete(0, 'end')
        btn.state(['disabled'])
        try:
            result = issue(data, secret)
        except (OSError, ValueError, subprocess.SubprocessError) as exc:
            messagebox.showerror('未签发', str(exc), parent=root)
            btn.state(['!disabled'])
            entry.focus_set()
            return
        finally:
            secret = None
        messagebox.showinfo('已验签并导出', '只需回传这个 ZIP：\n' + str(result) + '\n\n不要发送私钥或口令。', parent=root)
        root.destroy()
    btn = ttk.Button(wrap, text='签发并导出回传包', command=submit)
    btn.grid(sticky='ew', pady=8, ipady=6)
    root.mainloop()


def main():
    os.umask(0o077)
    require(sys.argv[1:] in ([], ['--check'], ['--terminal']), '未知选项。')
    data = checked_data()
    print('Prompt Gallery', VERSION, '· 离线工具自检通过。', ssl(BASE, 'version').decode().strip())
    if sys.argv[1:] == ['--check']:
        return
    if not sys.argv[1:]:
        return window(data)
    require(sys.stdin.isatty() and sys.stdout.isatty(), '请在交互终端中执行。')
    print('已审核且断网后签发。公钥指纹：', PIN)
    print('仅回传：', issue(data, getpass.getpass('原发行密钥口令：')))


if __name__ == '__main__':
    try:
        main()
    except (ValueError, OSError, subprocess.SubprocessError, KeyboardInterrupt, EOFError, KeyError, ImportError, zipfile.BadZipFile) as exc:
        print('停止：', str(exc), file=sys.stderr)
        sys.exit(1)
