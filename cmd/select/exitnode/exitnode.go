package exitnode

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/fosrl/cli/internal/api"
	"github.com/fosrl/cli/internal/companion"
	"github.com/fosrl/cli/internal/config"
	"github.com/fosrl/cli/internal/logger"
	"github.com/fosrl/cli/internal/olm"
	"github.com/fosrl/cli/internal/utils"
	"github.com/spf13/cobra"
)

type ExitNodeCmdOpts struct {
	ExitNode string
}

// disableChoice is the menu value for the "disable gateway" option.
const disableChoice = -1

func ExitNodeCmd() *cobra.Command {
	opts := ExitNodeCmdOpts{}

	cmd := &cobra.Command{
		Use:   "exit-node",
		Short: "Route all traffic through an exit node",
		Long: `List the exit nodes in your organization and select one to route all
tunnel traffic (full tunnel) through the sites backing it.

While an exit node is active, a "None" option is shown to turn it off.

With a running client the change takes effect immediately. Without one, the
choice is saved and applied the next time you run 'pangolin up'.`,
		Run: func(cmd *cobra.Command, args []string) {
			if err := exitNodeMain(cmd, &opts); err != nil {
				os.Exit(1)
			}
		},
	}

	cmd.Flags().StringVar(&opts.ExitNode, "exit-node", "", "Exit node resource identifier to select")

	return cmd
}

func exitNodeMain(cmd *cobra.Command, opts *ExitNodeCmdOpts) error {
	if err := companion.GuardMutatingAuth(cmd.Context()); err != nil {
		logger.Error("%v", err)
		return err
	}

	// The client doesn't have to be running: the choice is saved to the config
	// and applied by the next `pangolin up`. When it is running it is also
	// applied live.
	olmClient := olm.NewClient("")
	running := olmClient.IsRunning()
	status := &olm.StatusResponse{}
	if running {
		var err error
		status, err = olmClient.GetStatus()
		if err != nil {
			logger.Error("Failed to get client status: %v", err)
			return err
		}
	}

	apiClient := api.FromContext(cmd.Context())
	accountStore := config.AccountStoreFromContext(cmd.Context())

	orgID, err := utils.ResolveOrgID(accountStore, "")
	if err != nil {
		logger.Error("%v", err)
		return err
	}

	activeAccount, err := accountStore.ActiveAccount()
	if err != nil {
		logger.Error("%v", err)
		return err
	}

	gateways, err := apiClient.ListGatewayResources(orgID)
	if err != nil {
		logger.Error("Failed to list exit nodes: %v", err)
		return err
	}

	usable := gateways[:0]
	for _, g := range gateways {
		if g.Enabled && len(g.SiteIDs) > 0 {
			usable = append(usable, g)
		}
	}
	if utils.RefreshClientSettings(apiClient.GetMyClientSettings, accountStore, activeAccount, orgID).LockedExitNode() != 0 {
		err := fmt.Errorf("the exit node is locked by your organization")
		logger.Error("%v", err)
		return err
	}

	// The saved exit node, scoped to the account's current org.
	savedResourceID := activeAccount.ExitNode(orgID)
	// With a running client, the active exit node is the one it reports;
	// otherwise it is the saved one, which the next start will apply.
	isActive := func(g api.SiteResource) bool {
		if running {
			return status.GatewayActive && g.SiteResourceID == status.GatewaySiteResourceID
		}
		return savedResourceID != 0 && g.SiteResourceID == savedResourceID
	}
	// A saved exit node can outlive the active one (e.g. its sites weren't
	// connected on startup), so offer to clear it either way.
	hasGateway := status.GatewayActive || savedResourceID != 0
	if len(usable) == 0 && !hasGateway {
		err := fmt.Errorf("no exit nodes available in this organization")
		logger.Error("%v", err)
		return err
	}

	choice := disableChoice
	if opts.ExitNode != "" {
		choice = -2
		for i, g := range usable {
			if g.NiceID == opts.ExitNode {
				choice = i
				break
			}
		}
		if choice == -2 {
			err := fmt.Errorf("exit node '%s' not found or not available", opts.ExitNode)
			logger.Error("%v", err)
			return err
		}
	} else {
		choice, err = selectExitNodeForm(usable, isActive, hasGateway)
		if err != nil {
			logger.Error("%v", err)
			return err
		}
	}

	if choice == disableChoice {
		if running && status.GatewayActive {
			if _, err := olmClient.DisableGateway(); err != nil {
				logger.Error("Failed to disable exit node: %v", err)
				return err
			}
		}
		activeAccount.ClearExitNode(orgID)
		if !saveExitNode(accountStore, activeAccount, running) {
			return fmt.Errorf("failed to save exit node")
		}
		logger.Success("Exit node disabled")
		return nil
	}

	selected := usable[choice]
	if running {
		if _, err := olmClient.SelectGateway(selected.SiteResourceID, selected.SiteIDs); err != nil {
			logger.Error("Failed to select exit node: %v", err)
			return err
		}
	}
	activeAccount.SetExitNode(orgID, selected.SiteResourceID)
	if !saveExitNode(accountStore, activeAccount, running) {
		return fmt.Errorf("failed to save exit node")
	}

	if running {
		logger.Success("Routing all traffic through exit node: %s", selected.Name)
	} else {
		logger.Success("Exit node %s saved; it will be used the next time you run 'pangolin up'", selected.Name)
	}
	return nil
}

// saveExitNode persists the exit node on the account so the next `pangolin up`
// re-applies it. With a running client the change is already live, so a save
// failure is only a warning; without one, saving is the whole point, so it is
// an error.
func saveExitNode(accountStore *config.AccountStore, account *config.Account, alreadyApplied bool) bool {
	err := accountStore.UpdateActiveAccount(account)
	if err == nil {
		err = accountStore.Save()
	}
	if err != nil {
		if alreadyApplied {
			logger.Warning("Exit node applied but could not be saved for the next start: %v", err)
			return true
		}
		logger.Error("Failed to save exit node: %v", err)
		return false
	}
	return true
}

// selectExitNodeForm returns the index of the chosen gateway, or disableChoice.
func selectExitNodeForm(gateways []api.SiteResource, isActive func(api.SiteResource) bool, hasGateway bool) (int, error) {
	options := make([]huh.Option[int], 0, len(gateways)+1)
	if hasGateway {
		options = append(options, huh.NewOption("None (disable exit node)", disableChoice))
	}
	for i, g := range gateways {
		label := fmt.Sprintf("%s (%s)", g.Name, g.NiceID)
		if len(g.SiteNames) > 0 {
			label += " - " + strings.Join(g.SiteNames, ", ")
		}
		if isActive(g) {
			label += " [active]"
		}
		options = append(options, huh.NewOption(label, i))
	}

	// huh starts the cursor on the option matching this value, so preselect
	// "None" when it's offered.
	selected := 0
	if hasGateway {
		selected = disableChoice
	}
	form := huh.NewForm(
		huh.NewGroup(
			// Value must come before Options: Options positions the scroll
			// offset from the value bound at that moment, and Value doesn't
			// reposition it afterwards, which would leave "None" hidden above
			// the visible list.
			huh.NewSelect[int]().
				Title("Select an exit node").
				Value(&selected).
				Options(options...),
		),
	)
	if err := form.Run(); err != nil {
		return 0, fmt.Errorf("error selecting exit node: %w", err)
	}

	return selected, nil
}
