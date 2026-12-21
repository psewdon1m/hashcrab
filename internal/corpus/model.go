package corpus

type Manifest struct {
	Schema             string         `json:"schema"`
	ExperimentID       string         `json:"experimentId"`
	ProtocolVersion    string         `json:"protocolVersion"`
	SeedVersion        string         `json:"seedVersion"`
	GeneratorVersion   string         `json:"generatorVersion"`
	SnapshotVersion    string         `json:"snapshotVersion"`
	PlannedPublishedAt string         `json:"plannedPublishedAt"`
	LLMSTxtEnabled     bool           `json:"llmsTxtEnabled"`
	Sites              []ManifestSite `json:"sites"`
	Pages              []Page         `json:"pages"`
	ManifestHash       string         `json:"manifestHash"`
}

type ManifestSite struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	TopicType      string `json:"topicType"`
	Language       string `json:"language"`
	PublicHostname string `json:"publicHostname"`
	AgentHostname  string `json:"agentHostname"`
	Author         string `json:"author"`
}

type Page struct {
	ID                string            `json:"id"`
	SiteID            string            `json:"siteId"`
	StableID          string            `json:"stableId"`
	CanonicalPath     string            `json:"canonicalPath"`
	CanonicalURL      string            `json:"canonicalUrl"`
	HubID             string            `json:"hubId,omitempty"`
	PageType          string            `json:"pageType"`
	ComplexityTier    string            `json:"complexityTier,omitempty"`
	PublicationBatch  string            `json:"publicationBatch,omitempty"`
	Title             string            `json:"title"`
	Description       string            `json:"description"`
	TreatmentID       string            `json:"treatmentId,omitempty"`
	StratumID         string            `json:"stratumId,omitempty"`
	AssignmentHash    string            `json:"assignmentHash,omitempty"`
	PublishedAt       string            `json:"publishedAt"`
	ContentModifiedAt string            `json:"contentModifiedAt"`
	CanonicalHash     string            `json:"canonicalHash"`
	Artifacts         map[string]string `json:"artifacts"`
}

type Assignment struct {
	PageID         string
	StratumID      string
	TreatmentID    string
	AssignmentHash string
}
