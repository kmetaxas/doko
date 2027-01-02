// Package cli implements Doko's command-line interface using Cobra.
//
// The CLI is a thin transport over the application services: it must not
// reimplement operations that the REST API and Web UI also provide.
package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/kmetaxas/doko/internal/config"
	"github.com/kmetaxas/doko/internal/container"
	"github.com/kmetaxas/doko/internal/server"
)

// version is the Doko version, overridden at build time via -ldflags.
var version = "0.1.0-dev"

// NewRoot builds the root command.
func NewRoot() *cobra.Command {
	root := &cobra.Command{
		Use:          "doko",
		Short:        "AI-assisted document management",
		SilenceUsage: true,
	}

	root.AddCommand(newVersionCmd())
	root.AddCommand(newServeCmd())
	root.AddCommand(newIngestCmd())
	root.AddCommand(newBatchCmd())
	root.AddCommand(newAnalyzeCmd())
	root.AddCommand(newApproveCmd())
	root.AddCommand(newEntityCmd())
	root.AddCommand(newSourceCmd())
	root.AddCommand(newSearchCmd())
	root.AddCommand(newCleanupCmd())
	root.AddCommand(newCategoryCmd())
	root.AddCommand(newViewsCmd())

	return root
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the Doko version",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), version)
			return nil
		},
	}
}

func newServeCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the Doko server (REST API and Web UI)",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(configPath)
			if err != nil {
				return err
			}

			ctx, cancel := context.WithCancel(cmd.Context())
			defer cancel()

			c, err := container.New(ctx, cfg)
			if err != nil {
				return err
			}
			defer c.Close()

			if err := c.SeedSources(ctx); err != nil {
				return err
			}
			if err := c.SeedDestinations(ctx); err != nil {
				return err
			}

			if _, err := c.Cleanup.Cleanup(ctx); err != nil {
				return fmt.Errorf("startup cleanup: %w", err)
			}

			return server.Serve(ctx, cfg, c)
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "doko.yaml", "path to configuration file")
	return cmd
}

// loadContainer builds a container from the --config flag, used by the
// operational CLI commands.
func loadContainer(cmd *cobra.Command, configPath string) (*container.Container, config.Config, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, cfg, err
	}
	c, err := container.New(cmd.Context(), cfg)
	if err != nil {
		return nil, cfg, err
	}
	return c, cfg, nil
}
