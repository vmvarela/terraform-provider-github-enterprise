#!/usr/bin/env bash
# Checks whether the go-github release we depend on has moved, whether the
# provider still builds and tests against the newest patch of that major, and
# which enterprise API methods appeared since the pinned version.
#
# Usage: scripts/go-github-check.sh
#
# Exit status:
#   0  every planned check completed and nothing needs attention;
#   1  an actionable finding: a new major, a build or test failure against the
#      newest patch, or new enterprise API methods;
#   2  the check is incomplete: the proxy could not confirm the pinned or a
#      future major (transport error, unexpected HTTP status, empty or invalid
#      JSON), a dependency could not be prepared, or a module ZIP could not be
#      downloaded, extracted or compared. An incomplete check never passes.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

module_line="$(grep -oE 'github.com/google/go-github/v[0-9]+ v[0-9]+\.[0-9]+\.[0-9]+' "$repo_root/go.mod" | head -1)" || {
	echo "go-github-check: go.mod has no pinned go-github module line; the check is incomplete" >&2
	exit 2
}
pinned_major="$(echo "$module_line" | grep -oE 'v[0-9]+ ' | tr -d ' v')"
pinned_version="$(echo "$module_line" | awk '{print $2}')"
echo "go-github-check: pinned v${pinned_major} ${pinned_version}"

# The module proxy needs no token and is the authoritative source for what we
# can actually depend on; probing the next majors detects a major bump without
# depending on an authenticated API call.
#
# query_latest prints the version on stdout and returns:
#   0  the major exists (HTTP 200 with a valid Version of that module);
#   3  the proxy reports 404/410, so the major is absent;
#   2  the answer cannot be trusted: transport error, any other HTTP status,
#      or an empty/invalid JSON body. Causes go to stderr; response bodies are
#      never printed.
query_latest() { # major
	local major="$1"
	local out="$work/latest-v${major}.json"
	local code version rc=0
	if ! code=$(curl -sS -o "$out" -w '%{http_code}' \
		"https://proxy.golang.org/github.com/google/go-github/v${major}/@latest" 2>"$work/curl.err"); then
		echo "go-github-check: transport error querying v${major}: $(head -n 1 "$work/curl.err")" >&2
		return 2
	fi
	case "$code" in
	200) ;;
	404 | 410) return 3 ;;
	*)
		echo "go-github-check: proxy returned HTTP ${code} for v${major}; the response body is not shown" >&2
		return 2
		;;
	esac
	# JSON parsing stays in Python: sed cannot distinguish an empty or
	# malformed answer from a real version.
	version="$(python3 - "$out" "$major" <<'PY'
import json, re, sys

path, major = sys.argv[1], int(sys.argv[2])
try:
    with open(path, "rb") as fh:
        doc = json.load(fh)
    version = (doc or {}).get("Version") or ""
except Exception:
    print("the @latest response is not a JSON object", file=sys.stderr)
    sys.exit(1)
if not isinstance(version, str) or not re.fullmatch(r"v\d+\.\d+\.\d+", version):
    print("the @latest response has no valid Version field", file=sys.stderr)
    sys.exit(1)
if int(version[1:].split(".", 1)[0]) != major:
    print(f"the @latest response returned {version} for major {major}", file=sys.stderr)
    sys.exit(1)
print(version)
PY
	)" || rc=$?
	if [ "$rc" -ne 0 ]; then
		echo "go-github-check: unusable @latest answer for v${major} (cause above)" >&2
		return 2
	fi
	printf '%s\n' "$version"
}

latest_same_major=""
rc=0
latest_same_major="$(query_latest "$pinned_major")" || rc=$?
if [ "$rc" -eq 3 ]; then
	echo "go-github-check: the proxy has no v${pinned_major}; the pinned version cannot be confirmed" >&2
	exit 2
elif [ "$rc" -ne 0 ]; then
	exit 2
fi

newer_major=""
newer_version=""
for candidate in $((pinned_major + 1)) $((pinned_major + 2)) $((pinned_major + 3)); do
	rc=0
	version="$(query_latest "$candidate")" || rc=$?
	if [ "$rc" -eq 0 ]; then
		newer_major="$candidate"
		newer_version="$version"
		break
	elif [ "$rc" -eq 3 ]; then
		# Only 404/410 mean the future major is absent.
		continue
	else
		exit 2
	fi
done
echo "go-github-check: newest v${pinned_major} ${latest_same_major}${newer_major:+, newer major v${newer_major} ${newer_version}}"

status=0
if [[ -n "$newer_major" ]]; then
	echo "go-github-check: MAJOR BUMP: go-github v${newer_major} is out; import paths change, so this needs a migration"
	status=1
fi

incomplete() { # stage
	echo "go-github-check: $1; the check is incomplete" >&2
	exit 2
}

