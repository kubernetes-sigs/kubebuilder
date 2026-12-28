{{/*
Kubernetes expands references to earlier variables. Order the merged values
without changing the expressions that Kubernetes will expand.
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

{{- $envFrom := list }}
{{- if ne .Values.manager.envFrom nil }}
{{- if not (kindIs "slice" .Values.manager.envFrom) }}
{{- fail "manager.envFrom must be a list" }}
{{- end }}
{{- $envFrom = deepCopy .Values.manager.envFrom }}
{{- end }}
{{- /* A null selector clears the old source when switching between a Secret and a ConfigMap. */}}
{{- range $index, $source := $envFrom }}
{{- if not (kindIs "map" $source) }}
{{- fail (printf "manager.envFrom[%d] must be a map" $index) }}
{{- end }}
{{- $sourceCount := 0 }}
{{- range $selector := list "secretRef" "configMapRef" }}
{{- $reference := index $source $selector }}
{{- if eq $reference nil }}
{{- $_ := unset $source $selector }}
{{- else if or (not (kindIs "map" $reference)) (not (kindIs "string" $reference.name)) (empty $reference.name) }}
{{- fail (printf "manager.envFrom[%d]: %s requires a name" $index $selector) }}
{{- else }}
{{- $sourceCount = add1 $sourceCount }}
{{- end }}
{{- end }}
{{- if ne $sourceCount 1 }}
{{- fail (printf "manager.envFrom[%d]: specify exactly one of secretRef or configMapRef" $index) }}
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
