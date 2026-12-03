package flow

import "context"

// renameIdentity uses only independently reviewed identity evidence.
func renameIdentity(j Job) (Identifiers, bool) {
	var a *AcceptedRecordingIdentity
	if j.CanLinkSource() == nil {
		if j.RecordingIdentityDraft() == nil {
			return Identifiers{}, false
		}
		var err error
		a, err = j.prospectiveRecordingIdentity(artistMetadata(j, j.Shown))
		if err != nil {
			return Identifiers{}, false
		}
	} else if j.State == "published" && j.Approved != nil && j.Pending == nil && j.ApprovedSourceHash != "" && j.ApprovedSourceHash == j.SourceHash {
		a = j.AcceptedRecordingIdentity
		if a == nil || a.checkMetadata(*j.Approved) != nil {
			return Identifiers{}, false
		}
	} else {
		return Identifiers{}, false
	}
	if a == nil {
		return Identifiers{}, false
	}
	return Identifiers{Release: a.Binding.Release, ReleaseTrack: a.Binding.ReleaseTrack, Recording: a.Binding.Recording}, true
}

func unambiguousRename(jobs []Job, incoming, target Job) bool {
	for _, candidate := range []Job{incoming, target} {
		identity, ok := renameIdentity(candidate)
		if !ok {
			continue
		}
		for _, j := range jobs {
			if j.ID == incoming.ID || j.ID == target.ID {
				continue
			}
			other, eligible := renameIdentity(j)
			if eligible && other == identity {
				return false
			}
		}
	}
	return true
}

func reviewedRenamePair(jobs []Job, incoming, target Job) bool {
	var foundIncoming, foundTarget bool
	for _, j := range jobs {
		if j.ID == incoming.ID && j.Revision == incoming.Revision {
			incoming, foundIncoming = j, true
		}
		if j.ID == target.ID && j.Revision == target.Revision {
			target, foundTarget = j, true
		}
	}
	if !foundIncoming || !foundTarget || incoming.CanLink(target) != nil || incoming.SourceHash == target.SourceHash {
		return false
	}
	a, ok := renameIdentity(incoming)
	b, targetOK := renameIdentity(target)
	return ok && targetOK && a == b && unambiguousRename(jobs, incoming, target)
}

func (s *Store) linkReviewedRenames(ctx context.Context, jobs []Job, scan renameScan, fileCounts map[string]int) error {
	type candidates struct{ reviews, owners []Job }
	groups := make(map[Identifiers]*candidates)
	for _, j := range jobs {
		identity, ok := renameIdentity(j)
		if !ok {
			continue
		}
		group := groups[identity]
		if group == nil {
			group = &candidates{}
			groups[identity] = group
		}
		if j.CanLinkSource() == nil {
			group.reviews = append(group.reviews, j)
		} else {
			group.owners = append(group.owners, j)
		}
	}
	for _, group := range groups {
		if len(group.reviews) != 1 || len(group.owners) != 1 {
			continue
		}
		incoming, target := group.reviews[0], group.owners[0]
		file, ok := scan.files[incoming.Source]
		if ok && file.hash == incoming.SourceHash && fileCounts[incoming.SourceHash] == 1 && fileCounts[target.SourceHash] == 0 && reviewedRenamePair(jobs, incoming, target) {
			if err := s.linkIdenticalRename(ctx, incoming, target, scan); err != nil {
				return err
			}
		}
	}
	return nil
}
