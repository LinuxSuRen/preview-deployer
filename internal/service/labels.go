package service

import "strings"

// LabelsSatisfied reports whether a pull request carries every label that the
// project requires. An empty requirement matches everything, which keeps the
// behaviour of projects that do not opt into label filtering.
//
// Labels are compared case-insensitively after trimming, because they are typed
// by hand both in the UI and on GitHub.
func LabelsSatisfied(required string, actual []string) bool {
	want := splitLabels(required)
	if len(want) == 0 {
		return true
	}
	have := make(map[string]struct{}, len(actual))
	for _, label := range actual {
		if label = strings.ToLower(strings.TrimSpace(label)); label != "" {
			have[label] = struct{}{}
		}
	}
	for _, label := range want {
		if _, ok := have[strings.ToLower(label)]; !ok {
			return false
		}
	}
	return true
}

// splitLabels splits a comma separated label list, dropping empty entries.
func splitLabels(value string) []string {
	out := make([]string, 0, 4)
	for _, label := range strings.Split(value, ",") {
		if label = strings.TrimSpace(label); label != "" {
			out = append(out, label)
		}
	}
	return out
}

// SplitList splits a comma separated configuration value, dropping blanks.
func SplitList(value string) []string {
	out := make([]string, 0, 4)
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// BranchConfigured reports whether a branch is one of the watched branches of a
// project. Comparison is case sensitive, like git refs.
func BranchConfigured(configuredBranches, branch string) bool {
	if branch == "" {
		return false
	}
	for _, item := range SplitList(configuredBranches) {
		if item == branch {
			return true
		}
	}
	return false
}
