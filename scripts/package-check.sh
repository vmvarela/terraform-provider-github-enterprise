#!/usr/bin/env bash
# Build and verify signed snapshots without production credentials or publication.
set -euo pipefail
for tool in goreleaser terraform tofu gpg python3; do command -v "$tool" >/dev/null; done
scratch=$(mktemp -d)
export GNUPGHOME="$scratch/gnupg"
mkdir -m 700 "$GNUPGHOME"
cleanup() {
  gpgconf --kill all || true
  rm -rf "$scratch"
}
trap cleanup EXIT
export GPG_PASSPHRASE_FILE="$scratch/passphrase"
umask 077
python3 -c 'import secrets; print(secrets.token_hex(32))' > "$GPG_PASSPHRASE_FILE"
gpg --batch --pinentry-mode loopback --passphrase-file "$GPG_PASSPHRASE_FILE" \
  --quick-generate-key 'Provider CI <ci@example.invalid>' rsa2048 sign 1d
GPG_FINGERPRINT=$(gpg --batch --with-colons --list-secret-keys | awk -F: '$1 == "fpr" {print $10; exit}')
export GPG_FINGERPRINT
gpg --batch --armor --export "$GPG_FINGERPRINT" > "$scratch/public.asc"
goreleaser check
goreleaser release --snapshot --clean --skip=publish
python3 scripts/verify_release.py dist --public-key "$scratch/public.asc" --fingerprint "$GPG_FINGERPRINT"

# Negative: a valid signature carrying another fingerprint must be rejected.
cp -a dist "$scratch/wrong-fingerprint"
if wrong=$(python3 scripts/verify_release.py "$scratch/wrong-fingerprint" \
    --public-key "$scratch/public.asc" --fingerprint 0000000000000000000000000000000000000000 2>&1); then
  echo "package-check: wrong fingerprint was accepted" >&2
  exit 1
fi
grep -q "not made by the expected key" <<<"$wrong" || { echo "$wrong" >&2; exit 1; }
echo "package-check: rejected wrong fingerprint"

# Negative: altered checksums whose signature still verifies must be rejected.
cp -a dist "$scratch/altered-checksums"
version=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["version"])' \
  "$scratch/altered-checksums/metadata.json")
sums="$scratch/altered-checksums/terraform-provider-github-enterprise_${version}_SHA256SUMS"
python3 - "$sums" <<'PY'
import sys
from pathlib import Path
path = Path(sys.argv[1])
lines = path.read_text().splitlines()
digest, name = lines[0].split()
lines[0] = ("0" if digest[0] != "0" else "1") + digest[1:] + "  " + name
path.write_text("".join(line + "\n" for line in lines))
PY
gpg --batch --yes --pinentry-mode loopback --passphrase-file "$GPG_PASSPHRASE_FILE" \
  --local-user "$GPG_FINGERPRINT" --detach-sign --output "$sums.sig" "$sums"
gpg --batch --verify "$sums.sig" "$sums"
if altered=$(python3 scripts/verify_release.py "$scratch/altered-checksums" \
    --public-key "$scratch/public.asc" --fingerprint "$GPG_FINGERPRINT" 2>&1); then
  echo "package-check: altered checksums were accepted" >&2
  exit 1
fi
grep -q "Checksum mismatch" <<<"$altered" || { echo "$altered" >&2; exit 1; }
echo "package-check: rejected altered checksums with a valid signature"

# The untouched snapshot must still verify after the negative cases.
python3 scripts/verify_release.py dist --public-key "$scratch/public.asc" --fingerprint "$GPG_FINGERPRINT"
python3 scripts/smoke_package.py dist
