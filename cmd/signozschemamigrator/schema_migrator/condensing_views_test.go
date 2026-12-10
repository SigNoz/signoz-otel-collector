package schemamigrator

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

var passedOnWindow = regexp.MustCompile(`AS increment,\s+__meter_fingerprint\s`)

func TestCondensingViews_MeterFingerprint(t *testing.T) {
	testCases := []struct {
		name          string
		view          func(bool) CreateRefreshableMaterializedViewOperation
		wantAggregate int
		wantPassedOn  int
	}{
		{name: "Last60s", view: condensingLast60sView, wantAggregate: 2},
		{name: "Sum60sDelta", view: condensingSum60sDeltaView, wantAggregate: 2},
		{name: "Sum60sCumulative", view: condensingSum60sCumulativeView, wantAggregate: 2, wantPassedOn: 1},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			without := testCase.view(false).ToSQL()
			assert.NotContains(t, without, "__meter_fingerprint")

			with := testCase.view(true).ToSQL()
			assert.Equal(t, testCase.wantAggregate, strings.Count(with, "any(__meter_fingerprint) AS __meter_fingerprint"))
			assert.Len(t, passedOnWindow.FindAllString(with, -1), testCase.wantPassedOn)
			assert.Contains(t, with, "__meter_fingerprint UInt64, computed_at DateTime", "the column goes before computed_at")
		})
	}
}
