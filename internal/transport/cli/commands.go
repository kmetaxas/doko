package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/kmetaxas/doko/internal/app"
	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

func newIngestCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "ingest <source-id>",
		Short: "Scan a monitored source and ingest new documents",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			id, err := domain.ParseID(args[0])
			if err != nil {
				return fmt.Errorf("invalid source id: %w", err)
			}

			result, err := c.Ingester.IngestSource(cmd.Context(), id)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "scanned %d, ingested %d\n", result.Scanned, result.Ingested)
			return nil
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "doko.yaml", "path to configuration file")
	return cmd
}

func newBatchCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "batch",
		Short: "Manage scan batches",
	}

	finish := &cobra.Command{
		Use:   "finish <batch-id>",
		Short: "Mark a collecting batch complete and ready for analysis",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			id, err := domain.ParseID(args[0])
			if err != nil {
				return fmt.Errorf("invalid batch id: %w", err)
			}

			batch, err := c.Batches.Finish(cmd.Context(), id)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "batch %s -> %s\n", batch.ID, batch.Status)
			return nil
		},
	}

	list := newBatchListCmd(&configPath)
	inspect := newBatchInspectCmd(&configPath)
	reopen := newBatchReopenCmd(&configPath)

	cmd.PersistentFlags().StringVarP(&configPath, "config", "c", "doko.yaml", "path to configuration file")
	cmd.AddCommand(finish, list, inspect, reopen)
	return cmd
}

func newBatchReopenCmd(configPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "reopen <batch-id>",
		Short: "Cancel a batch, returning it to collecting (e.g. to clear a stuck analysis)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, *configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			id, err := domain.ParseID(args[0])
			if err != nil {
				return fmt.Errorf("invalid batch id: %w", err)
			}
			batch, err := c.Batches.Reopen(cmd.Context(), id)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "batch %s -> %s\n", batch.ID, batch.Status)
			return nil
		},
	}
}

func newBatchListCmd(configPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List scan batches",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, *configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			batches, err := c.Store.Batches().List(cmd.Context())
			if err != nil {
				return err
			}
			for _, b := range batches {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", b.ID, b.Status, b.SourceID)
			}
			return nil
		},
	}
}

func newBatchInspectCmd(configPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <batch-id>",
		Short: "Show a batch's reconstruction and classifications for review",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, *configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			id, err := domain.ParseID(args[0])
			if err != nil {
				return fmt.Errorf("invalid batch id: %w", err)
			}

			batch, err := c.Store.Batches().Get(cmd.Context(), id)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "batch %s  status=%s\n", batch.ID, batch.Status)
			for _, note := range batch.Notes {
				fmt.Fprintf(out, "  note: %s\n", note)
			}

			names, err := c.Store.Batches().FileNames(cmd.Context(), id)
			if err != nil {
				return err
			}
			if len(names) > 0 {
				fmt.Fprintf(out, "files (%d):\n", len(names))
				for _, name := range names {
					if name == "" {
						name = "(name unavailable)"
					}
					fmt.Fprintf(out, "  - %s\n", name)
				}
			}

			docs, err := c.Store.Documents().ListByBatch(cmd.Context(), id)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "documents (%d):\n", len(docs))
			for _, doc := range docs {
				rev, err := c.Store.Documents().LatestRevision(cmd.Context(), doc.ID)
				if err != nil {
					return err
				}
				entityName := "unknown"
				if rev.Metadata.EntityID != "" {
					if e, err := c.Store.Entities().Get(cmd.Context(), rev.Metadata.EntityID); err == nil {
						entityName = e.Name
					}
				}
				date := ""
				if rev.Metadata.DocumentDate != nil {
					date = rev.Metadata.DocumentDate.Format("2006-01-02")
				}
				fmt.Fprintf(out, "  - %s  %q  [%s]  type=%s  entity=%s  date=%s  issuer=%s  pages=%d\n",
					doc.ID, doc.Title, doc.Status, rev.Metadata.DocumentType, entityName, date, rev.Metadata.Issuer, len(rev.PageRefs))
			}
			return nil
		},
	}
}

func newAnalyzeCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "analyze <batch-id>",
		Short: "Analyze a finished batch (extract, classify, propose documents)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			id, err := domain.ParseID(args[0])
			if err != nil {
				return fmt.Errorf("invalid batch id: %w", err)
			}

			result, err := c.Analysis.AnalyzeBatch(cmd.Context(), id)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "batch %s: produced %d document proposal(s)\n", result.BatchID, result.Documents)
			return nil
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "doko.yaml", "path to configuration file")
	return cmd
}

func newEntityCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "entity",
		Short: "Manage the entity registry (people and companies)",
	}

	add := &cobra.Command{
		Use:   "add",
		Short: "Register an entity",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			name, _ := cmd.Flags().GetString("name")
			kind, _ := cmd.Flags().GetString("kind")
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			if kind != "person" && kind != "company" {
				return fmt.Errorf("--kind must be person or company")
			}

			entity := domain.Entity{
				ID:   domain.NewID(),
				Kind: domain.EntityKind(kind),
				Name: name,
			}
			saved, err := c.Store.Entities().Save(cmd.Context(), entity)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "added entity %s (%s)\n", saved.Name, saved.ID)
			return nil
		},
	}
	add.Flags().String("name", "", "entity display name")
	add.Flags().String("kind", "person", "person or company")

	list := &cobra.Command{
		Use:   "list",
		Short: "List registered entities",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			entities, err := c.Store.Entities().List(cmd.Context())
			if err != nil {
				return err
			}
			for _, e := range entities {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", e.ID, e.Kind, e.Name)
			}
			return nil
		},
	}

	cmd.PersistentFlags().StringVarP(&configPath, "config", "c", "doko.yaml", "path to configuration file")
	cmd.AddCommand(add, list)
	return cmd
}

func newSourceCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "source",
		Short: "Manage monitored sources",
	}

	add := &cobra.Command{
		Use:   "add",
		Short: "Register a monitored source",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			name, _ := cmd.Flags().GetString("name")
			kind, _ := cmd.Flags().GetString("kind")
			path, _ := cmd.Flags().GetString("path")
			poll, _ := cmd.Flags().GetString("poll-interval")
			completion, _ := cmd.Flags().GetString("completion")
			scanBatch, _ := cmd.Flags().GetBool("scan-batch-mode")

			if name == "" || path == "" {
				return fmt.Errorf("--name and --path are required")
			}
			if kind != "localfs" {
				return fmt.Errorf("--kind must be localfs (opencloud sources are configured in doko.yaml)")
			}
			pollInterval, err := time.ParseDuration(poll)
			if err != nil {
				return fmt.Errorf("invalid --poll-interval: %w", err)
			}
			if completion != "" && completion != "keep" && completion != "archive" && completion != "delete" {
				return fmt.Errorf("--completion must be keep, archive, or delete")
			}
			if completion == "" {
				completion = "archive"
			}

			src := domain.Source{
				ID:            domain.NewID(),
				Name:          name,
				Kind:          domain.SourceLocalFS,
				Path:          path,
				PollInterval:  pollInterval,
				Completion:    domain.SourceCompletion{Action: domain.CompletionAction(completion)},
				ScanBatchMode: scanBatch,
				CreatedAt:     time.Now(),
				UpdatedAt:     time.Now(),
			}
			saved, err := c.Store.Sources().Save(cmd.Context(), src)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "added source %s (%s)\n", saved.Name, saved.ID)
			return nil
		},
	}
	add.Flags().String("name", "", "source name")
	add.Flags().String("kind", "localfs", "source type (localfs)")
	add.Flags().String("path", "", "path or URL to monitor")
	add.Flags().String("poll-interval", "30s", "polling interval")
	add.Flags().String("completion", "archive", "keep, archive, or delete")
	add.Flags().Bool("scan-batch-mode", false, "accumulate scans into a batch")

	list := &cobra.Command{
		Use:   "list",
		Short: "List monitored sources",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			sources, err := c.Store.Sources().List(cmd.Context())
			if err != nil {
				return err
			}
			for _, s := range sources {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\t%s\n", s.ID, s.Kind, s.Name, s.Path)
			}
			return nil
		},
	}

	sync := &cobra.Command{
		Use:   "sync",
		Short: "Seed sources from the configuration file",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()
			return c.SeedSources(cmd.Context())
		},
	}

	remove := &cobra.Command{
		Use:   "remove <id-or-name>",
		Short: "Remove a monitored source",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			id, err := domain.ParseID(args[0])
			if err != nil {
				// Not a UUID; treat the argument as a source name.
				sources, lerr := c.Store.Sources().List(cmd.Context())
				if lerr != nil {
					return lerr
				}
				for _, s := range sources {
					if s.Name == args[0] {
						id = s.ID
						break
					}
				}
				if id == "" {
					return fmt.Errorf("no source named %q", args[0])
				}
			}
			if err := c.Store.Sources().Delete(cmd.Context(), id); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed source %s\n", args[0])
			return nil
		},
	}

	cmd.PersistentFlags().StringVarP(&configPath, "config", "c", "doko.yaml", "path to configuration file")
	cmd.AddCommand(add, list, sync, remove)
	return cmd
}

func newApproveCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "approve <batch-id>",
		Short: "Approve a reviewed batch and file its ready documents",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			id, err := domain.ParseID(args[0])
			if err != nil {
				return fmt.Errorf("invalid batch id: %w", err)
			}

			result, err := c.Publish.ApproveAndPublish(cmd.Context(), id)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "batch %s: filed %d, skipped %d, failed %d, conflicts %d\n",
				result.BatchID, result.Filed, result.Skipped, result.Failed, result.Conflicts)
			return nil
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "doko.yaml", "path to configuration file")
	return cmd
}

func newSearchCmd() *cobra.Command {
	var configPath string
	var entityID string
	var docType string
	var mode string
	var limit int

	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search documents by keyword",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			hits, err := c.Search.Search(cmd.Context(), args[0], ports.SearchFilter{
				EntityID:     domain.ID(entityID),
				DocumentType: docType,
			}, ports.SearchMode(mode), limit)
			if err != nil {
				return err
			}

			strip := strings.NewReplacer("<mark>", "", "</mark>", "")
			for _, h := range hits {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t[%s]\t%s\n    %s\n",
					h.Title, h.DocumentType, h.EntityName, strip.Replace(h.Snippet))
			}
			if len(hits) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "no results")
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "doko.yaml", "path to configuration file")
	cmd.Flags().StringVar(&entityID, "entity", "", "filter by entity id")
	cmd.Flags().StringVar(&docType, "type", "", "filter by document type")
	cmd.Flags().StringVar(&mode, "mode", "keyword", "search mode: keyword, semantic, or hybrid")
	cmd.Flags().IntVar(&limit, "limit", 20, "maximum results")
	return cmd
}

func newCleanupCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "cleanup",
		Short: "Delete processed sources and originals older than the retention window",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			result, err := c.Cleanup.Cleanup(cmd.Context())
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed %d processed file(s), %d asset(s)\n", result.ProcessedRemoved, result.AssetsRemoved)
			return nil
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "doko.yaml", "path to configuration file")
	return cmd
}

func newCategoryCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "category",
		Short: "Manage filing categories",
	}

	add := &cobra.Command{
		Use:   "add",
		Short: "Add a category (optionally nested under a parent)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			name, _ := cmd.Flags().GetString("name")
			parent, _ := cmd.Flags().GetString("parent")
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			category, err := c.Categories.Create(cmd.Context(), domain.Category{
				ID:       domain.NewID(),
				Name:     name,
				ParentID: domain.ID(parent),
			})
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "added category %s (%s)\n", category.Name, category.ID)
			return nil
		},
	}
	add.Flags().String("name", "", "category name")
	add.Flags().String("parent", "", "parent category id (optional)")

	list := &cobra.Command{
		Use:   "list",
		Short: "List categories with their nested paths",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			categories, err := c.Categories.WithPaths(cmd.Context())
			if err != nil {
				return err
			}
			for _, category := range categories {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", category.Path, category.ID)
			}
			return nil
		},
	}

	cmd.PersistentFlags().StringVarP(&configPath, "config", "c", "doko.yaml", "path to configuration file")
	cmd.AddCommand(add, list)
	return cmd
}

