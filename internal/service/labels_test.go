package service

import "testing"

func TestLabelsSatisfied(t *testing.T) {
	cases := []struct {
		name     string
		required string
		actual   []string
		want     bool
	}{
		{"no requirement matches anything", "", []string{"bug"}, true},
		{"no requirement and no labels", "", nil, true},
		{"blank requirement is no requirement", " , ,", nil, true},
		{"single label present", "preview", []string{"preview"}, true},
		{"single label missing", "preview", []string{"bug"}, false},
		{"no labels at all", "preview", nil, false},
		{"all required labels present", "preview,ready", []string{"ready", "preview", "bug"}, true},
		{"one of two required labels missing", "preview,ready", []string{"preview"}, false},
		{"spaces around names are ignored", " preview , ready ", []string{"ready", "preview"}, true},
		{"matching is case-insensitive", "Preview", []string{"preVIEW"}, true},
		{"empty entries in requirement are ignored", "preview,", []string{"preview"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LabelsSatisfied(tc.required, tc.actual); got != tc.want {
				t.Fatalf("LabelsSatisfied(%q, %v) = %v, want %v", tc.required, tc.actual, got, tc.want)
			}
		})
	}
}
