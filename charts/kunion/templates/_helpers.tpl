{{/* ---------- names and labels ---------- */}}

{{- define "kunion.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* Full name. With the release name "kunion" it is just "kunion". */}}
{{- define "kunion.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "kunion.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "kunion.labels" -}}
helm.sh/chart: {{ include "kunion.chart" . }}
app.kubernetes.io/name: {{ include "kunion.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ include "kunion.imageTag" (dict "image" .Values.image "root" .) | trunc 63 | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: kunion
{{- with .Values.commonLabels }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{- define "kunion.selectorLabels" -}}
app.kubernetes.io/name: {{ include "kunion.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: server
{{- end -}}

{{- define "kunion.agentSelectorLabels" -}}
app.kubernetes.io/name: {{ include "kunion.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: agent
{{- end -}}

{{- define "kunion.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "kunion.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{- define "kunion.agentServiceAccountName" -}}
{{- if .Values.agent.serviceAccount.create -}}
{{- default (printf "%s-agent" (include "kunion.fullname" .)) .Values.agent.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.agent.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{- define "kunion.agentNamespace" -}}
{{- default .Release.Namespace .Values.agent.namespace -}}
{{- end -}}

{{/* ---------- images ---------- */}}

{{- define "kunion.imageTag" -}}
{{- default .root.Chart.AppVersion .image.tag -}}
{{- end -}}

{{/* repository:tag, or repository@digest when a digest is set. */}}
{{- define "kunion.image" -}}
{{- if .image.digest -}}
{{- printf "%s@%s" .image.repository .image.digest -}}
{{- else -}}
{{- printf "%s:%s" .image.repository (include "kunion.imageTag" .) -}}
{{- end -}}
{{- end -}}

{{/* ---------- derived settings ---------- */}}

{{/* Effective -auth-mode. */}}
{{- define "kunion.authMode" -}}
{{- if .Values.auth.mode -}}
{{- .Values.auth.mode -}}
{{- else if .Values.oauth2Proxy.enabled -}}
proxy
{{- else -}}
token
{{- end -}}
{{- end -}}

{{/* Unix socket between the oauth2-proxy sidecar and kunion, in a shared emptyDir. */}}
{{- define "kunion.webSocketDir" -}}/var/run/kunion{{- end -}}
{{- define "kunion.webSocket" -}}{{ include "kunion.webSocketDir" . }}/web.sock{{- end -}}

{{/* Container port behind the web Service. */}}
{{- define "kunion.webPort" -}}
{{- if .Values.oauth2Proxy.enabled -}}4180{{- else -}}8080{{- end -}}
{{- end -}}

{{- define "kunion.clusterName" -}}
{{- default .Values.eks.clusterName .Values.clusterName -}}
{{- end -}}

{{- define "kunion.awsRegion" -}}
{{- if and .Values.prometheus.amp.enabled .Values.prometheus.amp.region -}}
{{- .Values.prometheus.amp.region -}}
{{- else -}}
{{- .Values.eks.region -}}
{{- end -}}
{{- end -}}

{{/* Comma list of enabled audit sources, empty when none. */}}
{{- define "kunion.auditSources" -}}
{{- $s := list -}}
{{- if .Values.audit.sources.webhook.enabled }}{{ $s = append $s "webhook" }}{{ end -}}
{{- if .Values.audit.sources.cloudwatch.enabled }}{{ $s = append $s "cloudwatch" }}{{ end -}}
{{- if .Values.audit.sources.file.path }}{{ $s = append $s "file" }}{{ end -}}
{{- join "," $s -}}
{{- end -}}

{{/* Effective incidents.cloudtrail.mode: off, lookup or logs. An unquoted off reads as false in YAML. */}}
{{- define "kunion.cloudtrailMode" -}}
{{- $m := .Values.incidents.cloudtrail.mode -}}
{{- if or (kindIs "invalid" $m) (eq (toString $m) "false") (eq (toString $m) "") -}}
off
{{- else -}}
{{- $m -}}
{{- end -}}
{{- end -}}

{{/* Effective incidents.logs.mode: auto (also when empty), kubernetes, cloudwatch or off (also an unquoted off, false). */}}
{{- define "kunion.logsMode" -}}
{{- $m := .Values.incidents.logs.mode -}}
{{- if and (kindIs "bool" $m) (not $m) -}}
off
{{- else -}}
{{- default "auto" $m -}}
{{- end -}}
{{- end -}}

{{/* "true" when the server reads container logs through pods/log: incidents with logs.mode auto or kubernetes. */}}
{{- define "kunion.podLogsWanted" -}}
{{- if and .Values.incidents.enabled (has (include "kunion.logsMode" .) (list "auto" "kubernetes")) -}}true{{- end -}}
{{- end -}}

{{/* Token Secret names: the user's existingSecret, or the one the chart generates. */}}
{{- define "kunion.apiTokenSecret" -}}
{{- default (printf "%s-api" (include "kunion.fullname" .)) .Values.tokens.api.existingSecret -}}
{{- end -}}
{{- define "kunion.agentTokenSecret" -}}
{{- default (printf "%s-agent" (include "kunion.fullname" .)) .Values.tokens.agent.existingSecret -}}
{{- end -}}
{{- define "kunion.auditTokenSecret" -}}
{{- default (printf "%s-audit" (include "kunion.fullname" .)) .Values.tokens.audit.existingSecret -}}
{{- end -}}

{{/* The server accepts agent reports when the chart runs agents or an agent token is supplied. */}}
{{- define "kunion.agentTokenWanted" -}}
{{- if or .Values.agent.enabled .Values.tokens.agent.existingSecret -}}true{{- end -}}
{{- end -}}

{{- define "kunion.ingestScheme" -}}
{{- if .Values.tls.enabled -}}https{{- else -}}http{{- end -}}
{{- end -}}

{{/* Ingest URL agents and webhook senders use. */}}
{{- define "kunion.ingestURL" -}}
{{- printf "%s://%s-ingest.%s.svc:8081" (include "kunion.ingestScheme" .) (include "kunion.fullname" .) .Release.Namespace -}}
{{- end -}}

{{/* CA file source for the agent: explicit secret or config map, else the server's TLS secret when it is reachable. */}}
{{- define "kunion.agentCASource" -}}
{{- if .Values.agent.tls.caSecret -}}
secret
{{- else if .Values.agent.tls.caConfigMap -}}
configMap
{{- else if and .Values.tls.enabled (eq (include "kunion.agentNamespace" .) .Release.Namespace) -}}
serverSecret
{{- end -}}
{{- end -}}

{{/*
Scalar for a flag value. Helm reads YAML numbers as float64, which print as
1.048576e+06; whole numbers are printed as integers instead.
*/}}
{{- define "kunion.scalar" -}}
{{- if kindIs "float64" . -}}
{{- if eq . (float64 (int64 .)) -}}{{ int64 . }}{{- else -}}{{ . }}{{- end -}}
{{- else -}}
{{- . -}}
{{- end -}}
{{- end -}}

{{/* "k=v,k=v" from a map, keys sorted. */}}
{{- define "kunion.kvList" -}}
{{- $out := list -}}
{{- range $k, $v := . -}}
{{- $out = append $out (printf "%s=%s" $k (include "kunion.scalar" $v)) -}}
{{- end -}}
{{- join "," $out -}}
{{- end -}}

{{/* ---------- guardrails ---------- */}}

{{- define "kunion.validate" -}}
{{- $v := .Values -}}
{{- $mode := include "kunion.authMode" . -}}
{{- $sources := include "kunion.auditSources" . -}}
{{- if and (gt (int $v.replicas) 1) $v.alerts.enabled (ne $v.audit.store "postgres") -}}
{{- fail (printf "kunion: replicas=%d with alerts.enabled needs audit.store=postgres: the replica holding a Postgres advisory lock evaluates and notifies, and with the memory store every replica would notify on its own. Set audit.store=postgres with audit.postgres.existingSecret, or replicas=1." (int $v.replicas)) -}}
{{- end -}}
{{- $am := $v.alerts.alertmanager -}}
{{- if $v.alerts.enabled -}}
{{- if and $am.basicAuth.username (not $am.existingSecret) -}}
{{- fail "kunion: alerts.alertmanager.basicAuth.username needs alerts.alertmanager.existingSecret, a Secret holding the password (passwordKey)." -}}
{{- end -}}
{{- $amp := false -}}
{{- range $am.urls }}{{ if regexMatch "^https://aps-workspaces\\." . }}{{ $amp = true }}{{ end }}{{ end -}}
{{- if and (or $am.sigv4 $amp) $am.existingSecret -}}
{{- fail "kunion: the Amazon Managed Prometheus alert manager (SigV4) authenticates with the pod's IAM role: drop alerts.alertmanager.existingSecret." -}}
{{- end -}}
{{- if and $am.ca.configMap $am.ca.secret -}}
{{- fail "kunion: set alerts.alertmanager.ca.configMap or alerts.alertmanager.ca.secret, not both." -}}
{{- end -}}
{{- if and (eq $v.alerts.agents "on") (not $v.agent.enabled) -}}
{{- fail "kunion: alerts.agents=on watches the chart's agent DaemonSet: it needs agent.enabled." -}}
{{- end -}}
{{- end -}}
{{- $inc := $v.incidents -}}
{{- $ctMode := include "kunion.cloudtrailMode" . -}}
{{- if and $v.finops.enabled (ne $v.audit.store "postgres") -}}
{{- fail "kunion: finops.enabled keeps the account's cost history in Postgres: set audit.store=postgres with audit.postgres.existingSecret." -}}
{{- end -}}
{{- if $inc.enabled -}}
{{- if and (kindIs "bool" $v.server.cache) (not $v.server.cache) -}}
{{- fail "kunion: incidents.enabled follows the informer cache's views of the cluster: it needs server.cache (true, or null for the default)." -}}
{{- end -}}
{{- if and (gt (int $v.replicas) 1) (ne $v.audit.store "postgres") -}}
{{- fail (printf "kunion: replicas=%d with incidents.enabled needs audit.store=postgres: the replica holding a Postgres advisory lock runs the incidents engine and the others read the store, and with the memory store every replica would keep incidents of its own. Set audit.store=postgres with audit.postgres.existingSecret, or replicas=1." (int $v.replicas)) -}}
{{- end -}}
{{- if and (eq (include "kunion.logsMode" .) "cloudwatch") (not $inc.logs.group) (not (include "kunion.clusterName" .)) -}}
{{- fail "kunion: incidents.logs.mode=cloudwatch needs incidents.logs.group, or clusterName (or eks.clusterName) for Container Insights' /aws/containerinsights/<name>/application." -}}
{{- end -}}
{{- if and (eq $ctMode "logs") (not $inc.cloudtrail.logGroup) -}}
{{- fail "kunion: incidents.cloudtrail.mode=logs needs incidents.cloudtrail.logGroup, the CloudWatch Logs group the trail delivers to." -}}
{{- end -}}
{{- else if ne $ctMode "off" -}}
{{- fail (printf "kunion: incidents.cloudtrail.mode=%s attaches AWS changes to incidents: it needs incidents.enabled." $ctMode) -}}
{{- end -}}
{{- $ivr := $inc.investigator -}}
{{- if $ivr.enabled -}}
{{- if not $ivr.acknowledgeDataEgress -}}
{{- fail (printf "kunion: incidents.investigator sends a redacted digest of each investigated incident, and the logs, events, audit and CloudTrail records the starting user may see, to %s. Set incidents.investigator.acknowledgeDataEgress=true to accept that." $ivr.provider) -}}
{{- end -}}
{{- if not $inc.enabled -}}
{{- fail "kunion: incidents.investigator investigates incidents: it needs incidents.enabled." -}}
{{- end -}}
{{- if and (eq $ivr.provider "anthropic") (not $ivr.existingSecret) -}}
{{- fail "kunion: incidents.investigator.provider=anthropic needs incidents.investigator.existingSecret, a Secret holding the Anthropic API key under incidents.investigator.apiKeyKey (the server reads it as ANTHROPIC_API_KEY)." -}}
{{- end -}}
{{- end -}}
{{- if and (gt (int $v.replicas) 1) (eq $v.audit.store "memory") $sources -}}
{{- fail (printf "kunion: replicas=%d with audit.store=memory and audit sources enabled (%s): each replica would keep a different, partial audit history. Set audit.store=postgres with audit.postgres.existingSecret, or replicas=1." (int $v.replicas) $sources) -}}
{{- end -}}
{{- if and (eq $mode "proxy") (not $v.oauth2Proxy.enabled) (empty $v.auth.trustedProxyCIDRs) -}}
{{- fail "kunion: auth.mode=proxy without oauth2Proxy.enabled needs auth.trustedProxyCIDRs, the addresses of the SSO proxy allowed to send identity headers. Otherwise enable the oauth2Proxy sidecar." -}}
{{- end -}}
{{- if and (eq $mode "proxy") (not $v.oauth2Proxy.enabled) (not $v.auth.allowAnyProxy) -}}
{{- range $v.auth.trustedProxyCIDRs -}}
{{- if hasSuffix "/0" (trim .) -}}
{{- fail (printf "kunion: auth.trustedProxyCIDRs contains %s, which lets anyone who reaches the web port claim any identity. Name the SSO proxy's addresses, or set auth.allowAnyProxy=true if a network policy admits only the proxy." .) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- if and $v.audit.sources.cloudwatch.enabled (not $v.eks.clusterName) (not $v.audit.sources.cloudwatch.logGroup) -}}
{{- fail "kunion: audit.sources.cloudwatch.enabled needs eks.clusterName (log group /aws/eks/<name>/cluster) or an explicit audit.sources.cloudwatch.logGroup." -}}
{{- end -}}
{{- if eq $mode "none" -}}
{{- fail "kunion: auth.mode=none is only allowed on loopback, and the chart exposes the web port. Use token, or proxy with oauth2Proxy.enabled." -}}
{{- end -}}
{{- if and $v.oauth2Proxy.enabled (ne $mode "proxy") -}}
{{- fail (printf "kunion: oauth2Proxy.enabled needs auth.mode=proxy (or empty), not %q." $mode) -}}
{{- end -}}
{{- if $v.oauth2Proxy.enabled -}}
{{- if not $v.oauth2Proxy.existingSecret -}}
{{- fail "kunion: oauth2Proxy.enabled needs oauth2Proxy.existingSecret, a Secret with the OAuth client secret and a cookie secret." -}}
{{- end -}}
{{- if not $v.oauth2Proxy.clientID -}}
{{- fail "kunion: oauth2Proxy.enabled needs oauth2Proxy.clientID." -}}
{{- end -}}
{{- if and (has $v.oauth2Proxy.provider (list "oidc" "entra-id")) (not $v.oauth2Proxy.issuerURL) -}}
{{- fail (printf "kunion: oauth2Proxy.provider=%s needs oauth2Proxy.issuerURL." $v.oauth2Proxy.provider) -}}
{{- end -}}
{{- if and (eq $v.oauth2Proxy.sessionStore.type "redis") (not $v.oauth2Proxy.sessionStore.redis.connectionURL) (empty $v.oauth2Proxy.sessionStore.redis.clusterConnectionURLs) -}}
{{- fail "kunion: oauth2Proxy.sessionStore.type=redis needs sessionStore.redis.connectionURL (or clusterConnectionURLs with useCluster)." -}}
{{- end -}}
{{- end -}}
{{- if and (eq $v.audit.store "postgres") (not $v.audit.postgres.existingSecret) -}}
{{- fail "kunion: audit.store=postgres needs audit.postgres.existingSecret, a Secret holding the DSN." -}}
{{- end -}}
{{- if and $v.prometheus.amp.enabled (not $v.prometheus.amp.workspaceURL) -}}
{{- fail "kunion: prometheus.amp.enabled needs prometheus.amp.workspaceURL." -}}
{{- end -}}
{{- if and $v.prometheus.amp.enabled $v.prometheus.url -}}
{{- fail "kunion: set either prometheus.url or prometheus.amp, not both." -}}
{{- end -}}
{{- if and $v.tls.enabled (not $v.tls.existingSecret) -}}
{{- fail "kunion: tls.enabled needs tls.existingSecret, a kubernetes.io/tls Secret." -}}
{{- end -}}
{{- end -}}

{{/* ---------- server flags ---------- */}}

{{- define "kunion.serverArgs" -}}
{{- $v := .Values -}}
{{- $mode := include "kunion.authMode" . -}}
{{- $a := list -}}
{{- /* listeners */ -}}
{{- if $v.oauth2Proxy.enabled -}}
{{- /* Only the sidecar, which shares the socket's volume, reaches the web listener: no TCP web port at all. */ -}}
{{- $a = append $a (printf "-addr=unix://%s" (include "kunion.webSocket" .)) -}}
{{- else -}}
{{- $a = append $a "-addr=:8080" -}}
{{- end -}}
{{- with $v.server.allowedHosts }}{{ $a = append $a (printf "-allowed-hosts=%s" (join "," .)) }}{{ end -}}
{{- with $v.server.allowedOrigins }}{{ $a = append $a (printf "-allowed-origins=%s" (join "," .)) }}{{ end -}}
{{- $a = append $a "-ingest-addr=:8081" -}}
{{- $a = append $a "-ops-addr=:9090" -}}
{{- if $v.server.pprof }}{{ $a = append $a "-pprof=true" }}{{ end -}}
{{- if $v.tls.enabled -}}
{{- $a = append $a "-tls-cert=/etc/kunion/tls/tls.crt" -}}
{{- $a = append $a "-tls-key=/etc/kunion/tls/tls.key" -}}
{{- end -}}
{{- with include "kunion.clusterName" . }}{{ $a = append $a (printf "-cluster-name=%s" .) }}{{ end -}}
{{- /* auth */ -}}
{{- $a = append $a (printf "-auth-mode=%s" $mode) -}}
{{- if eq $mode "proxy" -}}
{{- $a = append $a (printf "-auth-user-header=%s" $v.auth.userHeader) -}}
{{- $a = append $a (printf "-auth-groups-header=%s" $v.auth.groupsHeader) -}}
{{- if not $v.oauth2Proxy.enabled -}}
{{- /* With the sidecar the socket is the only trusted path; CIDRs apply to an SSO proxy elsewhere. */ -}}
{{- $a = append $a (printf "-auth-trusted-proxy-cidrs=%s" (join "," $v.auth.trustedProxyCIDRs)) -}}
{{- if $v.auth.allowAnyProxy }}{{ $a = append $a "-auth-allow-any-proxy=true" }}{{ end -}}
{{- end -}}
{{- with $v.auth.usernamePrefix }}{{ $a = append $a (printf "-auth-username-prefix=%s" .) }}{{ end -}}
{{- with $v.auth.groupsPrefix }}{{ $a = append $a (printf "-auth-groups-prefix=%s" .) }}{{ end -}}
{{- if $v.auth.groupMap }}{{ $a = append $a "-auth-group-map-file=/etc/kunion/auth/group-map.json" }}{{ end -}}
{{- if not (kindIs "invalid" $v.auth.authzQPS) }}{{ $a = append $a (printf "-authz-qps=%s" (include "kunion.scalar" $v.auth.authzQPS)) }}{{ end -}}
{{- with $v.auth.authzCacheTTL }}{{ $a = append $a (printf "-authz-cache-ttl=%s" .) }}{{ end -}}
{{- with $v.auth.authzDenyTTL }}{{ $a = append $a (printf "-authz-deny-ttl=%s" .) }}{{ end -}}
{{- $a = append $a (printf "-authz-share-by-groups=%t" $v.auth.shareByGroups) -}}
{{- end -}}
{{- /* server tuning */ -}}
{{- $s := $v.server -}}
{{- if not (kindIs "invalid" $s.cache) }}{{ $a = append $a (printf "-cache=%t" $s.cache) }}{{ end -}}
{{- range $flag, $val := dict "kube-qps" $s.kubeQPS "kube-burst" $s.kubeBurst "snapshot-min-interval" $s.snapshotMinInterval "snapshot-max-delay" $s.snapshotMaxDelay "rate-limit" $s.rateLimit "rate-burst" $s.rateBurst "max-inflight" $s.maxInflight "max-inflight-per-identity" $s.maxInflightPerIdentity -}}
{{- if not (kindIs "invalid" $val) }}{{ $a = append $a (printf "-%s=%s" $flag (include "kunion.scalar" $val)) }}{{ end -}}
{{- end -}}
{{- with $s.systemPrincipalPrefixes }}{{ $a = append $a (printf "-system-principal-prefixes=%s" (join "," .)) }}{{ end -}}
{{- with $s.builtinRBACPrefixes }}{{ $a = append $a (printf "-builtin-rbac-prefixes=%s" (join "," .)) }}{{ end -}}
{{- with $s.nodeLabelKeysAdd }}{{ $a = append $a (printf "-node-label-keys-add=%s" (join "," .)) }}{{ end -}}
{{- /* policy: system namespaces, thresholds, pricing */ -}}
{{- with $v.systemNamespaces.replace }}{{ $a = append $a (printf "-system-namespaces=%s" (join "," .)) }}{{ end -}}
{{- $addNS := $v.systemNamespaces.add | default (list) -}}
{{- $agentNS := include "kunion.agentNamespace" . -}}
{{- if and $v.agent.enabled (ne $agentNS .Release.Namespace) (not (has $agentNS $addNS)) -}}
{{- $addNS = append $addNS $agentNS -}}
{{- end -}}
{{- with $addNS }}{{ $a = append $a (printf "-system-namespaces-add=%s" (join "," .)) }}{{ end -}}
{{- /* The server judges agent reports by the interval its agents use (stale process data, missing agents). */ -}}
{{- if and $v.agent.enabled $v.agent.interval }}{{ $a = append $a (printf "-agent-interval=%s" $v.agent.interval) }}{{ end -}}
{{- $t := $v.thresholds -}}
{{- $tflags := dict "restartWarn" "restart-warn" "restartCrit" "restart-crit" "oomRecent" "oom-recent" "pendingGrace" "pending-grace" "notReadyGrace" "not-ready-grace" "terminatingGrace" "terminating-grace" "recentPod" "recent-pod" "activityWindow" "activity-window" "pvcMinAge" "pvc-min-age" "leakCritHours" "leak-crit-hours" "leakMinSlope" "leak-min-slope" "leakMinR2" "leak-min-r2" "leakDropRatio" "leak-drop-ratio" "leakMinPoints" "leak-min-points" "certCritCap" "cert-crit-cap" "certWarnCap" "cert-warn-cap" -}}
{{- range $key, $flag := $tflags -}}
{{- $val := index $t $key -}}
{{- if not (kindIs "invalid" $val) }}{{ $a = append $a (printf "-%s=%s" $flag (include "kunion.scalar" $val)) }}{{ end -}}
{{- end -}}
{{- if not (kindIs "invalid" $v.pricing.defaultPrice) }}{{ $a = append $a (printf "-pvc-default-price=%s" (include "kunion.scalar" $v.pricing.defaultPrice)) }}{{ end -}}
{{- with $v.pricing.ebsPrices }}{{ $a = append $a (printf "-ebs-prices=%s" (include "kunion.kvList" .)) }}{{ end -}}
{{- with $v.pricing.classPrices }}{{ $a = append $a (printf "-pvc-class-prices=%s" (include "kunion.kvList" .)) }}{{ end -}}
{{- /* owners and production namespaces */ -}}
{{- with $v.alerts.ownerAnnotation }}{{ $a = append $a (printf "-owner-annotation=%s" .) }}{{ end -}}
{{- with $v.alerts.production.labelKey }}{{ $a = append $a (printf "-production-label=%s=%s" . (toString $v.alerts.production.labelValue)) }}{{ end -}}
{{- /* alerts */ -}}
{{- $al := $v.alerts -}}
{{- if $al.enabled -}}
{{- $a = append $a "-alerts=true" -}}
{{- with $al.alertmanager.urls }}{{ $a = append $a (printf "-alertmanager-url=%s" (join "," .)) }}{{ end -}}
{{- if $al.alertmanager.sigv4 }}{{ $a = append $a "-alertmanager-sigv4=true" }}{{ end -}}
{{- with $al.alertmanager.basicAuth.username }}{{ $a = append $a (printf "-alertmanager-basic-auth-user=%s" .) }}{{ end -}}
{{- if or $al.alertmanager.ca.configMap $al.alertmanager.ca.secret }}{{ $a = append $a (printf "-alertmanager-ca-file=/etc/kunion/alertmanager-ca/%s" $al.alertmanager.ca.key) }}{{ end -}}
{{- range $flag, $val := dict "alerts-interval" $al.interval "alerts-resend" $al.resend "alerts-resolve-grace" $al.resolveGrace "alerts-default-owner" $al.defaultOwner "alerts-runbook-url" $al.runbookBaseURL "alerts-owner-window" $al.ownerWindow "alerts-max-silence" $al.maxSilence -}}
{{- with $val }}{{ $a = append $a (printf "-%s=%s" $flag .) }}{{ end -}}
{{- end -}}
{{- if not (kindIs "invalid" $al.maxNew) }}{{ $a = append $a (printf "-alerts-max-new=%s" (include "kunion.scalar" $al.maxNew)) }}{{ end -}}
{{- if not (kindIs "invalid" $al.ownerMaxNew) }}{{ $a = append $a (printf "-alerts-owner-max-new=%s" (include "kunion.scalar" $al.ownerMaxNew)) }}{{ end -}}
{{- if not (kindIs "invalid" $al.leakCritHours) }}{{ $a = append $a (printf "-alerts-leak-crit-hours=%s" (include "kunion.scalar" $al.leakCritHours)) }}{{ end -}}
{{- with $al.disableChecks }}{{ $a = append $a (printf "-alerts-disable-checks=%s" (join "," .)) }}{{ end -}}
{{- /* audit checks: null keeps the server default, [] is a value too */ -}}
{{- $aa := $al.audit -}}
{{- if not (kindIs "invalid" $aa.checks) }}{{ $a = append $a (printf "-alerts-audit=%s" (default "none" (join "," $aa.checks))) }}{{ end -}}
{{- if not (kindIs "invalid" $aa.productionOnly) }}{{ $a = append $a (printf "-alerts-audit-production-only=%s" (join "," $aa.productionOnly)) }}{{ end -}}
{{- range $flag, $val := dict "alerts-audit-hold" $aa.hold "alerts-audit-denied-burst" $aa.deniedBurst "alerts-audit-denied-window" $aa.deniedWindow -}}
{{- if not (kindIs "invalid" $val) }}{{ $a = append $a (printf "-%s=%s" $flag (include "kunion.scalar" $val)) }}{{ end -}}
{{- end -}}
{{- /* standing-state digests */ -}}
{{- $dg := $al.digests -}}
{{- with $dg.at -}}
{{- $a = append $a (printf "-alerts-digest-at=%s" .) -}}
{{- with $dg.tz }}{{ $a = append $a (printf "-alerts-digest-tz=%s" .) }}{{ end -}}
{{- if not (kindIs "invalid" $dg.kinds) }}{{ $a = append $a (printf "-alerts-digest-kinds=%s" (join "," $dg.kinds)) }}{{ end -}}
{{- if not (kindIs "invalid" $dg.certDays) }}{{ $a = append $a (printf "-alerts-cert-digest-days=%s" (include "kunion.scalar" $dg.certDays)) }}{{ end -}}
{{- end -}}
{{- /* agent-missing: the chart's own agent DaemonSet; every replica hears every agent with one replica or fan-out */ -}}
{{- if $v.agent.enabled -}}
{{- $a = append $a (printf "-agent-daemonset=%s/%s-agent" (include "kunion.agentNamespace" .) (include "kunion.fullname" .)) -}}
{{- if or (eq (int $v.replicas) 1) $v.agent.fanout }}{{ $a = append $a "-agent-fanout=true" }}{{ end -}}
{{- end -}}
{{- if ne $al.agents "auto" }}{{ $a = append $a (printf "-alerts-agents=%s" $al.agents) }}{{ end -}}
{{- else if $v.incidents.enabled -}}
{{- /* Incidents in a namespace without an owner annotation belong to the alerts' default owner. */ -}}
{{- with $al.defaultOwner }}{{ $a = append $a (printf "-alerts-default-owner=%s" .) }}{{ end -}}
{{- end -}}
{{- /* Alert and incident links, and the origin browsers may send write requests from. */ -}}
{{- with $v.externalURL }}{{ $a = append $a (printf "-external-url=%s" .) }}{{ end -}}
{{- /* prometheus */ -}}
{{- $p := $v.prometheus -}}
{{- $region := include "kunion.awsRegion" . -}}
{{- if $p.amp.enabled -}}
{{- $a = append $a (printf "-prometheus-url=%s" $p.amp.workspaceURL) -}}
{{- $a = append $a "-prometheus-sigv4=true" -}}
{{- else if $p.url -}}
{{- $a = append $a (printf "-prometheus-url=%s" $p.url) -}}
{{- else -}}
{{- $a = append $a (printf "-prometheus-autodiscover=%t" $p.autodiscover) -}}
{{- with $p.service }}{{ $a = append $a (printf "-prometheus-service=%s" .) }}{{ end -}}
{{- end -}}
{{- with $p.selector }}{{ $a = append $a (printf "-prometheus-selector=%s" .) }}{{ end -}}
{{- if $p.ksmLimits }}{{ $a = append $a "-prometheus-ksm-limits=true" }}{{ end -}}
{{- with $p.leakScan.interval }}{{ $a = append $a (printf "-leak-scan-interval=%s" .) }}{{ end -}}
{{- with $p.leakScan.window }}{{ $a = append $a (printf "-leak-scan-window=%s" .) }}{{ end -}}
{{- with $region }}{{ $a = append $a (printf "-aws-region=%s" .) }}{{ end -}}
{{- /* audit */ -}}
{{- $au := $v.audit -}}
{{- $a = append $a (printf "-audit-store=%s" $au.store) -}}
{{- if eq $au.store "postgres" -}}
{{- with $au.postgres.schema }}{{ $a = append $a (printf "-pg-schema=%s" .) }}{{ end -}}
{{- if not (kindIs "invalid" $au.postgres.maxConns) }}{{ $a = append $a (printf "-pg-max-conns=%s" (include "kunion.scalar" $au.postgres.maxConns)) }}{{ end -}}
{{- with $au.postgres.queryTimeout }}{{ $a = append $a (printf "-pg-query-timeout=%s" .) }}{{ end -}}
{{- with $au.retention }}{{ $a = append $a (printf "-audit-retention=%s" .) }}{{ end -}}
{{- else if not (kindIs "invalid" $au.maxEvents) -}}
{{- $a = append $a (printf "-audit-max-events=%s" (include "kunion.scalar" $au.maxEvents)) -}}
{{- end -}}
{{- if $au.redactExecArgs }}{{ $a = append $a "-audit-redact-exec-args=true" }}{{ end -}}
{{- with $au.sources.file.path -}}
{{- $a = append $a (printf "-audit-log-file=%s" .) -}}
{{- if $au.sources.file.fromStart }}{{ $a = append $a "-audit-from-start=true" }}{{ end -}}
{{- end -}}
{{- $cw := $au.sources.cloudwatch -}}
{{- if $cw.enabled -}}
{{- $a = append $a "-cloudwatch=true" -}}
{{- $a = append $a (printf "-cloudwatch-log-group=%s" (default (printf "/aws/eks/%s/cluster" $v.eks.clusterName) $cw.logGroup)) -}}
{{- with $cw.streamPrefix }}{{ $a = append $a (printf "-cloudwatch-stream-prefix=%s" .) }}{{ end -}}
{{- with $cw.start }}{{ $a = append $a (printf "-cloudwatch-start=%s" .) }}{{ end -}}
{{- with $cw.endpoint }}{{ $a = append $a (printf "-cloudwatch-endpoint=%s" .) }}{{ end -}}
{{- end -}}
{{- if $v.eks.awsAuth.read }}{{ $a = append $a "-aws-auth=true" }}{{ end -}}
{{- /* incidents: null leaves a flag off, so the server's default applies */ -}}
{{- $inc := $v.incidents -}}
{{- if $inc.enabled -}}
{{- $a = append $a "-incidents=true" -}}
{{- range $flag, $val := dict "incident-interval" $inc.interval "incident-max-range" $inc.maxRange "incident-retention" $inc.retention "incident-events-retention" $inc.eventsRetention "incident-quiet" $inc.quiet "incident-lookbehind" $inc.lookbehind "incident-log-lead" $inc.logLead "incident-log-lag" $inc.logLag -}}
{{- if not (kindIs "invalid" $val) }}{{ $a = append $a (printf "-%s=%s" $flag (include "kunion.scalar" $val)) }}{{ end -}}
{{- end -}}
{{- with $inc.namespaces }}{{ $a = append $a (printf "-incident-namespaces=%s" (join "," .)) }}{{ end -}}
{{- if $inc.includeSystem }}{{ $a = append $a "-incident-include-system=true" }}{{ end -}}
{{- with $inc.appLabel }}{{ $a = append $a (printf "-incident-app-label=%s" .) }}{{ end -}}
{{- with $inc.appLabels }}{{ $a = append $a (printf "-incident-app-labels=%s" (join "," .)) }}{{ end -}}
{{- $th := $inc.thresholds -}}
{{- $thflags := dict "requestRatio" "incident-request-ratio" "requestCritRatio" "incident-request-crit-ratio" "requestMinRPS" "incident-request-min-rps" "errorRatio" "incident-error-ratio" "errorCritRatio" "incident-error-crit-ratio" "memoryLimitPct" "incident-memory-limit-pct" "memoryCritPct" "incident-memory-crit-pct" "memoryJumpRatio" "incident-memory-jump-ratio" "memoryJumpMin" "incident-memory-jump-min" "spikeRecent" "incident-spike-recent" "spikeBaseline" "incident-spike-baseline" "eventMinCount" "incident-event-min-count" -}}
{{- range $key, $flag := $thflags -}}
{{- $val := index $th $key -}}
{{- if not (kindIs "invalid" $val) }}{{ $a = append $a (printf "-%s=%s" $flag (include "kunion.scalar" $val)) }}{{ end -}}
{{- end -}}
{{- /* [] is a value too: no built-in request profiles, Warnings only */ -}}
{{- if not (kindIs "invalid" $inc.requestSources) }}{{ $a = append $a (printf "-incident-request-sources=%s" (join "," $inc.requestSources)) }}{{ end -}}
{{- if $inc.requestProfiles }}{{ $a = append $a "-incident-request-profiles-file=/etc/kunion/incidents/request-profiles.json" }}{{ end -}}
{{- if $inc.alb }}{{ $a = append $a "-incident-alb=true" }}{{ end -}}
{{- if not (kindIs "invalid" $inc.eventNormalReasons) }}{{ $a = append $a (printf "-incident-event-normal-reasons=%s" (join "," $inc.eventNormalReasons)) }}{{ end -}}
{{- $lg := $inc.logs -}}
{{- $lgMode := include "kunion.logsMode" . -}}
{{- if or (ne $lgMode "auto") $lg.mode }}{{ $a = append $a (printf "-incident-logs=%s" $lgMode) }}{{ end -}}
{{- with $lg.group }}{{ $a = append $a (printf "-incident-logs-group=%s" .) }}{{ end -}}
{{- with $lg.streamPrefix }}{{ $a = append $a (printf "-incident-logs-stream-prefix=%s" .) }}{{ end -}}
{{- if not (kindIs "invalid" $lg.maxLines) }}{{ $a = append $a (printf "-incident-logs-max-lines=%s" (include "kunion.scalar" $lg.maxLines)) }}{{ end -}}
{{- if not (kindIs "invalid" $lg.maxBytes) }}{{ $a = append $a (printf "-incident-logs-max-bytes=%s" (include "kunion.scalar" $lg.maxBytes)) }}{{ end -}}
{{- range $inc.redactPatterns }}{{ $a = append $a (printf "-incident-redact-patterns=%s" .) }}{{ end -}}
{{- $ct := $inc.cloudtrail -}}
{{- $ctMode := include "kunion.cloudtrailMode" . -}}
{{- if ne $ctMode "off" -}}
{{- $a = append $a (printf "-cloudtrail=%s" $ctMode) -}}
{{- if eq $ctMode "logs" }}{{ $a = append $a (printf "-cloudtrail-log-group=%s" $ct.logGroup) }}{{ end -}}
{{- with $ct.region }}{{ $a = append $a (printf "-cloudtrail-region=%s" .) }}{{ end -}}
{{- if not (kindIs "invalid" $ct.qps) }}{{ $a = append $a (printf "-cloudtrail-qps=%s" (include "kunion.scalar" $ct.qps)) }}{{ end -}}
{{- with $ct.start }}{{ $a = append $a (printf "-cloudtrail-start=%s" .) }}{{ end -}}
{{- end -}}
{{- $ivr := $inc.investigator -}}
{{- /* The investigator's values go to the server whether or not it is on:
     they are the Helm values its Settings page starts from (settings: ui). */ -}}
{{- if $ivr.enabled -}}
{{- $a = append $a (printf "-investigator=%s" $ivr.provider) -}}
{{- else if ne $ivr.provider "bedrock" -}}
{{- $a = append $a (printf "-investigator-default-provider=%s" $ivr.provider) -}}
{{- end -}}
{{- if or $ivr.enabled $ivr.acknowledgeDataEgress }}{{ $a = append $a "-investigator-egress-ack=true" }}{{ end -}}
{{- if eq (default "ui" $ivr.settings) "locked" }}{{ $a = append $a "-investigator-settings=locked" }}{{ end -}}
{{- with $ivr.model }}{{ $a = append $a (printf "-investigator-model=%s" .) }}{{ end -}}
{{- with $ivr.effort }}{{ $a = append $a (printf "-investigator-effort=%s" .) }}{{ end -}}
{{- with $ivr.region }}{{ $a = append $a (printf "-investigator-region=%s" .) }}{{ end -}}
{{- if or (eq $ivr.provider "bedrock") (not $ivr.enabled) }}{{ with $ivr.bedrockAPI }}{{ $a = append $a (printf "-investigator-bedrock-api=%s" .) }}{{ end }}{{ end -}}
{{- with $ivr.endpoint }}{{ $a = append $a (printf "-investigator-endpoint=%s" .) }}{{ end -}}
{{- with $ivr.fallback }}{{ $a = append $a (printf "-investigator-fallback=%s" .) }}{{ end -}}
{{- with $ivr.timeout }}{{ $a = append $a (printf "-investigator-timeout=%s" .) }}{{ end -}}
{{- $lflags := dict "perHour" "investigator-per-hour" "perHourTotal" "investigator-per-hour-total" "concurrency" "investigator-concurrency" "maxTurns" "investigator-max-turns" "maxToolCalls" "investigator-max-tool-calls" "maxTokens" "investigator-max-tokens" -}}
{{- range $key, $flag := $lflags -}}
{{- $val := index $ivr.limits $key -}}
{{- if not (kindIs "invalid" $val) }}{{ $a = append $a (printf "-%s=%s" $flag (include "kunion.scalar" $val)) }}{{ end -}}
{{- end -}}
{{- end -}}
{{- $fo := $v.finops -}}
{{- if $fo.enabled -}}
{{- $a = append $a "-finops=true" -}}
{{- range $flag, $val := dict "finops-refresh" $fo.refresh "finops-ce-max-requests" $fo.maxRequestsPerDay "finops-history-months" $fo.historyMonths -}}
{{- if not (kindIs "invalid" $val) }}{{ $a = append $a (printf "-%s=%s" $flag (include "kunion.scalar" $val)) }}{{ end -}}
{{- end -}}
{{- with $fo.region }}{{ $a = append $a (printf "-finops-region=%s" .) }}{{ end -}}
{{- with $fo.endpoint }}{{ $a = append $a (printf "-finops-endpoint=%s" .) }}{{ end -}}
{{- end -}}
{{- range $v.extraArgs }}{{ $a = append $a . }}{{ end -}}
{{- toYaml $a -}}
{{- end -}}

{{/* ---------- agent flags ---------- */}}

{{- define "kunion.agentArgs" -}}
{{- $g := .Values.agent -}}
{{- $a := list (printf "-server=%s" (include "kunion.ingestURL" .)) -}}
{{- if $g.fanout -}}
{{- $a = append $a (printf "-server-fanout=%s-ingest-headless.%s.svc" (include "kunion.fullname" .) .Release.Namespace) -}}
{{- end -}}
{{- with $g.interval }}{{ $a = append $a (printf "-interval=%s" .) }}{{ end -}}
{{- if not (kindIs "invalid" $g.jitter) }}{{ $a = append $a (printf "-jitter=%s" (include "kunion.scalar" $g.jitter)) }}{{ end -}}
{{- if not (kindIs "invalid" $g.gzip) }}{{ $a = append $a (printf "-gzip=%t" $g.gzip) }}{{ end -}}
{{- if not (kindIs "invalid" $g.maxProcesses) }}{{ $a = append $a (printf "-max-processes=%s" (include "kunion.scalar" $g.maxProcesses)) }}{{ end -}}
{{- if include "kunion.agentCASource" . -}}
{{- $a = append $a (printf "-ca-file=/etc/kunion/ca/%s" $g.tls.caKey) -}}
{{- end -}}
{{- range $g.extraArgs }}{{ $a = append $a . }}{{ end -}}
{{- toYaml $a -}}
{{- end -}}
