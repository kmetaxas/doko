// Package container assembles Doko's adapters and application services from
// configuration. It is the single place where concrete implementations are
// chosen, shared by the CLI, REST API, and Web UI.
package container

import (
	"context"
	"fmt"

	"github.com/kmetaxas/doko/internal/adapters/ai/ollama"
	"github.com/kmetaxas/doko/internal/adapters/filer"
	"github.com/kmetaxas/doko/internal/adapters/filestore"
	"github.com/kmetaxas/doko/internal/adapters/ocr/tesseract"
	"github.com/kmetaxas/doko/internal/adapters/pdf/pdfcpu"
	"github.com/kmetaxas/doko/internal/adapters/postgres"
	"github.com/kmetaxas/doko/internal/adapters/sources/local"
	"github.com/kmetaxas/doko/internal/app"
	"github.com/kmetaxas/doko/internal/config"
	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// Container holds the assembled adapters and application services.
type Container struct {
	Store     *postgres.Store
	Filestore *filestore.Store

	Ingester       *app.Ingester
	Batches        *app.BatchService
	Extraction     *app.ExtractionService
	Classification *app.ClassificationService
	Analysis       *app.AnalysisService
	Filing         *app.FilingService
	Assembler      *app.DocumentAssembler
	Publish        *app.PublishService
	Review         *app.ReviewService
	Indexing       *app.IndexingService
	Search         *app.SearchService
	Cleanup        *app.CleanupService
	Categories     *app.CategoryService
	Discard        *app.DiscardService
	Views          *app.ViewService

	// Rule is the routing rule built from configuration, used for filing.
	Rule domain.RoutingRule

	// DestinationRoot is the filesystem root published documents are filed
	// under, exposed so the HTTP layer can serve filed files.
	DestinationRoot string

	cfg config.Config
}

// New builds the container from configuration.
func New(ctx context.Context, cfg config.Config) (*Container, error) {
	store, err := postgres.Open(ctx, postgres.Config{
		URL:      cfg.Database.URL,
		MaxConns: int32(cfg.Database.MaxConns),
	})
	if err != nil {
		return nil, fmt.Errorf("container: open database: %w", err)
	}
	if cfg.Database.Migrations {
		if err := store.Migrate(ctx); err != nil {
			store.Close()
			return nil, fmt.Errorf("container: migrate: %w", err)
		}
	}

	fsStore, err := filestore.New(cfg.Storage.Root)
	if err != nil {
		store.Close()
		return nil, fmt.Errorf("container: filestore: %w", err)
	}

	renderer, err := tesseract.NewRenderer()
	if err != nil {
		store.Close()
		return nil, fmt.Errorf("container: renderer: %w", err)
	}
	ocr, err := tesseract.NewExtractor()
	if err != nil {
		store.Close()
		return nil, fmt.Errorf("container: ocr: %w", err)
	}

	classifier := newClassifier(cfg.AI)

	scanner := local.New()
	fsFiler := filer.New()

	rule := domain.RoutingRule{
		DestinationRoot:         cfg.Routing.DestinationRoot,
		PathTemplate:            cfg.Routing.PathTemplate,
		CategoryDestinationRoot: cfg.Routing.CategoryDestinationRoot,
		CategoryPathTemplate:    cfg.Routing.CategoryPathTemplate,
		CategoryViewMode:        cfg.Routing.CategoryViewMode,
	}

	ingester := &app.Ingester{
		Sources:      store.Sources(),
		Scanner:      scanner,
		Opener:       scanner,
		Archiver:     scanner,
		Assets:       fsStore,
		AssetRecords: store.Assets(),
		Ingestions:   store.Ingestions(),
		Batches:      store.Batches(),
	}

	extraction := &app.ExtractionService{
		Assets:    fsStore,
		PDF:       pdfcpu.New(),
		Renderer:  renderer,
		OCR:       ocr,
		Pages:     store.Pages(),
		Languages: cfg.OCR.Languages,
	}

	categories := &app.CategoryService{Categories: store.Categories()}

	classification := &app.ClassificationService{
		Classifier:    classifier,
		Model:         cfg.AI.Model,
		PromptVersion: promptVersion,
		Categories:    categories,
		Entities:      store.Entities(),
		MinConfidence: cfg.AI.MinConfidence,
	}

	reconstruction := &app.ReconstructionService{
		Reconstructor: classifier,
	}

	var embedder ports.Embedder
	if cfg.AI.EmbeddingModel != "" {
		embedder = classifier
	}
	indexing := &app.IndexingService{
		Search:     store.Search(),
		Embedder:   embedder,
		EmbedModel: cfg.AI.EmbeddingModel,
	}

	analysis := &app.AnalysisService{
		Batches:         store.Batches(),
		Extraction:      extraction,
		Reconstruct:     reconstruction,
		Classification:  classification,
		Entities:        store.Entities(),
		Documents:       store.Documents(),
		Classifications: store.Classifications(),
		Indexing:        indexing,
	}

	views := &app.ViewService{
		Documents:  store.Documents(),
		Entities:   store.Entities(),
		Categories: categories,
		Filer:      fsFiler,
		Entries:    store.ViewEntries(),
		Lock:       store.TryViewLock,
	}

	filing := &app.FilingService{
		Assets: fsStore,
		Filer:  fsFiler,
		Views:  views,
	}

	assembler := &app.DocumentAssembler{
		Assets:       fsStore,
		AssetRecords: store.Assets(),
		Pages:        store.Pages(),
		PDF:          pdfcpu.New(),
	}

	publish := &app.PublishService{
		Batches:    store.Batches(),
		Documents:  store.Documents(),
		Entities:   store.Entities(),
		Assembler:  assembler,
		Filing:     filing,
		Categories: categories,
		Rule:       rule,
	}

	review := &app.ReviewService{Documents: store.Documents()}

	discard := &app.DiscardService{Documents: store.Documents()}

	search := &app.SearchService{
		Repo:      store.Search(),
		Documents: store.Documents(),
		Entities:  store.Entities(),
		Embedder:  embedder,
	}

	cleanup := &app.CleanupService{
		Assets:        fsStore,
		AssetRecords:  store.Assets(),
		Sources:       store.Sources(),
		Archiver:      scanner,
		RetentionDays: cfg.Retention.Days,
	}

	return &Container{
		Store:           store,
		Filestore:       fsStore,
		Ingester:        ingester,
		Batches:         &app.BatchService{Batches: store.Batches()},
		Extraction:      extraction,
		Classification:  classification,
		Analysis:        analysis,
		Filing:          filing,
		Assembler:       assembler,
		Publish:         publish,
		Review:          review,
		Indexing:        indexing,
		Search:          search,
		Cleanup:         cleanup,
		Categories:      categories,
		Discard:         discard,
		Views:           views,
		Rule:            rule,
		DestinationRoot: cfg.Routing.DestinationRoot,
		cfg:             cfg,
	}, nil
}

// newClassifier builds the AI classifier adapter, choosing the embed endpoint
// and model when configured.
func newClassifier(cfg config.AIConfig) *ollama.Client {
	var c *ollama.Client
	if cfg.EmbeddingModel != "" {
		c = ollama.NewWithEmbedEndpoint(cfg.BaseURL, cfg.Model, cfg.EmbeddingBaseURL, cfg.EmbeddingModel)
	} else {
		c = ollama.New(cfg.BaseURL, cfg.Model)
	}
	c.SetTimeout(cfg.Timeout.Std())
	return c
}

// Close releases resources held by the container.
func (c *Container) Close() {
	if c.Store != nil {
		c.Store.Close()
	}
}

// SeedSources upserts the sources declared in configuration into the database.
// Sources are matched by name so re-seeding is idempotent and preserves IDs.
func (c *Container) SeedSources(ctx context.Context) error {
	existing, err := c.Store.Sources().List(ctx)
	if err != nil {
		return fmt.Errorf("container: list sources: %w", err)
	}
	byName := make(map[string]domain.Source, len(existing))
	for _, s := range existing {
		byName[s.Name] = s
	}

	for _, sc := range c.cfg.Sources {
		src := sourceFromConfig(sc)
		if cur, ok := byName[src.Name]; ok {
			src.ID = cur.ID // preserve the id across re-seeds
		}
		if _, err := c.Store.Sources().Save(ctx, src); err != nil {
			return fmt.Errorf("container: seed source %q: %w", src.Name, err)
		}
	}
	return nil
}

// sourceFromConfig converts a configured source into the domain form. The ID is
// assigned fresh here; SeedSources overwrites it when matching an existing
// source by name.
func sourceFromConfig(sc config.SourceConfig) domain.Source {
	return domain.Source{
		ID:           domain.NewID(),
		Name:         sc.Name,
		Kind:         domain.SourceKind(sc.Kind),
		Path:         sc.Path,
		PollInterval: sc.PollInterval.Std(),
		Patterns: domain.IncludeExclude{
			Include:   sc.Include,
			Exclude:   sc.Exclude,
			Recursive: sc.Recursive,
		},
		CopyMode:      domain.CopyMode(sc.CopyMode),
		ScanBatchMode: sc.ScanBatchMode,
	}
}

// promptVersion is the classification prompt version recorded on proposals.
const promptVersion = "doko.classify.v3"
