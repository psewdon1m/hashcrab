package corpus

import (
	"regexp"
	"strings"
)

const similarityVersion = "word-jaccard-four-scores.v2"
const similarityThreshold = 0.75

var wordPattern = regexp.MustCompile("[\\pL\\pN]+")
var variablePattern = regexp.MustCompile("(?i)us[wc][a-z0-9]+|claude-[a-z0-9-]+|[0-9]+(?:[.,][0-9]+)*")

type SimilarityDecision struct {
	First      string     `json:"first"`
	Second     string     `json:"second"`
	FirstHash  string     `json:"firstHash"`
	SecondHash string     `json:"secondHash"`
	Reason     string     `json:"reason"`
	Scores     [4]float64 `json:"scores"`
}

type SimilarityPair struct {
	First      string  `json:"first"`
	Second     string  `json:"second"`
	Text       float64 `json:"textJaccard"`
	Masked     float64 `json:"maskedJaccard"`
	Question   float64 `json:"questionJaccard"`
	Structured float64 `json:"tableJaccard"`
	Exact      bool    `json:"exact"`
	Decision   string  `json:"decision,omitempty"`
}

type SimilarityReport struct {
	Version   string                    `json:"version,omitempty"`
	Threshold float64                   `json:"threshold,omitempty"`
	Pairs     int                       `json:"pairs"`
	Flagged   []SimilarityPair          `json:"flagged,omitempty"`
	Nearest   map[string]SimilarityPair `json:"nearest,omitempty"`
}

type fingerprint struct {
	text                           string
	grams, masked, question, table map[string]struct{}
}

func inspectSimilarity(articles []EditorialArticle, decisions []SimilarityDecision, sources map[string]EditorialSource) SimilarityReport {
	report := SimilarityReport{Version: similarityVersion, Threshold: similarityThreshold, Nearest: map[string]SimilarityPair{}}
	byPair := map[[2]string]SimilarityDecision{}
	for _, decision := range decisions {
		byPair[[2]string{decision.First, decision.Second}] = decision
	}
	fingerprints := make([]fingerprint, len(articles))
	for i, article := range articles {
		fingerprints[i] = articleFingerprint(article, sources)
	}
	for i, a := range articles {
		for j := i + 1; j < len(articles); j++ {
			b := articles[j]
			left, right := fingerprints[i], fingerprints[j]
			pair := SimilarityPair{First: a.ID, Second: b.ID, Exact: left.text == right.text,
				Text: jaccard(left.grams, right.grams), Masked: jaccard(left.masked, right.masked),
				Question: jaccard(left.question, right.question), Structured: jaccard(left.table, right.table)}
			score := pair.score()
			report.Pairs++
			if pair.Exact || score >= similarityThreshold {
				decision := byPair[[2]string{a.ID, b.ID}]
				if !pair.Exact && !blank(decision.Reason) && decision.FirstHash == a.Review.ContentHash && decision.SecondHash == b.Review.ContentHash &&
					decision.Scores == [4]float64{pair.Text, pair.Masked, pair.Question, pair.Structured} {
					pair.Decision = decision.Reason
				}
				report.Flagged = append(report.Flagged, pair)
			}
			for _, id := range []string{a.ID, b.ID} {
				prior, ok := report.Nearest[id]
				if !ok || score > prior.score() {
					report.Nearest[id] = pair
				}
			}
		}
	}
	return report
}

func (p SimilarityPair) score() float64 {
	return max(p.Text, p.Masked, p.Question, p.Structured)
}

func articleFingerprint(article EditorialArticle, sources map[string]EditorialSource) fingerprint {
	parts := []string{article.Answer, article.Limitations}
	var tableParts []string
	for _, section := range article.Sections {
		parts = append(parts, section.Title, section.Text)
		if section.Table != nil {
			parts = append(parts, section.Table.Caption)
			tableParts = append(tableParts, section.Table.Columns...)
			for _, row := range section.Table.Rows {
				tableParts = append(tableParts, row...)
			}
		}
	}
	parts = append(parts, tableParts...)
	words := wordPattern.FindAllString(strings.ToLower(strings.Join(parts, " ")), -1)
	masked := variablePattern.ReplaceAllString(strings.ToLower(strings.Join(parts, " ")), " number ")
	for _, claim := range article.Claims {
		for _, ref := range claim.Inputs {
			if sources[ref.SourceID].Publisher == "MDN Browser Compatibility Data" {
				masked = strings.ReplaceAll(masked, strings.ToLower(ref.Locator), " feature ")
			}
		}
	}
	return fingerprint{
		text: strings.Join(words, " "), grams: shingles(words, 5),
		masked:   shingles(wordPattern.FindAllString(masked, -1), 5),
		question: shingles(wordPattern.FindAllString(strings.ToLower(article.Question), -1), 3),
		table:    shingles(wordPattern.FindAllString(strings.ToLower(strings.Join(tableParts, " ")), -1), 3)}
}

func shingles(words []string, width int) map[string]struct{} {
	set := map[string]struct{}{}
	if len(words) == 0 {
		return set
	}
	width = min(len(words), width)
	for i := 0; i+width <= len(words); i++ {
		set[strings.Join(words[i:i+width], " ")] = struct{}{}
	}
	return set
}

func jaccard(a, b map[string]struct{}) float64 {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b) == 0 {
		return 0
	}
	var intersection int
	for token := range a {
		if _, ok := b[token]; ok {
			intersection++
		}
	}
	return float64(intersection) / float64(len(a)+len(b)-intersection)
}
