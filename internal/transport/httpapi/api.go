// Package httpapi exposes Doko's application services as a JSON REST API,
// consumed by the Web UI and (in client mode) the CLI.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/kmetaxas/doko/internal/app"
	"github.com/kmetaxas/doko/internal/container"
	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// Register mounts the API routes on the router.
func Register(e *echo.Echo, c *container.Container) {
	api := e.Group("/api")

	api.GET("/sources", listSources(c))
	api.DELETE("/sources/:id", deleteSource(c))
	api.POST("/sources/:id/ingest", ingestSource(c))
	api.GET("/entities", listEntities(c))
	api.POST("/entities", addEntity(c))
	api.GET("/batches", listBatches(c))
	api.GET("/batches/:id", getBatch(c))
	api.POST("/batches/:id/finish", finishBatch(c))
	api.POST("/batches/:id/analyze", analyzeBatch(c))
	api.POST("/batches/:id/approve", approveBatch(c))
	api.POST("/batches/:id/reopen", reopenBatch(c))
	api.POST("/documents/:id/review", reviewDocument(c))
	api.DELETE("/documents/:id", discardDocument(c))
	api.GET("/documents/:id", getDocument(c))
	api.GET("/documents/:id/file", getDocumentFile(c))
	api.GET("/search", searchDocuments(c))
	api.GET("/categories", listCategories(c))
	api.POST("/categories", createCategory(c))
	api.PATCH("/categories/:id", updateCategory(c))
	api.DELETE("/categories/:id", deleteCategory(c))
}

// --- response types ---

type sourceJSON struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	Path          string `json:"path"`
	ScanBatchMode bool   `json:"scan_batch_mode"`
}

type entityJSON struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type batchJSON struct {
	ID       string   `json:"id"`
	Status   string   `json:"status"`
	SourceID string   `json:"source_id"`
	Notes    []string `json:"notes"`
	Files    int      `json:"files"`
	// FileNames are the source paths of the scans ingested into the batch, so
	// the UI can show what is about to be analyzed before documents exist.
	FileNames []string       `json:"file_names,omitempty"`
	Documents []documentJSON `json:"documents,omitempty"`
}

type documentJSON struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Status       string `json:"status"`
	DocumentType string `json:"document_type"`
	Entity       string `json:"entity"`
	Date         string `json:"date"`
	Issuer       string `json:"issuer"`
	Description  string `json:"description,omitempty"`
	CategoryID   string `json:"category_id"`
	Category     string `json:"category"`
	Pages        int    `json:"pages"`
}

type countJSON struct {
	Documents int      `json:"documents"`
	Filed     int      `json:"filed"`
	Skipped   int      `json:"skipped"`
	Uncertain []string `json:"uncertain,omitempty"`
	// SkippedNoOwner counts documents skipped because no owner was assigned.
	SkippedNoOwner int `json:"skipped_no_owner,omitempty"`
	// SkippedNoPages counts documents skipped because their revision has no
	// pages.
	SkippedNoPages int `json:"skipped_no_pages,omitempty"`
	// Failed counts documents whose filing errored; their operations remain
	// active and a publish retry recovers them.
	Failed int `json:"failed,omitempty"`
	// Conflicts counts documents whose destination already held a foreign
	// file; they need operator attention before a retry.
	Conflicts int `json:"conflicts,omitempty"`
}

type ingestJSON struct {
	Scanned  int `json:"scanned"`
	Ingested int `json:"ingested"`
}

// --- helpers ---

func errJSON(err error) error {
	return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
}

func parseBatchID(c echo.Context) (domain.ID, error) {
	id, err := domain.ParseID(c.Param("id"))
	if err != nil {
		return "", echo.NewHTTPError(http.StatusBadRequest, "invalid batch id")
	}
	return id, nil
}

// --- handlers ---

