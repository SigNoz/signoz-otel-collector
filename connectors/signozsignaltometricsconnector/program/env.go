package program

// Env is a struct a program is compiled against and run on. The word is
// expr's: the names a program can read are its environment, or env, as in
// expr.Env. It is unrelated to environment variables and deployment
// environments.
//
// CompileCondition and CompileValue take it as E, to know which of the two
// structs to compile against.
type Env interface {
	Span | Log
}

// Span is the env of a program that runs on a span. The program reads the
// fields by their expr tags and nothing else.
//
// A field is named after the traces table column users filter on and holds
// the value that column stores. Renaming or retyping one breaks the
// definitions the backend has stored. Adding one is safe.
type Span struct {
	Name string `expr:"name"`
	// KindString is 'Server', not SPAN_KIND_SERVER.
	KindString       string `expr:"kind_string"`
	DurationNano     uint64 `expr:"duration_nano"`
	StatusCodeString string `expr:"status_code_string"`
	TraceID          string `expr:"trace_id"`
	SpanID           string `expr:"span_id"`
	ParentSpanID     string `expr:"parent_span_id"`
	TraceState       string `expr:"trace_state"`

	HasError           bool   `expr:"has_error"`
	ResponseStatusCode string `expr:"response_status_code"`
	HTTPURL            string `expr:"http_url"`
	HTTPMethod         string `expr:"http_method"`
	HTTPHost           string `expr:"http_host"`
	DBName             string `expr:"db_name"`
	DBOperation        string `expr:"db_operation"`
	ExternalHTTPURL    string `expr:"external_http_url"`
	ExternalHTTPMethod string `expr:"external_http_method"`

	// attributes['k'] and resource['k'] read as nil when the span, or its
	// resource, has no attribute k:
	//   - attributes['k'] == nil is true, which is how a program tests for a
	//     missing attribute.
	//   - ==, !=, in and contains accept nil: attributes['k'] == 'mysql' is
	//     false and attributes['k'] != 'mysql' is true.
	//   - Using nil as a number, as in attributes['k'] > 5 or
	//     float(attributes['k']), fails the program on that span. A program
	//     guards it: attributes['k'] != nil and float(attributes['k']) > 5.
	Attributes map[string]any `expr:"attributes"`
	Resource   map[string]any `expr:"resource"`
}

// Log is the env of a program that runs on a log record, with the logs
// table's column names and values. What Span says of its fields holds here.
type Log struct {
	Body           string `expr:"body"`
	SeverityText   string `expr:"severity_text"`
	SeverityNumber uint8  `expr:"severity_number"`
	TraceID        string `expr:"trace_id"`
	SpanID         string `expr:"span_id"`
	ScopeName      string `expr:"scope_name"`

	// A missing attribute reads as nil, as on Span.
	Attributes map[string]any `expr:"attributes"`
	Resource   map[string]any `expr:"resource"`
}
