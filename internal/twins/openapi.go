package twins

import "encoding/json"

func openAPI(host string) []byte {
	parameter := func(name, in, typ string, required bool) map[string]any {
		return map[string]any{"name": name, "in": in, "required": required, "schema": map[string]any{"type": typ}}
	}
	read := func(id, description string, parameters ...map[string]any) map[string]any {
		return map[string]any{"get": map[string]any{"operationId": id, "parameters": parameters, "responses": map[string]any{
			"200": map[string]any{"description": description, "content": map[string]any{"application/json": map[string]any{"schema": map[string]string{"type": "object"}}}},
			"400": map[string]string{"description": "Invalid input"}, "404": map[string]string{"description": "Unknown published object"},
			"429": map[string]string{"description": "Reader limit exceeded"},
		}}}
	}
	doc := map[string]any{"openapi": "3.1.0", "info": map[string]string{"title": "Climate published evidence", "version": "1.0.0"}, "servers": []any{map[string]string{"url": "https://" + host}},
		"paths": map[string]any{
			"/api/public/v1/evidence/{evidenceId}": read("get_evidence", "Reviewed published fragment with sources", parameter("evidenceId", "path", "string", true)),
			"/api/public/v1/search":                read("search_evidence", "Page of matching published fragments", parameter("q", "query", "string", true), parameter("limit", "query", "integer", false), parameter("cursor", "query", "string", false)),
		}}
	raw, _ := json.MarshalIndent(doc, "", "  ")
	return append(raw, '\n')
}