func listSources(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		sources, err := c.Store.Sources().List(ctx.Request().Context())
		if err != nil {
			return errJSON(err)
		}
		out := make([]sourceJSON, 0, len(sources))
		for _, s := range sources {
			out = append(out, sourceJSON{ID: string(s.ID), Name: s.Name, Kind: string(s.Kind), Path: s.Path, ScanBatchMode: s.ScanBatchMode})
		}
		return ctx.JSON(http.StatusOK, out)
	}
}

func listEntities(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		entities, err := c.Store.Entities().List(ctx.Request().Context())
		if err != nil {
			return errJSON(err)
		}
		out := make([]entityJSON, 0, len(entities))
		for _, e := range entities {
			out = append(out, entityJSON{ID: string(e.ID), Kind: string(e.Kind), Name: e.Name})
		}
		return ctx.JSON(http.StatusOK, out)
	}
}

type entityRequest struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

func addEntity(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		var req entityRequest
		if err := ctx.Bind(&req); err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			return echo.NewHTTPError(http.StatusBadRequest, "name is required")
		}
		kind := domain.EntityKind(req.Kind)
		if kind != domain.EntityPerson && kind != domain.EntityCompany {
			return echo.NewHTTPError(http.StatusBadRequest, "kind must be person or company")
		}

		entity, err := c.Store.Entities().Save(ctx.Request().Context(), domain.Entity{
			ID:        domain.NewID(),
			Kind:      kind,
			Name:      name,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		})
		if err != nil {
			return errJSON(err)
		}
		return ctx.JSON(http.StatusOK, entityJSON{ID: string(entity.ID), Kind: string(entity.Kind), Name: entity.Name})
	}
}

func deleteSource(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := domain.ParseID(ctx.Param("id"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid source id")
		}
		if err := c.Store.Sources().Delete(ctx.Request().Context(), id); err != nil {
			return errJSON(err)
		}
		return ctx.NoContent(http.StatusNoContent)
	}
}

func ingestSource(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := domain.ParseID(ctx.Param("id"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid source id")
		}
		result, err := c.Ingester.IngestSource(ctx.Request().Context(), id)
		if err != nil {
			return errJSON(err)
		}
		return ctx.JSON(http.StatusOK, ingestJSON{Scanned: result.Scanned, Ingested: result.Ingested})
	}
}

func listBatches(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		batches, err := c.Store.Batches().List(ctx.Request().Context())
		if err != nil {
			return errJSON(err)
		}
		out := make([]batchJSON, 0, len(batches))
		for _, b := range batches {
			row := batchJSON{ID: string(b.ID), Status: string(b.Status), SourceID: string(b.SourceID), Notes: b.Notes}
			if assets, err := c.Store.Batches().Assets(ctx.Request().Context(), b.ID); err == nil {
				row.Files = len(assets)
			}
			out = append(out, row)
		}
		return ctx.JSON(http.StatusOK, out)
	}
}

func getBatch(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := parseBatchID(ctx)
		if err != nil {
			return err
		}
		batch, err := c.Store.Batches().Get(ctx.Request().Context(), id)
		if err != nil {
			return errJSON(err)
		}

		out := batchJSON{ID: string(batch.ID), Status: string(batch.Status), SourceID: string(batch.SourceID), Notes: batch.Notes}

		if assets, err := c.Store.Batches().Assets(ctx.Request().Context(), id); err == nil {
			out.Files = len(assets)
		}
		if names, err := c.Store.Batches().FileNames(ctx.Request().Context(), id); err == nil {
			out.FileNames = names
		}

		docs, err := c.Store.Documents().ListByBatch(ctx.Request().Context(), id)
		if err != nil {
			return errJSON(err)
		}
		for _, doc := range docs {
			dj := documentJSON{ID: string(doc.ID), Title: doc.Title, Status: string(doc.Status)}
			if rev, err := c.Store.Documents().LatestRevision(ctx.Request().Context(), doc.ID); err == nil {
				dj.DocumentType = rev.Metadata.DocumentType
				dj.Issuer = rev.Metadata.Issuer
				dj.Description = rev.Metadata.Description
				dj.Pages = len(rev.PageRefs)
				if rev.Metadata.DocumentDate != nil {
					dj.Date = rev.Metadata.DocumentDate.Format("2006-01-02")
				}
				if rev.Metadata.EntityID != "" {
					if e, err := c.Store.Entities().Get(ctx.Request().Context(), rev.Metadata.EntityID); err == nil {
						dj.Entity = e.Name
					}
				}
				if rev.Metadata.CategoryID != "" {
					dj.CategoryID = string(rev.Metadata.CategoryID)
					if path, err := c.Categories.Path(ctx.Request().Context(), rev.Metadata.CategoryID); err == nil {
						dj.Category = path
					}
				}
			}
			out.Documents = append(out.Documents, dj)
		}
		return ctx.JSON(http.StatusOK, out)
	}
}

