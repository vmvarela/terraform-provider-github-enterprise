"""Regression tests for release layout and signature validation.

Layout tests need no external tools. Signature tests generate a disposable GPG
key with the same recipe as scripts/package-check.sh and are skipped without gpg.
"""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
import zipfile
from unittest import mock

from verify_release import (PLATFORMS, PROJECT, main, verify_layout,
                            verify_release_assets, verify_signature)

VERSION = "0.1.0-test"
PREFIX = f"{PROJECT}_{VERSION}"
requires_gpg = unittest.skipUnless(shutil.which("gpg"), "gpg is not available")


class SigningKey:
    """Disposable GPG key, mirroring the recipe in scripts/package-check.sh."""

    def __init__(self):
        self.root = Path(tempfile.mkdtemp(prefix="verify-release-gpg-"))
        os.chmod(self.root, 0o700)
        self.home = self.root / "gnupg"
        self.home.mkdir(mode=0o700)
        self.passphrase = self.root / "passphrase"
        self.passphrase.write_text("disposable-test-passphrase")
        self._gpg("--pinentry-mode", "loopback", "--passphrase-file", str(self.passphrase),
                  "--quick-generate-key", "Provider CI <ci@example.invalid>",
                  "rsa2048", "sign", "1d")
        listing = self._gpg("--with-colons", "--list-secret-keys").stdout
        self.fingerprint = next(line.split(":")[9] for line in listing.splitlines()
                                if line.startswith("fpr:"))
        self.public_key = self.root / "public.asc"
        self.public_key.write_text(self._gpg("--armor", "--export", self.fingerprint).stdout)

    def _gpg(self, *args):
        return subprocess.run(["gpg", "--homedir", str(self.home), "--batch", *args],
                              check=True, capture_output=True, text=True)

    def sign(self, path):
        self._gpg("--pinentry-mode", "loopback", "--passphrase-file", str(self.passphrase),
                  "--local-user", self.fingerprint, "--detach-sign", "--yes",
                  "--output", str(path) + ".sig", str(path))

    def close(self):
        subprocess.run(["gpgconf", "--kill", "gpg-agent"], check=False,
                       env={**os.environ, "GNUPGHOME": str(self.home)}, capture_output=True)
        shutil.rmtree(self.root, ignore_errors=True)


_KEY = None


def signing_key():
    global _KEY
    if _KEY is None:
        _KEY = SigningKey()
    return _KEY


def tearDownModule():
    global _KEY
    if _KEY is not None:
        _KEY.close()
        _KEY = None


