package changes

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/collector/pipeline"
)

func TestVersionCapAllow(t *testing.T) {
	day := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC).UnixMilli()
	type call struct {
		deployment   Deployment
		nowMilli     int64
		allowed      bool
		firstRefusal bool
	}
	testCases := []struct {
		name  string
		limit int
		calls []call
	}{
		{
			name:  "UnderLimit_Allowed",
			limit: 2,
			calls: []call{
				{deployment: Deployment{Service: "checkout", Version: "1.0"}, nowMilli: day, allowed: true},
				{deployment: Deployment{Service: "checkout", Version: "1.1"}, nowMilli: day, allowed: true},
			},
		},
		{
			name:  "OverLimit_Refused_FirstRefusalReportedOnce",
			limit: 2,
			calls: []call{
				{deployment: Deployment{Service: "cart", Version: "a"}, nowMilli: day, allowed: true},
				{deployment: Deployment{Service: "cart", Version: "b"}, nowMilli: day, allowed: true},
				{deployment: Deployment{Service: "cart", Version: "c"}, nowMilli: day, firstRefusal: true},
				{deployment: Deployment{Service: "cart", Version: "d"}, nowMilli: day},
			},
		},
		{
			name:  "OverLimit_AcceptedVersionsStillAllowed",
			limit: 1,
			calls: []call{
				{deployment: Deployment{Service: "ledger", Version: "7"}, nowMilli: day, allowed: true},
				{deployment: Deployment{Service: "ledger", Version: "8"}, nowMilli: day, firstRefusal: true},
				{deployment: Deployment{Service: "ledger", Version: "7"}, nowMilli: day + 3600000, allowed: true},
			},
		},
		{
			name:  "OtherServiceAndEnvironment_CountedApart",
			limit: 1,
			calls: []call{
				{deployment: Deployment{Service: "search", Environment: "prod", Version: "11"}, nowMilli: day, allowed: true},
				{deployment: Deployment{Service: "search", Environment: "staging", Version: "12"}, nowMilli: day, allowed: true},
				{deployment: Deployment{Service: "mailer", Environment: "prod", Version: "12"}, nowMilli: day, allowed: true},
				{deployment: Deployment{Service: "search", Environment: "prod", Version: "12"}, nowMilli: day, firstRefusal: true},
			},
		},
		{
			name:  "NextDay_CountStartsAgain",
			limit: 1,
			calls: []call{
				{deployment: Deployment{Service: "auth", Version: "5.0"}, nowMilli: day + 1000, allowed: true},
				{deployment: Deployment{Service: "auth", Version: "5.1"}, nowMilli: day + 2000, firstRefusal: true},
				{deployment: Deployment{Service: "auth", Version: "5.1"}, nowMilli: day + dayMilli, allowed: true},
				{deployment: Deployment{Service: "auth", Version: "5.2"}, nowMilli: day + dayMilli + 5, firstRefusal: true},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			versions := newVersionCap(testCase.limit)
			for i, call := range testCase.calls {
				allowed, firstRefusal := versions.Allow(call.deployment, call.nowMilli)
				assert.Equal(t, call.allowed, allowed, "call %d", i)
				assert.Equal(t, call.firstRefusal, firstRefusal, "call %d", i)
			}
		})
	}
}

func TestVersionCapReplace(t *testing.T) {
	day := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC).UnixMilli()
	testCases := []struct {
		name     string
		limit    int
		accepted []Deployment
		services []cappedService
		allowed  []Deployment
		refused  []Deployment
	}{
		{
			name:     "ServiceNotCountedHere_TakesTheVersionsOfTheRead",
			limit:    2,
			services: []cappedService{{service: "payments", environment: "prod", versions: []string{"6.0", "6.1"}}},
			allowed:  []Deployment{{Service: "payments", Environment: "prod", Version: "6.1"}},
			refused:  []Deployment{{Service: "payments", Environment: "prod", Version: "6.2"}},
		},
		{
			name:     "LocalVersionOutsideTheRead_RefusedAfterwards",
			limit:    2,
			accepted: []Deployment{{Service: "billing", Version: "local-1"}},
			services: []cappedService{{service: "billing", versions: []string{"shared-1", "shared-2"}}},
			allowed:  []Deployment{{Service: "billing", Version: "shared-2"}},
			refused:  []Deployment{{Service: "billing", Version: "local-1"}},
		},
		{
			name:     "MoreVersionsThanLimit_OnlyTheFirstKept",
			limit:    1,
			services: []cappedService{{service: "gateway", versions: []string{"g1", "g2"}}},
			allowed:  []Deployment{{Service: "gateway", Version: "g1"}},
			refused:  []Deployment{{Service: "gateway", Version: "g2"}},
		},
		{
			name:     "OtherServices_Untouched",
			limit:    1,
			accepted: []Deployment{{Service: "frontend", Version: "f1"}},
			services: []cappedService{{service: "orders", versions: []string{"o1"}}},
			allowed:  []Deployment{{Service: "frontend", Version: "f1"}},
			refused:  []Deployment{{Service: "frontend", Version: "f2"}},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			versions := newVersionCap(testCase.limit)
			for _, deployment := range testCase.accepted {
				versions.Allow(deployment, day)
			}

			versions.Replace(testCase.services, day)

			for _, deployment := range testCase.allowed {
				allowed, _ := versions.Allow(deployment, day)
				assert.True(t, allowed, deployment.Version)
			}
			for _, deployment := range testCase.refused {
				allowed, _ := versions.Allow(deployment, day)
				assert.False(t, allowed, deployment.Version)
			}
		})
	}
}

