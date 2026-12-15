{{/* The release name prefixes every resource. */}}
{{- define "aifolio.name" -}}aifolio{{- end -}}

{{- define "aifolio.fullname" -}}
{{- if .Values.fullnameOverride -}}{{ .Values.fullnameOverride }}
{{- else -}}{{ coalesce .Values.nameOverride .Release.Name | trunc 50 | trimSuffix "-" }}
{{- end -}}
{{- end -}}

{{- define "aifolio.chart" -}}{{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 50 | trimSuffix "-" }}{{- end -}}

{{- define "aifolio.labels" -}}
helm.sh/chart: {{ include "aifolio.chart" . }}
app.kubernetes.io/name: {{ include "aifolio.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: aifolio
{{- end -}}

{{- define "aifolio.selectorLabels" -}}
app.kubernetes.io/name: {{ include "aifolio.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/part-of: aifolio
{{- end -}}

{{/* The topology. Everything else derives from it. */}}
{{- define "aifolio.mode" -}}
{{- $m := .Values.mode | default "single" -}}
{{- if not (has $m (list "single" "cluster")) -}}{{- fail (printf "mode must be single or cluster, got %q" $m) -}}{{- end -}}
{{- $m -}}
{{- end -}}

{{- define "aifolio.tag" -}}{{ default .Chart.AppVersion .Values.image.tag }}{{- end -}}

{{- define "aifolio.runtimeImage" -}}
{{- if .Values.image.digest -}}{{ printf "%s@%s" .Values.image.repository .Values.image.digest }}
{{- else -}}{{ printf "%s:%s" .Values.image.repository (include "aifolio.tag" .) }}
{{- end -}}
{{- end -}}

{{- define "aifolio.rendererImage" -}}
{{- if .Values.rendererImage.digest -}}{{ printf "%s@%s" .Values.rendererImage.repository .Values.rendererImage.digest }}
{{- else -}}{{ printf "%s:%s" .Values.rendererImage.repository (default (include "aifolio.tag" .) .Values.rendererImage.tag) }}
{{- end -}}
{{- end -}}

{{- define "aifolio.envSecretName" -}}{{ include "aifolio.fullname" . }}-env{{- end -}}
{{- define "aifolio.pullSecretName" -}}{{ include "aifolio.fullname" . }}-pull{{- end -}}
{{- define "aifolio.buildServiceAccount" -}}{{ default (printf "%s-build" (include "aifolio.fullname" .)) .Values.cluster.build.serviceAccount }}{{- end -}}

{{/* Is any source of the application Secret configured? */}}
{{- define "aifolio.hasSecret" -}}
{{- if or .Values.secrets.externalSecret.enabled .Values.secrets.existingSecret -}}true{{- end -}}
{{- end -}}

{{/* Every pod reads the same ConfigMap and, when one is configured, Secret.
     Sources are applied in order and the last one wins, so the Secret goes
     first: it supplies what only a Secret holds (session, transfer, LDAP bind),
     while the chart's own values, written to the ConfigMap, win for the
     settings it manages. A stray non-secret AIFOLIO_* in the Secret no longer
     overrides the values. */}}
{{- define "aifolio.envFrom" -}}
envFrom:
  {{- if eq (include "aifolio.hasSecret" .) "true" }}
  - secretRef:
      name: {{ .Values.secrets.existingSecret | default (include "aifolio.envSecretName" .) }}
  {{- end }}
  - configMapRef:
      name: {{ include "aifolio.fullname" . }}-config
  {{- with .Values.extraEnvFrom }}
  {{- toYaml . | nindent 2 }}
  {{- end }}
{{- end -}}

{{/* With the bundled cluster the connection string comes from its own secret. */}}
{{- define "aifolio.postgresEnvList" -}}
{{- if and (eq (include "aifolio.mode" .) "cluster") .Values.cluster.postgres.enabled -}}
- name: AIFOLIO_META_POSTGRES_DSN
  valueFrom:
    secretKeyRef:
      name: {{ include "aifolio.fullname" . }}-pg-app
      key: uri
{{- end -}}
{{- end -}}

{{- define "aifolio.postgresEnv" -}}
{{- with (include "aifolio.postgresEnvList" .) }}
env:
{{- . | nindent 2 }}
{{- end }}
{{- end -}}

{{/* The env block of a service container: the bootstrap admin, the bundled
     database's connection string and the operator's extraEnv. Empty when the
     container needs none of them. */}}
{{- define "aifolio.env" -}}
{{- $env := list -}}
{{- with (include "aifolio.authEnv" .) }}{{- $env = concat $env (fromYamlArray .) -}}{{- end }}
{{- with (include "aifolio.postgresEnvList" .) }}{{- $env = concat $env (fromYamlArray .) -}}{{- end }}
{{- with .Values.extraEnv }}{{- $env = concat $env . }}{{- end }}
{{- with $env }}
env:
{{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{- define "aifolio.imagePullSecrets" -}}
{{- $names := .Values.imagePullSecrets | default list -}}
{{- if and .Values.secrets.externalSecret.enabled .Values.secrets.externalSecret.imagePullSecret.enabled -}}
{{- $names = append $names (include "aifolio.pullSecretName" .) -}}
{{- end -}}
{{- range $names }}
- name: {{ . }}
{{- end }}
{{- end -}}

{{/* A key entry is a full environment variable name: "AIFOLIO_AUTH_SESSION_SECRET"
     takes the store property of the same name, "AIFOLIO_NAME=PROPERTY" takes
     PROPERTY where the store calls it differently. */}}
{{- define "aifolio.secretKey" -}}{{ first (splitList "=" .item) }}{{- end -}}
{{- define "aifolio.secretProperty" -}}{{- $p := splitList "=" .item -}}{{ default (first $p) (last $p) }}{{- end -}}

{{/* Settings the service reads from the environment rather than the ConfigMap:
       the administrator's password among them. */}}
{{- define "aifolio.authEnv" -}}
{{- if .Values.auth.admin.enabled }}
- name: AIFOLIO_AUTH_BOOTSTRAP_ADMIN_EMAIL
  value: {{ .Values.auth.admin.email | quote }}{{ if .Values.auth.admin.existingSecret }}
- name: AIFOLIO_AUTH_BOOTSTRAP_ADMIN_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ .Values.auth.admin.existingSecret }}
      key: password{{ else }}
- name: AIFOLIO_AUTH_BOOTSTRAP_ADMIN_PASSWORD
  value: {{ .Values.auth.admin.password | quote }}{{ end }}
{{- end }}
{{- end -}}

{{/* Node placement shared by every workload; . is its values subtree. */}}
{{- define "aifolio.scheduling" -}}
{{- with .topologySpreadConstraints }}
topologySpreadConstraints:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .nodeSelector }}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{/* Refuses configurations that cannot start, naming what is missing. */}}
{{- define "aifolio.validate" -}}
{{- $cluster := eq (include "aifolio.mode" .) "cluster" -}}
{{- $es := .Values.secrets.externalSecret -}}
{{- if and $es.enabled .Values.secrets.existingSecret -}}
{{- fail "secrets: use either secrets.externalSecret or secrets.existingSecret, not both" -}}
{{- end -}}
{{- $hasSecret := eq (include "aifolio.hasSecret" .) "true" -}}
{{- if and $cluster (not $hasSecret) -}}
{{- fail "secrets: the cluster mode needs AIFOLIO_TRANSFER_SECRET and the storage keys: set secrets.existingSecret or enable secrets.externalSecret" -}}
{{- end -}}
{{- if and .Values.auth.loginProviders (not $hasSecret) -}}
{{- fail "secrets: dashboard login needs AIFOLIO_AUTH_SESSION_SECRET: set secrets.existingSecret or enable secrets.externalSecret" -}}
{{- end -}}
{{- if and (hasKey .Values.config "AIFOLIO_DEV_LOGIN_EMAIL") (not $hasSecret) -}}
{{- fail "secrets: the dev login creates sessions and needs AIFOLIO_AUTH_SESSION_SECRET: set secrets.existingSecret or enable secrets.externalSecret" -}}
{{- end -}}
{{- if not $hasSecret -}}
{{- if and (not $cluster) (not .Values.auth.loginProviders) -}}
{{- /* Nothing needs a secret: a single pod without dashboard login. */ -}}
{{- end -}}
{{- end -}}
{{- $need := list -}}
{{- if $cluster -}}{{ $need = append $need "AIFOLIO_TRANSFER_SECRET" -}}{{- end -}}
{{- if .Values.auth.loginProviders -}}{{ $need = append $need "AIFOLIO_AUTH_SESSION_SECRET" -}}{{- end -}}
{{- if and $cluster (not .Values.cluster.postgres.enabled) -}}{{ $need = append $need "AIFOLIO_META_POSTGRES_DSN" -}}{{- end -}}
{{- if and $cluster (eq .Values.cluster.storage.blobs "s3") -}}
{{- $need = append $need "AIFOLIO_BLOB_S3_ACCESS_KEY" -}}
{{- $need = append $need "AIFOLIO_BLOB_S3_SECRET_KEY" -}}
{{- end -}}
{{- if has "oidc" .Values.auth.loginProviders -}}{{ $need = append $need "AIFOLIO_OIDC_CLIENT_SECRET" -}}{{- end -}}
{{- if and (has "ldap" .Values.auth.loginProviders) .Values.auth.ldap.bindDn -}}{{ $need = append $need "AIFOLIO_LDAP_BIND_PASSWORD" -}}{{- end -}}
{{- $have := list -}}
{{- range $es.keys -}}
{{- $env := first (splitList "=" .) -}}
{{- if not (hasPrefix "AIFOLIO_" $env) -}}
{{- fail (printf "secrets.externalSecret.keys: %q is not an environment variable name: write the full name, e.g. AIFOLIO_AUTH_SESSION_SECRET (or AIFOLIO_NAME=PROPERTY when the store names the property differently)" .) -}}
{{- end -}}
{{- $have = append $have $env -}}
{{- end -}}
{{- $missing := list -}}
{{- range $need -}}{{ if not (has . $have) -}}{{ $missing = append $missing . -}}{{- end -}}{{- end -}}
{{- if and $es.enabled $es.keys $missing -}}
{{- fail (printf "secrets.externalSecret.keys lacks %s, which the enabled features require (or leave keys empty and name the keys as AIFOLIO_* in the store)" (join ", " $missing)) -}}
{{- end -}}
{{- $cert := .Values.ingress.certificate.externalSecret -}}
{{- if $cert.enabled -}}
{{- if not $cert.remoteKey -}}
{{- fail "ingress.certificate.externalSecret.remoteKey must name the object that holds the certificate" -}}
{{- end -}}
{{- $certName := $cert.secretName | default (printf "%s-tls" (include "aifolio.fullname" .)) -}}
{{- $certUsed := eq (.Values.httpRoute.gateway.tlsSecretName | toString) $certName -}}
{{- range .Values.ingress.tls -}}
{{- if eq (.secretName | toString) $certName -}}{{- $certUsed = true -}}{{- end -}}
{{- end -}}
{{- if not $certUsed -}}
{{- fail (printf "ingress.certificate.externalSecret: nothing uses the Secret %s: name it in ingress.tls[].secretName or httpRoute.gateway.tlsSecretName" $certName) -}}
{{- end -}}
{{- end -}}
{{- $adm := .Values.auth.admin -}}
{{- if $adm.enabled -}}
{{- if not $adm.email -}}
{{- fail "auth.admin.email is required" -}}
{{- end -}}
{{- if and $adm.existingSecret $adm.password -}}
{{- fail "auth.admin: give either existingSecret or password, not both" -}}
{{- end -}}
{{- if not (or $adm.existingSecret $adm.password) -}}
{{- fail "auth.admin: no source for the password: name a Secret with the key \"password\" in auth.admin.existingSecret, or, for development only, set auth.admin.password" -}}
{{- end -}}
{{- if and $adm.password (lt (len $adm.password) 8) -}}
{{- fail "auth.admin.password must be at least 8 characters" -}}
{{- end -}}
{{- end -}}
{{- if and .Values.httpRoute.enabled (not .Values.httpRoute.parentRefs) -}}
{{- fail "httpRoute.enabled: httpRoute.parentRefs must name the Gateway(s) that own the hostnames" -}}
{{- end -}}
{{- end -}}

{{/* The migration init container. . is a dict with root, image and mounts
       (a YAML list of volume mounts, or empty). Migrations are idempotent and
       serialized by an advisory lock, so several replicas may run them at
       once; a Job would make Argo CD wait for a finished object on every
       sync. */}}
{{- define "aifolio.migrate" -}}
- name: migrate
  image: {{ .image }}
  imagePullPolicy: {{ .root.Values.image.pullPolicy }}
  args: ["migrate"]
  {{- include "aifolio.envFrom" .root | nindent 2 }}
  {{- include "aifolio.env" .root | nindent 2 }}
  securityContext:
    {{- toYaml .root.Values.securityContext | nindent 4 }}
  resources:
    requests: { cpu: 10m, memory: 32Mi }
    limits: { cpu: 500m, memory: 128Mi }
  {{- with .mounts }}
  volumeMounts:
    {{- . | nindent 4 }}
  {{- end }}
{{- end -}}
