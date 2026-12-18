#!/usr/bin/env bash
# Renders the chart in its two modes and the supported combinations, and
# checks what each one must and must not contain. Run before publishing.
set -euo pipefail
cd "$(dirname "$0")"
chart=aifolio-chart
pass=0
fail=0
# Counters live in files: rendered() runs inside $(...), and variables set in a
# subshell never reach the summary — a failing check there used to print FAIL
# and still leave "failed: 0".
counters=$(mktemp -d); trap 'rm -rf "$counters"' EXIT
passes="$counters/pass"; fails="$counters/fail"; : > "$passes"; : > "$fails"

render() { helm template aifolio "$chart" --namespace aifolio "$@"; }

# rendered <helm args...>: render and check the shape of every document.
rendered() {
  local out problems
  out=$(render "$@")
  # A label that slipped out of its labels block would land under metadata.
  problems=$(grep -nE '^  app\.kubernetes\.io/(component|name|instance|part-of|version):' <<<"$out" || true)
  if [ -n "$problems" ]; then
    echo x >> "$fails"; echo "FAIL: $* — label outside its labels block:" >&2; echo "$problems" | head -3 >&2
  else
    echo x >> "$passes"
  fi
  if ruby -ryaml -e 'YAML.load_stream(STDIN.read)' <<<"$out" > /dev/null 2>&1; then
    echo x >> "$passes"
  else
    echo x >> "$fails"; echo "FAIL: $* — rendered YAML does not parse" >&2
  fi
  case " $* " in
    *" config."*) ;; # a setting set by hand in values.config is the user's to name
    *) known_settings "this set" "$out" ;;
  esac
  printf '%s\n' "$out"
}

expect() {
  if grep -qF -- "$3" <<<"$2"; then echo x >> "$passes"; else echo x >> "$fails"; echo "FAIL: $1 — missing: $3" >&2; fi
}
refuse() {
  if grep -qF -- "$3" <<<"$2"; then echo x >> "$fails"; echo "FAIL: $1 — unexpected: $3" >&2; else echo x >> "$passes"; fi
}
# count <description> <haystack> <exact count> <kind>
count() {
  local got
  got=$(grep -cxE "kind: $4" <<<"$2" || true)
  if [ "$got" = "$3" ]; then echo x >> "$passes"; else echo x >> "$fails"; echo "FAIL: $1 — $4: $got, want $3" >&2; fi
}
# counts <description> <haystack> <Kind:count ...>
counts() {
  local desc=$1 out=$2 spec
  shift 2
  for spec in "$@"; do count "$desc" "$out" "${spec#*:}" "${spec%:*}"; done
}
# known_settings <description> <haystack>: every AIFOLIO_* name the chart
# sets is read by the service; a renamed setting must fail here, not at runtime.
known_settings() {
  local names unknown=""
  names=$(grep -oE 'AIFOLIO_[A-Z0-9_]+' <<<"$2" | sort -u)
  for name in $names; do
    grep -q "\"${name#AIFOLIO_}\"" ../../internal/config/config.go || unknown="$unknown $name"
  done
  if [ -n "$unknown" ]; then
    echo x >> "$fails"; echo "FAIL: $1 — settings the service does not read:$unknown" >&2
  else
    echo x >> "$passes"
  fi
}

# refuses <description> <message fragment> <helm args...>
refuses() {
  local desc=$1 want=$2 err
  shift 2
  if err=$(render "$@" 2>&1 >/dev/null); then
    echo x >> "$fails"; echo "FAIL: $desc — rendered, but must be refused" >&2
  elif grep -qF -- "$want" <<<"$err"; then
    echo x >> "$passes"
  else
    echo x >> "$fails"; echo "FAIL: $desc — refused without saying '$want': $err" >&2
  fi
}

