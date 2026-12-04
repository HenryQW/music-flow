#!/usr/bin/env bash
# Check the partition with the real Go test runner and a tiny module.
set -euo pipefail
runner="$PWD/.github/ci/test-group.sh"
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
cd "$fixture"
go mod init example.org/shard-check
mkdir -p internal/flow
cat > internal/flow/sample_test.go <<'GO'
package flow

import (
	"fmt"
	"testing"
)

func TestSong(t *testing.T) { t.Run("track", func(t *testing.T) {}) }
func TestSongbook(t *testing.T) {}
func FuzzTrack(f *testing.F) { f.Add("a"); f.Fuzz(func(t *testing.T, s string) {}) }
func Example() { fmt.Println("track"); /* Output: track */ }
GO
for group in 1 2; do
  TEST_VERBOSE=1 TEST_SLICES=2 bash "$runner" flow "$group" 2 > "group-$group"
done
# Disjoint exact names, including a shared prefix, an example and a fuzz seed.
diff -u <(printf '%s\n' Example TestSong TestSong/track | sort) \
  <(awk '/^=== RUN/ {print $3}' group-1 | sort)
diff -u <(printf '%s\n' FuzzTrack FuzzTrack/seed#0 TestSongbook | sort) \
  <(awk '/^=== RUN/ {print $3}' group-2 | sort)
# A failing slice fails the group, also when a later slice passes.
mkdir -p internal/web
cat > internal/web/sample_test.go <<'GO'
package web

import "testing"

func TestFails(t *testing.T) { t.Fail() }
func TestPasses(t *testing.T) {}
GO
if TEST_SLICES=2 bash "$runner" web 1 1 > failing-group; then
  echo 'A failing slice did not fail the group.' >&2
  exit 1
fi
