package fieldvalues

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/cespare/xxhash/v2"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/SigNoz/signoz-otel-collector/pkg/metricreductionrule"
)

const (
	// metricNameField is the field of the row that says that a resource
	// has a metric. The row has the name of the metric as its value, no
	// metric name and no set.
	metricNameField = "__name__"
	// linkSeed keeps the id of such a row apart from the other ids of its
	// resource.
	linkSeed = 0xc2b2ae3d27d4eb4f
	// metricValueSeed keeps the id of a value of a field of a metric, and
	// that of a row of a metric in field_days_over_limit, apart from the
	// other ids.
	metricValueSeed = 0x27d4eb2f165667c5
	// numberSeed keeps the hash of a number apart from that of a string.
	numberSeed = 0x165667b19e3779f9
)

// The series of one data point, as the metrics exporter stores them. A
// gauge or a sum is one series with the name of the metric. The other types
// are a series for each part, with the name of the metric and a suffix.
const (
	seriesPlain = iota
	seriesCount
	seriesSum
	seriesMin
	seriesMax
	seriesBucket
	seriesQuantile
	seriesKinds
)

var seriesSuffixes = [seriesKinds]string{
	seriesCount:    metricreductionrule.CountSuffix,
	seriesSum:      metricreductionrule.SumSuffix,
	seriesMin:      metricreductionrule.MinSuffix,
	seriesMax:      metricreductionrule.MaxSuffix,
	seriesBucket:   metricreductionrule.BucketSuffix,
	seriesQuantile: metricreductionrule.QuantilesSuffix,
}

// seriesLabels has the label that the metrics exporter sets on each series
// of a kind, in place of an attribute of the point with that name: the
// bound of a bucket and the quantile. Such a label is not in the set of its
// series, which would be a set for each bound. An attribute of the scope or
// of the resource with that name takes the place of the label, as it does
// for each attribute of a point.
//
// A quantile is a value that a user filters on, so quantile has its key and
// its values, one time for a metric: see addSeries. le has no key and no
// value: a reader of buckets uses all of them, and the rows would need a
// walk of the bounds of each point.
var seriesLabels = [seriesKinds]string{seriesBucket: "le", seriesQuantile: "quantile"}

// label is one label of the data point that the walk is at: an attribute
// of its scope or of the point. The metrics exporter stores each label as a
// string.
type label struct {
	ctx  fieldContext
	name string
	// stored is false for a value that is not stored. The label then has
	// its key only.
	stored bool
	// str is the value. For a number it is empty and number has the
	// value: the string of a number is made only for a row, so that a
	// point of a known series allocates nothing.
	str    string
	number pcommon.Value
	// nameHash is the hash of the name, hash that of the key without its
	// metric, and value that of the value.
	nameHash, hash, value uint64
}

// metricWalk is the metric that the walk is at.
type metricWalk struct {
	name     string
	resource uint64
	// attrs is the attributes of the resource.
	attrs pcommon.Map
	// resourceKeys is a hash of the names of the attributes of the
	// resource.
	resourceKeys uint64
	// hashes has the hash of the name of each kind of series that the walk
	// met, and 0 for the others.
	hashes [seriesKinds]uint64
	// quantiles has the quantiles of the summary point that the walk is at.
	quantiles pmetric.SummaryDataPointValueAtQuantileSlice
}

