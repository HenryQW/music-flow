#!/usr/bin/env bash
set -euo pipefail

package=$1
group=$2
groups=$3

if [[ $package == other ]]; then
  for tool in ffmpeg ffprobe fpcalc opencc /usr/bin/prlimit; do
    command -v "$tool" >/dev/null
  done
  files=$(gofmt -l cmd internal)
  if [[ -n $files ]]; then
    printf 'Unformatted Go files:\n%s\n' "$files" >&2
    exit 1
  fi
  bash .github/ci/test-group-test.sh
  go vet ./...
  sharded_packages=$(go list ./internal/flow ./internal/web)
  other_packages=$(go list ./... | grep -Fxv -f <(printf '%s\n' "$sharded_packages"))
  mapfile -t packages <<< "$other_packages"
  go test -vet=off -count=1 -timeout=75m "${packages[@]}"
  exit
fi

if ! [[ $package == flow || $package == web ]] ||
   ! [[ $group =~ ^[1-9][0-9]*$ && $groups =~ ^[1-9][0-9]*$ ]] || (( group > groups )); then
  echo 'Expected flow or web and a group number between 1 and the group count.' >&2
  exit 1
fi

# Go lists complete top-level names. Each matching parent runs all its subtests.
pattern=$(go test -vet=off -list '^(Test|Example|Fuzz)' "./internal/$package" |
  LC_ALL=C sort |
  awk -v group="$group" -v groups="$groups" '
    /^(Test|Example|Fuzz)[^[:space:]]*$/ && (count++ % groups + 1 == group) {
      printf "%s%s", separator, $0
      separator = "|"
    }')
if [[ -z $pattern ]]; then
  echo "No $package tests selected for group $group." >&2
  exit 1
fi
go test -vet=off -count=1 -timeout=75m -run "^($pattern)$" "./internal/$package"
