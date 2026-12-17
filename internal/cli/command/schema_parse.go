package command

import (
	"github.com/pthm/melange/pkg/parser"
	"github.com/spf13/cobra"
	"io"
)

// MEL-007. Read stdin so editors can inspect unsaved schemas offline.
func init() {
	schemaCmd.AddCommand(&cobra.Command{
		Use: "parse", Short: "Read single-file FGA from stdin and write the checked OpenFGA model as JSON", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			source, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				return err
			}
			data, err := parser.ParseModelJSON(string(source))
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	})
}
