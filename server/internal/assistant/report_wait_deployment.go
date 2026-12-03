package assistant

import (
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

var reportedDeploymentCommit = lazyre.New(`\b[0-9a-fA-F]{40}\b`)
var reportedDeploymentRepository = lazyre.New(`\b[a-z0-9_.-]+/[a-z0-9_.-]+\b`)

// Only the already-supported local Persona deployment can be inferred. Other
// environments/repositories and ambiguous commits remain actionable reports.
func reportedDeploymentWait(text string) *parkDeployment {
	lower := strings.ToLower(text)
	if !reportedWaitIntent(text) || !strings.Contains(lower, "nwverse/persona") ||
		!containsAny(lower, []string{"local_hub", "local hub", "local deployment", "本机部署"}) || // i18n-ignore: literal Agent input.
		!containsAny(lower, []string{"contain", "包含"}) { // i18n-ignore: literal Agent input.
		return nil
	}
	// i18n-ignore: literal Agent own-work/negative-condition inputs.
	if closeoutOwnPRWork.MatchString(text) || containsAny(lower, []string{"i will deploy", "we will deploy", "i need to deploy", "we need to deploy", "等我", "待我", "由我", "我来", "not contain", "不包含", "remote_hub", "remote hub", "not local", "远端", "非本机", "approval", "permission", "owner decision", "user decision", "用户批准", "用户决定", "用户拍板"}) {
		return nil
	}
	if closeoutSource.MatchString(text) {
		return nil
	}
	repositories := reportedDeploymentRepository.FindAllString(lower, -1)
	slices.Sort(repositories)
	repositories = slices.Compact(repositories)
	if len(repositories) != 1 || repositories[0] != "nwverse/persona" {
		return nil
	}
	commits := reportedDeploymentCommit.FindAllString(lower, -1)
	slices.Sort(commits)
	commits = slices.Compact(commits)
	if len(commits) != 1 {
		return nil
	}
	d := &parkDeployment{Environment: "local_hub", Repository: "nwverse/persona", Commit: commits[0]}
	if !d.valid() {
		return nil
	}
	return d
}

func runtimeDeploymentWait(w *assistantwire.TaskWaitState) *parkDeployment {
	if w == nil || w.WaitingOn != assistantwire.WaitExternal {
		return nil
	}
	d := reportedDeploymentWait(w.Reason)
	if d == nil || !strings.EqualFold(w.Target.Ref, d.Commit) {
		return nil
	}
	return d
}

var reportedDeploymentHead = lazyre.New(`(?i)(?:PR\s*(?:head|头)|commit|提交|head)\s*[:=：]?\s*([0-9a-f]{8,40})\b`) // i18n-ignore: literal Agent closeout labels.

// Expand a short head only against fresh task-bound Persona PR facts, never a global Git lookup or a batch name.
func reportedTaskDeploymentWait(t Todo, text string, now time.Time) *parkDeployment {
	if d := reportedDeploymentWait(text); d != nil {
		return d
	}
	lower := strings.ToLower(text)
	if !reportedWaitIntent(text) || !containsAny(lower, []string{"local_hub", "local deployment", "local hub", "deployment batch", "deploy batch", "部署批次", "本机部署"}) ||
		closeoutOwnPRWork.MatchString(text) || containsAny(lower, []string{"remote", "staging", "非本机", "远端", "user approval", "owner approval", "owner decision", "user decision", "用户批准", "用户决定", "用户拍板", "等我", "待我", "由我", "我来", "not contain", "不包含"}) { // i18n-ignore: literal Agent scope/authority inputs.
		return nil
	}
	heads := reportedDeploymentHead.FindAllStringSubmatch(text, -1)
	if len(heads) != 1 {
		return nil
	}
	for _, repo := range reportedDeploymentRepository.FindAllString(lower, -1) {
		if repo != "nwverse/persona" {
			return nil
		}
	}
	var commit string
	for _, url := range polledPRs(t) {
		if !strings.HasPrefix(url, "https://github.com/nwverse/persona/pull/") {
			continue
		}
		fact := prFacts(t, url)
		if fact == nil || fact.CheckedAt.After(now) || now.Sub(fact.CheckedAt) > triagePRStatusFreshFor ||
			len(fact.HeadOID) != 40 || reportedDeploymentCommit.FindString(fact.HeadOID) != fact.HeadOID || !strings.HasPrefix(strings.ToLower(fact.HeadOID), strings.ToLower(heads[0][1])) {
			continue
		}
		if commit != "" && !strings.EqualFold(commit, fact.HeadOID) {
			return nil
		}
		commit = strings.ToLower(fact.HeadOID)
	}
	if commit == "" {
		return nil
	}
	for _, full := range reportedDeploymentCommit.FindAllString(text, -1) {
		if !strings.EqualFold(full, commit) {
			return nil // A different full commit makes the declaration ambiguous.
		}
	}
	// Recheck the complete declaration with the resolved SHA before clipping its prose.
	return reportedDeploymentWait(text + " [local_hub nwverse/persona contains commit " + commit + "]")
}
