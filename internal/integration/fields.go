package integration

// Field describes one setting of an integration type, so a client can build
// the add/edit form from the server instead of hard-coding one per type.
// Values go into the integration's config under Key, or, for Secret fields,
// into its secrets under Key (stored in the vault, never returned).
type Field struct {
	Key         string        `json:"key"`
	Kind        string        `json:"kind"` // text, url, number, bool, select, password, textarea, sshHost
	Label       string        `json:"label"`
	LabelDe     string        `json:"labelDe"`
	Hint        string        `json:"hint,omitempty"`
	HintDe      string        `json:"hintDe,omitempty"`
	Placeholder string        `json:"placeholder,omitempty"`
	Secret      bool          `json:"secret"`
	Required    bool          `json:"required"`
	Default     any           `json:"default,omitempty"`
	Options     []FieldOption `json:"options,omitempty"` // for select
	Min         *float64      `json:"min,omitempty"`     // for number
	Max         *float64      `json:"max,omitempty"`
	// ShowIf: shown (and sent) only while every condition holds. Two fields
	// may share a key when their conditions never hold together (one input
	// for a password, another for a key, both stored under the same name).
	ShowIf []FieldCondition `json:"showIf,omitempty"`
}

// FieldOption is one choice of a select field.
type FieldOption struct {
	Value   string `json:"value"`
	Label   string `json:"label"`
	LabelDe string `json:"labelDe"`
}

// FieldCondition makes a field depend on another field's value.
type FieldCondition struct {
	Key    string `json:"key"`
	Equals []any  `json:"equals"`
}

func num(v float64) *float64 { return &v }

// CreateVia names how a type is added when it is not the plain create call:
// "caddyPair" is POST /caddy/pair {name, baseUrl, code}. Empty means
// POST /integrations with the form's config and secrets.
func CreateVia(typeID string) string { return createVia[typeID] }

var createVia = map[string]string{"caddy": "caddyPair"}

// FormlessSecrets are secrets a type stores that no form sets: they come
// from a flow of their own (pairing, linking an account).
var FormlessSecrets = map[string]map[string]bool{
	"caddy": {"token": true, "cfToken": true},
}

// FieldsFor returns the form of an integration type, nil when none is described.
func FieldsFor(typeID string) []Field { return typeFields[typeID] }
