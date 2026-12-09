package domain

// ChunkKind distinguishes extracted page content from AI-generated summary.
// Generated descriptions stay distinguishable from source text so an
// inaccurate summary cannot masquerade as documentary evidence.
type ChunkKind string

const (
	// ChunkPage is a chunk holding one page's extracted text.
	ChunkPage ChunkKind = "page"
	// ChunkSummary is a chunk holding the AI title and description.
	ChunkSummary ChunkKind = "summary"
)

// Chunk is a searchable unit of a document: one page's text, or the AI title
// and description.
type Chunk struct {
	ID         ID
	DocumentID ID
	Kind       ChunkKind
	Index      int
	Text       string
	PageRefs   []ID
}

// Embedding is a dense vector for a chunk, tied to a specific model.
type Embedding struct {
	ChunkID    ID
	Model      string
	Dimensions int
	Vector     []float32
}

// SearchHit is one matching chunk with document context, returned by search.
type SearchHit struct {
	ChunkID    ID
	DocumentID ID
	Kind       ChunkKind
	PageRefs   []ID
	Snippet    string
	Rank       float64
	Title      string
	// DocumentType, EntityID, and EntityName are filled in by the search
	// service from the document's classification.
	DocumentType string
	EntityID     ID
	EntityName   string
	// FiledPath is the document's relative filed path, set when filed.
	FiledPath string
}