func finishBatch(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := parseBatchID(ctx)
		if err != nil {
			return err
		}
		batch, err := c.Batches.Finish(ctx.Request().Context(), id)
		if err != nil {
			return errJSON(err)
		}
		return ctx.JSON(http.StatusOK, batchJSON{ID: string(batch.ID), Status: string(batch.Status)})
	}
}

func analyzeBatch(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := parseBatchID(ctx)
		if err != nil {
			return err
		}
		result, err := c.Analysis.AnalyzeBatch(context.Background(), id)
		if err != nil {
			return errJSON(err)
		}
		return ctx.JSON(http.StatusOK, countJSON{Documents: result.Documents, Uncertain: result.Uncertain})
	}
}

func approveBatch(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := parseBatchID(ctx)
		if err != nil {
			return err
		}
		result, err := c.Publish.ApproveAndPublish(ctx.Request().Context(), id)
		if err != nil {
			return errJSON(err)
		}
		return ctx.JSON(http.StatusOK, countJSON{
			Filed:          result.Filed,
			Skipped:        result.Skipped,
			SkippedNoOwner: result.SkippedNoOwner,
			SkippedNoPages: result.SkippedNoPages,
			Failed:         result.Failed,
			Conflicts:      result.Conflicts,
		})
	}
}

func reopenBatch(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := parseBatchID(ctx)
		if err != nil {
			return err
		}
		batch, err := c.Batches.Reopen(ctx.Request().Context(), id)
		if err != nil {
			return errJSON(err)
		}
		return ctx.JSON(http.StatusOK, batchJSON{ID: string(batch.ID), Status: string(batch.Status)})
	}
}

// reviewRequest is the body for POST /documents/:id/review. All fields are
// optional; empty values leave the existing classification unchanged.
type reviewRequest struct {
	EntityID     string `json:"entity_id"`
	CategoryID   string `json:"category_id"`
	DocumentType string `json:"document_type"`
	Issuer       string `json:"issuer"`
	Date         string `json:"date"`
}

func reviewDocument(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := domain.ParseID(ctx.Param("id"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid document id")
		}

		var req reviewRequest
		if err := ctx.Bind(&req); err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
		}

		var correction app.ReviewCorrection
		if req.EntityID != "" {
			entityID, err := domain.ParseID(req.EntityID)
			if err != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "invalid entity_id")
			}
			correction.EntityID = entityID
		}
		if req.CategoryID != "" {
			categoryID, err := domain.ParseID(req.CategoryID)
			if err != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "invalid category_id")
			}
			correction.CategoryID = categoryID
		}
		correction.DocumentType = req.DocumentType
		correction.Issuer = req.Issuer
		if req.Date != "" {
			d, err := time.Parse("2006-01-02", req.Date)
			if err != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "invalid date (want YYYY-MM-DD)")
			}
			correction.DocumentDate = &d
		}

		doc, err := c.Review.Review(ctx.Request().Context(), id, correction)
		if err != nil {
			return errJSON(err)
		}
		return ctx.JSON(http.StatusOK, documentJSON{ID: string(doc.ID), Status: string(doc.Status), Title: doc.Title})
	}
}

