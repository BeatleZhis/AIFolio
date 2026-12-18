#!/usr/bin/env bash
# Validates the rendered manifests against the Kubernetes schemas and the
# CRDs of every operator the chart can talk to: Gateway API, CloudNativePG,
# External Secrets Operator and Prometheus Operator. Needs curl, tar and ruby.
set -euo pipefail
cd "$(dirname "$0")"

# Pinned so a result means the same thing on every machine. Bump deliberately.
kubeconform_version=v0.8.0
gateway_api=v1.2.0
cnpg=v1.31.0
eso_v1beta1=v0.20.4   # serves external-secrets.io/v1beta1
eso_v1=v2.15.0        # serves external-secrets.io/v1
prometheus_operator=v0.95.2
vm_operator=v0.67.0        # VictoriaMetrics operator: VMServiceScrape (the home cluster's version)

work=$(mktemp -d)
if [ "${KEEP_WORK:-}" = 1 ]; then trap - EXIT; echo "work kept in $work" >&2; else trap 'rm -rf "$work"' EXIT; fi
crds="$work/crds"
schemas="$work/schemas"
mkdir -p "$crds" "$schemas"
raw=https://raw.githubusercontent.com

fetch() { curl -fsSL --retry 3 -o "$crds/$1" "$2"; }
fetch gateway.yaml "$raw/kubernetes-sigs/gateway-api/$gateway_api/config/crd/standard/gateway.networking.k8s.io_gateways.yaml"
fetch httproute.yaml "$raw/kubernetes-sigs/gateway-api/$gateway_api/config/crd/standard/gateway.networking.k8s.io_httproutes.yaml"
fetch cluster.yaml "$raw/cloudnative-pg/cloudnative-pg/$cnpg/config/crd/bases/postgresql.cnpg.io_clusters.yaml"
fetch servicemonitor.yaml "$raw/prometheus-operator/prometheus-operator/$prometheus_operator/example/prometheus-operator-crd/monitoring.coreos.com_servicemonitors.yaml"
fetch vmservicescrape.yaml "$raw/VictoriaMetrics/operator/$vm_operator/config/crd/overlay/crd.yaml"
fetch externalsecret-v1beta1.yaml "$raw/external-secrets/external-secrets/$eso_v1beta1/deploy/crds/bundle.yaml"
fetch externalsecret-v1.yaml "$raw/external-secrets/external-secrets/$eso_v1/deploy/crds/bundle.yaml"

# Each custom resource is validated against exactly one schema: the
# validation schema of its CRD for the version the chart renders.
CRDS="$crds" SCHEMAS="$schemas" ruby <<'RUBY'
require 'yaml'
require 'json'
def schema(file, kind, version)
  YAML.load_stream(File.read(file)).each do |d|
    next unless d.is_a?(Hash) && d['kind'] == 'CustomResourceDefinition'
    next unless d.dig('spec', 'names', 'kind') == kind
    v = d['spec']['versions'].find { |x| x['name'] == version }
    return v['schema']['openAPIV3Schema'] if v
  end
  raise "no #{kind} #{version} in #{file}"
end
crds = ENV.fetch('CRDS')
schemas = ENV.fetch('SCHEMAS')
{
  'httproute' => ['httproute.yaml', 'HTTPRoute', 'v1'],
  'gateway' => ['gateway.yaml', 'Gateway', 'v1'],
  'cluster-postgresql' => ['cluster.yaml', 'Cluster', 'v1'],
  'servicemonitor' => ['servicemonitor.yaml', 'ServiceMonitor', 'v1'],
  'vmservicescrape' => ['vmservicescrape.yaml', 'VMServiceScrape', 'v1beta1'],
  'externalsecret-v1beta1' => ['externalsecret-v1beta1.yaml', 'ExternalSecret', 'v1beta1'],
  'externalsecret-v1' => ['externalsecret-v1.yaml', 'ExternalSecret', 'v1'],
  'clustersecretstore-external-v1' => ['externalsecret-v1.yaml', 'ClusterSecretStore', 'v1'],
}.each do |out, (file, kind, version)|
  File.write(File.join(schemas, "#{out}.json"), JSON.generate(schema(File.join(crds, file), kind, version)))
