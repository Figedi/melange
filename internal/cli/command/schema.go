package command

import "github.com/spf13/cobra"

var schemaCmd = &cobra.Command{
	Use:   "schema",
	Short: "Inspect a local or deployed authorization model",
	Long: `Use schema parse for a local model and schema pull for a migrated database.

Every migration stores the schema it applied, so a live database
can describe itself. Use 'schema pull' to reconstruct the .fga from it.`,
}

func init() {
	schemaCmd.AddCommand(schemaPullCmd)
}
