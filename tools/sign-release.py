"""Sign verified build outputs offline, or replay already issued signatures.

The private key must be external to the worktree and distribution directory.
Use a separate trusted signing machine. Do not sign unreviewed build output.
"""
import argparse, base64, hashlib, io, re, subprocess, sys, tarfile, zipfile
from pathlib import Path

root = Path(__file__).resolve().parents[1]
p = argparse.ArgumentParser(description=__doc__)
p.add_argument('directory',type=Path)
g = p.add_mutually_exclusive_group(required=True)
g.add_argument('--key',type=Path, help='external RSA private key file, not the passphrase')
g.add_argument('--reuse',type=Path, help='verify and reuse detached signatures to reproduce an existing build')
g.add_argument('--return-zip',type=Path, help='offline response from the existing trusted key (public files only)')
a = p.parse_args()
out = a.directory.resolve()
pub = out/'release-public.pem'
public = pub.read_bytes()
response = {}
if a.return_zip:
    # No extractall or user-controlled paths. Validate against the pinned build,
    # never adopt a replacement key from a response or a download.
    names = ['release-public.pem','SHA256SUMS.txt','SHA256SUMS.txt.sig',
             'prompt-linux-amd64.tar.gz.sig','prompt-linux-arm64.tar.gz.sig']
    if a.return_zip.stat().st_size > 32768:
        raise SystemExit('Oversized response')
    with zipfile.ZipFile(io.BytesIO(a.return_zip.read_bytes())) as z:
        if sorted(z.namelist()) != sorted(names) or any(i.file_size > 4096 or i.compress_type != zipfile.ZIP_STORED for i in z.infolist()):
            raise SystemExit('Unexpected response contents')
        response = {name: z.read(name) for name in names}
    if response['release-public.pem'] != public:
        raise SystemExit('Return key does not match the trusted build')
if a.key:
    key = a.key.resolve(strict=True)
    if key.is_relative_to(root) or key.is_relative_to(out):
        raise SystemExit('Keep private keys outside source and release directories')
    if subprocess.check_output(['openssl','pkey','-in',str(key),'-pubout']) != public:
        raise SystemExit('Signing key does not match build public key')

def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()

def sign(path):
    sig = path.with_name(path.name+'.sig')
    if a.key:
        subprocess.run(['openssl','dgst','-sha256','-sign',str(key),'-out',str(sig),str(path)],check=True)
    elif a.return_zip:
        if path.name=='SHA256SUMS.txt' and response[path.name]!=path.read_bytes():
            raise SystemExit('Signed manifest does not match rebuilt files')
        sig.write_bytes(response[sig.name])
    else:
        sig.write_bytes((a.reuse/sig.name).read_bytes())
    subprocess.run(['openssl','dgst','-sha256','-verify',pub.name,'-signature',sig.name,path.name],cwd=out,check=True)
    return base64.b64encode(sig.read_bytes()).decode('ascii')

def field(script, name, value):
    result,n = re.subn('^'+name+'=[^\\n]*$',name+'='+value,script,flags=re.MULTILINE)
    if n != 1:
        raise SystemExit('Expected exactly one '+name)
    return result

script = (root/'install.sh').read_text(encoding='utf-8')
encoded = base64.b64encode(public).decode('ascii')
script = field(script,'release_pub',encoded)
helper = (root/'scripts/manage.sh').read_bytes().replace(b'release_pub=BUILD_REQUIRED',b'release_pub='+encoded.encode('ascii'))
script = field(script,'helper_digest',hashlib.sha256(helper).hexdigest())
assets = ['install.sh','prompt-install.sh']
for arch in ['amd64','arm64']:
    name = 'prompt-linux-'+arch
    archive = out/(name+'.tar.gz')
    with tarfile.open(archive,'r:gz') as tar:
        data = tar.extractfile(name+'/manage.sh')
        if not data or data.read() != helper:
            raise SystemExit('Unexpected update helper or release key')
    script,n = re.subn('arch='+arch+'; digest=[0-9a-f]{64}','arch='+arch+'; digest='+digest(archive),script)
    if n!=1:
        raise SystemExit('Unexpected architecture marker')
    script=field(script,'sig_'+arch,sign(archive))
    assets.append(archive.name)
(out/'install.sh').write_bytes(script.encode())
subprocess.run([sys.executable,str(root/'tools/offline.py'),str(out)],check=True)
manifest=out/'SHA256SUMS.txt'
manifest.write_bytes(''.join(digest(out/name)+'  '+name+'\n' for name in assets).encode('ascii'))
sign(manifest)
# Only refresh the source bootstrap after all signatures have verified.
(root/'install.sh').write_bytes(script.encode())
print('Signed manifest verified. Public PEM SHA-256:',digest(pub))