end
RUBY

# Prints only the documents of one kind.
cat > "$work/pick.rb" <<'RUBY'
kind = ARGV.fetch(0)
picked = STDIN.read.split(/^---\s*$/).select { |d| d.match?(/^kind: #{Regexp.escape(kind)}\s*$/) }
puts(picked.map { |d| "#{d.strip}\n---" }.join("\n")) unless picked.empty?
RUBY

case "$(uname -s)-$(uname -m)" in
  Linux-x86_64) binary=kubeconform-linux-amd64 ;;
  Darwin-arm64) binary=kubeconform-darwin-arm64 ;;
  *) echo "unsupported platform $(uname -s)-$(uname -m)" >&2; exit 1 ;;
esac
curl -fsSL --retry 3 -o "$work/kubeconform.tgz" \
  "https://github.com/yannh/kubeconform/releases/download/$kubeconform_version/$binary.tar.gz"
tar -xzf "$work/kubeconform.tgz" -C "$work" kubeconform
kc="$work/kubeconform"

# Self-check: a known-bad object must be rejected, or a green run means nothing.
if printf 'apiVersion: external-secrets.io/v1beta1\nkind: ExternalSecret\nmetadata:\n  name: bad\nspec:\n  secretStoreRef:\n    name: x\n  target:\n    name: bad\n    deletionPolicy: Nope\n  data: []\n' \
  | "$kc" -schema-location "$schemas/externalsecret-v1beta1.json" > /dev/null 2>&1; then
  echo "self-check failed: a broken ExternalSecret passed validation" >&2
  exit 1
fi

# Built-in kinds come from the default schema set; custom resources are
# validated one kind at a time below.
check() { # check <name> <helm args...>
  local name=$1
  shift
  echo "== $name =="
  local rendered
  rendered=$(helm template aifolio aifolio-chart --namespace aifolio "$@")
  local es=externalsecret-v1beta1
  if printf '%s' "$rendered" | grep -q 'apiVersion: external-secrets.io/v1$'; then es=externalsecret-v1; fi
  printf '%s\n' "$rendered" | "$kc" -strict -summary -ignore-missing-schemas -schema-location default
  local pair
  for pair in Cluster:cluster-postgresql ExternalSecret:$es ClusterSecretStore:clustersecretstore-external-v1 Gateway:gateway HTTPRoute:httproute ServiceMonitor:servicemonitor VMServiceScrape:vmservicescrape; do
    [ -s "$schemas/${pair#*:}.json" ] || { echo "no schema extracted for $pair" >&2; exit 1; }
    printf '%s\n' "$rendered" | ruby "$work/pick.rb" "${pair%%:*}" | "$kc" -strict -summary -schema-location "$schemas/${pair#*:}.json"
  done
}
check "single (default)"
check "single with operators" -f examples/single.yaml
check "certificate from the secret store" -f examples/single-ingress.yaml --set ingress.certificate.externalSecret.enabled=true --set 'ingress.certificate.externalSecret.remoteKey=*.example.com' --set ingress.certificate.externalSecret.secretStore.create.name=vault-tls --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.server=https://vault.example.com --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.path=tls --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.version=v2 --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.auth.kubernetes.mountPath=kubernetes --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.auth.kubernetes.role=eso --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.auth.kubernetes.serviceAccountRef.name=eso --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.auth.kubernetes.serviceAccountRef.namespace=external-secrets-operator
check "cluster full" -f examples/cluster.yaml
check "cluster, ExternalSecret v1beta1 (operators of the v0.x line)" -f examples/cluster.yaml --set secrets.externalSecret.apiVersion=external-secrets.io/v1beta1
check "cluster, VictoriaMetrics scrapes" -f examples/cluster.yaml --set vmServiceScrape.enabled=true
check "single, VictoriaMetrics scrapes" -f examples/single.yaml --set vmServiceScrape.enabled=true
check "cluster minimal" -f examples/cluster-minimal.yaml
