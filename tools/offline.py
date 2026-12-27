"""Create a single Bash file containing both already-verified release bundles."""
import base64, hashlib, sys
from pathlib import Path

root = Path(__file__).resolve().parents[1]
dir_ = Path(sys.argv[1]).resolve()
script = (root / 'install.sh').read_text(encoding='utf-8')
assert script.count('offline=no') == 1
script = script.replace('offline=no', 'offline=yes', 1)
start = script.index('# BEGIN download')
end = script.index('# END download')
parts = [script[:start], 'fetch_package() {\n  case "$arch" in\n']
for arch in ['amd64', 'arm64']:
    data = (dir_ / f'prompt-linux-{arch}.tar.gz').read_bytes()
    digest = hashlib.sha256(data).hexdigest()
    if f'arch={arch}; digest={digest} ' not in script:
        raise SystemExit(f'{arch}: release checksum mismatch')
    parts.append(f'''    {arch}) base64 -d > "$archive" <<'PROMPT_{arch}'\n''')
    parts.append(base64.encodebytes(data).decode('ascii'))
    parts.append(f'PROMPT_{arch}\n      ;;\n')
parts.append('  esac\n}\n' + script[end:])
(dir_ / 'prompt-install.sh').write_bytes(''.join(parts).encode('utf-8'))