// addMetrics records the keys of the metrics of a resource, and collects
// the rows of what is new in the window:
//
//   - the rows of the resource, which have no metric name, as for logs
//     and traces;
//   - a row for each metric of the resource, with the name of the metric
//     as the value of metricNameField. A read finds the resources of a
//     metric with it, also for a metric that has no labels;
//   - with that row, the values of the resource attributes that the metric
//     has no row of yet: see addResourceValuesOfMetric;
//   - the rows of each series. A series is a record: its fields are its
//     labels, which have the name of the metric in their key.
//
// A label is an attribute of the scope or of the data point. The name and
// the version of the scope are not labels here: the metrics exporter stores
// them under names that a reader does not list.
//
// The points that the metrics exporter does not store have no rows: a
// point with a value, a sum, a minimum, a maximum or a quantile that is not
// a number, and an exponential histogram that is not delta. That exporter
// stores an exponential histogram only when its own setting allows it; this
// writer does not have the setting, and writes the rows of each delta one.
func (p *push) addMetrics(rm pmetric.ResourceMetrics) {
	attrs := rm.Resource().Attributes()
	p.resourceNames, p.resourceNameHashes = p.resourceNames[:0], p.resourceNameHashes[:0]
	var resourceKeys uint64
	p.quantileOfResource = false
	attrs.Range(func(name string, _ pcommon.Value) bool {
		// The metrics exporter stores the name of the metric under this
		// name, so a filter does not read an attribute with it.
		if name == metricNameField {
			return true
		}
		if name == seriesLabels[seriesQuantile] {
			p.quantileOfResource = true
		}
		h := xxhash.Sum64String(name)
		p.resourceNames = append(p.resourceNames, name)
		p.resourceNameHashes = append(p.resourceNameHashes, h)
		resourceKeys += h
		return true
	})
	resource := p.addResource(attrs, false)
	p.outOfID = p.outOfID[:0]
	if over := p.w.fields.overLimit(); len(over) > 0 {
		for i, name := range p.resourceNames {
			if _, ok := over[name]; ok {
				p.outOfID = append(p.outOfID, i)
			}
		}
	}
	sms := rm.ScopeMetrics()
	for j := 0; j < sms.Len(); j++ {
		sm := sms.At(j)
		p.labels = p.labels[:0]
		p.addLabels(contextScope, sm.Scope().Attributes(), 0)
		scope := len(p.labels)
		ms := sm.Metrics()
		for k := 0; k < ms.Len(); k++ {
			metric := ms.At(k)
			if metric.Name() == "" {
				continue
			}
			m := metricWalk{name: metric.Name(), resource: resource, attrs: attrs, resourceKeys: resourceKeys}
			switch metric.Type() {
			case pmetric.MetricTypeGauge:
				dps := metric.Gauge().DataPoints()
				for l := 0; l < dps.Len(); l++ {
					p.addNumberPoint(&m, dps.At(l), scope)
				}
			case pmetric.MetricTypeSum:
				dps := metric.Sum().DataPoints()
				for l := 0; l < dps.Len(); l++ {
					p.addNumberPoint(&m, dps.At(l), scope)
				}
			case pmetric.MetricTypeHistogram:
				dps := metric.Histogram().DataPoints()
				for l := 0; l < dps.Len(); l++ {
					dp := dps.At(l)
					if math.IsNaN(dp.Sum()) || math.IsNaN(dp.Min()) || math.IsNaN(dp.Max()) {
						continue
					}
					p.labels = p.labels[:scope]
					p.addLabels(contextAttribute, dp.Attributes(), scope)
					p.addParts(&m, dp.HasSum(), dp.HasMin(), dp.HasMax())
					p.addSeries(&m, seriesBucket)
					p.flushIfFull()
				}
			case pmetric.MetricTypeExponentialHistogram:
				if metric.ExponentialHistogram().AggregationTemporality() != pmetric.AggregationTemporalityDelta {
					continue
				}
				dps := metric.ExponentialHistogram().DataPoints()
				for l := 0; l < dps.Len(); l++ {
					dp := dps.At(l)
					if math.IsNaN(dp.Sum()) || math.IsNaN(dp.Min()) || math.IsNaN(dp.Max()) {
						continue
					}
					p.labels = p.labels[:scope]
					p.addLabels(contextAttribute, dp.Attributes(), scope)
					p.addParts(&m, dp.HasSum(), dp.HasMin(), dp.HasMax())
					p.flushIfFull()
				}
			case pmetric.MetricTypeSummary:
				dps := metric.Summary().DataPoints()
				for l := 0; l < dps.Len(); l++ {
					dp := dps.At(l)
					quantiles := dp.QuantileValues()
					stored := !math.IsNaN(dp.Sum())
					for q := 0; q < quantiles.Len() && stored; q++ {
						stored = !math.IsNaN(quantiles.At(q).Value())
					}
					if !stored {
						continue
					}
					p.labels = p.labels[:scope]
					p.addLabels(contextAttribute, dp.Attributes(), scope)
					p.addParts(&m, true, false, false)
					if quantiles.Len() > 0 {
						m.quantiles = quantiles
						p.addSeries(&m, seriesQuantile)
					}
					p.flushIfFull()
				}
			}
		}
	}
}

func (p *push) addNumberPoint(m *metricWalk, dp pmetric.NumberDataPoint, scope int) {
	if dp.ValueType() == pmetric.NumberDataPointValueTypeDouble && math.IsNaN(dp.DoubleValue()) {
		return
	}
	p.labels = p.labels[:scope]
	p.addLabels(contextAttribute, dp.Attributes(), scope)
	p.addSeries(m, seriesPlain)
	p.flushIfFull()
}

// addParts adds the series of the count of a histogram or a summary, and
// those of the parts that the point has.
func (p *push) addParts(m *metricWalk, hasSum, hasMin, hasMax bool) {
	p.addSeries(m, seriesCount)
	if hasSum {
		p.addSeries(m, seriesSum)
	}
	if hasMin {
		p.addSeries(m, seriesMin)
	}
	if hasMax {
		p.addSeries(m, seriesMax)
	}
}

