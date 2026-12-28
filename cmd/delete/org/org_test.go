package org

import (
	"strings"
	"testing"

	"github.com/fosrl/cli/internal/api"
)

func TestFindDeletableOrg(t *testing.T) {
	yes, no := true, false
	orgs := []api.Org{
		{OrgID: "main", Name: "Main", IsOwner: &yes},
		{OrgID: "old", Name: "Old", IsOwner: &yes},
		{OrgID: "shared", Name: "Shared", IsOwner: &no},
		{OrgID: "legacy", Name: "Legacy"},
	}

	tests := []struct {
		name    string
		orgID   string
		wantErr string
	}{
		{"owned", "old", ""},
		{"owner unknown", "legacy", ""},
		{"not owner", "shared", "only the owner"},
		{"selected", "main", "currently selected"},
		{"unknown", "nope", "not found"},
		{"name is not an ID", "Old", "not found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := findDeletableOrg(orgs, tt.orgID, "main")
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got.OrgID != tt.orgID {
					t.Fatalf("got %q, want %q", got.OrgID, tt.orgID)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("got error %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}
