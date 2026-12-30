#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."

# This entry point is intentionally separate from the CI deployment target.
for tool in docker kubectl helm node go openssl make; do
  command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 1; }
done
docker_cli=(docker --context desktop-linux)
kube=(kubectl --context docker-desktop --namespace blume-mcp-int)
if [[ "$("${docker_cli[@]}" info --format '{{.OperatingSystem}}')" != 'Docker Desktop' ]]; then
  echo 'This target requires Docker Desktop' >&2
  exit 1
fi
"${kube[@]}" get nodes
"${kube[@]}" get ingressclass traefik-int >/dev/null

make test
helm dependency build deploy/local/chart --skip-refresh
helm lint deploy/local/chart --namespace blume-mcp-int

plan_dir="$(mktemp -d)"
trap 'rm -rf "$plan_dir"' EXIT
go run ./tools/sync --list > "$plan_dir/instances.json"
if helm status blume-mcp --kube-context docker-desktop --namespace blume-mcp-int >/dev/null 2>&1; then
  helm get values blume-mcp --all --output json --kube-context docker-desktop --namespace blume-mcp-int > "$plan_dir/previous.json"
else
  echo '{}' > "$plan_dir/previous.json"
fi
node deploy/local/plan.mjs "$plan_dir/instances.json" "$plan_dir/previous.json" "$plan_dir/plan.json"
node deploy/local/build.mjs "$plan_dir/plan.json"

helm upgrade --install blume-mcp deploy/local/chart \
  -f deploy/local/chart/values.yaml \
  -f "$plan_dir/plan.json.values.json" \
  --kube-context docker-desktop --namespace blume-mcp-int --create-namespace \
  --atomic --wait --timeout 180s

bash deploy/local/smoke.sh
"${kube[@]}" get pods,services,ingress