class Fixture(unittest.TestCase):
    """Six archives, the manifest and their checksums in a temporary directory."""

    downloaded = False
    metadata = True

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.dist = Path(self.temp.name)
        self.prefix = PREFIX
        if self.downloaded:
            self.manifest = self.dist / f"{self.prefix}_manifest.json"
        else:
            self.manifest = self.dist / "manifest.json"
        self.manifest.write_text(json.dumps({"version": 1, "metadata": {"protocol_versions": ["6.0"]}}))
        if self.metadata:
            (self.dist / "metadata.json").write_text(json.dumps({"version": VERSION}))
        for os, arch in PLATFORMS:
            self.archive(os, arch)
        self.checksums()

    def archive(self, os, arch, executable=True, wrong_name=False):
        name = "wrong" if wrong_name else f"{PROJECT}_v{VERSION}"
        if os == "windows":
            name += ".exe"
        with zipfile.ZipFile(self.dist / f"{self.prefix}_{os}_{arch}.zip", "w") as archive:
            binary = zipfile.ZipInfo(name)
            binary.external_attr = (0o100755 if executable else 0o100644) << 16
            archive.writestr(binary, b"binary fixture")
            archive.writestr("LICENSE", "license")
            archive.writestr("README.md", "readme")

    def checksums(self):
        entries = {p.name: p for p in self.dist.glob("*.zip")}
        entries[f"{self.prefix}_manifest.json"] = self.manifest
        self.sums = self.dist / f"{self.prefix}_SHA256SUMS"
        self.sums.write_text("".join(f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {name}\n" for name, p in entries.items()))


class LayoutTests(Fixture):
    def test_valid_layout(self):
        self.assertEqual(verify_layout(self.dist, self.manifest), self.sums)

    def test_corrupt_archive(self):
        next(self.dist.glob("*.zip")).write_bytes(b"corrupted")
        with self.assertRaisesRegex(ValueError, "Checksum mismatch"):
            verify_layout(self.dist, self.manifest)

    def test_missing_archive(self):
        next(self.dist.glob("*.zip")).unlink()
        with self.assertRaisesRegex(ValueError, "missing platform"):
            verify_layout(self.dist, self.manifest)

    def test_duplicate_checksum(self):
        self.sums.write_text(self.sums.read_text() * 2)
        with self.assertRaisesRegex(ValueError, "duplicate"):
            verify_layout(self.dist, self.manifest)

    def test_wrong_protocol(self):
        self.manifest.write_text('{"version":1,"metadata":{"protocol_versions":["5.0"]}}')
        self.checksums()
        with self.assertRaisesRegex(ValueError, "protocol 6.0"):
            verify_layout(self.dist, self.manifest)

    def test_wrong_binary_name(self):
        self.archive("linux", "amd64", wrong_name=True)
        self.checksums()
        with self.assertRaisesRegex(ValueError, "archive contents"):
            verify_layout(self.dist, self.manifest)

    def test_non_executable_binary(self):
        self.archive("linux", "amd64", executable=False)
        self.checksums()
        with self.assertRaisesRegex(ValueError, "not executable"):
            verify_layout(self.dist, self.manifest)

    def test_explicit_version_skips_metadata(self):
        (self.dist / "metadata.json").unlink()
        self.assertEqual(verify_layout(self.dist, self.manifest, VERSION), self.sums)


@requires_gpg
class DownloadedAssetsTests(Fixture):
    """--release-tag mode: the downloaded set contains no metadata.json."""

    downloaded = True
    metadata = False

    def setUp(self):
        super().setUp()
        self.key = signing_key()
        self.key.sign(self.sums)

    def test_valid_download(self):
        verify_release_assets(self.dist, f"v{VERSION}", self.key.public_key, self.key.fingerprint)

    def test_tag_without_prefix(self):
        with self.assertRaisesRegex(ValueError, "Invalid release tag"):
            verify_release_assets(self.dist, VERSION, self.key.public_key, self.key.fingerprint)

    def test_empty_tag_selects_the_tag_mode(self):
        # An empty --release-tag must be rejected, not fall back to local mode.
        argv = ["verify_release.py", str(self.dist), "--release-tag", "",
                "--public-key", str(self.key.public_key),
                "--fingerprint", self.key.fingerprint]
        with mock.patch.object(sys, "argv", argv), \
                self.assertRaisesRegex(ValueError, "Invalid release tag"):
            main()

    def test_foreign_tag(self):
        with self.assertRaisesRegex(ValueError, "nine provider files"):
            verify_release_assets(self.dist, "v9.9.9", self.key.public_key, self.key.fingerprint)

    def test_tampered_manifest(self):
        self.manifest.write_bytes(self.manifest.read_bytes() + b" ")
        with self.assertRaisesRegex(ValueError, "Checksum mismatch"):
            verify_release_assets(self.dist, f"v{VERSION}", self.key.public_key, self.key.fingerprint)

    def test_tampered_archive(self):
        next(self.dist.glob("*.zip")).write_bytes(b"tampered")
        with self.assertRaisesRegex(ValueError, "Checksum mismatch"):
            verify_release_assets(self.dist, f"v{VERSION}", self.key.public_key, self.key.fingerprint)

    def test_extra_asset(self):
        (self.dist / "unexpected.txt").write_text("unexpected")
        with self.assertRaisesRegex(ValueError, "nine provider files"):
            verify_release_assets(self.dist, f"v{VERSION}", self.key.public_key, self.key.fingerprint)

    def test_missing_asset(self):
        next(self.dist.glob("*.zip")).unlink()
        with self.assertRaisesRegex(ValueError, "nine provider files"):
            verify_release_assets(self.dist, f"v{VERSION}", self.key.public_key, self.key.fingerprint)


@requires_gpg
class SignatureTests(Fixture):
    def setUp(self):
        super().setUp()
        self.key = signing_key()
        self.key.sign(self.sums)

    def test_signature_matches_expected_key(self):
        verify_signature(self.sums, self.key.public_key, self.key.fingerprint)

    def test_signature_rejects_other_fingerprint(self):
        other = "0" * 40 if self.key.fingerprint != "0" * 40 else "1" * 40
        with self.assertRaisesRegex(ValueError, "expected key"):
            verify_signature(self.sums, self.key.public_key, other)

    def test_altered_checksum_rejected_with_valid_signature(self):
        lines = self.sums.read_text().splitlines()
        digest, name = lines[0].split()
        lines[0] = ("0" if digest[0] != "0" else "1") + digest[1:] + "  " + name
        self.sums.write_text("".join(line + "\n" for line in lines))
        self.key.sign(self.sums)  # the signature stays valid over the altered checksums
        verify_signature(self.sums, self.key.public_key, self.key.fingerprint)
        with self.assertRaisesRegex(ValueError, "Checksum mismatch"):
            verify_layout(self.dist, self.manifest)

    def test_gpg_failure_reports_stage(self):
        self.sums.write_text(self.sums.read_text() + "corrupted\n")
        with self.assertRaisesRegex(ValueError, "GPG verify failed"):
            verify_signature(self.sums, self.key.public_key, self.key.fingerprint)

    def test_fingerprint_must_be_full(self):
        with self.assertRaisesRegex(ValueError, "full GPG fingerprint"):
            verify_signature(self.sums, self.key.public_key, self.key.fingerprint[:39])


if __name__ == "__main__":
    unittest.main()
