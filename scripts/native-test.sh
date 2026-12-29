#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p build
xcrun swiftc -swift-version 5 tests/NativePolicy.swift desktop/Files.swift desktop/Credentials.swift -o build/test-policies
build/test-policies
bash scripts/package.sh
work=$(mktemp -d build/native.XXXXXX)
trap 'rm -rf "$work"' EXIT
fixture_home="$PWD/$work/home"
export FEWPEERS_TEST_DIR="$PWD/$work/test-data"
mkdir -p "$FEWPEERS_TEST_DIR" "$fixture_home"
export FEWPEERS_SNAPSHOT="$PWD/build/native.png"
python3 - "$fixture_home" <<'PY'
import os
import subprocess
import sys

fixture_home = sys.argv[1]
environment = dict(os.environ, HOME=fixture_home, CFFIXED_USER_HOME=fixture_home, TMPDIR=fixture_home)
check = subprocess.run(["build/FewPeersChecks.app/Contents/MacOS/FewPeersChecks"],
                       env=environment, timeout=35, text=True, capture_output=True)
print(check.stdout.strip())
if check.returncode or "Native WKWebView smoke passed" not in check.stdout:
    print(check.stderr.strip())
    print("Native test runner failed with status", check.returncode)
    raise SystemExit(1)
PY
