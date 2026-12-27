"""Build the two Linux archives and pin their digests in the bootstrap script.
Run from the repository root: python3 tools/package.py dist
"""
import gzip, hashlib, io, os, re, subprocess, sys, tarfile
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = Path(sys.argv[1]).resolve()
out.mkdir(exist_ok=True, parents=True)
script = (root / 'install.sh').read_text(encoding='utf-8')
files = ['scripts/manage.sh','scripts/install.sh','scripts/backup.sh','scripts/restore.sh','scripts/update.sh',
         'prompt.service','LICENSE','NOTICES.txt','PHOTOS.md','README.md']

def sha(data):
    return hashlib.sha256(data).hexdigest()

# The bootstrap may run management commands without downloading a release again.
helper = (root / 'scripts/manage.sh').read_bytes()
assert sha((root / 'prompt.service').read_bytes()).encode() in helper, 'check the service fingerprint in manage.sh'
script, count = re.subn(r'helper_digest=[0-9a-f]{64}', 'helper_digest=' + sha(helper), script)
assert count == 1

for arch in ('amd64','arm64'):
    prefix = 'prompt-linux-' + arch
    binary = out / ('prompt-' + arch)
    subprocess.run(['go','build','-buildvcs=false','-trimpath','-ldflags=-s -w','-o',str(binary),'.'],
                   cwd=root, env={**os.environ,'CGO_ENABLED':'0','GOARCH':arch,'GOOS':'linux'}, check=True)
    payload = {Path(n).name:(root/n).read_bytes() for n in files}
    payload['prompt'] = binary.read_bytes()
    payload['SHA256SUMS'] = ''.join(sha(data)+'  '+k+'\n' for k,data in payload.items()).encode()
    archive = out / (prefix+'.tar.gz')
    with archive.open('wb') as f, gzip.GzipFile(fileobj=f,mode='wb',filename='',mtime=0) as g, tarfile.open(fileobj=g,mode='w|') as t:
        for k,data in payload.items():
            info = tarfile.TarInfo(prefix+'/'+k)
            info.size = len(data)
            info.mode = 0o755 if k=='prompt' or k.endswith('.sh') else 0o644
            t.addfile(info,io.BytesIO(data))
    script, count = re.subn(f'arch={arch}; digest=[0-9a-f]{{64}}',f'arch={arch}; digest='+sha(archive.read_bytes()),script)
    assert count == 1
(root/'install.sh').write_bytes(script.encode())
(out/'install.sh').write_bytes(script.encode())
subprocess.run([sys.executable,str(root/'tools/offline.py'),str(out)],check=True)
names = ['install.sh','prompt-install.sh','prompt-linux-amd64.tar.gz','prompt-linux-arm64.tar.gz']
(out/'SHA256SUMS.txt').write_bytes(''.join(sha((out/k).read_bytes())+'  '+k+'\n' for k in names).encode())
