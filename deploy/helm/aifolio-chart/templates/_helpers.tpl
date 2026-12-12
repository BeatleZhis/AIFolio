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

{{/* The worker needs Quarto only when it renders in its own process. */}}
{{- define "aifolio.workerImage" -}}
{{- if eq .Values.build.executor "local" -}}{{ include "aifolio.rendererImage" . -}}
{{- else if .Values.worker.image.digest -}}{{ printf "%s@%s" .Values.worker.image.repository .Values.worker.image.digest }}
{{- else -}}{{ printf "%s:%s" .Values.worker.image.repository (default (include "aifolio.tag" .) .Values.worker.image.tag) }}
{{- end -}}
{{- end -}}

{{- define "aifolio.envSecretName" -}}{{ include "aifolio.fullname" . }}-env{{- end -}}
{{- define "aifolio.pullSecretName" -}}{{ include "aifolio.fullname" . }}-pull{{- end -}}
{{- define "aifolio.buildServiceAccount" -}}{{ default (printf "%s-build" (include "aifolio.fullname" .)) .Values.build.serviceAccount }}{{- end -}}

{{/* Every deployment reads the same ConfigMap and Secret. */}}
{{- define "aifolio.envFrom" -}}
envFrom:
  - configMapRef:
      name: {{ include "aifolio.fullname" . }}-config
  - secretRef:
      name: {{ .Values.secrets.existingSecret | default (include "aifolio.envSecretName" .) }}
{{- end -}}

{{/* With the bundled cluster the connection string comes from its own secret. */}}
{{- define "aifolio.postgresEnv" -}}
{{- if .Values.postgres.enabled -}}
env:
  - name: AIFOLIO_META_POSTGRES_DSN
    valueFrom:
      secretKeyRef:
        name: {{ include "aifolio.fullname" . }}-pg-app
        key: uri
{{- end -}}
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

{{/* A key entry is "KEY" or "KEY=LOCAL_NAME"; the Secret key gains the prefix. */}}
{{- define "aifolio.secretKey" -}}
{{- $p := splitList "=" .item -}}AIFOLIO_{{ default (first $p) (last $p) }}
{{- end -}}
{{- define "aifolio.secretProperty" -}}{{ first (splitList "=" .item) }}{{- end -}}

{{/* Refuses configurations that cannot start, naming what is missing. */}}
{{- define "aifolio.validate" -}}
{{- $es := .Values.secrets.externalSecret -}}
{{- if and (not $es.enabled) (not .Values.secrets.existingSecret) -}}
{{- fail "secrets: set secrets.existingSecret or enable secrets.externalSecret; secret values never belong in values.yaml" -}}
{{- end -}}
{{- if and $es.enabled .Values.secrets.existingSecret -}}
{{- fail "secrets: use either secrets.externalSecret or secrets.existingSecret, not both" -}}
{{- end -}}
{{- $need := list "TRANSFER_SECRET" -}}
{{- if .Values.auth.loginProviders -}}{{ $need = append $need "AUTH_SESSION_SECRET" -}}{{- end -}}
{{- if and (eq .Values.storage.metaDriver "postgres") (not .Values.postgres.enabled) -}}{{ $need = append $need "META_POSTGRES_DSN" -}}{{- end -}}
{{- if eq .Values.storage.blobs "s3" -}}
{{- $need = append $need "BLOB_S3_ACCESS_KEY" -}}
{{- $need = append $need "BLOB_S3_SECRET_KEY" -}}
{{- end -}}
{{- if has "oidc" .Values.auth.loginProviders -}}{{ $need = append $need "OIDC_CLIENT_SECRET" -}}{{- end -}}
{{- if and (has "ldap" .Values.auth.loginProviders) .Values.auth.ldap.bindDn -}}{{ $need = append $need "LDAP_BIND_PASSWORD" -}}{{- end -}}
{{- $have := list -}}
{{- range $es.keys -}}{{ $have = append $have (include "aifolio.secretProperty" (dict "item" .)) -}}{{- end -}}
{{- $missing := list -}}
{{- range $need -}}{{ if not (has . $have) -}}{{ $missing = append $missing . -}}{{- end -}}{{- end -}}
{{- if and $es.enabled $missing -}}
{{- fail (printf "secrets.externalSecret.keys lacks %s, which the enabled features require" (join ", " $missing)) -}}
{{- end -}}
{{- if and .Values.httpRoute.enabled (not .Values.httpRoute.parentRefs) -}}
{{- fail "httpRoute.enabled: httpRoute.parentRefs must name the Gateway(s) that own the hostnames" -}}
{{- end -}}
{{- if not (has .Values.build.executor (list "k8sjob" "local")) -}}
{{- fail "build.executor must be k8sjob or local" -}}
{{- end -}}
{{- end -}}
