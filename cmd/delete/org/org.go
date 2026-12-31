package org

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/fosrl/cli/internal/api"
	"github.com/fosrl/cli/internal/config"
	"github.com/fosrl/cli/internal/logger"
	"github.com/fosrl/cli/internal/utils"
	"github.com/spf13/cobra"
)

type OrgCmdOpts struct {
	OrgID string
	Yes   bool
}

func OrgCmd() *cobra.Command {
	opts := OrgCmdOpts{}

	cmd := &cobra.Command{
		Use:   "org",
		Short: "Delete an organization",
		Long: `Permanently delete an organization you own, including its sites, clients,
resources and roles. This cannot be undone.

The organization currently selected in the CLI cannot be deleted; select
another one first with 'pangolin select org'.`,
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			if err := orgMain(cmd, &opts); err != nil {
				logger.Error("%v", err)
				os.Exit(1)
			}
		},
	}

	cmd.Flags().StringVar(&opts.OrgID, "org", "", "Organization `ID` to delete (prompts for one if omitted)")
	cmd.Flags().BoolVarP(&opts.Yes, "yes", "y", false, "Skip the confirmation prompt (requires --org)")

	return cmd
}

func orgMain(cmd *cobra.Command, opts *OrgCmdOpts) error {
	if opts.Yes && opts.OrgID == "" {
		return errors.New("--yes requires --org")
	}

	apiClient := api.FromContext(cmd.Context())
	accountStore := config.AccountStoreFromContext(cmd.Context())

	activeAccount, err := accountStore.ActiveAccount()
	if err != nil {
		return err
	}

	orgID := opts.OrgID
	if orgID == "" {
		orgID, err = utils.SelectOrgForm(apiClient, activeAccount.UserID)
		if err != nil {
			return err
		}
	}

	orgsResp, err := apiClient.ListUserOrgs(activeAccount.UserID)
	if err != nil {
		return fmt.Errorf("failed to list organizations: %w", err)
	}

	target, err := findDeletableOrg(orgsResp.Orgs, orgID, activeAccount.OrgID)
	if err != nil {
		return err
	}

	if !opts.Yes {
		if err := confirmDeletion(target); err != nil {
			return err
		}
	}

	if err := apiClient.DeleteOrg(target.OrgID); err != nil {
		return fmt.Errorf("failed to delete organization '%s': %w", target.Name, err)
	}

	logger.Success("Deleted organization: %s (%s)", target.Name, target.OrgID)
	return nil
}

// findDeletableOrg returns the organization with the given ID, or an error if
// the user cannot see it, does not own it, or currently has it selected.
func findDeletableOrg(orgs []api.Org, orgID, selectedOrgID string) (*api.Org, error) {
	for i := range orgs {
		org := &orgs[i]
		if org.OrgID != orgID {
			continue
		}
		// Older servers may omit isOwner; the server enforces it either way.
		if org.IsOwner != nil && !*org.IsOwner {
			return nil, fmt.Errorf("only the owner of organization '%s' can delete it", org.Name)
		}
		if org.OrgID == selectedOrgID {
			return nil, fmt.Errorf("organization '%s' is currently selected; run 'pangolin select org' to select another one first", org.Name)
		}
		return org, nil
	}
	return nil, fmt.Errorf("organization '%s' not found or you don't have access to it", orgID)
}

// confirmDeletion asks the user to type the organization's name.
func confirmDeletion(org *api.Org) error {
	var typed string
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title(fmt.Sprintf("Permanently delete %s (%s)?", org.Name, org.OrgID)).
				Description("Its sites, clients, resources and roles will be deleted too.\nType the organization name to confirm.").
				Value(&typed),
		),
	)
	if err := form.Run(); err != nil {
		return fmt.Errorf("deletion not confirmed: %w", err)
	}
	if strings.TrimSpace(typed) != strings.TrimSpace(org.Name) {
		return errors.New("the name does not match; nothing was deleted")
	}
	return nil
}
