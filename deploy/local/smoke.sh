#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
cert_file="$(mktemp "${TMPDIR:-/tmp}/blume-int-cert.XXXXXX")"
trap 'rm -f "$cert_file"' EXIT
kubectl --context docker-desktop -n blume-mcp-int get secret blume-local-tls \
  -o jsonpath='{.data.tls\.crt}' | openssl base64 -d -A > "$cert_file"
node deploy/local/smoke.mjs "$cert_file"