// discardDocument deletes a non-filed document (e.g. an empty reconstruction
// artifact) so it no longer holds the batch open. Filed documents are refused.
func discardDocument(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := domain.ParseID(ctx.Param("id"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid document id")
		}

		doc, err := c.Discard.Discard(ctx.Request().Context(), id)
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return echo.NewHTTPError(http.StatusNotFound, "document not found")
			}
			return echo.NewHTTPError(http.StatusConflict, err.Error())
		}
		return ctx.JSON(http.StatusOK, documentJSON{ID: string(doc.ID), Status: string(doc.Status), Title: doc.Title})
	}
}

// searchHitJSON is a search result row.
type searchHitJSON struct {
	DocumentID   string `json:"document_id"`
	Kind         string `json:"kind"`
	Snippet      string `json:"snippet"`
	Title        string `json:"title"`
	DocumentType string `json:"document_type"`
	EntityName   string `json:"entity"`
	FiledPath    string `json:"filed_path,omitempty"`
	// FileState is the filed file's lazily-observed availability: "ok",
	// "missing", "inaccessible", "content_changed", or "unknown" for
	// documents filed before storage references existed. Empty when the
	// hit is not a filed document.
	FileState string   `json:"file_state,omitempty"`
	PageRefs  []string `json:"page_refs"`
}

func searchDocuments(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		query := strings.TrimSpace(ctx.QueryParam("q"))
		if query == "" {
			return ctx.JSON(http.StatusOK, []searchHitJSON{})
		}

		limit := 20
		if raw := ctx.QueryParam("limit"); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				limit = n
			}
		}

		filter := ports.SearchFilter{
			EntityID:     domain.ID(strings.TrimSpace(ctx.QueryParam("entity"))),
			DocumentType: strings.TrimSpace(ctx.QueryParam("type")),
		}
		mode := ports.SearchMode(strings.TrimSpace(ctx.QueryParam("mode")))

		hits, err := c.Search.Search(ctx.Request().Context(), query, filter, mode, limit)
		if err != nil {
			return errJSON(err)
		}

		out := make([]searchHitJSON, 0, len(hits))
		for _, h := range hits {
			refs := make([]string, len(h.PageRefs))
			for i, r := range h.PageRefs {
				refs[i] = string(r)
			}
			row := searchHitJSON{
				DocumentID:   string(h.DocumentID),
				Kind:         string(h.Kind),
				Snippet:      h.Snippet,
				Title:        h.Title,
				DocumentType: h.DocumentType,
				EntityName:   h.EntityName,
				FiledPath:    h.FiledPath,
				PageRefs:     refs,
			}
			if row.FiledPath != "" && h.DocumentID != "" {
				// The observed availability decides whether the link
				// leads anywhere; it is one primary-key lookup per filed
				// hit and the search limit bounds the count.
				row.FileState = filedFileState(ctx.Request().Context(), c.Store.Locations(), h.DocumentID)
			}
			out = append(out, row)
		}
		return ctx.JSON(http.StatusOK, out)
	}
}

// filedFileState resolves a filed document's availability: the
// lazily-observed location state when the document has a storage reference,
// or "unknown" for documents filed before storage references existed. The
// retrieval endpoint re-validates on every open; this state is the last
// observation, not a guarantee.
func filedFileState(ctx context.Context, locations ports.LocationRepository, documentID domain.ID) string {
	loc, err := locations.Get(ctx, documentID)
	if err != nil {
		return "unknown"
	}
	return string(loc.State)
}

