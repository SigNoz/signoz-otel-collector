package fieldvalues

import (
	"math"
	"slices"
	"strconv"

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

// seriesLabels has the label that the metrics exporter adds to each series
// of a kind. Its values are those of the bounds or of the quantiles of the
// point.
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
	// resourceKeys is a hash of the names of the attributes of the
	// resource.
	resourceKeys uint64
	// hashes has the hash of the name of each kind of series that the walk
	// met, and 0 for the others.
	hashes [seriesKinds]uint64
}

// addMetrics records the keys of the metrics of a resource, and collects
// the rows of what is new in the window:
//
//   - the rows of the resource, which have no metric name, as for logs
//     and traces;
//   - a row for each metric of the resource, with the name of the metric
//     as the value of metricNameField. A read finds the resources of a
//     metric with it, also for a metric that has no labels;
//   - the rows of each series. A series is a record: its fields are its
//     labels, which have the name of the metric in their key.
//
// A label is an attribute of the scope or of the data point. The name and
// the version of the scope are not labels here: the metrics exporter stores
// them under names that a reader does not list.
//
// The points that the metrics exporter does not store have no rows: a
// point with a value, a sum, a minimum or a maximum that is not a number.
func (p *push) addMetrics(rm pmetric.ResourceMetrics) {
	attrs := rm.Resource().Attributes()
	p.resourceNames, p.resourceNameHashes = p.resourceNames[:0], p.resourceNameHashes[:0]
	var resourceKeys uint64
	attrs.Range(func(name string, _ pcommon.Value) bool {
		h := xxhash.Sum64String(name)
		p.resourceNames = append(p.resourceNames, name)
		p.resourceNameHashes = append(p.resourceNameHashes, h)
		resourceKeys += h
		return true
	})
	resource := p.addResource(attrs, false)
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
			m := metricWalk{name: metric.Name(), resource: resource, resourceKeys: resourceKeys}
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
					if set, isNew := p.addSeries(&m, seriesBucket); isNew {
						bounds := dp.ExplicitBounds()
						for b := 0; b < bounds.Len(); b++ {
							p.addSeriesLabel(&m, seriesBucket, set, strconv.FormatFloat(bounds.At(b), 'f', -1, 64))
						}
						p.addSeriesLabel(&m, seriesBucket, set, "+Inf")
					}
					p.flushIfFull()
				}
			case pmetric.MetricTypeExponentialHistogram:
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
					if math.IsNaN(dp.Sum()) {
						continue
					}
					p.labels = p.labels[:scope]
					p.addLabels(contextAttribute, dp.Attributes(), scope)
					p.addParts(&m, true, false, false)
					quantiles := dp.QuantileValues()
					stored := false
					for q := 0; q < quantiles.Len() && !stored; q++ {
						stored = !math.IsNaN(quantiles.At(q).Value())
					}
					if stored {
						if set, isNew := p.addSeries(&m, seriesQuantile); isNew {
							for q := 0; q < quantiles.Len(); q++ {
								if !math.IsNaN(quantiles.At(q).Value()) {
									p.addSeriesLabel(&m, seriesQuantile, set, strconv.FormatFloat(quantiles.At(q).Quantile(), 'f', -1, 64))
								}
							}
						}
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
// labels of the point, with the name of the series as their metric. It
// returns the set of the series, and whether the set is new in the window
// or is written ahead.
func (p *push) addSeries(m *metricWalk, kind int) (set uint64, isNew bool) {
	suffix := seriesSuffixes[kind]
	metric := m.hashes[kind]
	if metric == 0 {
		metric = metricHash(m.name, suffix)
		m.hashes[kind] = metric
		p.addMetricOfResource(m, suffix, metric)
	}
	p.pairs = p.pairs[:0]
	names := metric ^ m.resourceKeys
	for i := range p.labels {
		l := &p.labels[i]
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
		if name := seriesLabels[kind]; name != "" {
			p.seeKey(fieldKey{ctx: contextAttribute, dataType: typeString, name: name, metric: m.name, suffix: suffix})
		}
	}
	if !p.values {
		return 0, false
	}
	before := len(p.written)
	// The limit of sets is for each metric of a resource. One resource can
	// have all the series of a metric, as a Prometheus exporter does.
	set = p.addRecord(m.resource, m.resource^metric, p.pairs, nil)
	return set, len(p.written) > before
}

// addSeriesLabel writes a value of the label that the metrics exporter adds
// to the series of a kind: a bound of a histogram, or a quantile of a
// summary. It is not in the hash of the set: the series of a point differ
// only in it. The caller adds the values only with a set that is new, so a
// bound that a later point of the series has first waits for the next day.
func (p *push) addSeriesLabel(m *metricWalk, kind int, set uint64, value string) {
	k := fieldKey{ctx: contextAttribute, dataType: typeString, name: seriesLabels[kind], metric: m.name, suffix: seriesSuffixes[kind]}
	one := [1]pair{{key: k, id: keyID(labelHash(k.ctx, k.dataType, xxhash.Sum64String(k.name)), m.hashes[kind]), str: value}}
	p.setValue(&one[0], xxhash.Sum64String(value))
	p.addOutside(m.resource, set, one[:], 0)
}

// addMetricOfResource writes the row that says that the resource has the
// metric, one time in a window.
func (p *push) addMetricOfResource(m *metricWalk, suffix string, metric uint64) {
	if !p.values || len(m.name)+len(suffix) > maxValueBytes {
		return
	}
	id := mix64(mix64(m.resource^linkSeed) ^ metric)
	if write, ahead := p.plan(id); write || ahead {
		p.rows = append(p.rows, row{
			key:          fieldKey{ctx: contextResource, dataType: typeString, name: metricNameField},
			str:          m.name + suffix,
			resourceHash: m.resource,
			seen:         p.mark(id, ahead),
		})
	}
}
