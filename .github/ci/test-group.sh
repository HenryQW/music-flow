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

# One package test process uses one core. Build the test binary once, then run
# one process per core, each with its own slice of the group.
slices=${TEST_SLICES:-$(nproc)}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
go test -vet=off -c -o "$work/package.test" "./internal/$package"
cd "internal/$package"

# Go lists complete top-level names. Each matching parent runs all its subtests.
names=$("$work/package.test" -test.list '^(Test|Example|Fuzz)')
mapfile -t patterns < <(LC_ALL=C sort <<< "$names" |
  awk -v group="$group" -v groups="$groups" -v slices="$slices" '
    /^(Test|Example|Fuzz)[^[:space:]]*$/ && (count++ % groups + 1 == group) {
      slice = selected++ % slices
      pattern[slice] = pattern[slice] (pattern[slice] == "" ? "" : "|") $0
    }
    END { for (slice = 0; slice < slices; slice++) if (pattern[slice] != "") print pattern[slice] }')
if (( ${#patterns[@]} == 0 )); then
  echo "No $package tests selected for group $group." >&2
  exit 1
fi
pids=()
for slice in "${!patterns[@]}"; do
  "$work/package.test" -test.timeout=75m ${TEST_VERBOSE:+-test.v} \
    -test.run "^(${patterns[slice]})$" > "$work/$slice.log" 2>&1 &
  pids+=("$!")
done
status=0
for slice in "${!pids[@]}"; do
  wait "${pids[slice]}" || status=1
  printf 'Slice %d of %d:\n' "$((slice + 1))" "${#pids[@]}"
  cat "$work/$slice.log"
done
exit "$status"
