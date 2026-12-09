#!/usr/bin/env bash
# Shared spec parser, sourced by filter.sh and speclint.sh. Defines functions only, no `set` lines.
# spec_globs <spec-file> <heading>: one glob per line from the "## <heading>" section.

spec_globs() {
  # "- a/**, b.yml (comment) — note" -> one glob per line; tokens must look like paths or be a known extensionless file
  awk -v h="$2" '/^## /{on=index($0, "## " h)==1; next}
    on && /^- /{ l=$0; sub(/^- /,"",l); sub(/ (\(|—|--).*$/,"",l); gsub(/`/,"",l); gsub(/,/," ",l)
      n=split(l, t, /[ \t]+/); for(i=1;i<=n;i++) if (t[i] ~ /[\/.*]/ || t[i] ~ /^(Dockerfile|Containerfile|Makefile|Jenkinsfile|Procfile|LICENSE)$/) print t[i] }' "$1"
}
