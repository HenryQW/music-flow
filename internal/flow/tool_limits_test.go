package flow

import (
	"regexp"
	"testing"
)

// A media tool must start with its limits already set: no core dumps and a
// capped written-file size.
func TestToolStartsWithResourceLimits(t *testing.T) {
	out, err := tool(t.Context(), "cat", "/proc/self/limits")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"Max core file size": "0", "Max file size": "1073741824"} {
		if !regexp.MustCompile(name + `\s+` + want + `\s+` + want + `\s`).Match(out) {
			t.Errorf("%s is not %s:\n%s", name, want, out)
		}
	}
}
