package corpus

import "github.com/hashcrab/hashcrab/internal/config"

// ReadEditorialInputs uses the accepted editorial validator before delivering
// structured inputs to the independent four-site builder.
func ReadEditorialInputs(cfg config.Config) (map[string]EditorialArticle, map[string]EditorialSource, error) {
	input, err := loadEditorial(cfg)
	return input.Articles, input.Sources, err
}

// PublicationFormats renders the established editorial representations.
func PublicationFormats(page Page, article EditorialArticle, sources map[string]EditorialSource) map[string][]byte {
	return renderEditorialFormats(page, article, sources)
}
