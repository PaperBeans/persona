package updateprogram

// SourcePolicy is how staging differs between the kinds of release: a published one (stable or beta), a development
// build and a saved version. Staging asks it instead of the release. The zero SourcePolicy is a published release's.
type SourcePolicy struct{ development, backup bool }

// PolicyFor is the policy of what s holds.
func PolicyFor(s Selection) SourcePolicy {
	development := s.release.Development
	return SourcePolicy{development: development != nil, backup: development != nil && development.BackupID != ""}
}

// helperOperation is the development helper's operation that makes the files on this computer, with its first and
// last step.
func (p SourcePolicy) helperOperation() (operation, first, last string) {
	if p.backup {
		return "prepare_backup", "verify_snapshot", "prepare_artifacts"
	}
	return "build", "fetch", "manifest"
}

// stagesNodes says whether the computers' packages are staged too. A development build has no address they could be
// fetched from later, so it stages them even when the hub does not update its computers.
func (p SourcePolicy) stagesNodes(updatesNodes bool) bool { return updatesNodes || p.development }
