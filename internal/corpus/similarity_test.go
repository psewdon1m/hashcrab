package corpus

import (
	"slices"
	"testing"
)

func TestSimilarityAllFourScoresChooseReviewPairsAndNearest(t *testing.T) {
	a := EditorialArticle{
		ID: "a", Question: "How could this rainfall baseline help with outdoor planning?",
		Answer: "Measure the median across five complete high-quality observations.",
		Sections: []ArticleSection{{Title: "Station observations", Text: "Read each month explicitly.",
			Table: &ArticleTable{Caption: "Raw data", Columns: []string{"Station", "Month", "Normal"}, Rows: [][]string{
				{"Mesa station", "March", "11 mm"}, {"Harbor station", "May", "32 mm"}, {"Valley station", "July", "84 mm"},
			}},
		}},
	}
	for _, testcase := range []struct {
		name  string
		makeB func() EditorialArticle
	}{
		{"table alone", func() EditorialArticle {
			return EditorialArticle{ID: "b", Question: "What weather records report season timing?", Answer: "Choose an inland site so exposure differs.",
				Sections: []ArticleSection{{Title: "The comparison", Text: "Display a separate group of measurements.",
					Table: a.Sections[0].Table}}}
		}},
		{"question alone", func() EditorialArticle {
			return EditorialArticle{ID: "b", Question: a.Question, Answer: "Climatic estimates cannot establish a trip forecast.",
				Sections: []ArticleSection{{Title: "Forecast", Text: "Check daily conditions instead of annual thresholds."}}}
		}},
	} {
		t.Run(testcase.name, func(t *testing.T) {
			b := testcase.makeB()
			a := a
			a.Review.ContentHash = articleHash(a)
			b.Review.ContentHash = articleHash(b)
			c := EditorialArticle{ID: "c", Question: "A different question", Answer: "Measure the median at an earlier date.",
				Sections: slices.Clone(a.Sections)}
			c.Sections[0].Table = nil
			report := inspectSimilarity([]EditorialArticle{a, b, c}, nil, nil)
			pair := report.Flagged[0]
			if pair.First != "a" || pair.Second != "b" || pair.Exact ||
				pair.Masked >= similarityThreshold || pair.Text >= similarityThreshold {
				t.Fatalf("did not isolate the desired score: %+v", pair)
			}
			if got := report.Nearest["a"]; got.Second != "b" || got.score() != 1 {
				t.Fatalf("nearest must use all four scores: %+v", got)
			}
			decision := SimilarityDecision{First: a.ID, Second: b.ID, Reason: "Separate decisions and conclusions.",
				FirstHash: a.Review.ContentHash, SecondHash: b.Review.ContentHash,
				Scores: [4]float64{pair.Text, pair.Masked, pair.Question, pair.Structured}}
			approved := inspectSimilarity([]EditorialArticle{a, b}, []SimilarityDecision{decision}, nil).Flagged[0]
			if approved.Decision == "" {
				t.Fatal("current scores and hashes should accept the decision")
			}
			decision.Scores[0] = 0.53
			stale := inspectSimilarity([]EditorialArticle{a, b}, []SimilarityDecision{decision}, nil).Flagged[0]
			if stale.Decision != "" {
				t.Fatal("a decision with stale scores must be ignored")
			}
		})
	}
}