// documentDetailJSON is the full detail of one document.
type documentDetailJSON struct {
	ID            string         `json:"id"`
	BatchID       string         `json:"batch_id"`
	Title         string         `json:"title"`
	Status        string         `json:"status"`
	DocumentType  string         `json:"document_type,omitempty"`
	Issuer        string         `json:"issuer,omitempty"`
	Date          string         `json:"date,omitempty"`
	Entity        string         `json:"entity,omitempty"`
	Description   string         `json:"description,omitempty"`
	Language      string         `json:"language,omitempty"`
	TaxYear       int            `json:"tax_year"`
	CoveredPeriod string         `json:"covered_period,omitempty"`
	References    []string       `json:"references"`
	Extra         map[string]any `json:"extra,omitempty"`
	Pages         int            `json:"pages"`
	FiledPath     string         `json:"filed_path,omitempty"`
	// FileState is the filed file's availability; see searchHitJSON.
	FileState string         `json:"file_state,omitempty"`
	PageTexts []pageTextJSON `json:"page_texts,omitempty"`
}

// pageTextJSON is the extracted/OCR'd content of a single page within a
// document, in the document's page order.
type pageTextJSON struct {
	Number     int     `json:"number"`
	Text       string  `json:"text"`
	Blank      bool    `json:"blank"`
	Confidence float64 `json:"confidence,omitempty"`
}

// getDocument returns the full detail of a single document, resolved from its
// latest revision metadata and entity name.
func getDocument(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := domain.ParseID(ctx.Param("id"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid document id")
		}

		doc, err := c.Store.Documents().Get(ctx.Request().Context(), id)
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return echo.NewHTTPError(http.StatusNotFound, "document not found")
			}
			return errJSON(err)
		}

		out := documentDetailJSON{
			ID:         string(doc.ID),
			BatchID:    string(doc.BatchID),
			Title:      doc.Title,
			Status:     string(doc.Status),
			References: []string{},
		}
		if doc.Status == domain.DocumentFiled {
			out.FiledPath = doc.FiledPath
			// The location record is destination-neutral and survives
			// renames at the destination; prefer its last known path and
			// surface the observed availability.
			if loc, err := c.Store.Locations().Get(ctx.Request().Context(), id); err == nil {
				if loc.LastKnownPath != "" {
					out.FiledPath = loc.LastKnownPath
				}
				out.FileState = string(loc.State)
			} else if doc.FiledPath != "" {
				out.FileState = "unknown" // filed before storage references existed
			}
		}

		if rev, err := c.Store.Documents().LatestRevision(ctx.Request().Context(), id); err == nil {
			meta := rev.Metadata
			out.DocumentType = meta.DocumentType
			out.Issuer = meta.Issuer
			out.Description = meta.Description
			out.Language = meta.Language
			out.TaxYear = meta.TaxYear
			if len(meta.References) > 0 {
				out.References = meta.References
			}
			out.Pages = len(rev.PageRefs)
			if meta.DocumentDate != nil {
				out.Date = meta.DocumentDate.Format("2006-01-02")
			}
			if meta.CoveredPeriod != nil {
				out.CoveredPeriod = meta.CoveredPeriod.Start.Format("2006-01")
			}
			if meta.EntityID != "" {
				if e, err := c.Store.Entities().Get(ctx.Request().Context(), meta.EntityID); err == nil {
					out.Entity = e.Name
				}
			}
			if len(rev.Extra) > 0 {
				out.Extra = rev.Extra
			}
			if pageTexts, err := resolvePageTexts(ctx.Request().Context(), c.Store.Pages(), rev.PageRefs); err == nil {
				out.PageTexts = pageTexts
			}
		}
		return ctx.JSON(http.StatusOK, out)
	}
}

// resolvePageTexts loads the OCR'd text for each page referenced by a
// document revision, preserving the order of refs. Pages that no longer exist
// (ports.ErrNotFound) are skipped defensively so a missing page does not fail
// the whole document detail request.
func resolvePageTexts(ctx context.Context, pages ports.SourcePageRepository, refs []domain.PageRef) ([]pageTextJSON, error) {
	out := make([]pageTextJSON, 0, len(refs))
	for i, ref := range refs {
		page, err := pages.Get(ctx, ref.PageID)
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				continue
			}
			return nil, err
		}
		out = append(out, pageTextJSON{
			Number:     i + 1,
			Text:       page.Text,
			Blank:      page.Blank,
			Confidence: page.Confidence,
		})
	}
	return out, nil
}

