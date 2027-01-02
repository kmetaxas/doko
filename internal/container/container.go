// Package container assembles Doko's adapters and application services from
// configuration. It is the single place where concrete implementations are
// chosen, shared by the CLI, REST API, and Web UI.
package container

import (
	"context"
	"fmt"
	"sync"

	"github.com/kmetaxas/doko/internal/adapters/ai/ollama"
	"github.com/kmetaxas/doko/internal/adapters/filer"
	"github.com/kmetaxas/doko/internal/adapters/filestore"
	"github.com/kmetaxas/doko/internal/adapters/ocr/tesseract"
	oc "github.com/kmetaxas/doko/internal/adapters/opencloud"
	"github.com/kmetaxas/doko/internal/adapters/pdf/pdfcpu"
	"github.com/kmetaxas/doko/internal/adapters/pdf/pdftotext"
	"github.com/kmetaxas/doko/internal/adapters/postgres"
	"github.com/kmetaxas/doko/internal/adapters/sources/local"
	ocsource "github.com/kmetaxas/doko/internal/adapters/sources/opencloud"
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
	DocumentFiles  *app.DocumentFileService

	// Rule is the routing rule built from configuration, used for filing.
	Rule domain.RoutingRule

	// DestinationRoot is the filesystem root published documents are filed
	// under, exposed so the HTTP layer can serve filed files. Empty for
	// remote filing destinations.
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

	// The embedded-text inspector is only needed when the policy prefers a
	// usable text layer over OCR.
	var textLayer ports.TextLayerInspector
	if cfg.OCR.TextLayerPolicy == config.TextLayerPreferEmbedded {
		textLayer, err = pdftotext.New()
		if err != nil {
			store.Close()
			return nil, fmt.Errorf("container: text layer inspector: %w", err)
		}
	}

	classifier := newClassifier(cfg.AI)

	registry := newConnectorRegistry(cfg)
	fsFiler := filer.New()
	fsDestination := filer.NewLocalDestination()

	rule, destinationRoot, activeDest, err := routingRule(cfg)
	if err != nil {
		store.Close()
		return nil, fmt.Errorf("container: filing destination: %w", err)
	}

	ingester := &app.Ingester{
		Sources:      store.Sources(),
		Connectors:   registry,
		Assets:       fsStore,
		AssetRecords: store.Assets(),
		Ingestions:   store.Ingestions(),
		Batches:      store.Batches(),
	}

	extraction := &app.ExtractionService{
		Assets:         fsStore,
		PDF:            pdfcpu.New(),
		Renderer:       renderer,
		OCR:            ocr,
		SearchOCR:      ocr,
		TextLayer:      textLayer,
		Pages:          store.Pages(),
		Languages:      cfg.OCR.Languages,
		PreferEmbedded: cfg.OCR.TextLayerPolicy == config.TextLayerPreferEmbedded,
		Searchable:     cfg.OCR.SearchablePDF,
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

	destinationService := &app.DestinationService{
		Registry:   store.Destinations(),
		ActiveID:   cfg.Filing.ID,
		ActiveDest: activeDest,
	}
	destinationAdapters := newDestinationAdapters(fsDestination, cfg)

	filing := &app.FilingService{
		Assets:     fsStore,
		Rule:       rule,
		Dests:      destinationService,
		Adapters:   destinationAdapters,
		Operations: store.Filings(),
		Views:      views,
	}

	documentFiles := &app.DocumentFileService{
		Documents:    store.Documents(),
		Locations:    store.Locations(),
		Destinations: destinationService,
		Adapters:     destinationAdapters,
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
		Connectors:    registry,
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
		DocumentFiles:   documentFiles,
		Rule:            rule,
		DestinationRoot: destinationRoot,
		cfg:             cfg,
	}, nil
}

// newDestinationAdapters builds the destination-adapter registry. The local
// adapter is always available so historical local documents stay retrievable
// regardless of the active destination; the opencloud adapter resolves its
// connection from the destination's (secret-free) locator, lazily, so a
// missing connection only affects that destination's documents.
func newDestinationAdapters(local ports.FileDestination, cfg config.Config) ports.DestinationAdapters {
	return &staticDestinationAdapters{
		local:  local,
		cfg:    cfg,
		remote: map[string]ports.FileDestination{},
	}
}

type staticDestinationAdapters struct {
	local ports.FileDestination
	cfg   config.Config
	mu    sync.Mutex
	// remote caches one destination adapter per connection name.
	remote map[string]ports.FileDestination
}

func (a *staticDestinationAdapters) For(ctx context.Context, dest domain.Destination) (ports.FileDestination, error) {
	switch dest.Kind {
	case domain.DestinationLocalFS:
		return a.local, nil
	case domain.DestinationOpenCloud:
		return a.remoteDestination(dest)
	default:
		return nil, fmt.Errorf("no file destination adapter for kind %q", dest.Kind)
	}
}

// remoteDestination resolves the opencloud destination adapter for the
// destination's connection, building it on first use.
func (a *staticDestinationAdapters) remoteDestination(dest domain.Destination) (ports.FileDestination, error) {
	connName := dest.Locator["connection"]
	if connName == "" {
		return nil, fmt.Errorf("destination %q has no connection in its locator", dest.ID)
	}
	conn, ok := a.cfg.Connections[connName]
	if !ok {
		return nil, fmt.Errorf("destination %q references undefined connection %q; historical documents filed there cannot be retrieved until it is configured again", dest.ID, connName)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if d, ok := a.remote[connName]; ok {
		return d, nil
	}
	auth, err := resolveConnectionAuth(conn)
	if err != nil {
		return nil, fmt.Errorf("connection %q: %w", connName, err)
	}
	client, err := oc.New(oc.Config{
		URL:            conn.URL,
		Auth:           auth,
		TLS:            oc.TLSConfig{CAFile: conn.TLS.CAFile, Insecure: conn.TLS.Insecure},
		RequestTimeout: conn.RequestTimeout.Std(),
		MaxFileBytes:   conn.MaxFileBytes,
	})
	if err != nil {
		return nil, fmt.Errorf("connection %q: %w", connName, err)
	}
	d := oc.NewDestination(client)
	a.remote[connName] = d
	return d, nil
}

// newConnectorRegistry builds the connector registry from configuration.
// Source kinds without a configured connector fail at lookup time, not at
// startup, so a partial configuration never keeps the server from starting.
// Secrets are resolved lazily at first use, not at startup.
func newConnectorRegistry(cfg config.Config) ports.ConnectorRegistry {
	return &staticRegistry{
		local:  local.New(),
		cfg:    cfg,
		remote: map[string]ports.Connector{},
	}
}

// staticRegistry selects connectors by source kind, building remote
// connectors per connection on first use.
type staticRegistry struct {
	local ports.Connector
	cfg   config.Config
	mu    sync.Mutex
	// remote caches one connector per connection name.
	remote map[string]ports.Connector
}

func (r *staticRegistry) For(ctx context.Context, src domain.Source) (ports.Connector, error) {
	switch src.Kind {
	case domain.SourceLocalFS:
		return r.local, nil
	case domain.SourceOpenCloud:
		return r.remoteConnector(src)
	default:
		return nil, fmt.Errorf("no connector for source kind %q", src.Kind)
	}
}

// remoteConnector resolves the source's connection and returns its
// connector, building it on first use.
func (r *staticRegistry) remoteConnector(src domain.Source) (ports.Connector, error) {
	connName := src.Settings[domain.SourceSettingConnection]
	conn, ok := r.cfg.Connections[connName]
	if !ok {
		return nil, fmt.Errorf("source %q references undefined connection %q", src.Name, connName)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.remote[connName]; ok {
		return c, nil
	}

	auth, err := resolveConnectionAuth(conn)
	if err != nil {
		return nil, fmt.Errorf("connection %q: %w", connName, err)
	}
	client, err := oc.New(oc.Config{
		URL:            conn.URL,
		Auth:           auth,
		TLS:            oc.TLSConfig{CAFile: conn.TLS.CAFile, Insecure: conn.TLS.Insecure},
		RequestTimeout: conn.RequestTimeout.Std(),
		MaxFileBytes:   conn.MaxFileBytes,
	})
	if err != nil {
		return nil, fmt.Errorf("connection %q: %w", connName, err)
	}
	c := ocsource.New(client)
	r.remote[connName] = c
	return c, nil
}

// resolveConnectionAuth resolves the configured authentication out of band.
func resolveConnectionAuth(conn config.ConnectionConfig) (oc.AuthConfig, error) {
	out := oc.AuthConfig{
		ClientID: conn.Auth.ClientID,
		TokenURL: conn.Auth.TokenURL,
		Scopes:   conn.Auth.Scopes,
	}
	switch config.ConnectionAuthType(conn.Auth.Type) {
	case config.AuthAppToken:
		token, err := conn.Auth.Token.Resolve()
		if err != nil {
			return oc.AuthConfig{}, err
		}
		out.Type = oc.AuthAppToken
		out.Username = conn.Auth.Username
		out.Token = token
	case config.AuthClientCredentials:
		secret, err := conn.Auth.ClientSecret.Resolve()
		if err != nil {
			return oc.AuthConfig{}, err
		}
		out.Type = oc.AuthClientCredentials
		out.ClientSecret = secret
	default:
		return oc.AuthConfig{}, fmt.Errorf("unsupported auth type %q", conn.Auth.Type)
	}
	return out, nil
}

// routingRule builds the routing rule, the destination root (for legacy HTTP
// serving), and the active destination from the filing configuration.
// Templates are destination-independent: they render the relative path; only
// the destination adapter gives it a physical location.
func routingRule(cfg config.Config) (domain.RoutingRule, string, domain.Destination, error) {
	rule := domain.RoutingRule{PathTemplate: cfg.Filing.PathTemplate}

	switch domain.DestinationKind(cfg.Filing.Type) {
	case domain.DestinationLocalFS:
		if cfg.Filing.LocalFS == nil {
			return rule, "", domain.Destination{}, fmt.Errorf("localfs destination requires localfs.root")
		}
		rule.DestinationRoot = cfg.Filing.LocalFS.Root
		if v := cfg.Filing.CategoryView; v != nil {
			rule.CategoryDestinationRoot = v.Root
			rule.CategoryPathTemplate = v.PathTemplate
			rule.CategoryViewMode = v.Mode
		}
		dest := domain.Destination{
			ID:      cfg.Filing.ID,
			Kind:    domain.DestinationLocalFS,
			Locator: map[string]string{"root": cfg.Filing.LocalFS.Root},
		}
		return rule, cfg.Filing.LocalFS.Root, dest, nil
	case domain.DestinationOpenCloud:
		// The opencloud filing destination lands with the destination
		// adapter; the rule still carries the templates and category view
		// is rejected by configuration validation for remote destinations.
		oc := cfg.Filing.OpenCloud
		conn, ok := cfg.Connections[oc.Connection]
		if !ok {
			return rule, "", domain.Destination{}, fmt.Errorf("opencloud destination connection %q is not defined", oc.Connection)
		}
		dest := domain.Destination{
			ID:   cfg.Filing.ID,
			Kind: domain.DestinationOpenCloud,
			Locator: map[string]string{
				"url":        conn.URL,
				"space_id":   oc.SpaceID,
				"path":       oc.Path,
				"connection": oc.Connection,
			},
		}
		return rule, "", dest, nil
	default:
		return rule, "", domain.Destination{}, fmt.Errorf("unknown filing destination type %q", cfg.Filing.Type)
	}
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
		src, err := sourceFromConfig(sc)
		if err != nil {
			return fmt.Errorf("container: seed source %q: %w", sc.Name, err)
		}
		if cur, ok := byName[src.Name]; ok {
			src.ID = cur.ID // preserve the id across re-seeds
		}
		if _, err := c.Store.Sources().Save(ctx, src); err != nil {
			return fmt.Errorf("container: seed source %q: %w", sc.Name, err)
		}
	}
	return nil
}

// sourceFromConfig converts a configured source into the domain form. The ID
// is assigned fresh here; SeedSources overwrites it when matching an existing
// source by name.
func sourceFromConfig(sc config.SourceConfig) (domain.Source, error) {
	src := domain.Source{
		ID:           domain.NewID(),
		Name:         sc.Name,
		Kind:         domain.SourceKind(sc.Type),
		PollInterval: sc.PollInterval.Std(),
		Patterns: domain.IncludeExclude{
			Include:   sc.Include,
			Exclude:   sc.Exclude,
			Recursive: sc.Recursive,
		},
		ScanBatchMode: sc.ScanBatchMode,
	}

	switch src.Kind {
	case domain.SourceLocalFS:
		if sc.LocalFS == nil {
			return domain.Source{}, fmt.Errorf("localfs block missing")
		}
		src.Path = sc.LocalFS.Path
	case domain.SourceOpenCloud:
		if sc.OpenCloud == nil {
			return domain.Source{}, fmt.Errorf("opencloud block missing")
		}
		src.Path = sc.OpenCloud.Path
		src.Settings = map[string]string{
			domain.SourceSettingConnection: sc.OpenCloud.Connection,
			domain.SourceSettingSpaceID:    sc.OpenCloud.SpaceID,
		}
	default:
		return domain.Source{}, fmt.Errorf("unknown source type %q", sc.Type)
	}

	switch domain.CompletionAction(sc.Completion.Action) {
	case domain.CompletionKeep, domain.CompletionArchive, domain.CompletionDelete:
		src.Completion = domain.SourceCompletion{
			Action:      domain.CompletionAction(sc.Completion.Action),
			ArchivePath: sc.Completion.ArchivePath,
		}
	case "":
		if src.Kind == domain.SourceOpenCloud {
			src.Completion = domain.SourceCompletion{Action: domain.CompletionKeep}
		} else {
			src.Completion = domain.SourceCompletion{Action: domain.CompletionArchive}
		}
	default:
		return domain.Source{}, fmt.Errorf("invalid completion action %q", sc.Completion.Action)
	}
	return src, nil
}

// SeedDestinations registers the configured filing destination in the
// destination registry. The registry keeps historical destinations
// resolvable; an id that changes meaning is rejected.
func (c *Container) SeedDestinations(ctx context.Context) error {
	f := c.cfg.Filing
	dest := domain.Destination{
		ID:   f.ID,
		Kind: domain.DestinationKind(f.Type),
	}

	switch dest.Kind {
	case domain.DestinationLocalFS:
		if f.LocalFS == nil {
			return fmt.Errorf("container: localfs destination requires localfs.root")
		}
		dest.Locator = map[string]string{"root": f.LocalFS.Root}
	case domain.DestinationOpenCloud:
		if f.OpenCloud == nil {
			return fmt.Errorf("container: opencloud destination requires the opencloud block")
		}
		conn, ok := c.cfg.Connections[f.OpenCloud.Connection]
		if !ok {
			return fmt.Errorf("container: opencloud destination connection %q is not defined", f.OpenCloud.Connection)
		}
		dest.Locator = map[string]string{
			"url":      conn.URL,
			"space_id": f.OpenCloud.SpaceID,
			"path":     f.OpenCloud.Path,
		}
	default:
		return fmt.Errorf("container: unknown destination type %q", f.Type)
	}

	if _, err := c.Store.Destinations().Upsert(ctx, dest); err != nil {
		return fmt.Errorf("container: register destination %q: %w", dest.ID, err)
	}
	return nil
}

// promptVersion is the classification prompt version recorded on proposals.
const promptVersion = "doko.classify.v3"
