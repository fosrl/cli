package deletecmd

import (
	"github.com/fosrl/cli/cmd/delete/org"
	"github.com/spf13/cobra"
)

// DeleteCmd is the parent `delete` command for removing server-side items.
func DeleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete items from the server",
	}

	cmd.AddCommand(org.OrgCmd())

	return cmd
}
