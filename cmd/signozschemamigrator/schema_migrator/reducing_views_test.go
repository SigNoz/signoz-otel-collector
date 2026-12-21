package schemamigrator

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

var passedOnWindow = regexp.MustCompile(`AS increment,\s+__meter_fingerprint\s`)

func TestReducingViews_MeterFingerprint(t *testing.T) {
	testCases := []struct {
		name          string
		view          func(bool) CreateRefreshableMaterializedViewOperation
		wantAggregate int
		wantPassedOn  int
	}{
		{name: "Last60s", view: reducingLast60sView, wantAggregate: 2},
		{name: "Sum60sDelta", view: reducingSum60sDeltaView, wantAggregate: 2},
		{name: "Sum60sCumulative", view: reducingSum60sCumulativeView, wantAggregate: 2, wantPassedOn: 1},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			created := testCase.view(false)
			assert.NotContains(t, created.ToSQL(), "__meter_fingerprint")

			with := modifyReducingViewQuery(testCase.view, true).ToSQL()
			assert.True(t, strings.HasPrefix(with, "ALTER TABLE signoz_metrics."+created.ViewName+" MODIFY QUERY SELECT"), "the existing view is changed in place")
			assert.Equal(t, testCase.wantAggregate, strings.Count(with, "any(__meter_fingerprint) AS __meter_fingerprint"))
			assert.Len(t, passedOnWindow.FindAllString(with, -1), testCase.wantPassedOn)

			assert.Equal(t, "ALTER TABLE signoz_metrics."+created.ViewName+" MODIFY QUERY "+created.Query, modifyReducingViewQuery(testCase.view, false).ToSQL())
		})
	}
}