func TestWriterWriteDetectedCap(t *testing.T) {
	type push struct {
		after    time.Duration
		capped   []cappedService
		readErr  error
		versions []string
		expected []string
	}
	testCases := []struct {
		name   string
		pushes []push
	}{
		{
			name: "VersionsOverTheCap_NoRow",
			pushes: []push{
				{versions: []string{"v1", "v2", "v3", "v4"}, expected: []string{"v1", "v2"}},
			},
		},
		{
			name: "AcceptedVersions_WrittenAgainInTheNextWindow",
			pushes: []push{
				{versions: []string{"r1", "r2", "r3"}, expected: []string{"r1", "r2"}},
				{after: 31 * time.Minute, versions: []string{"r1", "r2", "r3"}, expected: []string{"r1", "r2"}},
			},
		},
		{
			name: "ReadOfOtherCollectors_ItsVersionsReplaceTheLocalOnes",
			pushes: []push{
				{versions: []string{"mine-1"}, expected: []string{"mine-1"}},
				{after: 31 * time.Minute, capped: []cappedService{{service: "checkout", versions: []string{"theirs-1", "theirs-2"}}}, versions: []string{"mine-1", "theirs-2"}, expected: []string{"theirs-2"}},
			},
		},
		{
			name: "FailedRead_LocalCountKept",
			pushes: []push{
				{versions: []string{"k1", "k2"}, expected: []string{"k1", "k2"}},
				{after: 31 * time.Minute, readErr: errors.New("timeout"), versions: []string{"k2", "k3"}, expected: []string{"k2"}},
			},
		},
		{
			name: "NextDay_CapStartsAgain",
			pushes: []push{
				{versions: []string{"d1", "d2", "d3"}, expected: []string{"d1", "d2"}},
				{after: 24 * time.Hour, versions: []string{"d3", "d4", "d5"}, expected: []string{"d3", "d4"}},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			now := time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC)
			cfg := DefaultConfig()
			cfg.MaxVersionsPerDay = 2
			writer, rows := newTestWriterWithConfig(t, cfg, pipeline.SignalMetrics, &now)

			for _, push := range testCase.pushes {
				now = now.Add(push.after)
				rows.capped, rows.readErr, rows.writes = push.capped, push.readErr, nil
				writer.readCappedServices(time.Second)

				for _, version := range push.versions {
					batch := writer.NewBatch()
					batch.AddDetected(context.Background(), newTestMap(t, map[string]any{"service.name": "checkout", "service.version": version}), uint64(now.UnixMilli()), Evidence{MetricName: "http.server.request.duration"})
					writer.Write(context.Background(), batch)
				}

				var written []string
				for _, write := range rows.writes {
					for _, row := range write {
						written = append(written, row.Labels.Values.ToMap()["service.version"])
					}
				}
				sort.Strings(written)
				assert.Equal(t, push.expected, written)
			}
		})
	}
}

func TestWriterStart(t *testing.T) {
	testCases := []struct {
		name            string
		capped          []cappedService
		readErr         error
		expectedAllowed bool
	}{
		{
			name:   "ServiceAtTheCap_RefusedFromTheFirstPush",
			capped: []cappedService{{service: "orders", versions: []string{"o1", "o2"}}},
		},
		{
			name:            "FailedRead_WriterStillStarts",
			readErr:         errors.New("connection refused"),
			expectedAllowed: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			now := time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC)
			cfg := DefaultConfig()
			cfg.MaxVersionsPerDay = 2
			writer, rows := newTestWriterWithConfig(t, cfg, pipeline.SignalTraces, &now)
			rows.capped, rows.readErr = testCase.capped, testCase.readErr

			writer.Start()

			allowed, _ := writer.versions.Allow(Deployment{Service: "orders", Version: "o3"}, now.UnixMilli())
			assert.Equal(t, testCase.expectedAllowed, allowed)
		})
	}
}