# 1. Does the provider still build and pass its tests against the newest patch?
# go get, go mod download, go build and go test are separate stages: a failed
# dependency preparation says nothing about compatibility (exit 2), while a
# build or test failure after preparation is an actionable finding (exit 1)
# that names the stage instead of claiming a demonstrated incompatibility.
if [[ -n "$latest_same_major" && "$latest_same_major" != "$pinned_version" ]]; then
	mkdir "$work/src"
	if ! (cd "$repo_root" && tar -cf - --exclude .git --exclude bin .) | (cd "$work/src" && tar -xf -); then
		echo "go-github-check: copying the repository into the work directory failed; the check is incomplete" >&2
		exit 2
	fi
	rc=0
	(cd "$work/src" && go get "github.com/google/go-github/v${pinned_major}@${latest_same_major}") >"$work/go-get.log" 2>&1 || rc=$?
	if [ "$rc" -ne 0 ]; then
		echo "go-github-check: dependency preparation failed at go get ${latest_same_major}; provider compatibility not evaluated" >&2
		tail -n 20 "$work/go-get.log" >&2 || true
		exit 2
	fi
	rc=0
	(cd "$work/src" && go mod download) >"$work/mod-download.log" 2>&1 || rc=$?
	if [ "$rc" -ne 0 ]; then
		echo "go-github-check: dependency preparation failed at go mod download; provider compatibility not evaluated" >&2
		tail -n 20 "$work/mod-download.log" >&2 || true
		exit 2
	fi
	rc=0
	(cd "$work/src" && go build ./...) >"$work/build.log" 2>&1 || rc=$?
	if [ "$rc" -ne 0 ]; then
		echo "go-github-check: FAILS to build with ${latest_same_major} (build stage); see the log below"
		tail -n 30 "$work/build.log" || true
		status=1
	else
		rc=0
		(cd "$work/src" && go test ./...) >"$work/test.log" 2>&1 || rc=$?
		if [ "$rc" -ne 0 ]; then
			echo "go-github-check: FAILS its tests with ${latest_same_major} (test stage); see the log below"
			tail -n 30 "$work/test.log" || true
			status=1
		else
			echo "go-github-check: builds and passes its tests with ${latest_same_major}"
		fi
	fi
else
	echo "go-github-check: already on the newest patch, no build check needed"
fi

# 2. Which enterprise API methods appeared since the pinned version?
fetch_zip() { # major version
	local code rc=0
	if ! code=$(curl -sS -o "$work/${2}.zip" -w '%{http_code}' \
		"https://proxy.golang.org/github.com/google/go-github/v${1}/@v/${2}.zip" 2>"$work/curl.err"); then
		echo "go-github-check: transport error downloading ZIP ${2}: $(head -n 1 "$work/curl.err")" >&2
		return 2
	fi
	if [ "$code" != "200" ]; then
		echo "go-github-check: ZIP download for ${2} returned HTTP ${code}; the response body is not shown" >&2
		return 2
	fi
	if ! unzip -q "$work/${2}.zip" -d "$work/${2}"; then
		echo "go-github-check: ZIP extraction failed for ${2}" >&2
		return 2
	fi
	printf '%s\n' "$work/${2}"
}

enterprise_api() { # extracted module dir
	python3 - "$1" <<'PY'
import pathlib, re, sys

root = pathlib.Path(sys.argv[1])
methods = set()
for path in root.rglob("github/*.go"):
    if path.name.endswith("_test.go"):
        continue
    text = path.read_text(errors="replace")
    if "enterprises/" not in text:
        continue
    for receiver, name in re.findall(r"^func \(\w+ \*(\w+)\) (\w+)\(", text, re.M):
        methods.add(f"{receiver}.{name}")
print("\n".join(sorted(methods)))
PY
}

if [[ -n "$latest_same_major" && "$latest_same_major" != "$pinned_version" ]]; then
	fetch_zip "$pinned_major" "$pinned_version" >/dev/null || incomplete "ZIP download for ${pinned_version}"
	fetch_zip "$pinned_major" "$latest_same_major" >/dev/null || incomplete "ZIP download for ${latest_same_major}"
	enterprise_api "$work/${pinned_version}" >"$work/before.txt" || incomplete "method extraction for ${pinned_version}"
	enterprise_api "$work/${latest_same_major}" >"$work/after.txt" || incomplete "method extraction for ${latest_same_major}"
	added="$(comm -13 "$work/before.txt" "$work/after.txt")" || incomplete "method comparison"
	if [[ -n "$added" ]]; then
		echo "go-github-check: enterprise API methods added since ${pinned_version}:"
		echo "$added" | sed 's/^/  /'
		status=1
	fi
fi

# 3. Which enterprise SDK methods does this provider never call? Informational:
# it is the backlog of enterprise surface we have not implemented yet. A
# download or extraction failure here still makes the check incomplete, but
# the unused inventory itself never changes the exit status.
if [[ -n "$latest_same_major" ]]; then
	if [[ ! -d "$work/${latest_same_major}" ]]; then
		fetch_zip "$pinned_major" "$latest_same_major" >/dev/null || incomplete "ZIP download for ${latest_same_major}"
	fi
	enterprise_api "$work/${latest_same_major}" >"$work/current.txt" || incomplete "method extraction for ${latest_same_major}"
	: >"$work/unused.txt"
	while read -r method; do
		name="${method#*.}"
		if ! grep -rqF ".${name}(" "$repo_root/internal"; then
			echo "$method" >>"$work/unused.txt"
		fi
	done <"$work/current.txt"
	echo "go-github-check: $(wc -l <"$work/unused.txt" | tr -d ' ') enterprise SDK methods are not called by this provider (informational)"
	sed 's/^/  /' "$work/unused.txt"
fi

exit "$status"
