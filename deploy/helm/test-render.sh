#!/usr/bin/env bash
# Renders the chart in the supported combinations and checks what each one
# must and must not contain. Run before publishing anything.
set -euo pipefail
cd "$(dirname "$0")"
chart=aifolio-chart
pass=0
fail=0

render() { helm template aifolio "$chart" --namespace aifolio "$@"; }
expect() {
  if grep -qF -- "$3" <<<"$2"; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "FAIL: $1 — missing: $3" >&2; fi
}
refuse() {
  if grep -qF -- "$3" <<<"$2"; then fail=$((fail + 1)); echo "FAIL: $1 — unexpected: $3" >&2; else pass=$((pass + 1)); fi
}
# count <description> <haystack> <exact count> <kind>
count() {
  local got
  got=$(grep -cxE "kind: $4" <<<"$2" || true)
  if [ "$got" = "$3" ]; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "FAIL: $1 — $4: $got, want $3" >&2; fi
}
# counts <description> <haystack> <Kind:count ...>
counts() {
  local desc=$1 out=$2 spec kind want
  shift 2
  for spec in "$@"; do
    kind=${spec%:*}
    want=${spec#*:}
    count "$desc" "$out" "$want" "$kind"
  done
}
# refuses <description> <message fragment> <helm args...>
refuses() {
  local desc=$1 want=$2 err
  shift 2
  if err=$(render "$@" 2>&1 >/dev/null); then
    fail=$((fail + 1)); echo "FAIL: $desc — rendered, but must be refused" >&2
  elif grep -qF -- "$want" <<<"$err"; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1)); echo "FAIL: $desc — refused without saying '$want': $err" >&2
  fi
}

echo "== lint =="
helm lint "$chart"
helm lint "$chart" -f examples/full.yaml
helm lint "$chart" -f examples/minimal.yaml

echo "== defaults: self-contained, no edge =="
out=$(render)
counts "defaults" "$out" Cluster:1 ConfigMap:1 ExternalSecret:1 Deployment:2 NetworkPolicy:3 \
  PodDisruptionBudget:1 Role:1 RoleBinding:1 Service:1 ServiceAccount:2
for kind in Ingress HTTPRoute Gateway ServiceMonitor; do refuse "defaults" "$out" "kind: $kind"; done
expect "defaults" "$out" "image: ghcr.io/beatlezhis/aifolio:0.1.1"
expect "defaults" "$out" 'AIFOLIO_BUILD_K8S_RENDERER_IMAGE: "ghcr.io/beatlezhis/aifolio-renderer:0.1.1"'
expect "defaults" "$out" "secretKey: AIFOLIO_TRANSFER_SECRET"
expect "defaults" "$out" 'property: "TRANSFER_SECRET"'
expect "defaults" "$out" "name: vault"
expect "defaults" "$out" 'key: "applications/aifolio"'
expect "defaults" "$out" "name: aifolio-pg-app"          # the DSN comes from the cluster's own secret
expect "defaults" "$out" "http://aifolio-api.aifolio.svc:8080"
expect "defaults" "$out" 'AIFOLIO_BUILD_K8S_SERVICE_ACCOUNT: "aifolio-build"'
expect "defaults" "$out" 'AIFOLIO_PUBLIC_BASE_URL: "https://aifolio.example.com"'
expect "defaults" "$out" 'AIFOLIO_PUBLIC_HOSTS: "read.aifolio.example.com"'
expect "defaults" "$out" 'command: ["migrate"]'
expect "defaults" "$out" "automountServiceAccountToken: false"
refuse "defaults" "$out" "TRANSFER_SECRET: "           # no secret value is ever rendered

echo "== full: PostgreSQL, ESO, Ingress, Gateway API =="
out=$(render -f examples/full.yaml)
counts "full" "$out" Cluster:1 ExternalSecret:2 Ingress:2 HTTPRoute:2 Gateway:1 ServiceMonitor:1 Deployment:2
expect "full" "$out" "secretKey: AIFOLIO_OIDC_CLIENT_SECRET"
expect "full" "$out" "type: kubernetes.io/dockerconfigjson"
expect "full" "$out" "imagePullSecrets:"
expect "full" "$out" 'AIFOLIO_AUTH_LOGIN_PROVIDERS: "oidc"'
expect "full" "$out" "more_clear_headers"
expect "full" "$out" "- name: edge"
expect "full" "$out" "certificateRefs:"
expect "full" "$out" "retentionPolicy: 14d"
expect "full" "$out" "hostnames:"
expect "full" "$out" "read.aifolio.example.com"

echo "== minimal: existing Secret, external database, Ingress only =="
out=$(render -f examples/minimal.yaml)
for kind in ExternalSecret Cluster HTTPRoute Gateway; do refuse "minimal" "$out" "kind: $kind"; done
count "minimal" "$out" 2 Ingress
expect "minimal" "$out" "name: aifolio-env"
refuse "minimal" "$out" "aifolio-pg-app"

echo "== overrides: digest pin, other namespace, values.config =="
out=$(render -f examples/minimal.yaml --set image.digest=sha256:abc --set config.AIFOLIO_MAX_QUEUED=7)
expect "overrides" "$out" "ghcr.io/beatlezhis/aifolio@sha256:abc"
expect "overrides" "$out" 'AIFOLIO_MAX_QUEUED: "7"'
out=$(render -f examples/minimal.yaml --namespace prod)
expect "overrides" "$out" "http://aifolio-api.prod.svc:8080"
expect "overrides" "$out" 'AIFOLIO_BUILD_K8S_NAMESPACE: "prod"'

echo "== refusals =="
refuses "no secret source" "secrets: set secrets.existingSecret" -f examples/minimal.yaml --set secrets.existingSecret=
refuses "two secret sources" "not both" -f examples/minimal.yaml --set secrets.externalSecret.enabled=true
refuses "missing keys" "lacks OIDC_CLIENT_SECRET" --set auth.loginProviders='{oidc}'
refuses "no parentRefs" "httpRoute.parentRefs" --set httpRoute.enabled=true
refuses "external database without a DSN key" "lacks META_POSTGRES_DSN" --set postgres.enabled=false
refuses "unknown executor" "build.executor must be" --set build.executor=magic

echo
echo "passed: $pass, failed: $fail"
[ "$fail" -eq 0 ]
