#!/usr/bin/env bash
# Use a trusted copy of this verifier, and a separately authenticated public key.
set -euo pipefail
[[ $# == 3 ]] || { echo 'Usage: bash verify-release.sh TRUSTED_PUBLIC_PEM RELEASE_DIR online|offline|all' >&2; exit 2; }
key=$(realpath -e -- "$1")
cd -- "$2"
case "$3" in
  online) files=(install.sh) ;;
  offline) files=(prompt-install.sh) ;;
  all) files=(install.sh prompt-install.sh prompt-linux-amd64.tar.gz prompt-linux-arm64.tar.gz) ;;
  *) exit 2 ;;
esac
openssl dgst -sha256 -verify "$key" -signature SHA256SUMS.txt.sig SHA256SUMS.txt
# Select only expected local names; never follow paths supplied in the manifest.
for file in "${files[@]}"; do
  [[ -f $file && ! -L $file ]] || exit 1
  sum=$(sha256sum < "$file" | cut -d ' ' -f1)
  grep -Fxq "$sum  $file" SHA256SUMS.txt || { echo "$file: checksum mismatch" >&2; exit 1; }
  echo "$file: OK"
done
if [[ $3 == all ]]; then
  for file in prompt-linux-{amd64,arm64}.tar.gz; do
    openssl dgst -sha256 -verify "$key" -signature "$file.sig" "$file"
  done
fi
