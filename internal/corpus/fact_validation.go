package corpus

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var numericVersion = regexp.MustCompile("^[0-9]+(?:\\.[0-9]+)*$")

func verifyFacts(source EditorialSource) error {
	switch source.Publisher {
	case "NOAA National Centers for Environmental Information":
		return verifyClimateFacts(source)
	case "MDN Browser Compatibility Data":
		return verifyBrowserFacts(source)
	case "Anthropic":
		if source.ID == "claude-pricing" {
			for locator, raw := range source.Facts {
				var tariff struct {
					Currency                 string
					RateUnitTokens           int
					Input, Output, CacheRead float64
				}
				if json.Unmarshal(raw, &tariff) != nil || tariff.Currency != "USD" || tariff.RateUnitTokens != 1000000 ||
					tariff.Input <= 0 || tariff.Output <= 0 || tariff.CacheRead <= 0 || tariff.CacheRead > tariff.Input {
					return fmt.Errorf("invalid Anthropic token rate unit or values at %s", locator)
				}
			}
		}
	}
	return nil
}

func verifyClimateFacts(source EditorialSource) error {
	if len(source.Facts) != 12 {
		return fmt.Errorf("NOAA station requires 12 months")
	}
	type measure struct{ Field, Value, Unit, CompletenessFlag string }
	expected := []struct {
		field, unit      string
		minimum, maximum float64
	}{
		{"MLY-TAVG-NORMAL", "degF", -150, 150},
		{"MLY-PRCP-NORMAL", "in", 0, 200},
		{"MLY-PRCP-AVGNDS-GE001HI", "days at or above 0.01 in", 0, 31},
	}
	for i := 1; i <= 12; i++ {
		month := fmt.Sprintf("%02d", i)
		var row struct {
			Station, Name, Month, Period string
			Temperature, Rain, Days      measure
		}
		if json.Unmarshal(source.Facts["DATE="+month], &row) != nil ||
			"noaa-"+strings.ToLower(row.Station) != source.ID || row.Month != month || row.Period != "1991–2020" || row.Name == "" {
			return fmt.Errorf("invalid NOAA station, period or month at DATE=%s", month)
		}
		for index, m := range []measure{row.Temperature, row.Rain, row.Days} {
			rule := expected[index]
			value, err := strconv.ParseFloat(m.Value, 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < rule.minimum || value > rule.maximum ||
				m.Unit != rule.unit || m.Field != rule.field || m.CompletenessFlag != "S" {
				return fmt.Errorf("invalid NOAA value, quality flag or unit at DATE=%s: %s", month, rule.field)
			}
		}
	}
	return nil
}

func verifyBrowserFacts(source EditorialSource) error {
	for locator, raw := range source.Facts {
		var entry struct {
			Status  struct{ Experimental, Deprecated bool }
			Support map[string]map[string]json.RawMessage
		}
		if json.Unmarshal(raw, &entry) != nil || entry.Status.Experimental || entry.Status.Deprecated {
			return fmt.Errorf("ambiguous browser support at %s", locator)
		}
		for _, browser := range []string{"chrome", "firefox", "safari", "safari_ios"} {
			support := entry.Support[browser]
			var version string
			if json.Unmarshal(support["version_added"], &version) != nil || !numericVersion.MatchString(version) {
				return fmt.Errorf("imprecise browser support at %s/%s", locator, browser)
			}
			for _, flag := range []string{"flags", "prefix", "alternative_name", "partial_implementation", "version_removed", "version_last"} {
				if value := support[flag]; len(value) != 0 && string(value) != "false" && string(value) != "null" {
					return fmt.Errorf("conditional browser support at %s/%s: %s", locator, browser, flag)
				}
			}
		}
	}
	return nil
}
