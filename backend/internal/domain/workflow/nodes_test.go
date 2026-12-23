package workflow

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestNodeConfigValidation(t *testing.T) {
	const ref = `{"kind": "reference", "node_id": "trigger_01", "path": "/body"}`
	// categories genera una lista JSON de n categorías distintas.
	categories := func(n int) string {
		items := make([]string, n)
		for i := range items {
			items[i] = fmt.Sprintf("%q", fmt.Sprintf("cat_%d", i))
		}
		return "[" + strings.Join(items, ",") + "]"
	}

	// extractFields genera una lista JSON de n campos válidos y distintos.
	extractFields := func(n int) string {
		items := make([]string, n)
		for i := range items {
			items[i] = fmt.Sprintf(`{"name": "f_%d", "type": "string"}`, i)
		}
		return "[" + strings.Join(items, ",") + "]"
	}

	tests := []struct {
		name   string
		typ    NodeType
		config string
		want   []string
	}{
		// triggers
		{name: "manual trigger", typ: NodeTriggerManual, config: `{}`},
		{name: "webhook trigger", typ: NodeTriggerWebhook, config: `{}`},
		{name: "trigger rejects config", typ: NodeTriggerWebhook, config: `{"secret": "x"}`, want: []string{"invalid_config@"}},

		// action.http
		{name: "http minimal", typ: NodeActionHTTP, config: `{"method": "GET", "url": "https://api.example.com/items"}`},
		{
			name: "http full",
			typ:  NodeActionHTTP,
			config: `{"method": "POST", "url": "http://api.example.com:8080/leads?src=orkestria",
				"headers": {"Content-Type": {"kind": "literal", "value": "application/json"}},
				"body": ` + ref + `, "timeout_ms": 15000, "retry_policy": {"max_attempts": 3}}`,
		},
		{
			// Nombres que contienen un marcador sin ser credenciales no deben
			// caer: se prueba que el chequeo no es demasiado amplio.
			name: "http ordinary headers and query",
			typ:  NodeActionHTTP,
			config: `{"method": "GET", "url": "https://x.io/items?src=a&page=2&monkey=1",
				"headers": {"Accept": {"kind": "literal", "value": "application/json"}, "X-Request-Source": {"kind": "literal", "value": "orkestria"}}}`,
		},
		{name: "http unknown field", typ: NodeActionHTTP, config: `{"method": "GET", "url": "https://x.io", "follow_redirects": true}`, want: []string{"invalid_config@"}},
		{name: "http lowercase method", typ: NodeActionHTTP, config: `{"method": "get", "url": "https://x.io"}`, want: []string{"invalid_value@/method"}},
		{name: "http missing url", typ: NodeActionHTTP, config: `{"method": "GET"}`, want: []string{"invalid_value@/url"}},
		{name: "http relative url", typ: NodeActionHTTP, config: `{"method": "GET", "url": "/leads"}`, want: []string{"invalid_value@/url"}},
		{name: "http non-http scheme", typ: NodeActionHTTP, config: `{"method": "GET", "url": "file:///etc/passwd"}`, want: []string{"invalid_value@/url"}},
		{name: "http url without host", typ: NodeActionHTTP, config: `{"method": "GET", "url": "http://:8080/x"}`, want: []string{"invalid_value@/url"}},
		{
			name:   "http credentials in url",
			typ:    NodeActionHTTP,
			config: `{"method": "GET", "url": "https://user:secret@api.example.com"}`,
			want:   []string{"credentials_in_url@/url"},
		},
		{
			name:   "http authorization header",
			typ:    NodeActionHTTP,
			config: `{"method": "GET", "url": "https://x.io", "headers": {"Authorization": {"kind": "literal", "value": "Bearer abc"}}}`,
			want:   []string{"sensitive_header@/headers/Authorization"},
		},
		{
			name:   "http sensitive header is case insensitive",
			typ:    NodeActionHTTP,
			config: `{"method": "GET", "url": "https://x.io", "headers": {"COOKIE": {"kind": "literal", "value": "a=b"}}}`,
			want:   []string{"sensitive_header@/headers/COOKIE"},
		},
		{
			name:   "http invalid header name is escaped in the path",
			typ:    NodeActionHTTP,
			config: `{"method": "GET", "url": "https://x.io", "headers": {"a/b": {"kind": "literal", "value": "x"}}}`,
			want:   []string{"invalid_value@/headers/a~1b"},
		},
		{
			name:   "http invalid header expression",
			typ:    NodeActionHTTP,
			config: `{"method": "GET", "url": "https://x.io", "headers": {"X-Lead": {"kind": "eval"}}}`,
			want:   []string{"invalid_value@/headers/X-Lead/kind"},
		},
		{name: "http connection id not available yet", typ: NodeActionHTTP, config: `{"method": "GET", "url": "https://x.io", "connection_id": "conn_1"}`, want: []string{"not_allowed@/connection_id"}},
		{
			name: "http credential-looking headers",
			typ:  NodeActionHTTP,
			config: `{"method": "GET", "url": "https://x.io", "headers": {
				"X-Auth-Token": {"kind": "literal", "value": "a"}, "X-Api-Key": {"kind": "literal", "value": "b"},
				"X-Session-Id": {"kind": "literal", "value": "c"}, "Set-Cookie": {"kind": "literal", "value": "d"}}}`,
			want: []string{"sensitive_header@/headers/Set-Cookie", "sensitive_header@/headers/X-Api-Key",
				"sensitive_header@/headers/X-Auth-Token", "sensitive_header@/headers/X-Session-Id"},
		},
		{
			name: "http reserved headers",
			typ:  NodeActionHTTP,
			config: `{"method": "GET", "url": "https://x.io", "headers": {
				"Host": {"kind": "literal", "value": "a"}, "Idempotency-Key": {"kind": "literal", "value": "b"},
				"accept-encoding": {"kind": "literal", "value": "gzip"}, "Proxy-Connection": {"kind": "literal", "value": "c"}}}`,
			want: []string{"not_allowed@/headers/Host", "not_allowed@/headers/Idempotency-Key",
				"not_allowed@/headers/Proxy-Connection", "not_allowed@/headers/accept-encoding"},
		},
		{
			name:   "http credential-looking query parameters",
			typ:    NodeActionHTTP,
			config: `{"method": "GET", "url": "https://x.io/items?api_key=a&Key=b&access_token=c&sig=d&q=e"}`,
			want:   []string{"credentials_in_url@/url", "credentials_in_url@/url", "credentials_in_url@/url", "credentials_in_url@/url"},
		},
		{
			name:   "http credential after a semicolon or escaped",
			typ:    NodeActionHTTP,
			config: `{"method": "GET", "url": "https://x.io/items?x=1;api_key=a&%74oken=b&bad=%zz"}`,
			want:   []string{"credentials_in_url@/url", "credentials_in_url@/url"},
		},
		{
			name: "http header repeated with other case",
			typ:  NodeActionHTTP,
			config: `{"method": "GET", "url": "https://x.io", "headers": {
				"X-Trace": {"kind": "literal", "value": "a"}, "x-trace": {"kind": "literal", "value": "b"}}}`,
			want: []string{"invalid_value@/headers/x-trace"},
		},
		{name: "http zero timeout", typ: NodeActionHTTP, config: `{"method": "GET", "url": "https://x.io", "timeout_ms": 0}`, want: []string{"invalid_value@/timeout_ms"}},
		{name: "http timeout over max", typ: NodeActionHTTP, config: `{"method": "GET", "url": "https://x.io", "timeout_ms": 15001}`, want: []string{"invalid_value@/timeout_ms"}},
		{
			name:   "http too many attempts",
			typ:    NodeActionHTTP,
			config: `{"method": "GET", "url": "https://x.io", "retry_policy": {"max_attempts": 4}}`,
			want:   []string{"invalid_value@/retry_policy/max_attempts"},
		},
		{name: "http GET with body", typ: NodeActionHTTP, config: `{"method": "GET", "url": "https://x.io", "body": {"kind": "literal", "value": 1}}`, want: []string{"not_allowed@/body"}},
		{name: "http DELETE with body", typ: NodeActionHTTP, config: `{"method": "DELETE", "url": "https://x.io", "body": {"kind": "literal", "value": 1}}`},
		{name: "http invalid body", typ: NodeActionHTTP, config: `{"method": "POST", "url": "https://x.io", "body": {"kind": "literal"}}`, want: []string{"required@/body/value"}},

		// data.transform
		{name: "transform", typ: NodeDataTransform, config: `{"fields": {"email": ` + ref + `}}`},
		{name: "transform without fields", typ: NodeDataTransform, config: `{"fields": {}}`, want: []string{"required@/fields"}},
		{name: "transform blank field name", typ: NodeDataTransform, config: `{"fields": {" ": ` + ref + `}}`, want: []string{"invalid_value@/fields/ "}},

		// logic.condition
		{name: "condition equals", typ: NodeLogicCondition, config: `{"left": ` + ref + `, "operator": "equals", "right": {"kind": "literal", "value": 1}}`},
		{name: "condition exists", typ: NodeLogicCondition, config: `{"left": ` + ref + `, "operator": "exists"}`},
		{name: "condition missing left", typ: NodeLogicCondition, config: `{"operator": "exists"}`, want: []string{"required@/left"}},
		{name: "condition unknown operator", typ: NodeLogicCondition, config: `{"left": ` + ref + `, "operator": "matches"}`, want: []string{"invalid_value@/operator"}},
		{name: "condition missing right", typ: NodeLogicCondition, config: `{"left": ` + ref + `, "operator": "greater_than"}`, want: []string{"required@/right"}},
		{
			name:   "condition right not allowed for exists",
			typ:    NodeLogicCondition,
			config: `{"left": ` + ref + `, "operator": "not_exists", "right": {"kind": "literal", "value": 1}}`,
			want:   []string{"not_allowed@/right"},
		},

		// ai.classify
		{name: "classify", typ: NodeAIClassify, config: `{"input": ` + ref + `, "categories": ["sales", "support"], "instruction": "Classify the lead."}`},
		{name: "classify max categories", typ: NodeAIClassify, config: `{"input": ` + ref + `, "categories": ` + categories(10) + `}`},
		{name: "classify missing input", typ: NodeAIClassify, config: `{"categories": ["a", "b"]}`, want: []string{"required@/input"}},
		{name: "classify one category", typ: NodeAIClassify, config: `{"input": ` + ref + `, "categories": ["a"]}`, want: []string{"invalid_value@/categories"}},
		{name: "classify too many categories", typ: NodeAIClassify, config: `{"input": ` + ref + `, "categories": ` + categories(11) + `}`, want: []string{"invalid_value@/categories"}},
		{name: "classify blank category", typ: NodeAIClassify, config: `{"input": ` + ref + `, "categories": ["a", " "]}`, want: []string{"required@/categories/1"}},
		{
			name:   "classify category too long",
			typ:    NodeAIClassify,
			config: `{"input": ` + ref + `, "categories": ["a", "` + strings.Repeat("x", maxCategoryLength+1) + `"]}`,
			want:   []string{"too_long@/categories/1"},
		},
		{name: "classify duplicate category", typ: NodeAIClassify, config: `{"input": ` + ref + `, "categories": ["a", "b", "a"]}`, want: []string{"duplicate_value@/categories/2"}},
		{
			name:   "classify instruction too long",
			typ:    NodeAIClassify,
			config: `{"input": ` + ref + `, "categories": ["a", "b"], "instruction": "` + strings.Repeat("x", maxInstructionLength+1) + `"}`,
			want:   []string{"too_long@/instruction"},
		},

		// ai.extract
		{
			name:   "extract",
			typ:    NodeAIExtract,
			config: `{"input": ` + ref + `, "fields": [{"name": "email", "type": "string", "description": "Lead email", "required": true}]}`,
		},
		{name: "extract missing input", typ: NodeAIExtract, config: `{"fields": [{"name": "a", "type": "string"}]}`, want: []string{"required@/input"}},
		{name: "extract without fields", typ: NodeAIExtract, config: `{"input": ` + ref + `, "fields": []}`, want: []string{"required@/fields"}},
		{
			name:   "extract duplicate and blank names",
			typ:    NodeAIExtract,
			config: `{"input": ` + ref + `, "fields": [{"name": "a", "type": "string"}, {"name": "a", "type": "number"}, {"name": "", "type": "boolean"}]}`,
			want:   []string{"duplicate_value@/fields/1/name", "required@/fields/2/name"},
		},
		{
			name:   "extract too many fields",
			typ:    NodeAIExtract,
			config: `{"input": ` + ref + `, "fields": ` + extractFields(maxExtractFields+1) + `}`,
			want:   []string{"invalid_value@/fields"},
		},
		{name: "extract max fields", typ: NodeAIExtract, config: `{"input": ` + ref + `, "fields": ` + extractFields(maxExtractFields) + `}`},
		{
			name: "extract name and description too long",
			typ:  NodeAIExtract,
			config: `{"input": ` + ref + `, "fields": [{"name": "` + strings.Repeat("n", maxExtractFieldNameLength+1) +
				`", "type": "string", "description": "` + strings.Repeat("d", maxExtractDescriptionLength+1) + `"}]}`,
			want: []string{"too_long@/fields/0/name", "too_long@/fields/0/description"},
		},
		{
			name:   "extract unsupported type",
			typ:    NodeAIExtract,
			config: `{"input": ` + ref + `, "fields": [{"name": "when", "type": "date"}]}`,
			want:   []string{"invalid_value@/fields/0/type"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, ps := nodeSpecs[tt.typ].parseConfig(json.RawMessage(tt.config), DefaultLimits())
			assertKeys(t, ps, tt.want)
		})
	}
}

func TestEveryNodeTypeHasPortsAndValidator(t *testing.T) {
	for typ, spec := range nodeSpecs {
		if len(spec.ports) == 0 || spec.parseConfig == nil {
			t.Errorf("node type %s is incomplete in the registry", typ)
		}
	}
}
