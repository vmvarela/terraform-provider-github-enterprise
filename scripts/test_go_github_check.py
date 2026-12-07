"""Offline regression tests for scripts/go-github-check.sh.

curl, go and unzip are the script's only commands that could reach the
network or need real archives; PATH stubs replace them with canned answers
from a scenario directory. The proxy variables point at a dead port as a
tripwire, so any command that escapes the stubs fails the test instead of
opening a connection. Every scenario runs against a minimal temporary copy of
the repository layout the script reads (scripts/, go.mod, internal/).
"""
import json
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
SCRIPT = REPO_ROOT / "scripts" / "go-github-check.sh"

CURL_STUB = """#!/usr/bin/env bash
# Serves canned answers from $GHC_STUB; never opens a network connection.
set -u
dir="${GHC_STUB:?GHC_STUB is required}"
out=""
fmt=""
url=""
args=("$@")
i=0
while [ "$i" -lt "${#args[@]}" ]; do
  arg="${args[$i]}"
  case "$arg" in
    -o) i=$((i + 1)); out="${args[$i]}" ;;
    -w) i=$((i + 1)); fmt="${args[$i]}" ;;
    -*) ;;
    *) url="$arg" ;;
  esac
  i=$((i + 1))
done
case "$url" in
  */@latest)
    major="${url##*/v}"
    key="v${major%%/@latest}"
    ;;
  */@v/*.zip)
    ver="${url##*/@v/}"
    key="zip_${ver%.zip}"
    ;;
  *)
    echo "curl stub: unexpected URL ${url}" >&2
    exit 97
    ;;
esac
if [ -f "${dir}/${key}.exit" ]; then
  if [ -f "${dir}/${key}.err" ]; then cat "${dir}/${key}.err" >&2; fi
  if [ -n "$fmt" ]; then printf '000'; fi
  exit "$(cat "${dir}/${key}.exit")"
fi
if [ -f "${dir}/${key}.code" ]; then
  code="$(cat "${dir}/${key}.code")"
elif [ "${key#zip_}" != "$key" ]; then
  code=200
else
  code=404
fi
if [ -n "$out" ]; then
  if [ -f "${dir}/${key}.body" ]; then cp "${dir}/${key}.body" "$out"; else : >"$out"; fi
fi
if [ -n "$fmt" ]; then printf '%s' "$code"; fi
exit 0
"""

GO_STUB = """#!/usr/bin/env bash
# Records the invocation and returns the scenario's exit code; never runs Go.
set -u
dir="${GHC_STUB:?GHC_STUB is required}"
echo "$*" >>"${dir}/go.log"
sub="${1:-none}"
code="$(cat "${dir}/go_${sub}.exit" 2>/dev/null || echo 0)"
if [ "$code" != "0" ]; then
  echo "go stub: simulated ${sub} failure" >&2
elif [ "$sub" = "test" ]; then
  echo "ok  github.com/vmvarela/terraform-provider-github-enterprise/internal/client 0.0s"
fi
exit "$code"
"""

UNZIP_STUB = """#!/usr/bin/env bash
# Materialises a canned module tree instead of extracting a real archive.
set -u
dir="${GHC_STUB:?GHC_STUB is required}"
target=""
archive=""
args=("$@")
i=0
while [ "$i" -lt "${#args[@]}" ]; do
  arg="${args[$i]}"
  case "$arg" in
    -d) i=$((i + 1)); target="${args[$i]}" ;;
    -*) ;;
    *) archive="$arg" ;;
  esac
  i=$((i + 1))
done
code="$(cat "${dir}/unzip.exit" 2>/dev/null || echo 0)"
if [ "$code" != "0" ]; then
  echo "unzip stub: simulated extraction failure" >&2
  exit "$code"
fi
if [ -z "$target" ]; then
  echo "unzip stub: missing -d target" >&2
  exit 97
fi
mkdir -p "${target}/github"
version="$(basename "$archive")"
version="${version%.zip}"
if [ -f "${dir}/methods_${version}.go" ]; then
  cp "${dir}/methods_${version}.go" "${target}/github/enterprise.go"
else
  cat >"${target}/github/enterprise.go" <<'GO'
package github

// enterprises/ canned inventory for the offline check.
func (s *EnterpriseService) PinnedMethod(ctx context.Context) {}
GO
fi
exit 0
"""


class GoGithubCheckTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        root = Path(self.temp.name)
        self.stub = root / "stub"
        self.stub.mkdir()
        self.scenario = root / "scenario"
        self.scenario.mkdir()
        self.repo = root / "repo"
        (self.repo / "scripts").mkdir(parents=True)
        shutil.copy(SCRIPT, self.repo / "scripts" / "go-github-check.sh")
        (self.repo / "go.mod").write_text(
            "module github.com/vmvarela/terraform-provider-github-enterprise\n\n"
            "go 1.24\n\n"
            "require github.com/google/go-github/v93 v93.0.0\n"
        )
        internal = self.repo / "internal"
        internal.mkdir()
        (internal / "client.go").write_text(
            "package client\n\n// .PinnedMethod( keeps one SDK method accounted for.\n"
        )
        for name, body in (("curl", CURL_STUB), ("go", GO_STUB), ("unzip", UNZIP_STUB)):
            path = self.stub / name
            path.write_text(body)
            path.chmod(0o755)
        # Defaults: the pinned major answers at the pinned version, the three
        # probed future majors are absent, ZIPs need no canned body.
        self.respond("v93", code="200", body=json.dumps({"Version": "v93.0.0"}))
        for major in (94, 95, 96):
            self.respond(f"v{major}", code="404")

    def respond(self, key, *, code=None, body=None, exit_code=None, err=None):
        if exit_code is not None:
            (self.scenario / f"{key}.exit").write_text(str(exit_code))
        if err is not None:
            (self.scenario / f"{key}.err").write_text(err + "\n")
        if code is not None:
            (self.scenario / f"{key}.code").write_text(code)
        if body is not None:
            (self.scenario / f"{key}.body").write_text(body)

    def respond_latest(self, version):
        self.respond("v93", code="200", body=json.dumps({"Version": version}))

    def run_check(self):
        env = dict(os.environ)
        env.update(
            {
                "GHC_STUB": str(self.scenario),
                "PATH": f"{self.stub}{os.pathsep}{env['PATH']}",
                # Tripwire: anything that escapes the stubs fails fast.
                "http_proxy": "http://127.0.0.1:9",
                "https_proxy": "http://127.0.0.1:9",
                "HTTP_PROXY": "http://127.0.0.1:9",
                "HTTPS_PROXY": "http://127.0.0.1:9",
            }
        )
        env.pop("NO_PROXY", None)
        env.pop("no_proxy", None)
        return subprocess.run(
            ["bash", str(self.repo / "scripts" / "go-github-check.sh")],
            env=env,
            capture_output=True,
            text=True,
            timeout=60,
        )

    @staticmethod
    def output(result):
        return result.stdout + result.stderr

    # --- Version probing: 0 only for a complete check, 2 when incomplete ---

    def test_same_version_completes(self):
        result = self.run_check()
        self.assertEqual(result.returncode, 0, self.output(result))
        self.assertIn("already on the newest patch", result.stdout)
        self.assertNotIn("MAJOR BUMP", self.output(result))

    def test_newer_major_is_a_finding(self):
        self.respond("v94", code="200", body=json.dumps({"Version": "v94.0.0"}))
        result = self.run_check()
        self.assertEqual(result.returncode, 1, self.output(result))
        self.assertIn("MAJOR BUMP", result.stdout)
        self.assertIn("newer major v94 v94.0.0", result.stdout)

    def test_later_major_absence_accepts_404_and_410(self):
        self.respond("v94", code="404")
        self.respond("v95", code="410")
        self.respond("v96", code="404")
        result = self.run_check()
        self.assertEqual(result.returncode, 0, self.output(result))
        self.assertNotIn("MAJOR BUMP", self.output(result))

    def test_pinned_absence_exits_two(self):
        self.respond("v93", code="404")
        result = self.run_check()
        self.assertEqual(result.returncode, 2, self.output(result))
        self.assertIn("cannot be confirmed", result.stderr)
        self.assertNotIn("already on the newest patch", self.output(result))

    def test_pinned_timeout_exits_two(self):
        self.respond("v93", exit_code=28, err="curl: (28) Operation timed out")
        result = self.run_check()
        self.assertEqual(result.returncode, 2, self.output(result))
        self.assertIn("transport error", result.stderr)
        self.assertIn("timed out", result.stderr)
        self.assertNotIn("already on the newest patch", self.output(result))

    def test_pinned_5xx_exits_two_without_body(self):
        self.respond("v93", code="503", body='{"message":"proxy-secret-body"}')
        result = self.run_check()
        self.assertEqual(result.returncode, 2, self.output(result))
        self.assertIn("HTTP 503", result.stderr)
        self.assertNotIn("proxy-secret-body", self.output(result))

    def test_invalid_json_exits_two(self):
        for body in ("", "not json at all", "{}", '{"Version":""}', '{"Version":42}'):
            with self.subTest(body=body):
                self.respond("v93", code="200", body=body)
                result = self.run_check()
                self.assertEqual(result.returncode, 2, self.output(result))
                self.assertIn("unusable @latest answer", result.stderr)
                self.assertNotIn("already on the newest patch", self.output(result))

    def test_go_mod_without_go_github_line_exits_two(self):
        (self.repo / "go.mod").write_text("module example.com/unrelated\n\ngo 1.24\n")
        result = self.run_check()
        self.assertEqual(result.returncode, 2, self.output(result))
        self.assertIn("go.mod has no pinned go-github module line", result.stderr)
        self.assertNotIn("pinned v", result.stdout)

    # --- Build stages: 2 when preparation fails, 1 for build/test findings ---

    def test_go_get_failure_exits_two(self):
        self.respond_latest("v93.0.1")
        self.respond("go_get", exit_code=1)
        result = self.run_check()
        self.assertEqual(result.returncode, 2, self.output(result))
        self.assertIn("dependency preparation failed at go get v93.0.1", self.output(result))
        log = (self.scenario / "go.log").read_text()
        self.assertNotIn("build", log)
        self.assertNotIn("test", log)

    def test_build_failure_exits_one(self):
        self.respond_latest("v93.0.1")
        self.respond("go_build", exit_code=1)
        result = self.run_check()
        self.assertEqual(result.returncode, 1, self.output(result))
        self.assertIn("build stage", result.stdout)
        log = (self.scenario / "go.log").read_text()
        self.assertIn("get github.com/google/go-github/v93@v93.0.1", log)
        self.assertNotIn("test ./...", log)

    def test_test_failure_exits_one(self):
        self.respond_latest("v93.0.1")
        self.respond("go_test", exit_code=1)
        result = self.run_check()
        self.assertEqual(result.returncode, 1, self.output(result))
        self.assertIn("test stage", result.stdout)
        log = (self.scenario / "go.log").read_text()
        self.assertIn("build ./...", log)
        self.assertIn("test ./...", log)

    def test_successful_newest_patch_reports_build_and_tests(self):
        self.respond_latest("v93.0.1")
        result = self.run_check()
        self.assertEqual(result.returncode, 0, self.output(result))
        self.assertIn("builds and passes its tests with v93.0.1", result.stdout)

    # --- ZIP stages: a failed download, extraction or comparison is exit 2 ---

    def test_zip_download_failure_exits_two(self):
        self.respond_latest("v93.0.1")
        self.respond("zip_v93.0.1", exit_code=28, err="curl: (28) Operation timed out")
        result = self.run_check()
        self.assertEqual(result.returncode, 2, self.output(result))
        self.assertIn("ZIP download for v93.0.1", self.output(result))
        self.assertIn("timed out", result.stderr)

    def test_zip_http_failure_exits_two_without_body(self):
        self.respond_latest("v93.0.1")
        self.respond("zip_v93.0.1", code="404", body="zip-secret-body")
        result = self.run_check()
        self.assertEqual(result.returncode, 2, self.output(result))
        self.assertIn("HTTP 404", result.stderr)
        self.assertNotIn("zip-secret-body", self.output(result))

    def test_unzip_failure_exits_two(self):
        self.respond_latest("v93.0.1")
        self.respond("unzip", exit_code=1)
        result = self.run_check()
        self.assertEqual(result.returncode, 2, self.output(result))
        self.assertIn("ZIP extraction failed for", self.output(result))
        self.assertIn("the check is incomplete", result.stderr)


if __name__ == "__main__":
    unittest.main()