// verbBase maps a view outcome to the verb printed for the action line.
var verbBase = map[string]string{
	"created":        "create",
	"repaired":       "repair",
	"adopted":        "adopt",
	"pruned":         "prune",
	"prunable":       "prunable",
	"conflict":       "conflict",
	"missing-source": "missing-source",
	"failed":         "failed",
}

// isStatement reports whether an outcome line reports a state rather than a
// planned change, so the dry-run marker is not applied to it.
func isStatement(action string) bool {
	switch action {
	case "prunable", "conflict", "missing-source", "failed":
		return true
	}
	return false
}

// newViewsCmd builds the `doko views` command tree for the alternate
// filesystem views of filed documents.
func newViewsCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "views",
		Short: "Manage alternate filesystem views of filed documents",
	}

	rebuild := &cobra.Command{
		Use:   "rebuild",
		Short: "Recreate, repair, or prune the category-first view",
		Long: `Rebuild the category-first view from the filed documents and the
current configuration.

The canonical filed documents are never touched. For every filed document the
view entry is created when missing, repaired when broken or stale, and left
alone when it already matches. Objects doko does not own are reported as
conflicts, never overwritten.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := loadContainer(cmd, configPath)
			if err != nil {
				return err
			}
			defer c.Close()

			dryRun, _ := cmd.Flags().GetBool("dry-run")
			prune, _ := cmd.Flags().GetBool("prune")

			report, err := c.Views.Rebuild(cmd.Context(), c.Rule, app.RebuildOptions{DryRun: dryRun, Prune: prune})
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			// verb converts an outcome into the action line, with the
			// dry-run marker applied to changes only.
			verb := func(action string) string {
				if dryRun && !isStatement(action) {
					return "would " + verbBase[action]
				}
				return verbBase[action]
			}
			for _, item := range report.Items {
				switch item.Outcome {
				case app.ViewOutcomeUnchanged:
					continue
				case app.ViewOutcomeConflict, app.ViewOutcomeMissing, app.ViewOutcomeFailed:
					fmt.Fprintf(out, "%-11s %s: %s\n", item.Outcome, item.Path, item.Detail)
				default:
					fmt.Fprintf(out, "%-11s %s\n", verb(string(item.Outcome)), item.Path)
				}
			}

			fmt.Fprintf(out, "\n%d filed document(s): %d created, %d repaired, %d adopted, %d unchanged",
				report.Created+report.Repaired+report.Unchanged+report.Adopted+report.Conflicts+report.MissingSource+report.Failed,
				report.Created, report.Repaired, report.Adopted, report.Unchanged)
			if report.AssumedLatestRevision > 0 {
				fmt.Fprintf(out, " (%d assumed the latest revision, filed before revisions were recorded)",
					report.AssumedLatestRevision)
			}
			fmt.Fprintln(out)
			fmt.Fprintf(out, "%d prunable, %d pruned\n", report.Prunable, report.Pruned)
			if report.Conflicts > 0 || report.MissingSource > 0 || report.Failed > 0 {
				return fmt.Errorf("rebuild finished with %d conflict(s), %d missing source(s), %d failure(s); nothing owned by doko was overwritten",
					report.Conflicts, report.MissingSource, report.Failed)
			}
			return nil
		},
	}

	rebuild.Flags().Bool("dry-run", false, "report the planned actions without changing anything")
	rebuild.Flags().Bool("prune", false, "also remove obsolete view entries doko owns")

	cmd.PersistentFlags().StringVarP(&configPath, "config", "c", "doko.yaml", "path to configuration file")
	cmd.AddCommand(rebuild)
	return cmd
}