// getDocumentFile serves the filed PDF of a document, inline. Retrieval goes
// through the destination-neutral storage reference; no local path is joined
// here, and remote destinations stream through the adapter.
func getDocumentFile(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := domain.ParseID(ctx.Param("id"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid document id")
		}

		file, err := c.DocumentFiles.Open(ctx.Request().Context(), id)
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return echo.NewHTTPError(http.StatusNotFound, "filed document not found")
			}
			return errJSON(err)
		}
		defer file.Content.Close()

		ctx.Response().Header().Set(echo.HeaderContentType, "application/pdf")
		ctx.Response().Header().Set("Content-Disposition",
			fmt.Sprintf(`inline; filename=%q`, file.Name))
		if file.Size > 0 {
			ctx.Response().Header().Set(echo.HeaderContentLength, strconv.FormatInt(file.Size, 10))
		}
		if file.Location.State == domain.LocationContentChanged {
			// The destination's bytes differ from what Doko published:
			// Doko's extracted text and metadata may be stale. Surface it
			// so clients can warn, never silently serve as if consistent.
			ctx.Response().Header().Set("X-Doko-Content-Changed", "true")
		}
		_, err = io.Copy(ctx.Response(), file.Content)
		if err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed streaming document")
		}
		return nil
	}
}

// categoryJSON is a category with its nested path.
type categoryJSON struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ParentID string `json:"parent_id"`
	Path     string `json:"path"`
}

// categoryRequest is the body for creating or updating a category.
type categoryRequest struct {
	Name     string `json:"name"`
	ParentID string `json:"parent_id"`
}

func listCategories(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		categories, err := c.Categories.WithPaths(ctx.Request().Context())
		if err != nil {
			return errJSON(err)
		}
		out := make([]categoryJSON, 0, len(categories))
		for _, cat := range categories {
			out = append(out, categoryJSON{ID: string(cat.ID), Name: cat.Name, ParentID: string(cat.ParentID), Path: cat.Path})
		}
		return ctx.JSON(http.StatusOK, out)
	}
}

func createCategory(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		var req categoryRequest
		if err := ctx.Bind(&req); err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			return echo.NewHTTPError(http.StatusBadRequest, "name is required")
		}
		category, err := c.Categories.Create(ctx.Request().Context(), domain.Category{
			ID:       domain.NewID(),
			Name:     name,
			ParentID: domain.ID(strings.TrimSpace(req.ParentID)),
		})
		if err != nil {
			return errJSON(err)
		}
		return ctx.JSON(http.StatusOK, categoryJSON{ID: string(category.ID), Name: category.Name, ParentID: string(category.ParentID)})
	}
}

func updateCategory(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := domain.ParseID(ctx.Param("id"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid category id")
		}
		var req categoryRequest
		if err := ctx.Bind(&req); err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			return echo.NewHTTPError(http.StatusBadRequest, "name is required")
		}
		if err := c.Categories.Update(ctx.Request().Context(), domain.Category{
			ID:       id,
			Name:     name,
			ParentID: domain.ID(strings.TrimSpace(req.ParentID)),
		}); err != nil {
			return errJSON(err)
		}
		return ctx.JSON(http.StatusOK, categoryJSON{ID: string(id), Name: name, ParentID: strings.TrimSpace(req.ParentID)})
	}
}

func deleteCategory(c *container.Container) echo.HandlerFunc {
	return func(ctx echo.Context) error {
		id, err := domain.ParseID(ctx.Param("id"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid category id")
		}
		if err := c.Categories.Delete(ctx.Request().Context(), id); err != nil {
			return errJSON(err)
		}
		return ctx.NoContent(http.StatusNoContent)
	}
}
