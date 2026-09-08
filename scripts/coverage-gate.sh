#!/bin/sh
# coverage-gate.sh <profile> — task 7.6's "everything has a test", made
# mechanical. Reads the profile `go test -coverpkg=... -coverprofile=...`
# wrote, prints statement coverage per package, and fails when a package
# is under its floor or the total is. The floors sit just under the
# numbers measured when they were set (2026-09-08: total 86.8%); raise
# them as tests land, never lower them — a drop means a change shipped
# without its tests.
#
# Override a floor for one run with COVERAGE_FLOOR_<PKG>=<pct> where PKG
# is the package path with / and - turned into _, e.g.
# COVERAGE_FLOOR_internal_web=85, or the total with COVERAGE_FLOOR_TOTAL.
set -eu
profile="${1:?usage: coverage-gate.sh <profile>}"
module="github.com/Muath-Hamad/sift/"

floors='
cmd/sift 57
internal/analyze 87
internal/auth 95
internal/config 96
internal/files 87
internal/ingest 81
internal/parse 90
internal/parse/android 89
internal/parse/ios 92
internal/store 82
internal/web 83
total 84
'
cmd/sift 55
internal/analyze 82
internal/auth 95
internal/config 90
internal/files 87
internal/ingest 83
internal/parse 92
internal/parse/android 86
internal/parse/ios 95
internal/store 86
internal/web 80
total 82
'

# statement-weighted coverage per package: covered statements over all
# statements, as `go tool cover -func` computes its total. With -coverpkg
# every test package writes its own line for the same block, so a block is
# counted once and is covered if any of its lines saw a hit.
awk -v module="$module" '
  NR == 1 && /^mode:/ { next }
  {
    key = $1; stmts[key] = $2
    if ($3 > 0) hit[key] = 1
  }
  END {
    for (key in stmts) {
      split(key, loc, ":"); file = loc[1]; sub(module, "", file)
      pkg = file; sub(/\/[^\/]*$/, "", pkg)
      n = stmts[key]
      total[pkg] += n; all += n
      if (key in hit) { covered[pkg] += n; allc += n }
    }
    for (p in total) printf "%s %.1f\n", p, 100 * covered[p] / total[p]
    printf "total %.1f\n", (all > 0 ? 100 * allc / all : 0)
  }
' "$profile" | sort > "$profile.pkgs"

status=0
printf '%-28s %8s %8s\n' package coverage floor
echo "$floors" | while read -r pkg floor; do
  [ -z "$pkg" ] && continue
  key=$(printf '%s' "$pkg" | tr '/-' '__' | tr '[:lower:]' '[:upper:]')
  eval "override=\${COVERAGE_FLOOR_${key}:-}"
  [ -n "$override" ] && floor="$override"
  got=$(awk -v p="$pkg" '$1 == p { print $2 }' "$profile.pkgs")
  if [ -z "$got" ]; then
    printf '%-28s %8s %7s%%  MISSING: no statements measured\n' "$pkg" "-" "$floor"
    echo "$pkg" >> "$profile.failed"
    continue
  fi
  mark=""
  if awk -v g="$got" -v f="$floor" 'BEGIN { exit !(g + 0 < f + 0) }'; then
    mark="  UNDER THE FLOOR"
    echo "$pkg" >> "$profile.failed"
  fi
  printf '%-28s %7s%% %7s%%%s\n' "$pkg" "$got" "$floor" "$mark"
done

if [ -f "$profile.failed" ]; then
  failed=$(tr '\n' ' ' < "$profile.failed")
  rm -f "$profile.failed" "$profile.pkgs"
  echo "coverage gate: ${failed}under the floor. A change shipped without its tests; add them, or raise nothing and fix the drop." >&2
  exit 1
fi
rm -f "$profile.pkgs"
echo "coverage gate: every package is at or above its floor."
