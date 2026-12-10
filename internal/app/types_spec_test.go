package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/TheOriUHD/homehub/internal/integration"
)

// What GET /integration-types sends must validate against the published
// schema, since typed clients (the iOS app) decode it strictly.
func TestIntegrationTypesMatchTheSpec(t *testing.T) {
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ref := doc.Components.Schemas["IntegrationType"]
	if ref == nil {
		t.Fatal("no IntegrationType schema")
	}
	for _, d := range allDriversForTest() {
		item := map[string]any{
			"id": d.TypeID(), "name": d.DisplayName(), "description": d.Description(),
			"secretNames": append([]string{}, d.SecretNames()...),
			"fields":      append([]integration.Field{}, integration.FieldsFor(d.TypeID())...),
			"createVia":   integration.CreateVia(d.TypeID()),
		}
		raw, _ := json.Marshal(item)
		var generic any
		_ = json.Unmarshal(raw, &generic)
		if err := ref.Value.VisitJSON(generic, openapi3.MultiErrors()); err != nil {
			t.Errorf("%s does not match IntegrationType: %v", d.TypeID(), err)
		}
	}
	_ = context.Background()
}
