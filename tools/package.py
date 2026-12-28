"""Build Linux archives with a pinned public key; no private key is needed.
Usage: python3 tools/package.py dist --public-key /trusted/release-public.pem
"""
import argparse, base64, gzip, hashlib, io, os, subprocess, tarfile
from pathlib import Path

root = Path(__file__).resolve().parents[1]
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('destination', type=Path)
parser.add_argument('--public-key', type=Path, required=True)
args = parser.parse_args()
out = args.destination.resolve()
out.mkdir(exist_ok=True, parents=True)
# Canonical SubjectPublicKeyInfo for the RSA verification key. No key download.
public = subprocess.check_output(['openssl','rsa','-pubin','-pubout'], input=args.public_key.read_bytes())
(out/'release-public.pem').write_bytes(public)
files = ['scripts/manage.sh','scripts/install.sh','scripts/backup.sh','scripts/restore.sh','scripts/update.sh',
         'prompt.service','LICENSE','NOTICES.txt','PHOTOS.md','README.md','RELEASE.md']

def sha(data):
    return hashlib.sha256(data).hexdigest()

# The bootstrap may run management commands without downloading a release again.
helper = (root / 'scripts/manage.sh').read_bytes()
assert sha((root / 'prompt.service').read_bytes()).encode() in helper, 'check the service fingerprint in manage.sh'
if helper.count(b'release_pub=BUILD_REQUIRED') != 1:
    raise SystemExit('Unexpected release key placeholder')
helper = helper.replace(b'release_pub=BUILD_REQUIRED',b'release_pub='+base64.b64encode(public))

for arch in ('amd64','arm64'):
    prefix = 'prompt-linux-' + arch
    binary = out / ('prompt-' + arch)
    subprocess.run(['go','build','-buildvcs=false','-trimpath','-ldflags=-s -w','-o',str(binary),'.'],
                   cwd=root, env={**os.environ,'CGO_ENABLED':'0','GOARCH':arch,'GOOS':'linux'}, check=True)
    payload = {Path(n).name:(root/n).read_bytes() for n in files}
    payload['manage.sh'] = helper
    payload['prompt'] = binary.read_bytes()
    payload['SHA256SUMS'] = ''.join(sha(data)+'  '+k+'\n' for k,data in payload.items()).encode()
    archive = out / (prefix+'.tar.gz')
    with archive.open('wb') as f, gzip.GzipFile(fileobj=f,mode='wb',filename='',mtime=0) as g, tarfile.open(fileobj=g,mode='w|') as t:
        for k,data in payload.items():
            info = tarfile.TarInfo(prefix+'/'+k)
            info.size = len(data)
            info.mode = 0o755 if k=='prompt' or k.endswith('.sh') else 0o644
            t.addfile(info,io.BytesIO(data))
print('Archives built. Run tools/sign-release.py before distributing any files.')