// addLabels adds the attributes of a scope or of a data point to the labels
// of the walk. The metrics exporter stores the labels of a series as one
// map, in which an attribute of the resource takes the place of an
// attribute of the scope with its name, and that of the scope the place of
// one of the point. A filter reads that map. So an attribute whose place is
// taken is not a label: it has no key and no value. scope is the count of
// the labels of the scope, for the attributes of a point.
func (p *push) addLabels(ctx fieldContext, attrs pcommon.Map, scope int) {
	attrs.Range(func(name string, v pcommon.Value) bool {
		h := xxhash.Sum64String(name)
		if slices.Contains(p.resourceNameHashes, h) || name == metricNameField {
			return true
		}
		for i := range p.labels[:scope] {
			if p.labels[i].nameHash == h {
				return true
			}
		}
		l := label{ctx: ctx, name: name, nameHash: h, hash: labelHash(ctx, typeString, h)}
		if p.values {
			switch v.Type() {
			case pcommon.ValueTypeInt:
				l.stored, l.number, l.value = true, v, mix64(uint64(v.Int())^numberSeed)
			case pcommon.ValueTypeDouble:
				l.stored, l.number, l.value = true, v, mix64(math.Float64bits(v.Double())^numberSeed)
			default:
				str := v.Str()
				if v.Type() != pcommon.ValueTypeStr {
					str = v.AsString()
				}
				if str != "" && len(str) <= maxValueBytes {
					l.stored, l.str, l.value = true, str, xxhash.Sum64String(str)
				}
			}
		}
		p.labels = append(p.labels, l)
		return true
	})
}

// addSeries adds one series of the data point that the walk is at: the
// labels of the point, with the name of the series as their metric.
func (p *push) addSeries(m *metricWalk, kind int) {
	suffix := seriesSuffixes[kind]
	metric := m.hashes[kind]
	var written, ahead bool
	if metric == 0 {
		metric = metricHash(m.name, suffix)
		m.hashes[kind] = metric
		written, ahead = p.addMetricOfResource(m, suffix, metric)
	}
	p.pairs = p.pairs[:0]
	names := metric ^ m.resourceKeys
	set := seriesLabels[kind]
	// quantile says that the series has the quantile of the point as a
	// label: no attribute of the scope or of the resource takes its place.
	quantile := kind == seriesQuantile && !p.quantileOfResource
	for i := range p.labels {
		l := &p.labels[i]
		if set != "" && l.name == set {
			if l.ctx == contextAttribute {
				continue
			}
			quantile = false
		}
		id := keyID(l.hash, metric)
		names += id
		p.pairs = append(p.pairs, pair{key: fieldKey{ctx: l.ctx, dataType: typeString, name: l.name, metric: m.name, suffix: suffix}, id: id})
		if l.stored {
			pr := &p.pairs[len(p.pairs)-1]
			pr.str, pr.number = l.str, l.number
			p.setValue(pr, l.value)
		}
	}
	// The keys of a metric are the attributes of its resources and its
	// labels. Most points of a push have the names of a point before them.
	names = mix64(names) | 1
	if slot := &p.seriesKeys[names%uint64(len(p.seriesKeys))]; *slot != names {
		*slot = names
		for _, name := range p.resourceNames {
			p.seeKey(fieldKey{ctx: contextResource, dataType: typeString, name: name, metric: m.name, suffix: suffix})
		}
		for i := range p.pairs {
			p.seeKeyID(p.pairs[i].id, p.pairs[i].key)
		}
		if quantile {
			p.seeKey(fieldKey{ctx: contextAttribute, dataType: typeString, name: set, metric: m.name, suffix: suffix})
		}
	}
	// The quantiles of the point that is first for a resource. A quantile
	// that only a later point has waits for the next resource or day.
	if quantile && written {
		k := fieldKey{ctx: contextAttribute, dataType: typeString, name: set, metric: m.name, suffix: suffix}
		id := keyID(labelHash(k.ctx, k.dataType, xxhash.Sum64String(set)), metric)
		for q := 0; q < m.quantiles.Len(); q++ {
			p.addValueOfMetric(k, id, strconv.FormatFloat(m.quantiles.At(q).Quantile(), 'f', -1, 64), m.resource, ahead)
		}
	}
	// A series with no labels has no rows of its own, so it needs no set
	// and no id.
	if !p.values || len(p.pairs) == 0 {
		return
	}
	// The limit of sets is for each metric of a resource. One resource can
	// have all the series of a metric, as a Prometheus exporter does.
	p.addRecord(m.resource, m.resource^metric, p.pairs, nil)
}

