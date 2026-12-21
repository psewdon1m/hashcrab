package corpus

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
)

const articleSchema = "hashcrab-article.v1"
const sourceSchema = "hashcrab-source.v1"
const reviewMethod = "independent-calculation.v3"
const auditKey = "hashcrab-stage03-deep-review-v1"

var articleID = regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$")
var sha256Pattern = regexp.MustCompile("^[0-9a-f]{64}$")

type EditorialArticle struct {
	Schema      string           `json:"schema"`
	ID          string           `json:"id"`
	SiteID      string           `json:"siteId"`
	HubID       string           `json:"hubId"`
	Language    string           `json:"language"`
	Path        string           `json:"path"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Question    string           `json:"question"`
	Answer      string           `json:"answer"`
	Snapshot    string           `json:"asOf"`
	Revision    string           `json:"revision"`
	Author      string           `json:"author"`
	Sections    []ArticleSection `json:"sections"`
	Limitations string           `json:"limitations"`
	Claims      []ArticleClaim   `json:"claims"`
	Review      ArticleReview    `json:"review"`
}

type ArticleSection struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	Text  string        `json:"text"`
	Table *ArticleTable `json:"table,omitempty"`
}

type ArticleTable struct {
	Caption string     `json:"caption"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

type ArticleClaim struct {
	ID      string      `json:"id"`
	Anchor  string      `json:"anchor"`
	Text    string      `json:"text"`
	Context string      `json:"context"`
	Inputs  []SourceRef `json:"inputs"`
}

type SourceRef struct {
	SourceID string `json:"sourceId"`
	Locator  string `json:"locator"`
}

type EditorialSource struct {
	Schema       string                     `json:"schema"`
	ID           string                     `json:"sourceId"`
	Publisher    string                     `json:"publisher"`
	Title        string                     `json:"title"`
	URL          string                     `json:"url"`
	Version      string                     `json:"version"`
	RetrievedAt  string                     `json:"retrievedAt"`
	Terms        string                     `json:"terms"`
	TermsURL     string                     `json:"termsUrl"`
	Attribution  string                     `json:"attribution"`
	Verification string                     `json:"verification"`
	OriginalHash string                     `json:"originalHash,omitempty"`
	FactsHash    string                     `json:"factsHash"`
	Facts        map[string]json.RawMessage `json:"facts"`
}

type ArticleReview struct {
	Status      string `json:"status"`
	Date        string `json:"date"`
	Method      string `json:"method"`
	Tool        string `json:"tool"`
	Result      string `json:"result"`
	Revision    string `json:"revision"`
	ContentHash string `json:"contentHash"`
	InputHash   string `json:"inputHash"`
}

type reviewReceipts struct {
	Schema  string          `json:"schema"`
	Reviews []reviewReceipt `json:"reviews"`
}

type reviewReceipt struct {
	ID          string `json:"id"`
	ContentHash string `json:"contentHash"`
	InputHash   string `json:"inputHash"`
	Method      string `json:"method"`
	Answer      string `json:"answer"`
	Limitations string `json:"limitations"`
}

func (record reviewReceipt) matches(a EditorialArticle) bool {
	return record.ID == a.ID && record.Method == a.Review.Method &&
		record.ContentHash == a.Review.ContentHash && record.InputHash == a.Review.InputHash &&
		record.Answer == a.Answer && record.Limitations == a.Limitations
}

type QualityIssue struct {
	Code   string `json:"code"`
	ID     string `json:"id,omitempty"`
	Detail string `json:"detail"`
}

type Complexity struct {
	Words    int    `json:"words"`
	Sections int    `json:"sections"`
	Tables   int    `json:"tables"`
	Sources  int    `json:"sources"`
	Score    int    `json:"score"`
	Tier     string `json:"tier"`
	Block    string `json:"block"`
}

type QualityReport struct {
	Schema            string                `json:"schema"`
	Mode              string                `json:"mode"`
	Publishable       bool                  `json:"publishable"`
	DecisionID        string                `json:"decisionId,omitempty"`
	DecisionHash      string                `json:"decisionHash,omitempty"`
	Articles          int                   `json:"articles"`
	SiteArticles      map[string]int        `json:"siteArticles"`
	Sources           int                   `json:"sources"`
	VerifiedReviews   int                   `json:"verifiedReviews"`
	ComplexityVersion string                `json:"complexityVersion,omitempty"`
	Complexity        map[string]Complexity `json:"complexity,omitempty"`
	DeepReview        map[string]string     `json:"deepReview,omitempty"`
	Similarity        SimilarityReport      `json:"similarity"`
	Issues            []QualityIssue        `json:"issues"`
}

type editorialInput struct {
	Articles map[string]EditorialArticle
	Sources  map[string]EditorialSource
	Report   QualityReport
}

type directions struct {
	Schema     string `json:"schema"`
	DecisionID string `json:"decisionId"`
	Status     string `json:"status"`
	Sites      []struct {
		ID        string `json:"siteId"`
		Name      string `json:"name"`
		TopicType string `json:"topicType"`
		Language  string `json:"language"`
		Hubs      []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"hubs"`
	} `json:"sites"`
}

func CheckContent(cfg config.Config) (QualityReport, error) {
	input, err := loadEditorial(cfg)
	return input.Report, err
}

func loadEditorial(cfg config.Config) (editorialInput, error) {
	input := editorialInput{
		Articles: map[string]EditorialArticle{},
		Sources:  map[string]EditorialSource{},
		Report:   QualityReport{Schema: "hashcrab-content-quality.v1", Mode: cfg.Content.EffectiveMode(), SiteArticles: map[string]int{}, Issues: []QualityIssue{}},
	}
	report := &input.Report
	if report.Mode == "fixture" {
		for _, site := range cfg.Sites {
			report.SiteArticles[site.ID] = 72
			report.Articles += 72
		}
		return input, nil
	}
	issue := func(code, id, detail string) {
		report.Issues = append(report.Issues, QualityIssue{code, id, detail})
	}
	dir := cfg.Content.Directory
	rawDirections, err := os.ReadFile(filepath.Join(dir, "directions.json"))
	if err != nil {
		issue("directions", "", err.Error())
	} else {
		var decision directions
		if err := json.Unmarshal(rawDirections, &decision); err != nil {
			issue("directions", "", err.Error())
		} else {
			report.DecisionID, report.DecisionHash = decision.DecisionID, digestBytes(rawDirections)
			if !matchesDirections(cfg, decision) {
				issue("directions", "", "configuration differs from approved directions")
			}
		}
	}
	var sources []EditorialSource
	if err := readStrictJSON(filepath.Join(dir, "sources.json"), &sources); err != nil {
		issue("sources", "", err.Error())
	}
	for _, source := range sources {
		if _, exists := input.Sources[source.ID]; exists {
			issue("duplicate-source", source.ID, "duplicate source ID")
		}
		if err := verifySource(source); err != nil {
			issue("source", source.ID, err.Error())
		} else {
			input.Sources[source.ID] = source
		}
	}
	report.Sources = len(input.Sources)
	var articles []EditorialArticle
	if err := readStrictJSON(filepath.Join(dir, "records.json"), &articles); err != nil {
		issue("records", "", err.Error())
	}
	var approved reviewReceipts
	receipts := map[string]reviewReceipt{}
	if err := readStrictJSON(filepath.Join(dir, "review-receipts.json"), &approved); err != nil {
		issue("review-receipts", "", err.Error())
	} else if approved.Schema != "hashcrab-review-receipts.v3" || len(approved.Reviews) != len(articles) {
		issue("review-receipts", "", "review version or receipt count differs from the corpus")
	}
	for _, receipt := range approved.Reviews {
		if _, ok := receipts[receipt.ID]; ok {
			issue("review-receipts", receipt.ID, "duplicate independent review receipt")
		}
		receipts[receipt.ID] = receipt
	}
	slices.SortFunc(articles, func(a, b EditorialArticle) int { return strings.Compare(a.ID, b.ID) })
	report.Articles = len(articles)
	if len(articles) != 216 {
		issue("article-count", "", "expected 216 accepted articles")
	}
	hubCounts := map[string]int{}
	titles := map[string]bool{}
	for _, article := range articles {
		if _, duplicate := input.Articles[article.ID]; duplicate {
			issue("duplicate-id", article.ID, "duplicate article ID")
		}
		input.Articles[article.ID] = article
		title := strings.ToLower(strings.TrimSpace(article.Title))
		if titles[title] {
			issue("duplicate-title", article.ID, "duplicate title")
		}
		titles[title] = true
		site, known := findSite(cfg, article.SiteID)
		if !known || !slices.ContainsFunc(site.Hubs, func(h config.HubConfig) bool { return h.ID == article.HubID }) ||
			article.Language != site.Language || article.Author != site.Author {
			issue("article-site", article.ID, "unknown site or hub, or mismatched language or author")
		}
		for _, problem := range verifyArticle(article, input.Sources) {
			issue(problem.Code, article.ID, problem.Detail)
		}
		if !receipts[article.ID].matches(article) {
			issue("stale-review-receipt", article.ID, "independent review receipt differs from this answer, limitation, or reviewed hash")
		} else if validEditorialReview(article, input.Sources) {
			report.VerifiedReviews++
		}
		hubCounts[article.SiteID+"/"+article.HubID]++
		report.SiteArticles[article.SiteID]++
	}
	for _, site := range cfg.Sites {
		for _, hub := range site.Hubs {
			key := site.ID + "/" + hub.ID
			if hubCounts[key] != 18 {
				issue("hub-count", key, fmt.Sprintf("expected 18 articles, received %d", hubCounts[key]))
			}
		}
	}
	report.ComplexityVersion = "words-sections-tables-sources.v1"
	report.Complexity, report.DeepReview = groupComplexity(cfg.Experiment.PublicationBatch, articles)
	var decisions []SimilarityDecision
	if err := readStrictJSON(filepath.Join(dir, "similarity-decisions.json"), &decisions); err != nil && !os.IsNotExist(err) {
		issue("similarity-decisions", "", err.Error())
	}
	report.Similarity = inspectSimilarity(articles, decisions, input.Sources)
	for _, pair := range report.Similarity.Flagged {
		switch {
		case pair.Exact:
			issue("exact-duplicate", pair.First, pair.Second)
		case pair.Decision == "":
			issue("near-duplicate", pair.First, pair.Second)
		}
	}
	report.Publishable = len(report.Issues) == 0
	if !report.Publishable {
		first := report.Issues[0]
		return input, fmt.Errorf("content validation found %d issues (%s %s: %s)", len(report.Issues), first.Code, first.ID, first.Detail)
	}
	return input, nil
}

func matchesDirections(cfg config.Config, decision directions) bool {
	if decision.Schema != "hashcrab-directions.v1" || decision.DecisionID != "directions-2026-12-16-v1" ||
		decision.Status != "APPROVED" || len(decision.Sites) != 3 || len(cfg.Sites) != 3 {
		return false
	}
	for i, expected := range decision.Sites {
		actual := cfg.Sites[i]
		if expected.ID != actual.ID || expected.Name != actual.Name || expected.TopicType != actual.TopicType ||
			expected.Language != actual.Language || len(expected.Hubs) != len(actual.Hubs) {
			return false
		}
		for j, hub := range expected.Hubs {
			if hub.ID != actual.Hubs[j].ID || hub.Title != actual.Hubs[j].Title {
				return false
			}
		}
	}
	return true
}

func verifySource(source EditorialSource) error {
	if source.Schema != sourceSchema || !articleID.MatchString(source.ID) ||
		blank(source.Publisher, source.Title, source.Version, source.Terms, source.Attribution) ||
		!isSourceURL(source.URL) || !isSourceURL(source.TermsURL) || source.Verification != "verified" ||
		!isUTC(source.RetrievedAt) || len(source.Facts) == 0 ||
		source.FactsHash != digestBytes(stableJSON(source.Facts)) ||
		(source.OriginalHash != "" && !sha256Pattern.MatchString(source.OriginalHash)) {
		return errors.New("missing or unverified primary source metadata or normalized facts hash")
	}
	return verifyFacts(source)
}

func verifyArticle(article EditorialArticle, sources map[string]EditorialSource) []QualityIssue {
	var issues []QualityIssue
	add := func(code, detail string) { issues = append(issues, QualityIssue{Code: code, Detail: detail}) }
	if article.Schema != articleSchema || !articleID.MatchString(article.ID) || !strings.HasPrefix(article.ID, article.SiteID+"-") ||
		article.Path != "/articles/"+article.ID+"/" || article.Language != "en" ||
		blank(article.Title, article.Description, article.Question, article.Answer, article.Revision, article.Author, article.Limitations) ||
		!isUTC(article.Snapshot) || len(article.Sections) == 0 {
		add("article-contract", "invalid identification, publication text or snapshot date")
	}
	if strings.Contains(article.Answer, "controlled information corpus") ||
		strings.Contains(article.Title, "complexity") && strings.Contains(article.Title, "field note") {
		add("fixture-text", "fixture language in editorial article")
	}
	visible := map[string]string{"answer": article.Answer, "limitations": article.Limitations}
	for _, section := range article.Sections {
		if _, exists := visible[section.ID]; exists || !articleID.MatchString(section.ID) ||
			slices.Contains([]string{"sources", "main-content"}, section.ID) || blank(section.Title, section.Text) {
			add("section", section.ID)
		}
		visible[section.ID] = section.Text
		if table := section.Table; table != nil {
			if blank(table.Caption) || len(table.Columns) < 2 || len(table.Rows) == 0 || blank(table.Columns...) {
				add("table", section.ID)
			}
			for _, row := range table.Rows {
				if len(row) != len(table.Columns) || blank(row...) {
					add("table-row", section.ID)
				}
			}
		}
	}
	covered := map[string]bool{}
	claimIDs := map[string]bool{}
	for _, claim := range article.Claims {
		if claimIDs[claim.ID] || !articleID.MatchString(claim.ID) || visible[claim.Anchor] != claim.Text ||
			blank(claim.Text, claim.Context) || len(claim.Inputs) == 0 {
			add("claim", "missing inputs or claim text differs from visible anchor: "+claim.ID)
		}
		covered[claim.Anchor], claimIDs[claim.ID] = true, true
		for _, ref := range claim.Inputs {
			src, exists := sources[ref.SourceID]
			if !exists {
				add("missing-source", ref.SourceID)
				continue
			}
			fact, found := src.Facts[ref.Locator]
			if !found || len(fact) == 0 || bytes.Equal(fact, []byte("null")) {
				add("bad-locator", ref.SourceID+"#"+ref.Locator)
			}
		}
	}
	for anchor := range visible {
		if !covered[anchor] {
			add("uncovered-section", anchor)
		}
	}
	if !validEditorialReview(article, sources) {
		add("stale-review", "independent review missing, review rules changed, or article content or cited facts changed")
	}
	sort.Slice(issues, func(i, j int) bool {
		return issues[i].Code+" "+issues[i].Detail < issues[j].Code+" "+issues[j].Detail
	})
	return issues
}

func validEditorialReview(article EditorialArticle, sources map[string]EditorialSource) bool {
	review := article.Review
	return review.Status == "accepted" && review.Method == reviewMethod && !blank(review.Tool, review.Result) &&
		review.Revision == article.Revision && review.ContentHash == articleHash(article) &&
		sha256Pattern.MatchString(review.InputHash) && review.InputHash == editorialInputHash(article, sources) &&
		isUTC(review.Date)
}

func editorialInputHash(article EditorialArticle, sources map[string]EditorialSource) string {
	refs := map[string]SourceRef{}
	for _, claim := range article.Claims {
		for _, ref := range claim.Inputs {
			refs[ref.SourceID+"\t"+ref.Locator] = ref
		}
	}
	keys := make([]string, 0, len(refs))
	for key := range refs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	inputs := make([]map[string]any, 0, len(keys))
	for _, key := range keys {
		ref := refs[key]
		source, ok := sources[ref.SourceID]
		value, found := source.Facts[ref.Locator]
		if !ok || !found || len(value) == 0 {
			return ""
		}
		inputs = append(inputs, map[string]any{
			"sourceId": ref.SourceID, "locator": ref.Locator, "version": source.Version,
			"url": source.URL, "publisher": source.Publisher, "terms": source.Terms,
			"termsUrl": source.TermsURL, "attribution": source.Attribution, "value": value,
		})
	}
	return digestBytes(stableJSON(map[string]any{"method": reviewMethod, "inputs": inputs}))
}

func groupComplexity(batch string, articles []EditorialArticle) (map[string]Complexity, map[string]string) {
	result, deep := map[string]Complexity{}, map[string]string{}
	hubs := map[string][]string{}
	for _, article := range articles {
		score := Complexity{Words: len(strings.Fields(article.Answer + " " + article.Limitations)), Sections: len(article.Sections)}
		sourceIDs := map[string]bool{}
		for _, section := range article.Sections {
			score.Words += len(strings.Fields(section.Text))
			if section.Table != nil {
				score.Tables++
			}
		}
		for _, claim := range article.Claims {
			for _, ref := range claim.Inputs {
				sourceIDs[ref.SourceID] = true
			}
		}
		score.Sources = len(sourceIDs)
		score.Score = score.Words + 25*score.Sections + 40*score.Tables + 15*score.Sources
		result[article.ID] = score
		key := article.SiteID + "/" + article.HubID
		hubs[key] = append(hubs[key], article.ID)
	}
	for key, ids := range hubs {
		sort.Slice(ids, func(i, j int) bool {
			a, b := result[ids[i]], result[ids[j]]
			if a.Score == b.Score {
				return ids[i] < ids[j]
			}
			return a.Score < b.Score
		})
		for index, id := range ids {
			if index >= 18 {
				break
			}
			score := result[id]
			score.Tier = []string{"low", "medium", "high"}[index/6]
			score.Block = key + "/" + score.Tier + "/" + batch
			result[id] = score
			prior := deep[score.Block]
			if prior == "" || digestBytes([]byte(auditKey+"/"+id)) < digestBytes([]byte(auditKey+"/"+prior)) {
				deep[score.Block] = id
			}
		}
	}
	return result, deep
}

func articleHash(article EditorialArticle) string {
	data, _ := json.Marshal(article)
	var fields map[string]any
	if json.Unmarshal(data, &fields) != nil {
		return ""
	}
	delete(fields, "review")
	return digestBytes(stableJSON(fields))
}

func stableJSON(value any) []byte {
	raw, _ := json.Marshal(value)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var sortable any
	if dec.Decode(&sortable) != nil {
		return nil
	}
	var buffer bytes.Buffer
	enc := json.NewEncoder(&buffer)
	enc.SetEscapeHTML(false)
	if enc.Encode(sortable) != nil {
		return nil
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'})
}

func readStrictJSON(path string, target any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("%s: unexpected trailing data", filepath.Base(path))
	}
	return nil
}

func blank(values ...string) bool {
	return slices.ContainsFunc(values, func(v string) bool { return strings.TrimSpace(v) == "" })
}

func isUTC(value string) bool {
	_, err := time.Parse(time.RFC3339, value)
	return err == nil && strings.HasSuffix(value, "Z")
}

func isSourceURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}