echo "== lint =="
helm lint "$chart"
for f in examples/*.yaml; do helm lint "$chart" -f "$f"; done

echo "== single (default): one pod, one volume, no secrets needed =="
out=$(rendered)
counts "single" "$out" Deployment:1 PersistentVolumeClaim:1 Service:1 ConfigMap:2 NetworkPolicy:1
for kind in ExternalSecret Cluster Role RoleBinding ServiceAccount Ingress HTTPRoute Gateway PodDisruptionBudget ServiceMonitor; do
  refuse "single" "$out" "kind: $kind"
done
expect "single" "$out" "image: ghcr.io/beatlezhis/aifolio-renderer:0.1.31"
# The maintenance pass is configured from values in both modes.
expect "single" "$out" 'AIFOLIO_RETENTION_INTERVAL: "1h"'
expect "single" "$out" 'AIFOLIO_RETENTION_CLOSED_ARTIFACTS: "720h"'
expect "single" "$out" 'AIFOLIO_RETENTION_ORPHAN_GRACE: "1h"'
rout=$(rendered -f examples/single.yaml --set retention.interval=0 --set retention.failedBuilds=0)
expect "retention off" "$rout" 'AIFOLIO_RETENTION_INTERVAL: "0"'
expect "retention off" "$rout" 'AIFOLIO_RETENTION_FAILED_BUILDS: "0"'
# Rate limits come from values; trusted proxies only when listed.
expect "single" "$out" 'AIFOLIO_RATELIMIT_LOGIN: "0"'
refuse "single" "$out" 'AIFOLIO_TRUSTED_PROXIES: "'
rout=$(rendered -f examples/single.yaml --set rateLimit.login=10 --set rateLimit.mcp=120 --set 'rateLimit.trustedProxies={10.42.0.0/16,192.0.2.10}')
expect "rate limits" "$rout" 'AIFOLIO_RATELIMIT_LOGIN: "10"'
expect "rate limits" "$rout" 'AIFOLIO_RATELIMIT_MCP: "120"'
expect "rate limits" "$rout" 'AIFOLIO_TRUSTED_PROXIES: "10.42.0.0/16,192.0.2.10"'
# The Grafana dashboard ships as a ConfigMap the sidecar picks up by label;
# its JSON must parse, and it is switched off as a whole.
expect "single" "$out" "name: aifolio-dashboard"
expect "single" "$out" 'grafana_dashboard: "1"'
expect "single" "$out" 'grafana_folder: "AIFolio"'
rout=$(rendered -f examples/single.yaml --set dashboards.namespace=monitoring)
expect "dashboards namespace" "$rout" 'namespace: "monitoring"'
rout=$(rendered -f examples/single.yaml | awk '/^kind: ConfigMap/{f=0} /name: aifolio-dashboard/{f=1} f' | grep -c '^  namespace: "aifolio"')
[ "$rout" = 1 ] && echo x >> "$passes" || { echo "FAIL: dashboards namespace — default is the release namespace" >&2; echo x >> "$fails"; }
dash=$(rendered -f examples/single.yaml | awk '/^  aifolio.json: \|-/{f=1; next} f && /^[^ ]/{f=0} f' | sed 's/^    //')
printf '%s\n' "$dash" | python3 -c 'import json,sys; d=json.load(sys.stdin); ps=[p for p in d["panels"] if "targets" in p]; assert len(ps) >= 10, len(ps); assert d["uid"] == "aifolio"' || { echo "FAIL: dashboard json does not parse or lost panels" >&2; echo x >> "$fails"; }
rout=$(rendered -f examples/single.yaml --set dashboards.enabled=false)
refuse "dashboards off" "$rout" "aifolio.json"
refuse "single" "$out" "image: ghcr.io/beatlezhis/aifolio:0.1.31"      # the single pod needs Quarto
expect "single" "$out" 'args: ["serve", "--worker"]'
expect "single" "$out" 'command: ["/usr/local/bin/aifolio"]'       # skips the renderer image's network-cutting ENTRYPOINT
expect "single" "$out" 'AIFOLIO_BUILD_EXECUTOR: "local"'
expect "single" "$out" 'AIFOLIO_META_SQLITE_PATH: "/data/aifolio.db"'
expect "single" "$out" 'AIFOLIO_BLOB_DISK_DIR: "/data/blobs"'
expect "single" "$out" "persistentVolumeClaim:"
expect "single" "$out" "storage: 10Gi"
expect "single" "$out" "type: Recreate"
expect "single" "$out" "mountPath: /data"                             # migrations see the volume too
expect "single" "$out" "mountPath: /tmp"                              # renders unpack here; the root is read-only
expect "single" "$out" "automountServiceAccountToken: false"
refuse "single" "$out" "secretRef:"                                   # nothing needs a secret here
refuse "single" "$out" "secretKeyRef"                                  # least of all the bundled PostgreSQL's
refuse "single" "$out" "AIFOLIO_BUILD_K8S_"
expect "single" "$out" 'AIFOLIO_PUBLIC_BASE_URL: "https://aifolio.example.com"'
expect "single" "$out" 'AIFOLIO_PUBLIC_HOSTS: "read.aifolio.example.com"'

echo "== single with operators: PVC class, ESO, OIDC, Ingress, HTTPRoute =="
out=$(rendered -f examples/single.yaml)
counts "single+operators" "$out" Deployment:1 PersistentVolumeClaim:1 ExternalSecret:1 Ingress:2 HTTPRoute:2 ServiceMonitor:1
count "single+operators" "$out" 0 Cluster
expect "single+operators" "$out" 'storageClassName: "longhorn"'
expect "single+operators" "$out" "secretKey: AIFOLIO_OIDC_CLIENT_SECRET"
expect "single+operators" "$out" 'AIFOLIO_AUTH_LOGIN_PROVIDERS: "password,oidc"'
expect "single+operators" "$out" "secretRef"
expect "single+operators" "$out" "- name: edge"
refuse "single+operators" "$out" "configuration-snippet"           # rejected by ingress-nginx unless snippets are enabled

echo "== single without persistence: a warning shape, not a PVC =="
out=$(rendered --set single.persistence.enabled=false)
count "single ephemeral" "$out" 0 PersistentVolumeClaim
expect "single ephemeral" "$out" "sizeLimit: 10Gi"

echo "== certificate from the secret store =="
cert=(-f examples/single-ingress.yaml --set ingress.certificate.externalSecret.enabled=true --set 'ingress.certificate.externalSecret.remoteKey=*.example.com'
  --set ingress.certificate.externalSecret.secretStore.create.name=vault-tls --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.server=https://vault.example.com --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.path=tls --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.version=v2 --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.auth.kubernetes.mountPath=kubernetes --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.auth.kubernetes.role=eso --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.auth.kubernetes.serviceAccountRef.name=eso --set ingress.certificate.externalSecret.secretStore.create.spec.provider.vault.auth.kubernetes.serviceAccountRef.namespace=external-secrets-operator)
out=$(rendered "${cert[@]}")
counts "certificate" "$out" ExternalSecret:1 ClusterSecretStore:1 Ingress:2 PersistentVolumeClaim:1
count "certificate" "$out" 0 Cluster                              # the store is not a database cluster
expect "certificate" "$out" "name: aifolio-tls"
expect "certificate" "$out" 'type: kubernetes.io/tls'
expect "certificate" "$out" "engineVersion: v2"
expect "certificate" "$out" 'key: "*.example.com"'
expect "certificate" "$out" 'property: "cert"'
expect "certificate" "$out" 'property: "key"'
expect "certificate" "$out" 'tls.crt: "{{ .cert }}"'
expect "certificate" "$out" 'tls.key: "{{ .key }}"'
expect "certificate" "$out" "kind: ClusterSecretStore"
expect "certificate" "$out" "name: vault-tls"
expect "certificate" "$out" "path: tls"
refuses "certificate without a remote key" "remoteKey must name" "${cert[@]}" --set ingress.certificate.externalSecret.remoteKey=
refuses "certificate nothing uses" "nothing uses the Secret" --set ingress.certificate.externalSecret.enabled=true
refuses "certificate not referenced by the Ingress" "nothing uses the Secret" -f examples/single-ingress.yaml --set ingress.certificate.externalSecret.enabled=true --set 'ingress.certificate.externalSecret.remoteKey=*.example.com' --set ingress.certificate.externalSecret.secretName=other-tls

echo "== password login and the administrator created at startup =="
out=$(rendered --set secrets.existingSecret=aifolio-env --set 'auth.loginProviders={password}' --set auth.admin.enabled=true --set auth.admin.existingSecret=aifolio-admin)
expect "administrator" "$out" 'AIFOLIO_AUTH_LOGIN_PROVIDERS: "password"'
expect "administrator" "$out" 'AIFOLIO_AUTH_PASSWORD_MAX_FAILURES: "5"'
expect "administrator" "$out" 'AIFOLIO_AUTH_PASSWORD_LOCK_FOR: "15m"'
expect "administrator" "$out" "- name: AIFOLIO_AUTH_BOOTSTRAP_ADMIN_EMAIL"
expect "administrator" "$out" 'value: admin@example.com'
expect "administrator" "$out" 'AIFOLIO_AUTH_ADMIN_EMAILS: "admin@example.com"'   # the account is created as administrator
expect "administrator" "$out" "name: aifolio-admin"
expect "administrator" "$out" "key: password"
refuse "administrator" "$out" 'AIFOLIO_AUTH_BOOTSTRAP_ADMIN_PASSWORD: "'          # a Secret is never rendered as text
out=$(rendered --set secrets.existingSecret=aifolio-env --set 'auth.loginProviders={password}' --set auth.admin.enabled=true --set auth.admin.password=devpass123)
expect "development password" "$out" 'value: devpass123'
refuse "development password" "$out" "secretKeyRef:"
out=$(rendered -f examples/cluster-minimal.yaml --set auth.admin.enabled=true --set auth.admin.existingSecret=aifolio-admin)
expect "cluster administrator" "$out" "- name: AIFOLIO_AUTH_BOOTSTRAP_ADMIN_EMAIL"
expect "cluster administrator" "$out" "name: aifolio-admin"
out=$(rendered -f examples/single-ingress.yaml)
refuse "nothing enabled" "$out" "AIFOLIO_AUTH_BOOTSTRAP_ADMIN"
refuse "nothing enabled" "$out" "AIFOLIO_AUTH_PASSWORD_"
refuses "administrator without a password source" "no source for the password" --set auth.admin.enabled=true
refuses "administrator with two password sources" "not both" --set auth.admin.enabled=true --set auth.admin.existingSecret=s --set auth.admin.password=devpass123
refuses "administrator with a short password" "at least 8 characters" --set auth.admin.enabled=true --set auth.admin.password=short
refuses "password login without a session secret" "dashboard login needs AIFOLIO_AUTH_SESSION_SECRET" --set 'auth.loginProviders={password}'

echo "== HTTPRoute: the reader host behind its own Gateway =="
out=$(rendered -f examples/single.yaml --set ingress.enabled=false --set httpRoute.readerParentRefs[0].name=edge-public --set httpRoute.readerParentRefs[0].namespace=gateways-public --set httpRoute.readerParentRefs[0].sectionName=https)
count "two gateways" "$out" 2 HTTPRoute
app=$(awk "/^kind: HTTPRoute/{n++} n==1" <<<"$out"); reader=$(awk "/^kind: HTTPRoute/{n++} n==2" <<<"$out")
refuse "two gateways" "$app" "edge-public"
expect "two gateways" "$app" "- name: edge"
expect "two gateways" "$reader" "name: edge-public"
expect "two gateways" "$reader" "namespace: gateways-public"
# The reader host also answers the brand icons a document tab asks for.
expect "reader icons" "$reader" "value: /favicon.ico"
expect "reader icons" "$reader" "value: /favicon.svg"
expect "reader icons" "$reader" "value: /apple-touch-icon.png"
refuse "reader icons" "$reader" "value: /dashboard"
# Without a list of its own, the reader route follows the application's parents.
out=$(rendered -f examples/single.yaml --set ingress.enabled=false)
reader=$(awk "/^kind: HTTPRoute/{n++} n==2" <<<"$out")
expect "one list of parents" "$reader" "- name: edge"
# Every Gateway namespace gets its own rule in the API policy.
out=$(rendered -f examples/single.yaml --set ingress.enabled=false --set "networkPolicy.gatewayNamespaces={a,b}")
expect "gateway namespaces" "$out" 'kubernetes.io/metadata.name: "a"'
expect "gateway namespaces" "$out" 'kubernetes.io/metadata.name: "b"'
# Prometheus namespaces may scrape /metrics through the policy.
rout=$(rendered -f examples/single.yaml --set ingress.enabled=false --set "networkPolicy.metricsNamespaces={monitoring}")
expect "metrics namespaces" "$rout" 'kubernetes.io/metadata.name: "monitoring"'
rout=$(rendered -f examples/single.yaml --set ingress.enabled=false)
refuse "metrics namespaces" "$rout" 'kubernetes.io/metadata.name: "monitoring"'

echo "== LDAP, as FreeIPA: no certificate check, chosen explicitly =="
out=$(rendered -f examples/single.yaml --set 'auth.loginProviders={password,ldap}' --set 'secrets.externalSecret.keys={AIFOLIO_AUTH_SESSION_SECRET,AIFOLIO_LDAP_BIND_PASSWORD}' \
  --set auth.ldap.url=ldaps://ipa.example.org \
  --set 'auth.ldap.baseDn=cn=users\,cn=accounts\,dc=example\,dc=com' \
  --set 'auth.ldap.bindDn=uid=svc-aifolio\,cn=sysaccounts\,cn=etc\,dc=example\,dc=com' \
  --set 'auth.ldap.groupBaseDn=cn=groups\,cn=accounts\,dc=example\,dc=com' \
  --set auth.ldap.startTLS=false --set auth.ldap.insecureSkipVerify=true --set auth.ldap.roleGroups.admin=admin)
expect "ldap" "$out" 'AIFOLIO_AUTH_LOGIN_PROVIDERS: "password,ldap"'
expect "ldap" "$out" 'AIFOLIO_LDAP_URL: "ldaps://ipa.example.org"'
expect "ldap" "$out" 'AIFOLIO_LDAP_BASE_DN: "cn=users,cn=accounts,dc=example,dc=com"'
expect "ldap" "$out" 'AIFOLIO_LDAP_GROUP_FILTER: "(member=%s)"'
expect "ldap" "$out" 'AIFOLIO_LDAP_STARTTLS: "false"'
expect "ldap" "$out" 'AIFOLIO_LDAP_INSECURE_SKIP_VERIFY: "true"'
expect "ldap" "$out" 'AIFOLIO_LDAP_ROLE_GROUPS: "admin=admin"'
# The certificate is verified unless the operator says otherwise, and StartTLS stays on by default.
out=$(rendered -f examples/single.yaml --set 'auth.loginProviders={password,ldap}' --set 'secrets.externalSecret.keys={AIFOLIO_AUTH_SESSION_SECRET,AIFOLIO_LDAP_BIND_PASSWORD}' --set auth.ldap.url=ldap://ipa.example.org --set 'auth.ldap.baseDn=cn=users\,cn=accounts\,dc=example\,dc=com' --set 'auth.ldap.bindDn=uid=svc-aifolio\,cn=sysaccounts\,cn=etc\,dc=example\,dc=com')
expect "ldap defaults" "$out" 'AIFOLIO_LDAP_STARTTLS: "true"'
expect "ldap defaults" "$out" 'AIFOLIO_LDAP_INSECURE_SKIP_VERIFY: "false"'
refuses "ldap bind without its password" "lacks AIFOLIO_LDAP_BIND_PASSWORD" -f examples/single.yaml --set 'auth.loginProviders={password,ldap}' --set auth.ldap.url=ldap://ipa.example.org --set 'auth.ldap.baseDn=cn=users\,cn=accounts\,dc=example\,dc=com' --set 'auth.ldap.bindDn=uid=svc\,cn=sysaccounts\,cn=etc\,dc=example\,dc=com'

echo "== cluster full: PostgreSQL, ESO, Ingress, Gateway API =="
out=$(rendered -f examples/cluster.yaml)
counts "cluster" "$out" Deployment:2 Cluster:1 ExternalSecret:2 Ingress:2 HTTPRoute:2 Gateway:1 ServiceMonitor:2 \
  NetworkPolicy:3 Role:1 RoleBinding:1 ServiceAccount:2 PodDisruptionBudget:1 Service:2
refuse "cluster" "$out" "kind: PersistentVolumeClaim"
refuse "cluster" "$out" "type: Recreate"                            # API pods roll; only the single pod has a volume to release
expect "cluster" "$out" 'args: ["serve"]'
refuse "cluster" "$out" "command:"                                    # the runtime image's ENTRYPOINT serves as is
refuse "cluster" "$out" '"--worker"'
expect "cluster" "$out" 'AIFOLIO_BUILD_EXECUTOR: "k8sjob"'
expect "cluster" "$out" 'AIFOLIO_BUILD_K8S_TRANSFER_IMAGE: "ghcr.io/beatlezhis/aifolio:0.1.31"'
expect "cluster" "$out" 'AIFOLIO_BUILD_K8S_RENDERER_IMAGE: "ghcr.io/beatlezhis/aifolio-renderer:0.1.31"'
# The worker exports its own /metrics: port, env, service and ServiceMonitor.
expect "cluster" "$out" 'AIFOLIO_WORKER_LISTEN_ADDR: ":9090"'
expect "cluster" "$out" "containerPort: 9090"
expect "cluster" "$out" "name: aifolio-worker-metrics"
rout=$(rendered -f examples/cluster.yaml --set serviceMonitor.enabled=true)
count "cluster monitors" "$rout" 2 ServiceMonitor
expect "cluster monitors" "$rout" "name: aifolio-worker"
expect "cluster monitors" "$rout" "- port: metrics"
rout=$(rendered -f examples/single.yaml --set serviceMonitor.enabled=true)
count "single monitors" "$rout" 1 ServiceMonitor
refuse "single monitors" "$rout" "component: worker"
refuse "single monitors" "$rout" "AIFOLIO_WORKER_LISTEN_ADDR"
# VictoriaMetrics' operator gets the same endpoints as VMServiceScrape.
rout=$(rendered -f examples/cluster.yaml --set vmServiceScrape.enabled=true)
count "cluster vm scrapes" "$rout" 2 VMServiceScrape
expect "cluster vm scrapes" "$rout" "name: aifolio-worker"
expect "cluster vm scrapes" "$rout" "- port: metrics"
rout=$(rendered -f examples/single.yaml --set vmServiceScrape.enabled=true)
count "single vm scrapes" "$rout" 1 VMServiceScrape
refuse "single vm scrapes" "$rout" "name: aifolio-worker"
rout=$(rendered -f examples/single.yaml)
refuse "vm scrapes off" "$rout" "VMServiceScrape"
expect "cluster" "$out" "http://aifolio-api.aifolio.svc:8080"
expect "cluster" "$out" 'AIFOLIO_BUILD_K8S_SERVICE_ACCOUNT: "aifolio-build"'
expect "cluster" "$out" "name: aifolio-pg-app"                       # the DSN comes from the cluster's own secret
refuse "cluster" "$out" "AIFOLIO_META_POSTGRES_DSN:"                 # ...and is never rendered as text
expect "cluster" "$out" "secretKey: AIFOLIO_TRANSFER_SECRET"
expect "cluster" "$out" 'type: kubernetes.io/dockerconfigjson'
expect "cluster" "$out" "certificateRefs:"
expect "cluster" "$out" "retentionPolicy: 14d"

echo "== cluster minimal: existing Secret, external database, Ingress only =="
out=$(rendered -f examples/cluster-minimal.yaml)
for kind in ExternalSecret Cluster HTTPRoute Gateway PersistentVolumeClaim; do refuse "cluster minimal" "$out" "kind: $kind"; done
count "cluster minimal" "$out" 2 Ingress
expect "cluster minimal" "$out" "name: aifolio-env"
refuse "cluster minimal" "$out" "aifolio-pg-app"

echo "== overrides: digest pin, other namespace, values.config =="
out=$(rendered -f examples/cluster-minimal.yaml --set image.digest=sha256:abc --set config.AIFOLIO_MAX_QUEUED=7)
expect "overrides" "$out" "ghcr.io/beatlezhis/aifolio@sha256:abc"
refuse "overrides" "$out" "ghcr.io/beatlezhis/aifolio:aifolio"
expect "overrides" "$out" 'AIFOLIO_MAX_QUEUED: "7"'
out=$(rendered -f examples/cluster-minimal.yaml --namespace prod)
expect "overrides" "$out" "http://aifolio-api.prod.svc:8080"
expect "overrides" "$out" 'AIFOLIO_BUILD_K8S_NAMESPACE: "prod"'

echo "== ESO: no keys means the whole object (dataFrom.extract) =="
extract=(--set-json 'secrets.externalSecret.keys=[]' --set 'auth.loginProviders={password,ldap}' --set auth.ldap.url=ldaps://ipa.example.org --set 'auth.ldap.baseDn=cn=users\,cn=accounts\,dc=example\,dc=com' --set auth.ldap.bindDn=uid=svc)
out=$(rendered -f examples/single.yaml "${extract[@]}")
expect "extract" "$out" "dataFrom:"
expect "extract" "$out" "- extract:"
expect "extract" "$out" 'key: "applications/aifolio"'
refuse "extract" "$out" "secretKey:"
refuse "extract" "$out" "remoteRef:"
expect "extract" "$out" "AIFOLIO_LDAP_BIND_DN: \"uid=svc\""
# No keys configured at all (not even empty): still the whole object, no refusal.
out=$(rendered -f examples/cluster-minimal.yaml --set secrets.existingSecret= --set secrets.externalSecret.enabled=true)
expect "extract by default" "$out" "dataFrom:"
expect "extract by default" "$out" "- extract:"
refuse "extract by default" "$out" "secretKey:"
# A template maps short property names to the AIFOLIO_* env keys.
out=$(rendered -f examples/single.yaml "${extract[@]}" --set-string 'secrets.externalSecret.template.AIFOLIO_AUTH_SESSION_SECRET=from-template')
expect "extract template" "$out" "template:"
expect "extract template" "$out" "engineVersion: v2"
expect "extract template" "$out" "AIFOLIO_AUTH_SESSION_SECRET: from-template"
# A short name is refused: the entries are full environment variable names.
refuses "short key name" "is not an environment variable name" -f examples/single.yaml --set 'auth.loginProviders={password}' --set 'secrets.externalSecret.keys={AUTH_SESSION_SECRET}'
# AIFOLIO_NAME=PROPERTY takes a property the store calls differently.
out=$(rendered -f examples/single.yaml --set 'auth.loginProviders={password}' --set 'secrets.externalSecret.keys={AIFOLIO_AUTH_SESSION_SECRET=AUTH_SESSION_SECRET}')
expect "remapped property" "$out" "secretKey: AIFOLIO_AUTH_SESSION_SECRET"
expect "remapped property" "$out" 'property: "AUTH_SESSION_SECRET"'
expect "remapped property" "$out" "remoteRef:"

# A listed key set stays the source of truth and is checked.
refuses "list without a key" "lacks AIFOLIO_LDAP_BIND_PASSWORD" -f examples/single.yaml --set 'auth.loginProviders={password,ldap}' --set auth.ldap.url=ldap://ipa.example.org --set 'auth.ldap.baseDn=cn=users\,cn=accounts\,dc=example\,dc=com' --set auth.ldap.bindDn=uid=svc

echo "== envFrom order: Secret first, ConfigMap last, so values win =="
out=$(rendered -f examples/single.yaml)
order=$(ruby -ryaml -e 'docs=YAML.load_stream(STDIN.read); d=docs.find{|x| x && x["kind"]=="Deployment"}; e=d["spec"]["template"]["spec"]["containers"][0]["envFrom"]; puts e.map{|x| x.keys.first}.join(",")' <<<"$out")
if [ "$order" = "secretRef,configMapRef" ]; then echo x >> "$passes"; else echo x >> "$fails"; echo "FAIL: envFrom order — $order, want secretRef,configMapRef (ConfigMap must come last)" >&2; fi
out=$(rendered -f examples/cluster.yaml)
order=$(ruby -ryaml -e 'docs=YAML.load_stream(STDIN.read); d=docs.find{|x| x && x["kind"]=="Deployment" && x["metadata"]["name"].end_with?("-worker")}; e=d["spec"]["template"]["spec"]["containers"][0]["envFrom"]; puts e.map{|x| x.keys.first}.join(",")' <<<"$out")
if [ "$order" = "secretRef,configMapRef" ]; then echo x >> "$passes"; else echo x >> "$fails"; echo "FAIL: envFrom order (worker) — $order" >&2; fi

echo "== extra environment: arbitrary env, valueFrom and envFrom sources =="
out=$(rendered -f examples/single.yaml --set 'extraEnv[0].name=TZ' --set 'extraEnv[0].value=Europe/Moscow' --set 'extraEnv[1].name=HTTP_PROXY' --set 'extraEnv[1].valueFrom.secretKeyRef.name=proxy' --set 'extraEnv[1].valueFrom.secretKeyRef.key=url' --set 'extraEnvFrom[0].secretRef.name=proxy')
expect "extraEnv" "$out" "name: TZ"
expect "extraEnv" "$out" "value: Europe/Moscow"
expect "extraEnv" "$out" "name: HTTP_PROXY"
expect "extraEnv" "$out" "secretKeyRef:"
expect "extraEnv" "$out" "key: url"
expect "extraEnvFrom" "$out" "secretRef:"
expect "extraEnvFrom" "$out" "name: proxy"
# Cluster mode: api, worker and the migration init container all get them.
out=$(rendered -f examples/cluster-minimal.yaml --set 'extraEnv[0].name=TZ' --set 'extraEnv[0].value=UTC')
got=$(grep -cF 'name: TZ' <<<"$out" || true)   # api + migrate, worker + migrate
if [ "$got" = "4" ]; then echo x >> "$passes"; else echo x >> "$fails"; echo "FAIL: extraEnv cluster — name: TZ: $got, want 4" >&2; fi
# The bootstrap admin and the bundled database still come through as before.
out=$(rendered -f examples/single.yaml --set auth.admin.enabled=true --set auth.admin.existingSecret=aifolio-admin --set 'extraEnv[0].name=TZ' --set 'extraEnv[0].value=UTC')
expect "admin with extraEnv" "$out" "name: AIFOLIO_AUTH_BOOTSTRAP_ADMIN_EMAIL"
expect "admin with extraEnv" "$out" "name: TZ"
out=$(rendered -f examples/cluster-minimal.yaml --set cluster.postgres.enabled=true)
expect "database env" "$out" "name: AIFOLIO_META_POSTGRES_DSN"

echo "== refusals =="
refuses "unknown mode" "mode must be single or cluster" --set mode=medium
refuses "cluster without a secret source" "the cluster mode needs AIFOLIO_TRANSFER_SECRET" -f examples/cluster-minimal.yaml --set secrets.existingSecret=
refuses "two secret sources" "not both" -f examples/cluster-minimal.yaml --set secrets.externalSecret.enabled=true
refuses "cluster missing keys" "lacks AIFOLIO_TRANSFER_SECRET, AIFOLIO_META_POSTGRES_DSN" -f examples/cluster-minimal.yaml --set secrets.existingSecret= --set secrets.externalSecret.enabled=true --set 'secrets.externalSecret.keys={AIFOLIO_AUTH_SESSION_SECRET}'
refuses "login without a secret source" "dashboard login needs AIFOLIO_AUTH_SESSION_SECRET" --set auth.loginProviders='{oidc}'
refuses "dev login without a session secret" "dev login creates sessions and needs AIFOLIO_AUTH_SESSION_SECRET" --set config.AIFOLIO_DEV_LOGIN_EMAIL=me@localhost
refuses "single missing login key" "lacks AIFOLIO_OIDC_CLIENT_SECRET" -f examples/single.yaml --set secrets.externalSecret.keys='{AIFOLIO_AUTH_SESSION_SECRET}'
refuses "no parentRefs" "httpRoute.parentRefs" --set httpRoute.enabled=true
refuses "external database without a DSN key" "lacks AIFOLIO_META_POSTGRES_DSN" -f examples/cluster.yaml --set cluster.postgres.enabled=false

pass=$(wc -l < "$passes" | tr -d ' ')
fail=$(wc -l < "$fails" | tr -d ' ')
echo
echo "passed: $pass, failed: $fail"
[ "$fail" -eq 0 ]
