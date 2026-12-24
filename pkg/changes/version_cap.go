package changes

import "sync"

const dayMilli = 24 * 60 * 60 * 1000

type serviceKey struct {
	service     string
	environment string
}

// versionCap holds, for each service and environment, the versions accepted in the UTC day.
type versionCap struct {
	limit int

	mu       sync.Mutex
	day      int64
	versions map[serviceKey]map[string]struct{}
	reported map[serviceKey]struct{}
}

func newVersionCap(limit int) *versionCap {
	return &versionCap{
		limit:    limit,
		versions: make(map[serviceKey]map[string]struct{}),
		reported: make(map[serviceKey]struct{}),
	}
}

func (c *versionCap) rotate(nowMilli int64) {
	if day := nowMilli / dayMilli; day != c.day {
		c.day = day
		clear(c.versions)
		clear(c.reported)
	}
}

// Allow reports whether a row of the version can be written, and whether this is the first refusal of the service in the day.
func (c *versionCap) Allow(deployment Deployment, nowMilli int64) (bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rotate(nowMilli)

	key := serviceKey{service: deployment.Service, environment: deployment.Environment}
	versions, ok := c.versions[key]
	if !ok {
		versions = make(map[string]struct{})
		c.versions[key] = versions
	}
	if _, ok := versions[deployment.Version]; ok {
		return true, false
	}
	if len(versions) < c.limit {
		versions[deployment.Version] = struct{}{}
		return true, false
	}
	_, reported := c.reported[key]
	c.reported[key] = struct{}{}
	return false, !reported
}

// Replace sets the versions of the services that all collectors together have at the limit.
func (c *versionCap) Replace(services []cappedService, nowMilli int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rotate(nowMilli)

	for _, service := range services {
		versions := make(map[string]struct{}, len(service.versions))
		for _, version := range service.versions[:min(len(service.versions), c.limit)] {
			versions[version] = struct{}{}
		}
		c.versions[serviceKey{service: service.service, environment: service.environment}] = versions
	}
}
