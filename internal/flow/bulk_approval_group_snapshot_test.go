package flow

import "testing"

func TestBulkApprovalGroupSnapshot(t *testing.T) {
	testApprovalTransactionSnapshots(t, []approvalSnapshotCase{
		{"bulk folder unchanged", "", "folder", true},
		{"bulk release unchanged", "", "release", true},
		{"bulk folder member leaves", "leave", "folder", true},
		{"bulk release member leaves", "leave", "release", true},
		{"bulk folder member enters", "enter", "folder", true},
		{"bulk release member enters", "enter", "release", true},
		{"bulk folder peer body", "peer-body", "folder", true},
		{"bulk release peer body", "peer-body", "release", true},
		{"bulk folder approved peer unchanged", "", "folder", true},
		{"bulk release approved peer unchanged", "", "release", true},
		{"bulk folder approved peer changes", "peer-approved-body", "folder", true},
		{"bulk release approved peer changes", "peer-approved-body", "release", true},
		{"bulk folder peer recreated with different body", "peer-recreate-body", "folder", true},
		{"bulk release peer recreated with different body", "peer-recreate-body", "release", true},
		{"bulk folder peer recreated with different source", "peer-recreate-source", "folder", true},
		{"bulk release peer recreated with different source", "peer-recreate-source", "release", true},
		{"bulk folder peer source", "peer-source", "folder", true},
		{"bulk folder peer enters by SQL source only", "peer-source-enter", "folder", true},
		{"bulk release peer source", "peer-source", "release", true},
		{"bulk folder peer source mismatch before list", "peer-pre-source", "folder", true},
		{"bulk release peer source mismatch before list", "peer-pre-source", "release", true},
		{"bulk folder peer oversized body", "peer-enlarge", "folder", true},
		{"bulk folder peer oversized source", "peer-source-enlarge", "folder", true},
		{"bulk unrelated change", "unrelated", "release", true},
	})
}
