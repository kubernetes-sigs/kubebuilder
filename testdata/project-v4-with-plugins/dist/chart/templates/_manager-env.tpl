{{/*
Renders the manager's env entries from .Values.manager.env in dependency order
so Kubernetes can expand $(NAME) references. The Deployment can pass envFrom
to import keys from Secrets and ConfigMaps. The optional resourceNames map
resolves references in both lists to the names used by this release.
Usage: include "project-v4-with-plugins.managerEnv" .
       include "project-v4-with-plugins.managerEnv" (merge (dict "envFrom" $envFrom
         "resourceNames" $resourceNames) .)
*/}}
{{- define "project-v4-with-plugins.managerEnv" -}}
{{- $envByName := .Values.manager.env }}
{{- if and (ne $envByName nil) (not (kindIs "map" $envByName)) }}
{{- fail "manager.env must be a map" }}
{{- end }}

{{- $envEntries := list }}
{{- $pending := dict }}
{{- range $name, $value := $envByName }}
{{- if or (not (regexMatch "^[[:print:]]+$" $name)) (contains "=" $name) }}
{{- fail (printf "invalid manager.env name %s" $name) }}
{{- end }}

{{- if kindIs "map" $value }}
{{- if hasKey $value "valueFrom" }}
{{- fail (printf "manager.env.%s: omit the valueFrom wrapper" $name) }}
{{- end }}
{{- /* Ignore selectors set to null when switching sources. */}}
{{- $valueFrom := dict }}
{{- range $selector, $reference := $value }}
{{- if ne $reference nil }}
{{- if or (not (kindIs "map" $reference)) (empty $reference) }}
{{- fail (printf "manager.env.%s: expected a reference" $name) }}
{{- end }}
{{- $_ := set $valueFrom $selector (deepCopy $reference) }}
{{- end }}
{{- end }}
{{- if ne (len $valueFrom) 1 }}
{{- fail (printf "manager.env.%s: specify one source. Set the previous source to null" $name) }}
{{- end }}
{{- $envEntries = append $envEntries (dict "name" $name "valueFrom" $valueFrom) }}
{{- else if kindIs "slice" $value }}
{{- fail (printf "manager.env.%s: expected a scalar or source" $name) }}
{{- else if ne $value nil }}
{{- if not (kindIs "string" $value) }}
{{- $value = mustToJson $value }}
{{- end }}
{{- /* Match $$ first so $$(NAME) stays literal and $$$(NAME) still references NAME. */}}
{{- $refs := without (regexFindAll "\\$\\$|\\$\\([^)]+\\)" $value -1) "$$" }}
{{- if $refs }}
{{- $_ := set $pending $name $refs }}
{{- else }}
{{- $envEntries = append $envEntries (dict "name" $name "value" $value) }}
{{- end }}
{{- end }}
{{- end }}

{{- /* Template range visits names alphabetically. Pick the first ready entry on each pass. */}}
{{- range until (len $pending) }}
{{- $before := len $pending }}
{{- range $name, $refs := $pending }}
{{- $ready := true }}
{{- range $ref := $refs }}
{{- if hasKey $pending ($ref | trimPrefix "$(" | trimSuffix ")") }}
{{- $ready = false }}
{{- break }}
{{- end }}
{{- end }}
{{- if $ready }}
{{- $envEntries = append $envEntries (dict "name" $name "value" (index $envByName $name)) }}
{{- $_ := unset $pending $name }}
{{- break }}
{{- end }}
{{- end }}
{{- if eq (len $pending) $before }}
{{- break }}
{{- end }}
{{- end }}
{{- /* Cycles and variables blocked by them remain in name order. */}}
{{- range $name, $_ := $pending }}
{{- $envEntries = append $envEntries (dict "name" $name "value" (index $envByName $name)) }}
{{- end }}

{{- $envFrom := .envFrom | default list }}
{{- /* Use the same names in env and envFrom as in the rendered resources. */}}
{{- with $resourceNames := .resourceNames }}
{{- $kindBySelector := dict
  "secretKeyRef" "Secret" "secretRef" "Secret"
  "configMapKeyRef" "ConfigMap" "configMapRef" "ConfigMap" }}
{{- range $entry := concat $envFrom $envEntries }}
{{- range $selector, $reference := ($entry.valueFrom | default $entry) }}
{{- $kind := index $kindBySelector $selector }}
{{- if $kind }}
{{- $resource := printf "%s/%s" $kind $reference.name }}
{{- with $renderedName := index $resourceNames $resource }}
{{- $_ := set $reference "name" $renderedName }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- with $envFrom }}
envFrom: {{- include "project-v4-with-plugins.managerEnvYaml" . | nindent 2 }}
{{- end }}
{{- with $envEntries }}
env: {{- include "project-v4-with-plugins.managerEnvYaml" . | nindent 2 }}
{{- end }}
{{- end }}

{{/*
Writes the environment as YAML. Use JSON escapes to preserve control characters
and the literal text <no value> that Helm removes.
*/}}
{{- define "project-v4-with-plugins.managerEnvYaml" -}}
{{- if regexMatch "[^[:print:]]|<no value>" (toString .) }}
{{- $encoded := mustToPrettyJson . }}
{{- range $character := regexFindAll "[\\x7F-\\x9F\\x{FFFE}\\x{FFFF}]" $encoded -1 | uniq }}
{{- $encoded = replace $character ($character | quote | trimAll "\"") $encoded }}
{{- end }}
{{- $encoded }}
{{- else }}
{{- toYaml . }}
{{- end }}
{{- end }}
