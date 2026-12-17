// Package semconvfamilies holds the semantic-convention families that the
// collector reads when it derives telemetry from spans. The span-metrics
// processor and the traces exporter must resolve a family the same way.
package semconvfamilies

import "go.opentelemetry.io/collector/pdata/pcommon"

// Each list is one semantic-convention family: the current name first, then
// the old names in the order a reader must try them.
var families = [][]string{
	{"deployment.environment.name", "deployment.environment"},
	{"db.system.name", "db.system"},
	{"db.namespace", "db.elasticsearch.cluster.name", "db.name", "db.cassandra.keyspace", "db.hbase.namespace"},
	{"db.operation.name", "db.operation"},
	{"db.query.text", "db.statement"},
	{"rpc.system.name", "rpc.system"},
	{"service.peer.name", "peer.service"},
	{"messaging.destination.name", "messaging.destination"},
	{"messaging.operation.type", "messaging.operation"},
	{"messaging.consumer.group.name", "messaging.eventhubs.consumer.group", "messaging.kafka.consumer.group", "messaging.rocketmq.client_group", "messaging.kafka.consumer_group"},
	{"messaging.client.id", "messaging.client_id", "messaging.kafka.client_id", "messaging.rocketmq.client_id"},
	{"container.runtime.name", "container.runtime"},
	{"code.file.path", "code.filepath"},
	{"code.function.name", "code.function"},
	{"code.line.number", "code.lineno"},
	{"http.request.method", "http.method"},
	{"http.response.status_code", "http.status_code"},
	{"url.full", "http.url"},
	{"url.scheme", "http.scheme"},
	{"user_agent.original", "browser.user_agent", "http.user_agent"},
}

var familyOfMember = func() map[string][]string {
	index := make(map[string][]string)
	for _, members := range families {
		for _, member := range members {
			index[member] = members
		}
	}
	return index
}()

// Members returns the family that name belongs to. A name that has no family
// is the only member of its own family.
func Members(name string) []string {
	if members, ok := familyOfMember[name]; ok {
		return members
	}
	return []string{name}
}

// Value returns the value of the first name that has a non-empty value. For
// one name, the first map that has the name gives its value. An empty string
// does not stop the search, because a span can carry an empty current name
// next to the old name that has the value. When no name has a non-empty
// value, the result is the first empty string found.
func Value(names []string, attributes ...pcommon.Map) (pcommon.Value, bool) {
	var empty pcommon.Value
	foundEmpty := false
	for _, name := range names {
		for _, attrs := range attributes {
			value, ok := attrs.Get(name)
			if !ok {
				continue
			}
			if value.Type() != pcommon.ValueTypeStr || value.Str() != "" {
				return value, true
			}
			if !foundEmpty {
				empty, foundEmpty = value, true
			}
			break
		}
	}
	return empty, foundEmpty
}
