#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
build=$(mktemp -d)
trap 'rm -rf -- "$build"' EXIT
export MEDUSA_BIN="$build/medusa"
go build -o "$MEDUSA_BIN" .

# Keep the caller's solc-select installation visible by leaving VIRTUAL_ENV alone.
uv venv --python 3.11 "$build/venv"
python=$(uv python find "$build/venv")
uv pip install --python "$python" -r tests/mcp/requirements.txt
export NO_PROXY=127.0.0.1,localhost
"$python" -B -m pytest -p no:cacheprovider -v tests/mcp "$@"