// addMetricOfResource writes the row that says that the resource has the
// metric, one time in a window. When the set of ids has no room, a resource
// that is new for the metric has no such row. It reports whether it wrote
// the row, and whether the row is written ahead.
func (p *push) addMetricOfResource(m *metricWalk, suffix string, metric uint64) (written, ahead bool) {
	if !p.values || len(m.name)+len(suffix) > maxValueBytes {
		return false, false
	}
	// The row of the day of an attribute that is out of the id cannot wait
	// for a resource that is new for the metric: without the attribute,
	// the id of this resource can be one that the metric has from an
	// earlier push.
	p.addOverLimitOfMetric(m, suffix, metric, false)
	id := mix64(mix64(m.resource^linkSeed) ^ metric)
	write, ahead := p.planValue(id)
	if !write && !ahead {
		return false, false
	}
	p.rows = append(p.rows, row{
		key:          fieldKey{ctx: contextResource, dataType: typeString, name: metricNameField},
		str:          m.name + suffix,
		resourceHash: m.resource,
		seen:         p.mark(id, ahead),
	})
	if ahead {
		// The next day then has the row before its first push.
		p.addOverLimitOfMetric(m, suffix, metric, true)
	}
	p.addResourceValuesOfMetric(m, suffix, metric, ahead)
	return true, ahead
}

// addOverLimitOfMetric writes the row of the day in field_days_over_limit
// for each attribute of the resource that is out of its id. Such an
// attribute has no rows with the name of the metric: see
// addResourceValuesOfMetric. The row is written one time: its id is in the
// set of ids.
func (p *push) addOverLimitOfMetric(m *metricWalk, suffix string, metric uint64, ahead bool) {
	day := p.day
	if ahead {
		day++
	}
	for _, i := range p.outOfID {
		k := fieldKey{ctx: contextResource, dataType: typeString, name: p.resourceNames[i], metric: m.name, suffix: suffix}
		id := mix64(keyID(labelHash(k.ctx, k.dataType, p.resourceNameHashes[i]), metric) ^ metricValueSeed)
		if p.newValueOfMetric(id, ahead) {
			p.mark(id, ahead)
			// The row outlives the data of the push.
			k.name = strings.Clone(k.name)
			k.metric, k.suffix = strings.Clone(k.metricName()), ""
			p.w.fieldPassed(overField{key: k, day: day})
		}
	}
}

// addResourceValuesOfMetric collects the values of the attributes of the
// resource that the metric has no row of in the window. A row has the name
// of the metric, the context of the resource, and the id of this resource:
// the first one that had the value for the metric. So a read of the values
// of a resource attribute for one metric is the read of a label. A read
// with a filter on a resource must use the rows of the resources, which
// have no metric name: these rows are not in the hash.
//
// A reader must find, for a metric and an attribute, each value in these
// rows or a row in field_days_over_limit for the day. With that row the
// reader finds the values through the rows of metricNameField.
//
// An attribute in the id of a resource has each value in these rows: a new
// value of it makes a new resource. An attribute over its limit is out of
// the id, so nothing here would see its next value. It has no such rows,
// and the row of each day on which a resource with the attribute has the
// metric: see addMetricOfResource.
func (p *push) addResourceValuesOfMetric(m *metricWalk, suffix string, metric uint64, ahead bool) {
	over := p.w.fields.overLimit()
	m.attrs.Range(func(name string, v pcommon.Value) bool {
		if name == metricNameField {
			return true
		}
		str := v.Str()
		if v.Type() != pcommon.ValueTypeStr {
			str = v.AsString()
		}
		if str == "" || len(str) > maxValueBytes {
			return true
		}
		k := fieldKey{ctx: contextResource, dataType: typeString, name: name, metric: m.name, suffix: suffix}
		if _, ok := over[name]; !ok {
			p.addValueOfMetric(k, keyID(labelHash(k.ctx, k.dataType, xxhash.Sum64String(name)), metric), str, m.resource, ahead)
		}
		return true
	})
}

// addValueOfMetric collects the row of a value of a field that the metric
// has no row of in the window. The row is of the metric and not of a
// series: it has no set, and the id of the resource that had the value
// first.
func (p *push) addValueOfMetric(k fieldKey, field uint64, str string, resource uint64, ahead bool) {
	id := mix64(mix64(field^mix64(xxhash.Sum64String(str))) ^ metricValueSeed)
	if p.newValueOfMetric(id, ahead) {
		p.rows = append(p.rows, row{key: k, str: str, resourceHash: resource, seen: p.mark(id, ahead)})
	}
}
